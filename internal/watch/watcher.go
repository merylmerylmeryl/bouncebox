// Package watch polls a bounce folder and reports each finished audio file
// exactly once.
package watch

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultExtensions are the audio types Logic can bounce to.
var DefaultExtensions = []string{".wav", ".aif", ".aiff", ".mp3", ".m4a", ".caf"}

// Key identifies one version of a bounce. Re-bouncing over the same name
// changes the mtime, so it gets a new key even if the bytes are identical.
type Key struct {
	Path    string
	Size    int64
	ModTime int64 // UnixNano
}

func (k Key) String() string {
	return fmt.Sprintf("%s|%d|%d", k.Path, k.Size, k.ModTime)
}

// Config controls what the watcher looks at and how patient it is.
type Config struct {
	Dir        string
	Extensions []string      // lowercase, with the leading dot
	Stable     time.Duration // size and mtime must be unchanged this long
}

// Watcher tracks files across polls. It never holds a file open between
// polls: each Scan is one os.ReadDir plus a stat per entry.
type Watcher struct {
	cfg  Config
	exts map[string]bool
	seen *Seen
	log  *log.Logger

	// Swapped out in tests.
	now      func() time.Time
	isBusy   func(path string) (bool, error)
	duration func(path string) (float64, error)

	files    map[string]*fileState
	rejected map[Key]bool // stable, not busy, but afinfo couldn't read it
}

type fileState struct {
	key         Key
	stableSince time.Time
	busyLogged  bool
}

// New returns a Watcher that uses lsof and afinfo for the ready check.
func New(cfg Config, seen *Seen, logger *log.Logger) *Watcher {
	exts := make(map[string]bool, len(cfg.Extensions))
	for _, e := range cfg.Extensions {
		exts[strings.ToLower(e)] = true
	}
	return &Watcher{
		cfg:      cfg,
		exts:     exts,
		seen:     seen,
		log:      logger,
		now:      time.Now,
		isBusy:   OpenForWriting,
		duration: Duration,
		files:    make(map[string]*fileState),
		rejected: make(map[Key]bool),
	}
}

// Baseline records every audio file currently in the folder as already seen,
// so a first run ignores the past. It returns how many files it recorded.
func (w *Watcher) Baseline() (int, error) {
	keys, err := w.list()
	if err != nil {
		return 0, err
	}
	if err := w.seen.Add(keys...); err != nil {
		return 0, err
	}
	return len(keys), nil
}

// Scan polls the folder once and returns the files that became ready.
func (w *Watcher) Scan() ([]Key, error) {
	keys, err := w.list()
	if err != nil {
		return nil, err
	}
	now := w.now()
	present := make(map[string]bool, len(keys))
	var ready []Key

	for _, key := range keys {
		present[key.Path] = true
		st, ok := w.files[key.Path]
		switch {
		case !ok:
			st = &fileState{key: key, stableSince: now}
			w.files[key.Path] = st
			if !w.seen.Has(key) {
				w.log.Printf("new: %s (%d bytes)", key.Path, key.Size)
			}
		case st.key != key:
			*st = fileState{key: key, stableSince: now}
			w.log.Printf("changed: %s (%d bytes)", key.Path, key.Size)
		}

		if w.seen.Has(key) || w.rejected[key] || now.Sub(st.stableSince) < w.cfg.Stable {
			continue
		}

		busy, err := w.isBusy(key.Path)
		if err != nil {
			w.log.Printf("lsof: %v", err)
			continue
		}
		if busy {
			if !st.busyLogged {
				w.log.Printf("busy: %s is still open for writing", key.Path)
				st.busyLogged = true
			}
			continue
		}

		if _, err := w.duration(key.Path); err != nil {
			// Retried only if the file changes again.
			w.log.Printf("skip: %s: %v", key.Path, err)
			w.rejected[key] = true
			continue
		}

		// If this fails the file stays unseen and is retried next poll.
		if err := w.seen.Add(key); err != nil {
			w.log.Printf("seen: %v", err)
			continue
		}
		ready = append(ready, key)
	}

	for path := range w.files {
		if !present[path] {
			delete(w.files, path)
		}
	}
	return ready, nil
}

// Run scans every interval until ctx is done, calling onReady for each
// finished file. Scan errors are logged (once per distinct error) and the
// loop keeps going, so a missing folder or a wake from sleep isn't fatal.
func (w *Watcher) Run(ctx context.Context, interval time.Duration, onReady func(Key)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var lastErr string
	for {
		ready, err := w.Scan()
		if err != nil {
			if err.Error() != lastErr {
				w.log.Printf("scan: %v", err)
				lastErr = err.Error()
			}
		} else {
			lastErr = ""
		}
		for _, k := range ready {
			onReady(k)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// list returns a key for every eligible audio file in the folder.
func (w *Watcher) list() ([]Key, error) {
	entries, err := os.ReadDir(w.cfg.Dir)
	if err != nil {
		return nil, err
	}
	keys := make([]Key, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !w.exts[strings.ToLower(filepath.Ext(name))] {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue // vanished since ReadDir, or a directory/symlink
		}
		keys = append(keys, Key{
			Path:    filepath.Join(w.cfg.Dir, name),
			Size:    info.Size(),
			ModTime: info.ModTime().UnixNano(),
		})
	}
	return keys, nil
}
