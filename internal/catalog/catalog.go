// Package catalog is catalog.json, the contract between the Mac and the
// phone: every uploaded version of every track, plus the bounces that
// couldn't be parsed. The daemon keeps a local copy as the source of truth
// and publishes it to S3 after each change.
package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Catalog struct {
	Updated  time.Time  `json:"updated"`
	Tracks   []Track    `json:"tracks"`
	Unsorted []Unsorted `json:"unsorted"`
}

// Track is one song in one variant: "PAPER MOON" and "PAPER MOON (no vox)"
// are separate tracks, so an instrumental never replaces the full mix.
type Track struct {
	ID       string    `json:"id"` // derived from the identity; stable across re-parses
	Artist   string    `json:"artist"`
	Title    string    `json:"title"`
	Variant  *string   `json:"variant"`  // null for the main mix
	Versions []Version `json:"versions"` // newest first
}

type Version struct {
	ID       string    `json:"id"`
	Version  string    `json:"version"` // "3.1"
	Date     *string   `json:"date"`    // "2026-12-17", or null if the name had none
	Key      string    `json:"key"`     // S3 key: songs/<random>.m4a
	Duration float64   `json:"duration"`
	Bytes    int64     `json:"bytes"`
	Source   string    `json:"source"` // original filename
	Added    time.Time `json:"added"`  // when it was uploaded
}

// Unsorted is a bounce whose name couldn't be parsed. It isn't uploaded;
// it's listed so the phone can show what was skipped and why.
type Unsorted struct {
	Source string    `json:"source"`
	Reason string    `json:"reason"`
	Added  time.Time `json:"added"`
}

// New returns an empty catalog.
func New() *Catalog { return &Catalog{Tracks: []Track{}, Unsorted: []Unsorted{}} }

// TrackID derives a track's ID from its identity (case-insensitive).
func TrackID(artist, title, variant string) string {
	sum := sha256.Sum256([]byte(fold(artist) + "\x00" + fold(title) + "\x00" + fold(variant)))
	return "trk_" + hex.EncodeToString(sum[:6])
}

func fold(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// Superseded returns the versions that adding v makes obsolete, without
// changing anything: every other version of the track if v is its newest. If
// v is older than one already there, only an entry with v's own number is
// obsolete, so a late bounce of an old version never costs the newest one.
func (c *Catalog) Superseded(artist, title, variant string, v Version) []Version {
	id := TrackID(artist, title, variant)
	for _, t := range c.Tracks {
		if t.ID != id {
			continue
		}
		var same, others []Version
		newest := true
		for _, o := range t.Versions {
			switch {
			case o.Key == v.Key: // v itself: the step is being repeated
			case o.Version == v.Version:
				same = append(same, o)
			default:
				others = append(others, o)
				newest = newest && newer(v, o)
			}
		}
		if newest {
			return append(same, others...)
		}
		return same
	}
	return nil
}

// Drop removes the versions with these S3 keys. It never removes a track's
// last version.
func (c *Catalog) Drop(old []Version) {
	drop := make(map[string]bool)
	for _, v := range old {
		drop[v.Key] = true
	}
	for i := range c.Tracks {
		var kept []Version
		for _, v := range c.Tracks[i].Versions {
			if !drop[v.Key] {
				kept = append(kept, v)
			}
		}
		if len(kept) > 0 {
			c.Tracks[i].Versions = kept
		}
	}
}

// HasKey reports whether any version points at this S3 key.
func (c *Catalog) HasKey(key string) bool {
	for _, t := range c.Tracks {
		for _, v := range t.Versions {
			if v.Key == key {
				return true
			}
		}
	}
	return false
}

// AddVersion adds v to its track, creating the track if needed. A version
// with the same number replaces the old entry (a re-bounce of v3.2 over
// v3.2), and the old entry is returned.
func (c *Catalog) AddVersion(artist, title, variant string, v Version) (replaced *Version) {
	id := TrackID(artist, title, variant)
	var t *Track
	for i := range c.Tracks {
		if c.Tracks[i].ID == id {
			t = &c.Tracks[i]
			break
		}
	}
	if t == nil {
		c.Tracks = append(c.Tracks, Track{ID: id})
		t = &c.Tracks[len(c.Tracks)-1]
	}
	// Newest spelling wins, so a title alias added later fixes the display.
	t.Artist, t.Title = artist, title
	t.Variant = nil
	if variant != "" {
		t.Variant = &variant
	}

	for i := range t.Versions {
		if t.Versions[i].Version == v.Version {
			old := t.Versions[i]
			replaced = &old
			t.Versions = append(t.Versions[:i], t.Versions[i+1:]...)
			break
		}
	}
	t.Versions = append(t.Versions, v)
	sort.SliceStable(t.Versions, func(i, j int) bool { return newer(t.Versions[i], t.Versions[j]) })

	sort.SliceStable(c.Tracks, func(i, j int) bool {
		a, b := c.Tracks[i], c.Tracks[j]
		if x, y := fold(a.Artist), fold(b.Artist); x != y {
			return x < y
		}
		if x, y := fold(a.Title), fold(b.Title); x != y {
			return x < y
		}
		return a.Variant == nil && b.Variant != nil ||
			a.Variant != nil && b.Variant != nil && *a.Variant < *b.Variant
	})
	return replaced
}

// newer orders versions: highest number, then latest date, then latest upload.
func newer(a, b Version) bool {
	am, an := splitVersion(a.Version)
	bm, bn := splitVersion(b.Version)
	if am != bm {
		return am > bm
	}
	if an != bn {
		return an > bn
	}
	ad, bd := deref(a.Date), deref(b.Date)
	if ad != bd {
		return ad > bd // ISO dates sort as strings; "" (no date) is oldest
	}
	return a.Added.After(b.Added)
}

func splitVersion(s string) (major, minor int) {
	fmt.Sscanf(s, "%d.%d", &major, &minor)
	return
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// AddUnsorted records a skipped bounce. The same filename is listed once.
func (c *Catalog) AddUnsorted(u Unsorted) {
	for i := range c.Unsorted {
		if c.Unsorted[i].Source == u.Source {
			c.Unsorted[i] = u
			return
		}
	}
	c.Unsorted = append(c.Unsorted, u)
}

// Marshal returns the catalog as indented JSON.
func (c *Catalog) Marshal() ([]byte, error) { return json.MarshalIndent(c, "", "  ") }

// Unmarshal parses catalog JSON.
func Unmarshal(data []byte) (*Catalog, error) {
	c := New()
	if err := json.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	if c.Tracks == nil {
		c.Tracks = []Track{}
	}
	if c.Unsorted == nil {
		c.Unsorted = []Unsorted{}
	}
	return c, nil
}

// Load reads a local catalog. A missing file returns an error satisfying
// errors.Is(err, fs.ErrNotExist).
func Load(path string) (*Catalog, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Unmarshal(data)
}

// Save writes the catalog to path via a temp file and rename, so a crash
// can't leave a half-written file.
func (c *Catalog) Save(path string) error {
	data, err := c.Marshal()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".catalog-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
