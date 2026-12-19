package config

import (
	"errors"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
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

func TestMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.yaml")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v", err)
	}
}
