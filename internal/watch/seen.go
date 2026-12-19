package watch

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// Seen is the persisted set of keys already reported, so rescans and
// restarts never report a file twice. It's a JSON file for now; the SQLite
// state store (milestone 5) replaces it.
type Seen struct {
	path     string
	keys     map[string]bool
	firstRun bool
}

// OpenSeen loads the seen set from path. A missing file means first run.
func OpenSeen(path string) (*Seen, error) {
	s := &Seen{path: path, keys: make(map[string]bool)}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		s.firstRun = true
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var list []string
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	for _, k := range list {
		s.keys[k] = true
	}
	return s, nil
}

// FirstRun reports whether there was no seen file when it was opened.
func (s *Seen) FirstRun() bool { return s.firstRun }

func (s *Seen) Has(k Key) bool { return s.keys[k.String()] }

// Add records keys and saves the file. It saves even with no keys, so an
// empty folder on first run still writes the file. On error nothing is added.
func (s *Seen) Add(keys ...Key) error {
	var added []string
	for _, k := range keys {
		if ks := k.String(); !s.keys[ks] {
			s.keys[ks] = true
			added = append(added, ks)
		}
	}
	if err := s.save(); err != nil {
		for _, ks := range added {
			delete(s.keys, ks)
		}
		return err
	}
	s.firstRun = false
	return nil
}

// save writes to a temp file and renames it so a crash can't leave a
// half-written seen file.
func (s *Seen) save() error {
	list := make([]string, 0, len(s.keys))
	for k := range s.keys {
		list = append(list, k)
	}
	sort.Strings(list)
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".seen-*.json")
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
	return os.Rename(tmp.Name(), s.path)
}
