package watch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSeenPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "seen.json")
	s, err := OpenSeen(path)
	if err != nil {
		t.Fatal(err)
	}
	if !s.FirstRun() {
		t.Fatal("missing file should be first run")
	}
	k := Key{Path: "/b/Song.wav", Size: 10, ModTime: 123}
	if err := s.Add(k); err != nil {
		t.Fatal(err)
	}

	s2, err := OpenSeen(path)
	if err != nil {
		t.Fatal(err)
	}
	if s2.FirstRun() || !s2.Has(k) {
		t.Fatalf("reloaded: firstRun=%v has=%v", s2.FirstRun(), s2.Has(k))
	}
	if s2.Has(Key{Path: "/b/Song.wav", Size: 10, ModTime: 124}) {
		t.Fatal("different mtime should be a different key")
	}
}

func TestSeenAddFailureLeavesKeyUnseen(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenSeen(filepath.Join(dir, "seen.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })

	k := Key{Path: "/b/Song.wav", Size: 10, ModTime: 123}
	if err := s.Add(k); err == nil {
		t.Fatal("expected save to fail in a read-only dir")
	}
	if s.Has(k) {
		t.Fatal("key should not be marked seen when saving failed")
	}
}

func TestSeenCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seen.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSeen(path); err == nil {
		t.Fatal("expected an error for a corrupt seen file")
	}
}
