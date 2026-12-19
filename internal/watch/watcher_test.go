package watch

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

type harness struct {
	t        *testing.T
	dir      string
	state    string
	clock    *fakeClock
	busy     bool
	badAudio map[string]bool
	w        *Watcher
}

// newHarness builds a Watcher with a fake clock and fake lsof/afinfo checks.
func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		t:        t,
		dir:      t.TempDir(),
		state:    filepath.Join(t.TempDir(), "seen.json"),
		clock:    &fakeClock{t: time.Date(2026, 12, 18, 22, 0, 0, 0, time.UTC)},
		badAudio: make(map[string]bool),
	}
	h.restart()
	return h
}

// restart simulates the daemon restarting: fresh Watcher, seen set reloaded.
func (h *harness) restart() {
	h.t.Helper()
	seen, err := OpenSeen(h.state)
	if err != nil {
		h.t.Fatal(err)
	}
	w := New(Config{Dir: h.dir, Extensions: DefaultExtensions, Stable: 5 * time.Second},
		seen, log.New(io.Discard, "", 0))
	w.now = h.clock.now
	w.isBusy = func(string) (bool, error) { return h.busy, nil }
	w.duration = func(path string) (float64, error) {
		if h.badAudio[filepath.Base(path)] {
			return 0, errors.New("unreadable")
		}
		return 1, nil
	}
	h.w = w
}

func (h *harness) path(name string) string { return filepath.Join(h.dir, name) }

func (h *harness) write(name string, size int) {
	h.t.Helper()
	if err := os.WriteFile(h.path(name), make([]byte, size), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

// scan polls once and returns the base names that became ready.
func (h *harness) scan() []string {
	h.t.Helper()
	keys, err := h.w.Scan()
	if err != nil {
		h.t.Fatal(err)
	}
	var names []string
	for _, k := range keys {
		names = append(names, filepath.Base(k.Path))
	}
	return names
}

// poll scans every 2s for d and returns everything that became ready.
func (h *harness) poll(d time.Duration) []string {
	h.t.Helper()
	var all []string
	for end := h.clock.t.Add(d); !h.clock.t.After(end); h.clock.advance(2 * time.Second) {
		all = append(all, h.scan()...)
	}
	return all
}

func expect(t *testing.T, got []string, want ...string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("ready = %q, want %q", got, want)
	}
}

func TestReadyOnlyAfterGrowthStops(t *testing.T) {
	h := newHarness(t)
	f, err := os.Create(h.path("Song.wav"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	// Grows a chunk per poll for 10s: never ready while growing.
	for i := 0; i < 5; i++ {
		if _, err := f.Write(make([]byte, 64*1024)); err != nil {
			t.Fatal(err)
		}
		expect(t, h.scan())
		h.clock.advance(2 * time.Second)
	}

	// Stopped growing at the last scan. 2s and 4s later: still waiting.
	expect(t, h.scan())
	h.clock.advance(2 * time.Second)
	expect(t, h.scan())
	h.clock.advance(2 * time.Second)

	// 6s unchanged: ready, exactly once.
	expect(t, h.scan(), "Song.wav")
	expect(t, h.poll(30*time.Second))
}

func TestBusyFileWaitsForWriterToClose(t *testing.T) {
	h := newHarness(t)
	h.busy = true
	h.write("Song.wav", 1000)
	expect(t, h.poll(20*time.Second))

	h.busy = false
	expect(t, h.scan(), "Song.wav")
	expect(t, h.poll(10*time.Second))
}

func TestRebounceIsNewVersion(t *testing.T) {
	h := newHarness(t)
	h.write("Song.wav", 1000)
	expect(t, h.poll(10*time.Second), "Song.wav")

	// Byte-identical re-bounce: only the mtime changes.
	later := time.Now().Add(time.Minute)
	h.write("Song.wav", 1000)
	if err := os.Chtimes(h.path("Song.wav"), later, later); err != nil {
		t.Fatal(err)
	}
	expect(t, h.poll(10*time.Second), "Song.wav")
}

// Logic closes its main write descriptor, then patches a few bytes in place
// (same size, new mtime). See docs/logic-observations.md, run 2.
func TestInPlacePatchAfterGrowthRestartsStability(t *testing.T) {
	h := newHarness(t)
	h.write("Song.wav", 1000)
	expect(t, h.poll(4*time.Second))

	patched := time.Now().Add(time.Minute)
	if err := os.Chtimes(h.path("Song.wav"), patched, patched); err != nil {
		t.Fatal(err)
	}
	expect(t, h.poll(4*time.Second))
	expect(t, h.poll(4*time.Second), "Song.wav")
}

// Logic re-bounces by unlinking the old file and creating a new one, so a
// poll can land in the gap and see no file at all.
func TestRebounceWithUnlinkGap(t *testing.T) {
	h := newHarness(t)
	h.write("Song.wav", 1000)
	expect(t, h.poll(10*time.Second), "Song.wav")

	if err := os.Remove(h.path("Song.wav")); err != nil {
		t.Fatal(err)
	}
	expect(t, h.scan())
	h.clock.advance(2 * time.Second)
	h.write("Song.wav", 2000)
	expect(t, h.poll(10*time.Second), "Song.wav")
}

func TestFirstRunIgnoresExistingFiles(t *testing.T) {
	h := newHarness(t)
	h.write("Old.wav", 1000)
	h.write("Older.aif", 1000)
	if !h.w.seen.FirstRun() {
		t.Fatal("expected first run")
	}
	n, err := h.w.Baseline()
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("baseline recorded %d files, want 2", n)
	}
	expect(t, h.poll(20*time.Second))

	h.write("New.wav", 1000)
	expect(t, h.poll(10*time.Second), "New.wav")
}

func TestFirstRunOnEmptyFolderIsRemembered(t *testing.T) {
	h := newHarness(t)
	if _, err := h.w.Baseline(); err != nil {
		t.Fatal(err)
	}
	h.restart()
	if h.w.seen.FirstRun() {
		t.Fatal("second start still thinks it's the first run")
	}
}

func TestRestartDoesNotReReport(t *testing.T) {
	h := newHarness(t)
	h.write("Song.wav", 1000)
	expect(t, h.poll(10*time.Second), "Song.wav")

	h.restart()
	expect(t, h.poll(20*time.Second))
}

func TestBounceWhileStoppedIsPickedUpOnStart(t *testing.T) {
	h := newHarness(t)
	if _, err := h.w.Baseline(); err != nil {
		t.Fatal(err)
	}
	h.write("WhileStopped.wav", 1000)
	h.restart()
	expect(t, h.poll(10*time.Second), "WhileStopped.wav")
}

func TestFilter(t *testing.T) {
	h := newHarness(t)
	h.write(".DS_Store", 10)
	h.write(".hidden.wav", 10)
	h.write("notes.txt", 10)
	h.write("Project.logicx", 10)
	h.write("LOUD.WAV", 10)
	h.write("mix.mp3", 10)
	if err := os.Mkdir(h.path("folder.wav"), 0o755); err != nil {
		t.Fatal(err)
	}
	expect(t, h.poll(10*time.Second), "LOUD.WAV", "mix.mp3")
}

func TestSpacesAndNonASCIINames(t *testing.T) {
	h := newHarness(t)
	name := "____nova kite - u never call ;( - Café ♡ v1.4 12-08-26.wav"
	h.write(name, 1000)
	expect(t, h.poll(10*time.Second), name)
}

func TestUnreadableAudioSkippedUntilItChanges(t *testing.T) {
	h := newHarness(t)
	h.badAudio["Broken.wav"] = true
	h.write("Broken.wav", 100)
	expect(t, h.poll(20*time.Second))

	// Fixed and rewritten: retried.
	h.badAudio["Broken.wav"] = false
	h.write("Broken.wav", 200)
	expect(t, h.poll(10*time.Second), "Broken.wav")
}

func TestDeletedFileIsForgotten(t *testing.T) {
	h := newHarness(t)
	h.write("Song.wav", 1000)
	h.scan()
	if err := os.Remove(h.path("Song.wav")); err != nil {
		t.Fatal(err)
	}
	expect(t, h.scan())
	if len(h.w.files) != 0 {
		t.Fatalf("still tracking %d files", len(h.w.files))
	}
}

func TestManyFiles(t *testing.T) {
	h := newHarness(t)
	var want []string
	for i := 0; i < 320; i++ {
		name := fmt.Sprintf("song %03d.wav", i)
		h.write(name, 100)
		want = append(want, name)
	}
	expect(t, h.poll(10*time.Second), want...)
	expect(t, h.poll(10*time.Second))
}
