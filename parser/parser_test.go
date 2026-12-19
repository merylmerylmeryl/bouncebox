package parser

import (
	"testing"
	"time"
)

// Cases 1–37 are real bounce filenames with the artist and track names
// replaced by fake ones (the repo is public). Prefixes, casing, separators,
// punctuation, version and date are exactly as Logic's bounce folder has them.

var testArtists = []string{"Nova Kite", "GLASSWING"}

func day(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.UTC) }

type want struct {
	artist, title, variant string
	major, minor           int
	date                   time.Time
}

func TestParseRealNames(t *testing.T) {
	ok := func(artist, title, variant string, major, minor int, date time.Time) *want {
		return &want{artist, title, variant, major, minor, date}
	}
	const (
		nk = "Nova Kite"
		gw = "GLASSWING"
	)
	cases := []struct {
		name string
		want *want // nil = unparseable
	}{
		{"111 GLASSWING - NEON GHOST - no vox - v1.3 12-07-26.wav", ok(gw, "NEON GHOST", "no vox", 1, 3, day(12, 7))},
		{"111 GLASSWING - WARM TAPES COLD KEYS v1.2 12-07-26.wav", ok(gw, "WARM TAPES COLD KEYS", "", 1, 2, day(12, 7))},
		{"111 GLASSWING - no vox - MOTH QUEEN v1.3 12-08-26.wav", ok(gw, "MOTH QUEEN", "no vox", 1, 3, day(12, 8))},
		{"111 GLASSWING - no vox - DEN v1.3 12-07-26.wav", ok(gw, "DEN", "no vox", 1, 3, day(12, 7))},
		{"111 NOVA KITE - STATIC HEART v1.6 12-08-26.wav", ok(nk, "STATIC HEART", "", 1, 6, day(12, 8))},
		{"111 NOVA KITE - no guitar - under the ice v1.3 12-07-26.wav", ok(nk, "under the ice", "no guitar", 1, 3, day(12, 7))},
		{"111 nova kite - PAPER MOON - no vox - v1.7 12-08-26.wav", ok(nk, "PAPER MOON", "no vox", 1, 7, day(12, 8))},
		{"111 nova kite - PAPER MOON - v2.0 12-10-26.wav", ok(nk, "PAPER MOON", "", 2, 0, day(12, 10))},
		{"111 nova kite - PAPER MOON - v2.1 12-10-26.wav", ok(nk, "PAPER MOON", "", 2, 1, day(12, 10))},
		{"111 nova kite - PAPER MOON - v2.2 12-11-26.wav", ok(nk, "PAPER MOON", "", 2, 2, day(12, 11))},
		{"111 nova kite - PAPER MOON - v2.3 12-12-26.wav", ok(nk, "PAPER MOON", "", 2, 3, day(12, 12))},
		{"111 nova kite - PAPER MOON - v2.4 12-13-26.wav", ok(nk, "PAPER MOON", "", 2, 4, day(12, 13))},
		{"111 nova kite - PAPER MOON - v2.5 12-13-26.wav", ok(nk, "PAPER MOON", "", 2, 5, day(12, 13))},
		{"111 nova kite - PAPER MOON - v2.6 12-13-26.wav", ok(nk, "PAPER MOON", "", 2, 6, day(12, 13))},
		{"111 nova kite - PAPER MOON - v2.7 12-14-26.wav", ok(nk, "PAPER MOON", "", 2, 7, day(12, 14))},
		{"111 nova kite - PAPER MOON - v2.8 12-14-26.wav", ok(nk, "PAPER MOON", "", 2, 8, day(12, 14))},
		{"111 nova kite - PAPER MOON - v3.0 12-15-26.wav", ok(nk, "PAPER MOON", "", 3, 0, day(12, 15))},
		{"111 nova kite - PAPER MOON - v3.1 12-17-26.wav", ok(nk, "PAPER MOON", "", 3, 1, day(12, 17))},
		{"111 nova kite - PAPER MOON - v3.2 12-18-26.wav", ok(nk, "PAPER MOON", "", 3, 2, day(12, 18))},
		{"111 nova kite - PAPER MOON - v3.3 12-18-26.wav", ok(nk, "PAPER MOON", "", 3, 3, day(12, 18))},
		{"111 nova kite - PAPER MOON - v3.4 12-18-26.wav", ok(nk, "PAPER MOON", "", 3, 4, day(12, 18))},
		{"111 nova kite - PAPER MOON - v3.5 12-18-26.wav", ok(nk, "PAPER MOON", "", 3, 5, day(12, 18))},
		{"111 nova kite - PAPER MOON - v3.6 12-18-26.wav", ok(nk, "PAPER MOON", "", 3, 6, day(12, 18))},
		{"111 nova kite - purr x3 (no vox) v1.0 12-07-26.wav", ok(nk, "purr x3", "no vox", 1, 0, day(12, 7))},
		{"111 nova kite - u never call ;( - no vox - v1.5 12-08-26.wav", ok(nk, "u never call ;(", "no vox", 1, 5, day(12, 8))},
		{"111 nova kite - u never call ;( - no vox - v1.6 12-09-26.wav", ok(nk, "u never call ;(", "no vox", 1, 6, day(12, 9))},
		{"___ nova kite - u never call ;( - no vox - v1.4 12-08-26.wav", ok(nk, "u never call ;(", "no vox", 1, 4, day(12, 8))},
		{"____GLASSWING - no vox - MOTH QUEEN v1.2 12-07-26.wav", ok(gw, "MOTH QUEEN", "no vox", 1, 2, day(12, 7))},
		{"____NOVA KITE - STATIC HEART v1.3 12-07-26.wav", ok(nk, "STATIC HEART", "", 1, 3, day(12, 7))},
		{"____NOVA KITE - STATIC HEART v1.4 12-08-26.wav", ok(nk, "STATIC HEART", "", 1, 4, day(12, 8))},
		// Any run of digits and underscores at the start is junk, spaces or not.
		{"_NOVA KITE - STATIC HEART v1.4 12-08-26.wav", ok(nk, "STATIC HEART", "", 1, 4, day(12, 8))},
		{"_ nova kite - PAPER MOON - v3.1 12-17-26.wav", ok(nk, "PAPER MOON", "", 3, 1, day(12, 17))},
		{"1_nova kite - PAPER MOON - v3.1 12-17-26.wav", ok(nk, "PAPER MOON", "", 3, 1, day(12, 17))},
		{"111nova kite - PAPER MOON - v3.1 12-17-26.wav", ok(nk, "PAPER MOON", "", 3, 1, day(12, 17))},
		{"01 _ 2__GLASSWING - DEN v1.3 12-07-26.wav", ok(gw, "DEN", "", 1, 3, day(12, 7))},
		{"____NOVA KITE - STATIC HEART v1.5 12-08-26.wav", ok(nk, "STATIC HEART", "", 1, 5, day(12, 8))},
		{"____nova kite - PAPER MOON - no vox - v1.6 12-07-26.wav", ok(nk, "PAPER MOON", "no vox", 1, 6, day(12, 7))},
		{"____nova kite - u never call ;( - no vox - v1.3 12-07-26.wav", ok(nk, "u never call ;(", "no vox", 1, 3, day(12, 7))},
		{"PAPER MOON - this is fine.wav", nil},
		{"PAPER MOON - dadadadadadada.wav", nil},
		{"vox - MAIN #31.aif", nil},
		{"vox 8bit - shouty parts and final melody #66.aif", nil},
	}
	p := mustNew(t, Config{Artists: testArtists})
	for _, c := range cases {
		check(t, p, c.name, c.want)
	}
}

func TestParseEdgeCases(t *testing.T) {
	p := mustNew(t, Config{Artists: testArtists})
	cases := []struct {
		name string
		want *want
	}{
		// Minor is an integer: v2.10 is minor 10, not 1.
		{"nova kite - PAPER MOON - v2.10 12-18-26.wav", &want{"Nova Kite", "PAPER MOON", "", 2, 10, day(12, 18)}},
		// "x3" and a bare "v" are not versions.
		{"nova kite - purr x3 v1.0 12-07-26.wav", &want{"Nova Kite", "purr x3", "", 1, 0, day(12, 7)}},
		{"nova kite - v for vendetta v1.0 12-07-26.wav", &want{"Nova Kite", "v for vendetta", "", 1, 0, day(12, 7)}},
		// Variant tags match case-insensitively and come back canonical.
		{"nova kite - PAPER MOON - NO VOX - v1.0 12-07-26.wav", &want{"Nova Kite", "PAPER MOON", "no vox", 1, 0, day(12, 7)}},
		{"nova kite - PAPER MOON (No Guitar) v1.0 12-07-26.wav", &want{"Nova Kite", "PAPER MOON", "no guitar", 1, 0, day(12, 7)}},
		// Version as its own segment before the variant.
		{"nova kite - PAPER MOON - v1.0 - no vox 12-07-26.wav", &want{"Nova Kite", "PAPER MOON", "no vox", 1, 0, day(12, 7)}},
		// A title can contain " - ".
		{"nova kite - PAPER MOON - reprise v1.0 12-07-26.wav", &want{"Nova Kite", "PAPER MOON - reprise", "", 1, 0, day(12, 7)}},
		// Date is optional; artist and version are not.
		{"nova kite - PAPER MOON v1.0.wav", &want{"Nova Kite", "PAPER MOON", "", 1, 0, time.Time{}}},
		{"111 ____nova kite - PAPER MOON v1.0 12-07-26.m4a", &want{"Nova Kite", "PAPER MOON", "", 1, 0, day(12, 7)}},
		// Non-ASCII title.
		{"nova kite - café ☆ v1.0 12-07-26.wav", &want{"Nova Kite", "café ☆", "", 1, 0, day(12, 7)}},
		// No extension.
		{"nova kite - PAPER MOON v1.2 12-07-26", &want{"Nova Kite", "PAPER MOON", "", 1, 2, day(12, 7)}},

		// Unparseable.
		{"nova kite - PAPER MOON 12-07-26.wav", nil},                    // no version
		{"someone else - PAPER MOON v1.0 12-07-26.wav", nil},            // unknown artist
		{"PAPER MOON v1.0 12-07-26.wav", nil},                           // no artist segment
		{"111 GLASSWING - v1.0 12-07-26.wav", nil},                      // no title
		{"nova kite - PAPER MOON v1.0 13-45-26.wav", nil},               // impossible date
		{"nova kite - PAPER MOON - v1.0 - v1.1 12-07-26.wav", nil},      // two versions
		{"nova kite - PAPER MOON - no vox - no guitar - v1.0.wav", nil}, // two variants
		{"", nil},
	}
	for _, c := range cases {
		check(t, p, c.name, c.want)
	}
}

func TestReason(t *testing.T) {
	p := mustNew(t, Config{Artists: testArtists})
	r := p.Parse("PAPER MOON - this is fine.wav")
	if r.OK || r.Reason != "no known artist, no version" {
		t.Errorf("got OK=%v Reason=%q", r.OK, r.Reason)
	}
}

func TestCustomVariants(t *testing.T) {
	p := mustNew(t, Config{Artists: testArtists, Variants: []string{"instrumental"}})
	check(t, p, "nova kite - PAPER MOON (instrumental) v1.0 12-07-26.wav",
		&want{"Nova Kite", "PAPER MOON", "instrumental", 1, 0, day(12, 7)})
	// Defaults are replaced, not extended.
	check(t, p, "nova kite - PAPER MOON - no vox - v1.0 12-07-26.wav",
		&want{"Nova Kite", "PAPER MOON - no vox", "", 1, 0, day(12, 7)})
}

func TestAliases(t *testing.T) {
	p := mustNew(t, Config{
		Artists:       testArtists,
		ArtistAliases: map[string]string{"nova kit": "Nova Kite", "GLASWING": "glasswing"},
		TitleAliases: []TitleAlias{
			{Artist: "Nova Kite", From: "PAPR MOON", To: "PAPER MOON"},
			{Artist: "nova kit", From: "statik heart", To: "STATIC HEART"}, // via an artist alias
			{Artist: "GLASSWING", From: "moth qeen", To: "MOTH QUEEN"},
		},
	})
	nk, gw := "Nova Kite", "GLASSWING"
	cases := []struct {
		name string
		want *want
	}{
		// Artist alias, any case, comes back canonical.
		{"111 NOVA KIT - PAPER MOON v1.0 12-07-26.wav", &want{nk, "PAPER MOON", "", 1, 0, day(12, 7)}},
		{"____glaswing - DEN v1.3 12-07-26.wav", &want{gw, "DEN", "", 1, 3, day(12, 7)}},
		// Title alias, any case; the variant is kept.
		{"111 nova kite - papr moon - v2.0 12-10-26.wav", &want{nk, "PAPER MOON", "", 2, 0, day(12, 10)}},
		{"111 nova kite - PAPR MOON (no vox) v2.0 12-10-26.wav", &want{nk, "PAPER MOON", "no vox", 2, 0, day(12, 10)}},
		// Artist alias and title alias together.
		{"111 nova kit - PAPR MOON v2.0 12-10-26.wav", &want{nk, "PAPER MOON", "", 2, 0, day(12, 10)}},
		{"111 nova kite - STATIK HEART v1.0 12-07-26.wav", &want{nk, "STATIC HEART", "", 1, 0, day(12, 7)}},
		// Title aliases are per artist.
		{"111 GLASSWING - PAPR MOON v1.0 12-07-26.wav", &want{gw, "PAPR MOON", "", 1, 0, day(12, 7)}},
		{"111 nova kite - moth qeen v1.0 12-07-26.wav", &want{nk, "moth qeen", "", 1, 0, day(12, 7)}},
		// Whole title only, not a substring.
		{"111 nova kite - PAPR MOON - reprise v1.0 12-07-26.wav", &want{nk, "PAPR MOON - reprise", "", 1, 0, day(12, 7)}},
		// Aliases don't rescue a name missing a version.
		{"111 nova kit - PAPR MOON 12-07-26.wav", nil},
	}
	for _, c := range cases {
		check(t, p, c.name, c.want)
	}
}

func TestConfigErrors(t *testing.T) {
	for name, c := range map[string]Config{
		"empty artist":            {Artists: []string{"Nova Kite", " "}},
		"artist twice":            {Artists: []string{"Nova Kite", "NOVA KITE"}},
		"empty variant":           {Artists: testArtists, Variants: []string{""}},
		"alias to unknown artist": {Artists: testArtists, ArtistAliases: map[string]string{"nova kit": "Nova Kyte"}},
		"empty artist alias":      {Artists: testArtists, ArtistAliases: map[string]string{"": "Nova Kite"}},
		"alias shadows artist":    {Artists: testArtists, ArtistAliases: map[string]string{"glasswing": "Nova Kite"}},
		"title alias, bad artist": {Artists: testArtists, TitleAliases: []TitleAlias{{"Nobody", "a", "b"}}},
		"title alias, empty from": {Artists: testArtists, TitleAliases: []TitleAlias{{"Nova Kite", " ", "b"}}},
		"title alias, empty to":   {Artists: testArtists, TitleAliases: []TitleAlias{{"Nova Kite", "a", ""}}},
		"title aliased two ways":  {Artists: testArtists, TitleAliases: []TitleAlias{{"Nova Kite", "a", "b"}, {"nova kite", "A", "c"}}},
	} {
		if _, err := New(c); err == nil {
			t.Errorf("%s: New succeeded, want error", name)
		}
	}
	// Repeating an identical alias is fine.
	mustNew(t, Config{Artists: testArtists, TitleAliases: []TitleAlias{{"Nova Kite", "a", "b"}, {"nova kite", "A", "b"}}})
}

func mustNew(t *testing.T, c Config) *Parser {
	t.Helper()
	p, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestVersionLess(t *testing.T) {
	for _, c := range []struct {
		a, b Version
		less bool
	}{
		{Version{2, 9}, Version{2, 10}, true},
		{Version{2, 10}, Version{2, 9}, false},
		{Version{1, 9}, Version{2, 0}, true},
		{Version{3, 1}, Version{3, 1}, false},
	} {
		if got := c.a.Less(c.b); got != c.less {
			t.Errorf("%v.Less(%v) = %v, want %v", c.a, c.b, got, c.less)
		}
	}
}

func check(t *testing.T, p *Parser, name string, w *want) {
	t.Helper()
	r := p.Parse(name)
	if w == nil {
		if r.OK {
			t.Errorf("%q: parsed as %+v, want unparseable", name, r)
		} else if r.Reason == "" {
			t.Errorf("%q: unparseable with empty Reason", name)
		}
		return
	}
	if !r.OK {
		t.Errorf("%q: unparseable (%s)", name, r.Reason)
		return
	}
	got := want{r.Artist, r.Title, r.Variant, r.Version.Major, r.Version.Minor, r.Date}
	if got != *w {
		t.Errorf("%q:\n got  %+v\n want %+v", name, got, *w)
	}
}
