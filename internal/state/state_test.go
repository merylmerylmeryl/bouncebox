package state

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bouncebox/internal/watch"
)

var t0 = time.Date(2026, 12, 19, 22, 41, 0, 123456789, time.UTC)

// open opens the database in a folder with a space in its name, like
// "Application Support".
func open(t *testing.T, path string) *DB {
	t.Helper()
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func dbPath(t *testing.T) string {
	return filepath.Join(t.TempDir(), "Application Support", "state.db")
}

func key(name string, mtime int64) watch.Key {
	return watch.Key{Path: "/b/" + name, Size: 100, ModTime: mtime}
}

func TestFirstRunUntilBaselined(t *testing.T) {
	path := dbPath(t)
	db := open(t, path)
	if !db.FirstRun() {
		t.Fatal("new database should be a first run")
	}
	db.Close()
	// Crashed before baselining: still the first run.
	db = open(t, path)
	if !db.FirstRun() {
		t.Fatal("not baselined yet, should still be a first run")
	}
	if err := db.Baseline(nil); err != nil { // empty folder
		t.Fatal(err)
	}
	if db.FirstRun() {
		t.Fatal("still first run after Baseline")
	}
	db.Close()
	if open(t, path).FirstRun() {
		t.Fatal("an empty-folder baseline wasn't remembered")
	}
}

func TestKeysPersist(t *testing.T) {
	path := dbPath(t)
	db := open(t, path)
	old, song, twin := key("Old.wav", 1), key("Song.mp3", 2), key("Song.wav", 3)
	if err := db.Baseline([]watch.Key{old}); err != nil {
		t.Fatal(err)
	}
	if err := db.Release(song, []watch.Key{twin}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	db = open(t, path)
	for _, k := range []watch.Key{old, song, twin} {
		if !db.Has(k) {
			t.Errorf("Has(%v) = false after reopening", k)
		}
	}
	if db.Has(key("Song.mp3", 4)) {
		t.Error("a re-bounce (new mtime) counts as seen")
	}
	want := map[watch.Key]Status{old: Baseline, song: Pending, twin: Twin}
	for k, st := range want {
		j, err := db.Get(k)
		if err != nil || j == nil || j.Status != st {
			t.Errorf("Get(%s) = %+v, %v; want status %s", k.Path, j, err, st)
		}
	}
	q, err := db.Queued()
	if err != nil || len(q) != 1 || q[0].Key != song {
		t.Errorf("Queued = %+v, %v", q, err)
	}
}

func TestReleaseIsAtomic(t *testing.T) {
	db := open(t, dbPath(t))
	song, twin := key("Song.mp3", 2), key("Song.wav", 3)
	// Break the second insert: no row may be left behind for the first.
	if _, err := db.db.Exec(`CREATE TRIGGER no_twins BEFORE INSERT ON bounces WHEN NEW.status = 'twin'
		BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.Release(song, []watch.Key{twin}); err == nil {
		t.Fatal("want error")
	}
	if db.Has(song) || db.Has(twin) {
		t.Error("failed Release still marked keys seen")
	}
	if j, err := db.Get(song); err != nil || j != nil {
		t.Errorf("Get = %+v, %v; want no row", j, err)
	}
}

func TestSaveRoundTrips(t *testing.T) {
	path := dbPath(t)
	db := open(t, path)
	k := key("111 nova kite - PAPER MOON - v3.1 12-17-26.wav", 5)
	if err := db.Release(k, nil); err != nil {
		t.Fatal(err)
	}
	j, err := db.Get(k)
	if err != nil {
		t.Fatal(err)
	}
	if !j.NextTry.IsZero() || j.Created.IsZero() {
		t.Fatalf("new job = %+v", j)
	}
	j.Status = Cataloged
	j.S3Key = "songs/0123.m4a"
	j.VersionID = "ver_abc"
	j.Duration = 158.8
	j.Bytes = 5012345
	j.Uploaded = t0
	j.Published = true
	j.Attempts = 2
	j.NextTry = t0.Add(time.Minute)
	j.LastError = "ntfy: HTTP 429"
	if err := db.Save(j); err != nil {
		t.Fatal(err)
	}
	db.Close()

	got, err := open(t, path).Get(k)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Cataloged || got.S3Key != j.S3Key || got.VersionID != j.VersionID ||
		got.Duration != j.Duration || got.Bytes != j.Bytes || !got.Uploaded.Equal(t0) ||
		!got.Published || got.Notified || got.Attempts != 2 || !got.NextTry.Equal(j.NextTry) ||
		got.LastError != j.LastError || !got.Created.Equal(j.Created) {
		t.Errorf("reloaded = %+v\nsaved    = %+v", got, j)
	}
}

func TestSaveUnknownJobFails(t *testing.T) {
	db := open(t, dbPath(t))
	if err := db.Save(&Job{Key: key("Nope.wav", 1), Status: Done}); err == nil {
		t.Fatal("want error")
	}
}

func TestDueAndRetryNow(t *testing.T) {
	db := open(t, dbPath(t))
	a, b, c := key("A.wav", 1), key("B.wav", 2), key("C.wav", 3)
	for _, k := range []watch.Key{a, b, c} {
		if err := db.Release(k, nil); err != nil {
			t.Fatal(err)
		}
	}
	jb, _ := db.Get(b)
	jb.NextTry = t0.Add(time.Hour)
	jb.Attempts = 8
	jb.LastError = "offline"
	jc, _ := db.Get(c)
	jc.Status = Done
	for _, j := range []*Job{jb, jc} {
		if err := db.Save(j); err != nil {
			t.Fatal(err)
		}
	}

	due := func(at time.Time) []string {
		t.Helper()
		jobs, err := db.Due(at)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, j := range jobs {
			names = append(names, filepath.Base(j.Key.Path))
		}
		return names
	}
	if got := due(t0); len(got) != 1 || got[0] != "A.wav" {
		t.Errorf("due now = %v, want [A.wav]", got)
	}
	if got := due(t0.Add(time.Hour)); len(got) != 2 || got[0] != "A.wav" || got[1] != "B.wav" {
		t.Errorf("due in an hour = %v, want [A.wav B.wav] (oldest first)", got)
	}

	n, err := db.RetryNow()
	if err != nil || n != 2 {
		t.Fatalf("RetryNow = %d, %v; want 2 queued", n, err)
	}
	if got := due(t0); len(got) != 2 {
		t.Errorf("after RetryNow, due = %v", got)
	}
	j, _ := db.Get(b)
	if j.Attempts != 0 {
		t.Errorf("after RetryNow, attempts = %d; want 0 so the backoff starts over at 30s", j.Attempts)
	}
	if j.LastError != jb.LastError {
		t.Errorf("RetryNow changed last_error to %q", j.LastError)
	}
}

func TestNewerSchemaRefused(t *testing.T) {
	path := dbPath(t)
	open(t, path).Close()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("PRAGMA user_version = 2"); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	if db, err := Open(path); err == nil {
		db.Close()
		t.Fatal("opened a database from a newer build")
	}
}

func TestNotADatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seen.json")
	if err := os.WriteFile(path, []byte(`["/b/Song.wav|1|2"]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if db, err := Open(path); err == nil {
		db.Close()
		t.Fatal("opened a JSON file as the state database")
	}
}

func TestDeletionsPersistUntilDone(t *testing.T) {
	path := dbPath(t)
	db := open(t, path)
	if err := db.DeleteLater([]string{"songs/b", "songs/a"}, t0); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteLater([]string{"songs/a"}, t0.Add(time.Hour)); err != nil { // keeps its time
		t.Fatal(err)
	}
	db.Close()
	db = open(t, path)
	if keys, err := db.ToDelete(t0.Add(-time.Second)); err != nil || len(keys) != 0 {
		t.Fatalf("due early: %v, %v", keys, err)
	}
	if err := db.DeletionDone("songs/b"); err != nil {
		t.Fatal(err)
	}
	if keys, err := db.ToDelete(t0); err != nil || len(keys) != 1 || keys[0] != "songs/a" {
		t.Errorf("ToDelete = %v, %v", keys, err)
	}
}
