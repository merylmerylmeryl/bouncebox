package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"bouncebox/internal/catalog"
	"bouncebox/internal/convert"
	"bouncebox/internal/notify"
	"bouncebox/internal/state"
	"bouncebox/internal/store"
	"bouncebox/internal/watch"
	"bouncebox/parser"
)

var t0 = time.Date(2026, 12, 18, 22, 41, 0, 0, time.UTC)

// fakeConverter "converts" by copying the source to a temp file.
type fakeConverter struct {
	t   *testing.T
	err error
}

func (f fakeConverter) Convert(_ context.Context, src string) (convert.Result, error) {
	if f.err != nil {
		return convert.Result{}, f.err
	}
	ct := "audio/mp4"
	if strings.HasSuffix(src, ".mp3") {
		return convert.Result{Path: src, ContentType: "audio/mpeg", Duration: 158.8}, nil
	}
	out := filepath.Join(f.t.TempDir(), "bounce.m4a")
	if err := os.WriteFile(out, []byte("aac:"+filepath.Base(src)), 0o644); err != nil {
		return convert.Result{}, err
	}
	return convert.Result{Path: out, ContentType: ct, Duration: 158.8, Converted: true}, nil
}

type harness struct {
	t       *testing.T
	dir     string
	store   *store.Mem
	db      *state.DB
	dbPath  string
	p       *Pipeline
	logs    bytes.Buffer
	ids     int
	catPath string
	now     time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, dir: t.TempDir(), store: store.NewMem(), now: t0}
	h.catPath = filepath.Join(t.TempDir(), "catalog.json")
	h.dbPath = filepath.Join(t.TempDir(), "state.db")
	h.openDB()
	h.p = h.pipeline(catalog.New())
	return h
}

// pipeline builds a Pipeline as main does, around the harness's fakes.
func (h *harness) pipeline(c *catalog.Catalog) *Pipeline {
	h.t.Helper()
	pr, err := parser.New(parser.Config{Artists: []string{"Nova Kite", "GLASSWING"}})
	if err != nil {
		h.t.Fatal(err)
	}
	return &Pipeline{
		Parser:      pr,
		Converter:   fakeConverter{t: h.t},
		Store:       h.store,
		Catalog:     c,
		CatalogPath: h.catPath,
		Log:         log.New(&h.logs, "", 0),
		Now:         func() time.Time { return h.now },
		NewID: func() string {
			h.ids++
			return fmt.Sprintf("%032x", h.ids)
		},
	}
}

func (h *harness) openDB() {
	h.t.Helper()
	db, err := state.Open(h.dbPath)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { db.Close() })
	h.db = db
}

// restart simulates the daemon restarting: the database and the local
// catalog are reopened, and the queue is made due, as main does.
func (h *harness) restart() {
	h.t.Helper()
	h.db.Close()
	h.openDB()
	c, err := catalog.Load(h.catPath)
	if errors.Is(err, fs.ErrNotExist) {
		c, err = catalog.New(), nil
	}
	if err != nil {
		h.t.Fatal(err)
	}
	old := h.p
	h.p = h.pipeline(c)
	h.p.Converter, h.p.Notifier, h.p.LinkExpiry, h.p.Loc, h.p.HideNames = old.Converter, old.Notifier, old.LinkExpiry, old.Loc, old.HideNames
	if _, err := h.db.RetryNow(); err != nil {
		h.t.Fatal(err)
	}
}

// bounce writes a finished bounce and queues it, as the watcher does.
func (h *harness) bounce(name string) watch.Key {
	h.t.Helper()
	p := filepath.Join(h.dir, name)
	if err := os.WriteFile(p, []byte("pcm:"+h.now.String()), 0o644); err != nil {
		h.t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		h.t.Fatal(err)
	}
	k := watch.Key{Path: p, Size: fi.Size(), ModTime: fi.ModTime().UnixNano()}
	if err := h.db.Release(k, nil); err != nil {
		h.t.Fatal(err)
	}
	return k
}

// work runs one pass over the queue and returns the S3 keys delivered.
func (h *harness) work() []string {
	h.t.Helper()
	var keys []string
	for _, j := range h.p.Work(context.Background(), h.db) {
		keys = append(keys, j.S3Key)
	}
	return keys
}

// job returns the bounce's row.
func (h *harness) job(k watch.Key) *state.Job {
	h.t.Helper()
	j, err := h.db.Get(k)
	if err != nil || j == nil {
		h.t.Fatalf("Get(%s) = %v, %v", k.Path, j, err)
	}
	return j
}

// songs lists the song objects in the bucket.
func (h *harness) songs() []string {
	var out []string
	for _, k := range h.store.Keys() {
		if strings.HasPrefix(k, "songs/") {
			out = append(out, k)
		}
	}
	return out
}

func failKeys(prefix string, err error) func(string) error {
	return func(key string) error {
		if strings.HasPrefix(key, prefix) {
			return err
		}
		return nil
	}
}

// published returns the catalog the phone would read.
func (h *harness) published() *catalog.Catalog {
	h.t.Helper()
	data, err := h.store.Get(context.Background(), CatalogKey)
	if err != nil {
		h.t.Fatal(err)
	}
	c, err := catalog.Unmarshal(data)
	if err != nil {
		h.t.Fatal(err)
	}
	return c
}

var songKey = regexp.MustCompile(`^songs/[0-9a-f]{32}\.(m4a|mp3)$`)

func TestUploadsSongThenCatalog(t *testing.T) {
	h := newHarness(t)
	k := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	got := h.work()
	if len(got) != 1 || !songKey.MatchString(got[0]) || !strings.HasSuffix(got[0], ".m4a") {
		t.Fatalf("delivered = %v", got)
	}
	key := got[0]
	obj := h.store.Objects[key]
	if obj.ContentType != "audio/mp4" || !bytes.HasPrefix(obj.Data, []byte("aac:")) {
		t.Errorf("song object = %+v", obj)
	}
	if h.store.Objects[CatalogKey].ContentType != "application/json" {
		t.Error("catalog content type")
	}

	c := h.published()
	if len(c.Tracks) != 1 {
		t.Fatalf("tracks = %+v", c.Tracks)
	}
	tr := c.Tracks[0]
	if tr.ID != catalog.TrackID("Nova Kite", "PAPER MOON", "") || tr.Artist != "Nova Kite" ||
		tr.Title != "PAPER MOON" || tr.Variant != nil {
		t.Errorf("track = %+v", tr)
	}
	v := tr.Versions[0]
	if v.Version != "3.1" || v.Date == nil || *v.Date != "2026-12-17" || v.Key != key ||
		v.Duration != 158.8 || v.Bytes != int64(len(obj.Data)) || v.Source != filepath.Base(k.Path) ||
		!v.Added.Equal(t0) || !strings.HasPrefix(v.ID, "ver_") {
		t.Errorf("version = %+v", v)
	}
	if !c.Updated.Equal(t0) {
		t.Errorf("updated = %v", c.Updated)
	}

	// The local copy matches what was published.
	local, err := catalog.Load(h.catPath)
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := local.Marshal(); string(a) != string(h.store.Objects[CatalogKey].Data) {
		t.Error("local catalog differs from published")
	}

	j := h.job(k)
	if j.Status != state.Done || j.S3Key != key || !j.Published || !j.Notified || j.Attempts != 0 {
		t.Errorf("job = %+v", j)
	}
	if got := h.work(); len(got) != 0 {
		t.Errorf("second pass delivered %v again", got)
	}
}

func TestMP3UploadedAsIs(t *testing.T) {
	h := newHarness(t)
	h.bounce("nova kite - purr x3 (no vox) v1.0 12-07-26.mp3")
	got := h.work()
	if len(got) != 1 || !strings.HasSuffix(got[0], ".mp3") || h.store.Objects[got[0]].ContentType != "audio/mpeg" {
		t.Errorf("delivered = %v, objects = %v", got, h.store.Keys())
	}
	if v := h.published().Tracks[0].Variant; v == nil || *v != "no vox" {
		t.Errorf("variant = %v", v)
	}
}

func TestNoSongNamesInKeys(t *testing.T) {
	h := newHarness(t)
	h.p.NewID = nil // real random IDs
	h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	h.bounce("____GLASSWING - no vox - MOTH QUEEN v1.2 12-07-26.wav")
	if got := h.work(); len(got) != 2 {
		t.Fatalf("delivered = %v", got)
	}
	for _, k := range h.store.Keys() {
		if k != CatalogKey && !songKey.MatchString(k) {
			t.Errorf("key %q isn't songs/<random>", k)
		}
	}
}

func TestUnparseableListedNotUploaded(t *testing.T) {
	h := newHarness(t)
	k := h.bounce("vox - TAKE #12.aif")
	if got := h.work(); len(got) != 0 {
		t.Fatalf("delivered = %v", got)
	}
	if keys := h.store.Keys(); len(keys) != 1 || keys[0] != CatalogKey {
		t.Errorf("keys = %v, want only the catalog", keys)
	}
	c := h.published()
	if len(c.Tracks) != 0 || len(c.Unsorted) != 1 || c.Unsorted[0].Source != "vox - TAKE #12.aif" ||
		c.Unsorted[0].Reason != "no known artist, no version" {
		t.Errorf("catalog = %+v", c)
	}
	if !strings.Contains(h.logs.String(), "unuploadable: vox - TAKE #12.aif") {
		t.Errorf("logs = %s", h.logs.String())
	}
	if j := h.job(k); j.Status != state.Done || j.S3Key != "" {
		t.Errorf("job = %+v", j)
	}
}

func TestNoBucketDoesNotUpload(t *testing.T) {
	h := newHarness(t)
	h.p.Store = nil
	k := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	if got := h.work(); len(got) != 0 {
		t.Fatalf("delivered = %v", got)
	}
	if len(h.p.Catalog.Tracks) != 0 {
		t.Error("catalog has a track with no upload")
	}
	if !strings.Contains(h.logs.String(), "not uploading") {
		t.Errorf("logs = %s", h.logs.String())
	}
	if j := h.job(k); j.Status != state.Done {
		t.Errorf("job = %+v", j)
	}
}

func TestBackoff(t *testing.T) {
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute,
		5 * time.Minute, 5 * time.Minute}
	for i, w := range want {
		if got := Backoff(i + 1); got != w {
			t.Errorf("Backoff(%d) = %s, want %s", i+1, got, w)
		}
	}
	if got := Backoff(1000); got != 5*time.Minute {
		t.Errorf("Backoff(1000) = %s", got)
	}
}

func TestConvertFailureIsRetried(t *testing.T) {
	h := newHarness(t)
	h.p.Converter = fakeConverter{t: t, err: errors.New("afconvert: disk full")}
	k := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	if got := h.work(); len(got) != 0 {
		t.Fatalf("delivered = %v", got)
	}
	if len(h.store.Keys()) != 0 || len(h.p.Catalog.Tracks) != 0 {
		t.Errorf("keys = %v, tracks = %v", h.store.Keys(), h.p.Catalog.Tracks)
	}
	j := h.job(k)
	if j.Status != state.Pending || j.Attempts != 1 || !j.NextTry.Equal(t0.Add(30*time.Second)) ||
		!strings.Contains(j.LastError, "disk full") {
		t.Fatalf("job = %+v", j)
	}
	if !strings.Contains(h.logs.String(), "disk full (attempt 1, retrying in 30s)") {
		t.Errorf("logs = %s", h.logs.String())
	}

	// Not due yet; the second failure backs off further.
	h.now = t0.Add(29 * time.Second)
	h.work()
	if j := h.job(k); j.Attempts != 1 {
		t.Fatalf("retried before its backoff: %+v", j)
	}
	h.now = t0.Add(30 * time.Second)
	h.work()
	if j := h.job(k); j.Attempts != 2 || !j.NextTry.Equal(h.now.Add(time.Minute)) {
		t.Fatalf("job = %+v", j)
	}

	h.p.Converter = fakeConverter{t: t}
	h.now = h.now.Add(time.Minute)
	if got := h.work(); len(got) != 1 {
		t.Fatalf("delivered = %v", got)
	}
	if j := h.job(k); j.Status != state.Done || j.Attempts != 0 || j.LastError != "" {
		t.Errorf("job = %+v", j)
	}
}

func TestSongUploadRetryReusesKey(t *testing.T) {
	h := newHarness(t)
	h.store.Fail = failKeys("songs/", errors.New("network down"))
	k := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	h.work()
	if len(h.store.Keys()) != 0 || len(h.p.Catalog.Tracks) != 0 {
		t.Errorf("keys = %v, tracks = %v", h.store.Keys(), h.p.Catalog.Tracks)
	}
	j := h.job(k)
	if j.Status != state.Pending || !songKey.MatchString(j.S3Key) {
		t.Fatalf("job = %+v; the key should be saved before the upload", j)
	}

	h.store.Fail = nil
	h.now = h.now.Add(time.Minute)
	got := h.work()
	if len(got) != 1 || got[0] != j.S3Key {
		t.Fatalf("delivered %v, want the saved key %s", got, j.S3Key)
	}
	if s := h.songs(); len(s) != 1 {
		t.Errorf("songs = %v, want one object", s)
	}
}

// crashingStore uploads songs, then "crashes": it cancels the daemon's
// context, so Work returns without saving anything.
type crashingStore struct {
	*store.Mem
	cancel context.CancelFunc
}

func (c crashingStore) PutFile(ctx context.Context, key, path, contentType string) error {
	if err := c.Mem.PutFile(ctx, key, path, contentType); err != nil {
		return err
	}
	c.cancel()
	return context.Canceled
}

func TestCrashDuringUploadLeavesNoOrphan(t *testing.T) {
	h := newHarness(t)
	k := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	ctx, cancel := context.WithCancel(context.Background())
	h.p.Store = crashingStore{h.store, cancel}
	h.p.Work(ctx, h.db)
	if len(h.songs()) != 1 {
		t.Fatalf("songs = %v", h.songs())
	}

	h.restart()
	got := h.work()
	if len(got) != 1 || len(h.songs()) != 1 || h.songs()[0] != got[0] {
		t.Errorf("delivered = %v, songs = %v; the retry should overwrite the same object", got, h.songs())
	}
	if j := h.job(k); j.Status != state.Done {
		t.Errorf("job = %+v", j)
	}
}

func TestCrashAfterUploadDoesNotReupload(t *testing.T) {
	h := newHarness(t)
	k := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	// The catalog can't be saved (its folder is a file): the song is up,
	// the catalog step fails.
	blocker := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocker, nil, 0o644)
	h.p.CatalogPath = filepath.Join(blocker, "catalog.json")
	h.work()
	j := h.job(k)
	if j.Status != state.Uploaded || len(h.songs()) != 1 || h.songs()[0] != j.S3Key {
		t.Fatalf("job = %+v, songs = %v", j, h.songs())
	}

	// Restart: the catalog step resumes without converting or uploading.
	h.p.CatalogPath = h.catPath
	catalog.New().Save(h.catPath) // the failed step's change never reached disk
	h.restart()
	h.p.Converter = fakeConverter{t: t, err: errors.New("convert must not run again")}
	if got := h.work(); len(got) != 1 || got[0] != j.S3Key {
		t.Fatalf("delivered = %v", got)
	}
	if len(h.songs()) != 1 {
		t.Errorf("songs = %v", h.songs())
	}
	v := h.published().Tracks[0].Versions[0]
	if v.Key != j.S3Key || v.ID != j.VersionID || !v.Added.Equal(t0) {
		t.Errorf("version = %+v, job = %+v", v, j)
	}
}

func TestRepeatedCatalogStepIsIdempotent(t *testing.T) {
	h := newHarness(t)
	k := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	h.work()
	// Pretend the crash came after the catalog save, before its state save.
	j := h.job(k)
	j.Status = state.Uploaded
	j.Published, j.Notified = false, false
	if err := h.db.Save(j); err != nil {
		t.Fatal(err)
	}
	before := h.logs.Len()
	h.work()
	if vs := h.published().Tracks[0].Versions; len(vs) != 1 || vs[0].Key != j.S3Key {
		t.Errorf("versions = %+v", vs)
	}
	if strings.Contains(h.logs.String()[before:], "replaced") {
		t.Errorf("logged a replacement of itself: %s", h.logs.String()[before:])
	}
}

func TestCatalogPublishFailureIsRetried(t *testing.T) {
	h := newHarness(t)
	h.store.Fail = failKeys(CatalogKey, errors.New("network down"))
	k := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	if got := h.work(); len(got) != 0 {
		t.Fatalf("delivered = %v before the catalog was published", got)
	}
	// Saved locally even though S3 failed.
	if local, err := catalog.Load(h.catPath); err != nil || len(local.Tracks) != 1 {
		t.Fatalf("local = %+v, %v", local, err)
	}
	if j := h.job(k); j.Status != state.Cataloged || j.Published || j.Attempts != 1 {
		t.Fatalf("job = %+v", j)
	}

	h.store.Fail = nil
	h.now = h.now.Add(time.Minute)
	got := h.work()
	if len(got) != 1 {
		t.Fatalf("delivered = %v", got)
	}
	if c := h.published(); len(c.Tracks) != 1 || c.Tracks[0].Versions[0].Key != got[0] {
		t.Errorf("published = %+v", c)
	}
}

func TestRebounceSameVersionReplacesEntry(t *testing.T) {
	h := newHarness(t)
	name := "111 nova kite - PAPER MOON - v3.2 12-18-26.wav"
	h.bounce(name)
	first := h.work()
	h.now = h.now.Add(time.Minute)
	h.bounce(name) // new contents and mtime: a new job
	second := h.work()
	if len(first) != 1 || len(second) != 1 || first[0] == second[0] {
		t.Fatalf("first = %v, second = %v", first, second)
	}
	vs := h.published().Tracks[0].Versions
	if len(vs) != 1 || vs[0].Key != second[0] {
		t.Errorf("versions = %+v", vs)
	}
	if s := h.songs(); len(s) != 1 || s[0] != second[0] {
		t.Errorf("songs = %v, want only the re-bounce", s)
	}
}

func TestRebounceBeforeRetryMakesOldJobGone(t *testing.T) {
	h := newHarness(t)
	h.store.Fail = failKeys("songs/", errors.New("network down"))
	name := "111 nova kite - PAPER MOON - v3.2 12-18-26.wav"
	old := h.bounce(name)
	h.work()

	h.store.Fail = nil
	h.now = h.now.Add(time.Minute)
	if err := os.Chtimes(old.Path, h.now, h.now); err != nil { // the re-bounce
		t.Fatal(err)
	}
	h.bounce(name)
	got := h.work()
	if len(got) != 1 {
		t.Fatalf("delivered = %v, want only the new bounce", got)
	}
	if j := h.job(old); j.Status != state.Gone {
		t.Errorf("old job = %+v", j)
	}
	if !strings.Contains(h.logs.String(), "gone: "+name) {
		t.Errorf("logs = %s", h.logs.String())
	}
	if len(h.songs()) != 1 {
		t.Errorf("songs = %v", h.songs())
	}
}

func TestDeletedBeforeUploadIsGone(t *testing.T) {
	h := newHarness(t)
	h.p.Converter = fakeConverter{t: t, err: errors.New("disk full")}
	k := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	h.work()
	os.Remove(k.Path)
	h.now = h.now.Add(time.Minute)
	h.work()
	if j := h.job(k); j.Status != state.Gone {
		t.Errorf("job = %+v", j)
	}
}

func TestOneFailureDoesNotBlockOthers(t *testing.T) {
	h := newHarness(t)
	bad := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.mp3")
	h.store.Fail = func(key string) error {
		if strings.HasSuffix(key, ".mp3") {
			return errors.New("network down")
		}
		return nil
	}
	h.bounce("____GLASSWING - no vox - MOTH QUEEN v1.2 12-07-26.wav")
	if got := h.work(); len(got) != 1 {
		t.Fatalf("delivered = %v", got)
	}
	if j := h.job(bad); j.Status != state.Pending {
		t.Errorf("bad job = %+v", j)
	}
}

func TestShutdownMidJobIsNotAFailure(t *testing.T) {
	h := newHarness(t)
	k := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	ctx, cancel := context.WithCancel(context.Background())
	h.store.Fail = func(string) error { cancel(); return context.Canceled }
	h.p.Work(ctx, h.db)
	if j := h.job(k); j.Attempts != 0 || j.LastError != "" {
		t.Errorf("job = %+v; a shutdown shouldn't count as a failed attempt", j)
	}
}

type fakeNotifier struct {
	sent []notify.Message
	err  error
}

func (f *fakeNotifier) Send(_ context.Context, m notify.Message) error {
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, m)
	return nil
}

func (h *harness) withNotifier() *fakeNotifier {
	n := &fakeNotifier{}
	h.p.Notifier = n
	h.p.LinkExpiry = 15 * time.Minute
	h.p.Loc = time.UTC
	return n
}

func TestNotifiesWithSongName(t *testing.T) {
	h := newHarness(t)
	n := h.withNotifier()
	h.bounce("111 nova kite - u never call ;( - no vox - v1.6 12-09-26.wav")
	got := h.work()
	if len(n.sent) != 1 || len(got) != 1 {
		t.Fatalf("sent %d notifications, delivered %v", len(n.sent), got)
	}
	m := n.sent[0]
	if m.Title != "fresh bounce!! 🍜" {
		t.Errorf("title = %q", m.Title)
	}
	if m.Body != "u never call ;( (no vox) v1.6 is ready, come listen\nNova Kite · link works for 15 min" {
		t.Errorf("body = %q", m.Body)
	}
	if m.Click != "mem://"+got[0]+"?expires=15m0s" || len(m.Links) != 0 {
		t.Errorf("click = %q, links = %v", m.Click, m.Links)
	}
	if !strings.Contains(h.logs.String(), "notified: u never call ;( (no vox) v1.6") {
		t.Errorf("logs = %s", h.logs.String())
	}
}

func TestOpenPlayerKeepsThePlayLinkAsAButton(t *testing.T) {
	h := newHarness(t)
	n := h.withNotifier()
	h.p.OpenPlayer = true
	h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	got := h.work()
	if len(n.sent) != 1 || len(got) != 1 {
		t.Fatalf("sent %d notifications, delivered %v", len(n.sent), got)
	}
	m := n.sent[0]
	if m.Click != "bouncebox://sync" {
		t.Errorf("click = %q", m.Click)
	}
	want := notify.Link{Label: "Play in Safari", URL: "mem://" + got[0] + "?expires=15m0s"}
	if len(m.Links) != 1 || m.Links[0] != want {
		t.Errorf("links = %v, want %v", m.Links, want)
	}
}

func TestHideNamesKeepsSongOutOfNotification(t *testing.T) {
	h := newHarness(t)
	n := h.withNotifier()
	h.p.HideNames = true
	h.p.OpenPlayer = true
	h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	h.work()
	if len(n.sent) != 1 {
		t.Fatalf("sent %d notifications", len(n.sent))
	}
	m := n.sent[0]
	if m.Title != "fresh bounce!! 🍜" || m.Body != "ready at 22:41, come listen\nlink works for 15 min" {
		t.Errorf("message = %+v", m)
	}
	all := strings.ToLower(fmt.Sprintf("%+v", m))
	for _, leak := range []string{"paper", "moon", "nova", "kite", "3.1"} {
		if strings.Contains(all, leak) {
			t.Errorf("notification contains %q: %+v", leak, m)
		}
	}
}

func TestNoNotificationWithoutUpload(t *testing.T) {
	h := newHarness(t)
	n := h.withNotifier()
	h.bounce("vox - TAKE #12.aif")
	h.work()
	h.store.Fail = failKeys("songs/", errors.New("network down"))
	h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	h.work()
	if len(n.sent) != 0 {
		t.Errorf("sent %+v", n.sent)
	}
}

func TestNotifyFailureIsRetriedAlone(t *testing.T) {
	h := newHarness(t)
	n := h.withNotifier()
	n.err = errors.New("ntfy: HTTP 429")
	k := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	if got := h.work(); len(got) != 0 {
		t.Fatalf("delivered = %v", got)
	}
	if c := h.published(); len(c.Tracks) != 1 {
		t.Errorf("catalog not published: %+v", c)
	}
	j := h.job(k)
	if j.Status != state.Cataloged || !j.Published || j.Notified || !strings.Contains(j.LastError, "429") {
		t.Fatalf("job = %+v", j)
	}

	// The retry notifies without publishing the catalog again.
	n.err = nil
	delete(h.store.Objects, CatalogKey)
	h.now = h.now.Add(time.Minute)
	if got := h.work(); len(got) != 1 || len(n.sent) != 1 {
		t.Fatalf("delivered = %v, sent = %d", got, len(n.sent))
	}
	if _, ok := h.store.Objects[CatalogKey]; ok {
		t.Error("catalog published again on the notify retry")
	}
}

func TestNotifiesEvenIfCatalogPublishFails(t *testing.T) {
	h := newHarness(t)
	n := h.withNotifier()
	h.store.Fail = failKeys(CatalogKey, errors.New("network blip"))
	k := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	h.work()
	if len(n.sent) != 1 {
		t.Errorf("sent %d notifications, want 1", len(n.sent))
	}
	// The publish retry doesn't notify twice.
	h.store.Fail = nil
	h.now = h.now.Add(time.Minute)
	h.work()
	if j := h.job(k); j.Status != state.Done || len(n.sent) != 1 {
		t.Errorf("job = %+v, sent = %d", j, len(n.sent))
	}
}

func TestRestartResumesQueue(t *testing.T) {
	h := newHarness(t)
	n := h.withNotifier()
	n.err = errors.New("offline")
	h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	h.work()
	if len(n.sent) != 0 {
		t.Fatal("sent while offline")
	}
	// Back online and restarted well before the backoff is up.
	n.err = nil
	h.restart()
	if got := h.work(); len(got) != 1 || len(n.sent) != 1 {
		t.Fatalf("delivered = %v, sent = %d; the restart should retry right away", got, len(n.sent))
	}
}

func TestHumanDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		15 * time.Minute: "15 min",
		time.Hour:        "1 hour",
		3 * time.Hour:    "3 hours",
		24 * time.Hour:   "1 day",
		168 * time.Hour:  "7 days",
		90 * time.Second: "1m30s",
	} {
		if got := humanDuration(d); got != want {
			t.Errorf("humanDuration(%s) = %q, want %q", d, got, want)
		}
	}
}

// versions lists a catalog track's version numbers.
func versions(tr catalog.Track) string {
	var out []string
	for _, v := range tr.Versions {
		out = append(out, v.Version)
	}
	return strings.Join(out, " ")
}

func TestNewVersionDeletesTheOldOne(t *testing.T) {
	h := newHarness(t)
	h.p.LinkExpiry = 15 * time.Minute
	h.bounce("111 nova kite - PAPER MOON - v1.4 12-17-26.wav")
	h.bounce("111 nova kite - PAPER MOON - no vox - v1.0 12-17-26.wav")
	h.bounce("____GLASSWING - MOTH QUEEN v1.2 12-07-26.wav")
	first := h.work()
	if len(first) != 3 {
		t.Fatalf("delivered = %v", first)
	}
	h.now = h.now.Add(time.Hour)
	h.bounce("111 nova kite - PAPER MOON - v1.5 12-18-26.wav")
	next := h.work()

	// Out of the catalog at once; the file stays while its link works.
	for _, tr := range h.published().Tracks {
		if len(tr.Versions) != 1 || tr.Title == "PAPER MOON" && tr.Variant == nil && tr.Versions[0].Version != "1.5" {
			t.Errorf("%s: versions = %s", tr.Title, versions(tr))
		}
	}
	h.now = h.now.Add(15*time.Minute - time.Second)
	h.work()
	if s := h.songs(); len(s) != 4 {
		t.Fatalf("songs = %v; deleted before the link expired", s)
	}
	h.now = h.now.Add(time.Second)
	h.work()
	want := map[string]bool{first[1]: true, first[2]: true, next[0]: true}
	if s := h.songs(); len(s) != 3 || !want[s[0]] || !want[s[1]] || !want[s[2]] {
		t.Errorf("songs = %v, want %v", s, want)
	}
	if !strings.Contains(h.logs.String(), "deleted old version "+first[0]) {
		t.Errorf("logs = %s", h.logs.String())
	}
}

func TestLateOldVersionDeletesNothing(t *testing.T) {
	h := newHarness(t)
	h.bounce("111 nova kite - PAPER MOON - v1.4 12-17-26.wav")
	h.work()
	h.bounce("111 nova kite - PAPER MOON - v1.2 12-18-26.wav")
	h.work()
	h.work()
	if v := versions(h.published().Tracks[0]); v != "1.4 1.2" || len(h.songs()) != 2 {
		t.Fatalf("versions = %s, songs = %v", v, h.songs())
	}
	// The next newest one replaces both.
	h.bounce("111 nova kite - PAPER MOON - v1.5 12-19-26.wav")
	h.work()
	if v := versions(h.published().Tracks[0]); v != "1.5" || len(h.songs()) != 1 {
		t.Errorf("versions = %s, songs = %v", v, h.songs())
	}
}

func TestFailedUploadLeavesTheOldVersion(t *testing.T) {
	h := newHarness(t)
	h.bounce("111 nova kite - PAPER MOON - v1.4 12-17-26.wav")
	old := h.work()
	h.store.Fail = failKeys("songs/", errors.New("network down"))
	h.bounce("111 nova kite - PAPER MOON - v1.5 12-18-26.wav")
	h.work()
	if s := h.songs(); len(s) != 1 || s[0] != old[0] || h.published().Tracks[0].Versions[0].Key != old[0] {
		t.Errorf("songs = %v, want %v", s, old)
	}
	if keys, err := h.db.ToDelete(h.now.Add(time.Hour)); err != nil || len(keys) != 0 {
		t.Errorf("queued for deletion: %v, %v", keys, err)
	}
}

// The phone still reads the old catalog, so the old song must stay.
func TestNothingDeletedUntilTheCatalogIsPublished(t *testing.T) {
	h := newHarness(t)
	h.bounce("111 nova kite - PAPER MOON - v1.4 12-17-26.wav")
	old := h.work()
	h.store.Fail = failKeys(CatalogKey, errors.New("network down"))
	h.bounce("111 nova kite - PAPER MOON - v1.5 12-18-26.wav")
	h.work()
	if h.published().Tracks[0].Versions[0].Key != old[0] || len(h.songs()) != 2 {
		t.Fatalf("songs = %v", h.songs())
	}
	h.store.Fail = nil
	h.now = h.now.Add(time.Minute)
	h.restart() // the queue is in the database
	got := h.work()
	if s := h.songs(); len(got) != 1 || len(s) != 1 || s[0] != got[0] {
		t.Errorf("delivered = %v, songs = %v", got, s)
	}
}

func TestDeleteFailureIsRetriedWithoutHoldingUpBounces(t *testing.T) {
	h := newHarness(t)
	h.bounce("111 nova kite - PAPER MOON - v1.4 12-17-26.wav")
	old := h.work()
	h.store.Fail = failKeys(old[0], errors.New("AccessDenied"))
	k := h.bounce("111 nova kite - PAPER MOON - v1.5 12-18-26.wav")
	if got := h.work(); len(got) != 1 || h.job(k).Status != state.Done {
		t.Fatalf("delivered = %v, job = %+v", got, h.job(k))
	}
	h.work() // backing off: no second attempt yet
	if n := strings.Count(h.logs.String(), "deleting old versions: AccessDenied (attempt"); n != 1 {
		t.Errorf("%d attempts logged: %s", n, h.logs.String())
	}
	h.store.Fail = nil
	h.now = h.now.Add(30 * time.Second)
	h.work()
	if s := h.songs(); len(s) != 1 || s[0] == old[0] {
		t.Errorf("songs = %v", s)
	}
}

// A crash after queueing the deletion but before the catalog was saved: the
// old song is still the current one.
func TestQueuedSongStillInUseIsKept(t *testing.T) {
	h := newHarness(t)
	h.bounce("111 nova kite - PAPER MOON - v1.4 12-17-26.wav")
	old := h.work()
	if err := h.db.DeleteLater([]string{old[0], CatalogKey, "songs/../catalog.json"}, h.now); err != nil {
		t.Fatal(err)
	}
	h.work()
	if s := h.songs(); len(s) != 1 || len(h.store.Keys()) != 2 {
		t.Errorf("keys = %v", h.store.Keys())
	}
	if keys, _ := h.db.ToDelete(h.now); len(keys) != 0 {
		t.Errorf("still queued: %v", keys)
	}
}

func TestNothingDeletedIfTheCatalogCantBeSaved(t *testing.T) {
	h := newHarness(t)
	h.bounce("111 nova kite - PAPER MOON - v1.4 12-17-26.wav")
	old := h.work()
	blocker := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocker, nil, 0o644)
	h.p.CatalogPath = filepath.Join(blocker, "catalog.json")
	h.bounce("111 nova kite - PAPER MOON - v1.5 12-18-26.wav")
	h.work()
	if _, ok := h.store.Objects[old[0]]; !ok {
		t.Fatal("deleted while the published catalog still pointed at it")
	}
	h.p.CatalogPath = h.catPath
	h.restart()
	if got := h.work(); len(got) != 1 || len(h.songs()) != 1 || h.songs()[0] != got[0] {
		t.Errorf("delivered = %v, songs = %v", got, h.songs())
	}
}

func TestNoNotificationForAReplacedVersion(t *testing.T) {
	h := newHarness(t)
	n := h.withNotifier()
	n.err = errors.New("ntfy down")
	k := h.bounce("111 nova kite - PAPER MOON - v1.4 12-17-26.wav")
	h.work()
	n.err = nil
	h.bounce("111 nova kite - PAPER MOON - v1.5 12-18-26.wav")
	h.work()
	h.now = h.now.Add(time.Hour)
	h.work()
	if len(n.sent) != 1 || !strings.HasPrefix(n.sent[0].Body, "PAPER MOON v1.5 ") {
		t.Errorf("sent = %+v, want only v1.5", n.sent)
	}
	if j := h.job(k); j.Status != state.Done {
		t.Errorf("job = %+v", j)
	}
}
