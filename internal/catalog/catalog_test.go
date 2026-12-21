package catalog

import (
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 18, 22, 0, 0, 0, time.UTC)

func ver(n string, date string, added time.Duration) Version {
	v := Version{ID: "ver_" + n, Version: n, Key: "songs/" + n + ".m4a", Added: t0.Add(added)}
	if date != "" {
		v.Date = &date
	}
	return v
}

func versions(t Track) []string {
	var out []string
	for _, v := range t.Versions {
		out = append(out, v.Version)
	}
	return out
}

func TestTrackIDStableAndCaseInsensitive(t *testing.T) {
	a := TrackID("Nova Kite", "PAPER MOON", "")
	if a != TrackID("nova kite", "paper moon ", "") {
		t.Error("track ID depends on case or spaces")
	}
	if a == TrackID("Nova Kite", "PAPER MOON", "no vox") {
		t.Error("variant doesn't change the track ID")
	}
	if !strings.HasPrefix(a, "trk_") || len(a) != 16 {
		t.Errorf("TrackID = %q", a)
	}
	// Pinned: the phone keys its library on these, so they must never change.
	if a != "trk_8bfbee6934a2" {
		t.Errorf("TrackID changed: %q", a)
	}
}

func TestAddVersionOrdersNewestFirst(t *testing.T) {
	c := New()
	c.AddVersion("Nova Kite", "PAPER MOON", "", ver("2.9", "2026-12-14", 0))
	c.AddVersion("Nova Kite", "PAPER MOON", "", ver("2.10", "2026-12-15", 1))
	c.AddVersion("Nova Kite", "PAPER MOON", "", ver("1.0", "2026-12-01", 2))
	if len(c.Tracks) != 1 {
		t.Fatalf("tracks = %d, want 1", len(c.Tracks))
	}
	if got := versions(c.Tracks[0]); !reflect.DeepEqual(got, []string{"2.10", "2.9", "1.0"}) {
		t.Errorf("versions = %v", got)
	}
}

func TestVariantIsSeparateTrack(t *testing.T) {
	c := New()
	c.AddVersion("Nova Kite", "PAPER MOON", "no vox", ver("1.7", "", 0))
	c.AddVersion("Nova Kite", "PAPER MOON", "", ver("3.1", "", 1))
	c.AddVersion("GLASSWING", "DEN", "", ver("1.3", "", 2))
	var got []string
	for _, tr := range c.Tracks {
		got = append(got, tr.Artist+"/"+tr.Title+"/"+deref(tr.Variant))
	}
	want := []string{"GLASSWING/DEN/", "Nova Kite/PAPER MOON/", "Nova Kite/PAPER MOON/no vox"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tracks = %v, want %v", got, want)
	}
	if c.Tracks[1].Variant != nil {
		t.Error("main mix variant should be null")
	}
}

func TestRebounceSameVersionReplaces(t *testing.T) {
	c := New()
	if r := c.AddVersion("Nova Kite", "PAPER MOON", "", ver("3.2", "2026-12-18", 0)); r != nil {
		t.Fatalf("replaced = %+v on first add", r)
	}
	nv := ver("3.2", "2026-12-18", time.Hour)
	nv.Key = "songs/new.m4a"
	r := c.AddVersion("Nova Kite", "PAPER MOON", "", nv)
	if r == nil || r.Key != "songs/3.2.m4a" {
		t.Fatalf("replaced = %+v, want the old 3.2", r)
	}
	if vs := c.Tracks[0].Versions; len(vs) != 1 || vs[0].Key != "songs/new.m4a" {
		t.Errorf("versions = %+v", vs)
	}
}

func TestTieBreaks(t *testing.T) {
	a, b := ver("1.0", "2026-12-07", 0), ver("1.0", "2026-12-08", 0)
	if !newer(b, a) || newer(a, b) {
		t.Error("later date should win on a version tie")
	}
	c, d := ver("1.0", "", 0), ver("1.0", "", time.Minute)
	if !newer(d, c) {
		t.Error("later upload should win on a version and date tie")
	}
	if !newer(a, c) {
		t.Error("a dated version should beat an undated one")
	}
}

func TestNewestSpellingWins(t *testing.T) {
	c := New()
	c.AddVersion("Nova Kite", "paper moon", "", ver("1.0", "", 0))
	c.AddVersion("Nova Kite", "PAPER MOON", "", ver("1.1", "", 1))
	if len(c.Tracks) != 1 || c.Tracks[0].Title != "PAPER MOON" {
		t.Errorf("tracks = %+v", c.Tracks)
	}
}

func TestUnsortedListedOnce(t *testing.T) {
	c := New()
	c.AddUnsorted(Unsorted{Source: "vox - TAKE #12.aif", Reason: "no known artist", Added: t0})
	c.AddUnsorted(Unsorted{Source: "vox - TAKE #12.aif", Reason: "no known artist", Added: t0.Add(time.Hour)})
	if len(c.Unsorted) != 1 || !c.Unsorted[0].Added.Equal(t0.Add(time.Hour)) {
		t.Errorf("unsorted = %+v", c.Unsorted)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "catalog.json")
	if _, err := Load(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Load missing = %v, want ErrNotExist", err)
	}
	c := New()
	c.Updated = t0
	c.AddVersion("Nova Kite", "PAPER MOON", "no vox", ver("3.1", "2026-12-17", 0))
	c.AddUnsorted(Unsorted{Source: "x.wav", Reason: "no version", Added: t0})
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, c) {
		t.Errorf("round trip:\n got  %+v\n want %+v", got, c)
	}
}

func TestEmptyCatalogJSON(t *testing.T) {
	data, err := New().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	// The phone expects arrays, never null.
	if !strings.Contains(string(data), `"tracks": []`) || !strings.Contains(string(data), `"unsorted": []`) {
		t.Errorf("empty catalog = %s", data)
	}
	c, err := Unmarshal([]byte(`{"updated":"2026-12-18T22:00:00Z"}`))
	if err != nil || c.Tracks == nil || c.Unsorted == nil {
		t.Errorf("Unmarshal sparse = %+v, %v", c, err)
	}
}
