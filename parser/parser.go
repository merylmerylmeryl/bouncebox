// Package parser turns a Logic bounce filename into artist, title, variant,
// version and date. It is pure: no file system, no clock, no network.
//
// Rules (docs/PLAN.md, "Filename parser"):
//  1. Strip the extension.
//  2. Strip sorting junk at the start: leading digits plus space ("111 ")
//     and leading underscores ("____").
//  3. Pull an MM-DD-YY date off the end (optional).
//  4. Split the rest on " - ".
//  5. Pull the version: v<major>.<minor>, as its own segment or stuck to the
//     end of one (required).
//  6. Pull variant tags, as their own segment or in parentheses (optional).
//  7. The first remaining segment is the artist, matched case-insensitively
//     against the known list (required).
//  8. Whatever is left is the title, kept as typed (required).
//
// A name that breaks a required rule is not guessed at: Result.OK is false
// and Result.Reason says why, so the caller can list it as unuploadable.
package parser

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultVariants are the variant tags used when none are configured.
var DefaultVariants = []string{"no vox", "no guitar"}

// Version is a bounce version. Minor is compared as an integer, so v2.10 is
// newer than v2.9.
type Version struct {
	Major, Minor int
}

// Less reports whether v is older than o.
func (v Version) Less(o Version) bool {
	if v.Major != o.Major {
		return v.Major < o.Major
	}
	return v.Minor < o.Minor
}

func (v Version) String() string { return fmt.Sprintf("%d.%d", v.Major, v.Minor) }

// Result is what Parse found. Fields other than OK and Reason are only
// meaningful when OK is true.
type Result struct {
	Artist  string // canonical spelling from the known list
	Title   string // as typed
	Variant string // canonical tag, e.g. "no vox"; "" for the main mix
	Version Version
	Date    time.Time // UTC midnight; zero if the name has no date
	OK      bool
	Reason  string // why OK is false, e.g. "no known artist, no version"
}

// Parser holds the known artists and variant tags.
type Parser struct {
	artists  map[string]string // lower-case -> canonical
	variants []string          // canonical spellings
}

// New returns a Parser. artists are canonical spellings ("Nova Kite");
// matching is case-insensitive. If variants is nil, DefaultVariants is used.
func New(artists, variants []string) *Parser {
	p := &Parser{artists: make(map[string]string, len(artists))}
	for _, a := range artists {
		p.artists[strings.ToLower(strings.TrimSpace(a))] = a
	}
	if variants == nil {
		variants = DefaultVariants
	}
	p.variants = variants
	return p
}

var (
	extRe     = regexp.MustCompile(`\.[A-Za-z0-9]{1,5}$`)
	junkRe    = regexp.MustCompile(`^(?:\d+ +|_+ *)+`)
	dateRe    = regexp.MustCompile(`(?:^|\s)(\d{2})-(\d{2})-(\d{2})$`)
	versionRe = regexp.MustCompile(`(?:^|\s)[vV](\d+)\.(\d+)$`)
)

// Parse parses one filename (base name, with or without extension).
func (p *Parser) Parse(filename string) Result {
	var r Result

	s := extRe.ReplaceAllString(filename, "")
	s = junkRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)

	if m := dateRe.FindStringSubmatchIndex(s); m != nil {
		mm, _ := strconv.Atoi(s[m[2]:m[3]])
		dd, _ := strconv.Atoi(s[m[4]:m[5]])
		yy, _ := strconv.Atoi(s[m[6]:m[7]])
		d := time.Date(2000+yy, time.Month(mm), dd, 0, 0, 0, 0, time.UTC)
		if d.Month() != time.Month(mm) || d.Day() != dd {
			return fail(fmt.Sprintf("invalid date %q", s[m[2]:m[7]]))
		}
		r.Date = d
		s = trimSep(s[:m[0]])
	}

	var (
		rest     []string
		versions int
		variants int
	)
	for _, seg := range strings.Split(s, " - ") {
		seg = strings.TrimSpace(seg)

		if m := versionRe.FindStringSubmatchIndex(seg); m != nil {
			r.Version.Major, _ = strconv.Atoi(seg[m[2]:m[3]])
			r.Version.Minor, _ = strconv.Atoi(seg[m[4]:m[5]])
			versions++
			seg = strings.TrimSpace(seg[:m[0]])
		}

		if v, ok := p.variantSegment(seg); ok {
			r.Variant = v
			variants++
			continue
		}
		if v, without, ok := p.variantInParens(seg); ok {
			r.Variant = v
			variants++
			seg = without
		}

		if seg != "" {
			rest = append(rest, seg)
		}
	}

	var problems []string
	if versions > 1 {
		problems = append(problems, "more than one version")
	}
	if variants > 1 {
		problems = append(problems, "more than one variant")
	}
	if len(rest) > 0 {
		if a, ok := p.artists[strings.ToLower(rest[0])]; ok {
			r.Artist = a
			r.Title = strings.Join(rest[1:], " - ")
		}
	}
	if r.Artist == "" {
		problems = append(problems, "no known artist")
	}
	if versions == 0 {
		problems = append(problems, "no version")
	}
	if r.Artist != "" && r.Title == "" {
		problems = append(problems, "no title")
	}
	if len(problems) > 0 {
		return fail(strings.Join(problems, ", "))
	}

	r.OK = true
	return r
}

// variantSegment reports whether seg is exactly a variant tag.
func (p *Parser) variantSegment(seg string) (string, bool) {
	for _, v := range p.variants {
		if strings.EqualFold(seg, v) {
			return v, true
		}
	}
	return "", false
}

// variantInParens finds "(tag)" inside seg and returns seg without it.
func (p *Parser) variantInParens(seg string) (variant, without string, ok bool) {
	for i := 0; i < len(seg); i++ {
		if seg[i] != '(' {
			continue
		}
		for _, v := range p.variants {
			tag := "(" + v + ")"
			end := i + len(tag)
			if end <= len(seg) && strings.EqualFold(seg[i:end], tag) {
				without = strings.TrimSpace(seg[:i]) + " " + strings.TrimSpace(seg[end:])
				return v, strings.TrimSpace(without), true
			}
		}
	}
	return "", seg, false
}

// trimSep drops trailing spaces and a dangling " -" separator.
func trimSep(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, " -")
	return strings.TrimSpace(s)
}

func fail(reason string) Result { return Result{Reason: reason} }
