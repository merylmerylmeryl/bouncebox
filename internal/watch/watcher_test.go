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

// memSeen is an in-memory Seen. The harness keeps one across restarts, the
// way the state database outlives the process.
type memSeen struct {
	status      map[Key]string // "baseline", "ready" or "twin"
	failRelease error
}

func (m *memSeen) Has(k Key) bool { return m.status[k] != "" }

func (m *memSeen) Baseline(keys []Key) error {
	for _, k := range keys {
		m.status[k] = "baseline"
	}
	return nil
}

func (m *memSeen) Release(ready Key, twins []Key) error {
	if m.failRelease != nil {
		return m.failRelease
	}
	m.status[ready] = "ready"
	for _, k := range twins {
		m.status[k] = "twin"
	}
	return nil
}

type harness struct {
	t        *testing.T
	dir      string
	seen     *memSeen
	clock    *fakeClock
	busy     bool
	badAudio map[string]bool
	twin     time.Duration // TwinWindow for the next restart
	w        *Watcher
}

// newHarness builds a Watcher with a fake clock and fake lsof/afinfo checks.
func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		t:        t,
		dir:      t.TempDir(),
		seen:     &memSeen{status: make(map[Key]string)},
		clock:    &fakeClock{t: time.Date(2026, 12, 18, 22, 0, 0, 0, time.UTC)},
		badAudio: make(map[string]bool),
	}
	h.restart()
	return h
}

// restart simulates the daemon restarting: a fresh Watcher, same Seen.
func (h *harness) restart() {
	h.t.Helper()
	w := New(Config{Dir: h.dir, Extensions: DefaultExtensions, Stable: 5 * time.Second, TwinWindow: h.twin},
		h.seen, log.New(io.Discard, "", 0))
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

// Twin grouping. Polls are every 2s and Stable is 5s, so a file written at t
// is ready (and held) at t+6; with a 10s window its group is released at t+16.

func newTwinHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.twin = 10 * time.Second
	h.restart()
	return h
}

func TestTwinSingleFileWaitsOutWindow(t *testing.T) {
	h := newTwinHarness(t)
	h.write("Song.wav", 100)
	expect(t, h.poll(14*time.Second)) // ready at 6, held until 16
	expect(t, h.scan(), "Song.wav")   // t=16
	expect(t, h.poll(20*time.Second))
}

func TestTwinPrefersMP3AndMarksBothSeen(t *testing.T) {
	h := newTwinHarness(t)
	h.write("Song.wav", 100)
	expect(t, h.poll(4*time.Second))
	h.write("Song.mp3", 10) // t=6: WAV becomes ready now, MP3 at 12
	expect(t, h.poll(8*time.Second))
	expect(t, h.scan(), "Song.mp3") // t=16
	expect(t, h.poll(20*time.Second))
	wav := Key{Path: h.path("Song.wav"), Size: 100, ModTime: modTime(t, h.path("Song.wav"))}
	mp3 := Key{Path: h.path("Song.mp3"), Size: 10, ModTime: modTime(t, h.path("Song.mp3"))}
	if h.seen.status[mp3] != "ready" || h.seen.status[wav] != "twin" {
		t.Fatalf("status = %v", h.seen.status)
	}

	h.restart()
	expect(t, h.poll(30*time.Second))
}

func TestReleaseFailureRetriesNextPoll(t *testing.T) {
	h := newHarness(t)
	h.seen.failRelease = errors.New("disk full")
	h.write("Song.wav", 100)
	expect(t, h.poll(20*time.Second))
	h.seen.failRelease = nil
	expect(t, h.scan(), "Song.wav")
	expect(t, h.poll(20*time.Second))
}

func TestTwinMP3ReadyFirst(t *testing.T) {
	h := newTwinHarness(t)
	h.write("Song.mp3", 10)
	expect(t, h.poll(4*time.Second))
	h.write("Song.wav", 100)
	expect(t, h.poll(30*time.Second), "Song.mp3")
}

func TestTwinWaitsForTwinStillBeingWritten(t *testing.T) {
	h := newTwinHarness(t)
	h.write("Song.wav", 100)
	expect(t, h.poll(4*time.Second))
	// t=6..20: the MP3 keeps growing past the WAV's window (16).
	for size := 10; size <= 80; size += 10 {
		h.write("Song.mp3", size)
		expect(t, h.scan())
		h.clock.advance(2 * time.Second)
	}
	// Last write at t=20; MP3 ready at 26 and released with the WAV then.
	expect(t, h.poll(2*time.Second)) // t=22, 24
	expect(t, h.scan(), "Song.mp3")
	expect(t, h.poll(20*time.Second))
}

func TestTwinRestartDuringHoldDoesNotDrop(t *testing.T) {
	h := newTwinHarness(t)
	h.write("Song.wav", 100)
	expect(t, h.poll(6*time.Second)) // held at 6, not yet seen
	h.restart()
	expect(t, h.poll(30*time.Second), "Song.wav")
}

func TestTwinRebounceDuringHold(t *testing.T) {
	h := newTwinHarness(t)
	h.write("Song.wav", 100)
	expect(t, h.poll(6*time.Second)) // held at 6
	h.write("Song.wav", 200)         // re-bounced at 8
	expect(t, h.poll(30*time.Second), "Song.wav")
	if len(h.w.held) != 0 || len(h.w.heldKeys) != 0 {
		t.Fatalf("held = %v, heldKeys = %v, want empty", h.w.held, h.w.heldKeys)
	}
	if !h.w.seen.Has(Key{Path: h.path("Song.wav"), Size: 200, ModTime: modTime(t, h.path("Song.wav"))}) {
		t.Fatal("re-bounced version not marked seen")
	}
}

func TestTwinDeletedDuringHold(t *testing.T) {
	h := newTwinHarness(t)
	h.write("Song.wav", 100)
	h.write("Song.mp3", 10)
	expect(t, h.poll(6*time.Second)) // both held at 6
	if err := os.Remove(h.path("Song.mp3")); err != nil {
		t.Fatal(err)
	}
	expect(t, h.poll(30*time.Second), "Song.wav")
}

func TestTwinDifferentNamesDontGroup(t *testing.T) {
	h := newTwinHarness(t)
	h.write("A.wav", 100)
	h.write("B.mp3", 10)
	expect(t, h.poll(30*time.Second), "A.wav", "B.mp3")
}

func modTime(t *testing.T, path string) int64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.ModTime().UnixNano()
}
