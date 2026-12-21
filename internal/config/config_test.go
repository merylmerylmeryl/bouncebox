package config

import (
	"errors"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestExampleConfigLoads(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	c, err := Load(filepath.Join(filepath.Dir(file), "..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Artists) != 2 || c.S3.Bucket == "" || c.S3.Profile != "bouncebox" {
		t.Errorf("got %+v", c)
	}
	p, err := c.Parser()
	if err != nil {
		t.Fatal(err)
	}
	r := p.Parse("111 nova kit - papr moon (no vox) v1.0 12-07-26.wav")
	if !r.OK || r.Artist != "Nova Kite" || r.Title != "PAPER MOON" || r.Variant != "no vox" {
		t.Errorf("parse via example config = %+v", r)
	}
}

func TestMinimalConfig(t *testing.T) {
	c, err := parse([]byte("artists: [Nova Kite]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.S3.Bucket != "" {
		t.Error("bucket should be empty")
	}
}

func TestConfigErrors(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, errHas string }{
		"empty":            {"", "artists"},
		"no artists":       {"artists: []\n", "artists"},
		"typo'd key":       {"artists: [A]\nartist_alias:\n  a: A\n", "artist_alias"},
		"bad alias":        {"artists: [A]\nartist_aliases:\n  b: C\n", "not in the artist list"},
		"bucket no region": {"artists: [A]\ns3:\n  bucket: b\n", "region"},
		"not yaml":         {"artists: [A\n", "yaml"},
	} {
		_, err := parse([]byte(tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.errHas) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, tc.errHas)
		}
	}
}

func TestNtfyDefaults(t *testing.T) {
	c, err := parse([]byte("artists: [A]\nntfy:\n  topic: bouncebox-k3x9q7mw2p\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Ntfy.Server != "https://ntfy.sh" || c.Ntfy.LinkExpiry != 15*time.Minute || c.Ntfy.HideNames || c.Ntfy.OpenPlayer {
		t.Errorf("ntfy = %+v", c.Ntfy)
	}
	c, err = parse([]byte("artists: [A]\nntfy:\n  topic: t\n  link_expiry: 1h\n  hide_names: true\n  open_player: true\n  server: https://ntfy.example.com\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Ntfy.LinkExpiry != time.Hour || !c.Ntfy.HideNames || !c.Ntfy.OpenPlayer || c.Ntfy.Server != "https://ntfy.example.com" {
		t.Errorf("ntfy = %+v", c.Ntfy)
	}
	// No topic: nothing to default.
	if c, _ := parse([]byte("artists: [A]\n")); c.Ntfy.Server != "" {
		t.Errorf("ntfy without topic = %+v", c.Ntfy)
	}
}

func TestNtfyErrors(t *testing.T) {
	for name, y := range map[string]string{
		"topic with slash":  "artists: [A]\nntfy:\n  topic: a/b\n",
		"expiry too long":   "artists: [A]\nntfy:\n  topic: t\n  link_expiry: 200h\n",
		"expiry too short":  "artists: [A]\nntfy:\n  topic: t\n  link_expiry: 10s\n",
		"expiry not a time": "artists: [A]\nntfy:\n  topic: t\n  link_expiry: soon\n",
	} {
		if _, err := parse([]byte(y)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.yaml")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v", err)
	}
}
