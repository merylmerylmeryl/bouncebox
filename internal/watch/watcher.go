// Package watch polls a bounce folder and reports each finished audio file
// exactly once.
package watch

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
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

	// TwinWindow is how long a ready file waits for a twin: the same name
	// with another extension (Logic can bounce WAV and MP3 together). Only
	// one file per group is reported, preferring compressed formats; the
	// rest are marked seen. 0 reports every file as soon as it's ready.
	TwinWindow time.Duration
}

// twinRank orders twins: lower is preferred. Compressed files skip the
// conversion step.
func twinRank(path string) int {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".m4a":
		return 0
	case ".mp3":
		return 1
	}
	return 2
}

func stem(path string) string { return strings.TrimSuffix(path, filepath.Ext(path)) }

// Seen is the persistent record of files the watcher has handled
// (state.DB). A file in it is never reported again.
type Seen interface {
	Has(Key) bool
	// Baseline records files that predate the first run.
	Baseline(keys []Key) error
	// Release records a twin group in one step: ready is queued for
	// upload, and twins are the files skipped in its favor.
	Release(ready Key, twins []Key) error
}

// Watcher tracks files across polls. It never holds a file open between
// polls: each Scan is one os.ReadDir plus a stat per entry.
type Watcher struct {
	cfg  Config
	exts map[string]bool
	seen Seen
	log  *log.Logger

	// Swapped out in tests.
	now      func() time.Time
	isBusy   func(path string) (bool, error)
	duration func(path string) (float64, error)

	files    map[string]*fileState
	rejected map[Key]bool // stable, not busy, but afinfo couldn't read it

	// Ready files waiting out TwinWindow, by stem. Not yet in seen, so a
	// restart rediscovers them instead of dropping them.
	held     map[string]*twinGroup
	heldKeys map[Key]bool
}

type twinGroup struct {
	since      time.Time // when the first file became ready
	keys       []Key
	waitLogged bool
}

type fileState struct {
	key         Key
	stableSince time.Time
	busyLogged  bool
}

// New returns a Watcher that uses lsof and afinfo for the ready check.
func New(cfg Config, seen Seen, logger *log.Logger) *Watcher {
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
		held:     make(map[string]*twinGroup),
		heldKeys: make(map[Key]bool),
	}
}

// Baseline records every audio file currently in the folder as already seen,
// so a first run ignores the past. It returns how many files it recorded.
func (w *Watcher) Baseline() (int, error) {
	keys, err := w.list()
	if err != nil {
		return 0, err
	}
	if err := w.seen.Baseline(keys); err != nil {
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
			w.unhold(st.key)
			*st = fileState{key: key, stableSince: now}
			w.log.Printf("changed: %s (%d bytes)", key.Path, key.Size)
		}

		if w.seen.Has(key) || w.rejected[key] || w.heldKeys[key] || now.Sub(st.stableSince) < w.cfg.Stable {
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

		w.hold(key, now)
	}

	for path, st := range w.files {
		if !present[path] {
			w.unhold(st.key)
			delete(w.files, path)
		}
	}
	return w.release(now), nil
}

// hold adds a ready file to its twin group.
func (w *Watcher) hold(k Key, now time.Time) {
	s := stem(k.Path)
	g, ok := w.held[s]
	if !ok {
		g = &twinGroup{since: now}
		w.held[s] = g
	}
	g.keys = append(g.keys, k)
	w.heldKeys[k] = true
}

// unhold drops a held file that changed or vanished before its group was
// released. If it changed, it becomes ready again under its new key.
func (w *Watcher) unhold(k Key) {
	if !w.heldKeys[k] {
		return
	}
	delete(w.heldKeys, k)
	s := stem(k.Path)
	g := w.held[s]
	for i, gk := range g.keys {
		if gk == k {
			g.keys = append(g.keys[:i], g.keys[i+1:]...)
			break
		}
	}
	if len(g.keys) == 0 {
		delete(w.held, s)
	}
}

// release reports one file from each twin group whose window has passed and
// that has no twin still being written. The group is handed to Seen.Release
// (the best file queued, the rest skipped); if that fails, the group is
// retried next poll.
func (w *Watcher) release(now time.Time) []Key {
	var ready []Key
	for s, g := range w.held {
		if now.Sub(g.since) < w.cfg.TwinWindow {
			continue
		}
		if p := w.twinInProgress(s); p != "" {
			if !g.waitLogged {
				w.log.Printf("twin: waiting for %s to finish", p)
				g.waitLogged = true
			}
			continue
		}
		best := g.keys[0]
		for _, k := range g.keys[1:] {
			if r, br := twinRank(k.Path), twinRank(best.Path); r < br || (r == br && k.Path < best.Path) {
				best = k
			}
		}
		var twins []Key
		for _, k := range g.keys {
			if k != best {
				twins = append(twins, k)
			}
		}
		if err := w.seen.Release(best, twins); err != nil {
			w.log.Printf("state: %v", err)
			continue
		}
		for _, k := range g.keys {
			delete(w.heldKeys, k)
		}
		for _, k := range twins {
			w.log.Printf("twin: skipping %s, keeping %s", filepath.Base(k.Path), filepath.Base(best.Path))
		}
		delete(w.held, s)
		ready = append(ready, best)
	}
	sort.Slice(ready, func(i, j int) bool { return ready[i].Path < ready[j].Path })
	return ready
}

// twinInProgress returns the path of a file with this stem that is new but
// not ready yet (still growing, busy), or "" if there is none.
func (w *Watcher) twinInProgress(s string) string {
	for path, st := range w.files {
		if stem(path) == s && !w.seen.Has(st.key) && !w.rejected[st.key] && !w.heldKeys[st.key] {
			return path
		}
	}
	return ""
}

// Run scans every interval until ctx is done, calling afterScan after
// every scan; ready files are already queued in Seen by then. Scan errors
// are logged (once per distinct error) and the loop keeps going, so a
// missing folder or a wake from sleep isn't fatal.
func (w *Watcher) Run(ctx context.Context, interval time.Duration, afterScan func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var lastErr string
	for {
		_, err := w.Scan()
		if err != nil {
			if err.Error() != lastErr {
				w.log.Printf("scan: %v", err)
				lastErr = err.Error()
			}
		} else {
			lastErr = ""
		}
		afterScan()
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
