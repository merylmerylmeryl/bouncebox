package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"bouncebox/internal/catalog"
	"bouncebox/internal/convert"
	"bouncebox/internal/store"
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
	p       *Pipeline
	logs    bytes.Buffer
	ids     int
	catPath string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	pr, err := parser.New(parser.Config{Artists: []string{"Nova Kite", "GLASSWING"}})
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, dir: t.TempDir(), store: store.NewMem()}
	h.catPath = filepath.Join(t.TempDir(), "catalog.json")
	h.p = &Pipeline{
		Parser:      pr,
		Converter:   fakeConverter{t: t},
		Store:       h.store,
		Catalog:     catalog.New(),
		CatalogPath: h.catPath,
		Log:         log.New(&h.logs, "", 0),
		Now:         func() time.Time { return t0 },
		NewID: func() string {
			h.ids++
			return fmt.Sprintf("%032x", h.ids)
		},
	}
	return h
}

func (h *harness) bounce(name string) string {
	h.t.Helper()
	p := filepath.Join(h.dir, name)
	if err := os.WriteFile(p, []byte("pcm"), 0o644); err != nil {
		h.t.Fatal(err)
	}
	return p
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
	src := h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")
	up, err := h.p.Process(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if up == nil || !songKey.MatchString(up.Key) || up.Version != "3.1" {
		t.Fatalf("upload = %+v", up)
	}
	obj := h.store.Objects[up.Key]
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
	if tr.ID != up.TrackID || tr.Artist != "Nova Kite" || tr.Title != "PAPER MOON" || tr.Variant != nil {
		t.Errorf("track = %+v", tr)
	}
	v := tr.Versions[0]
	if v.Version != "3.1" || v.Date == nil || *v.Date != "2026-12-17" || v.Key != up.Key ||
		v.Duration != 158.8 || v.Bytes != int64(len(obj.Data)) || v.Source != filepath.Base(src) ||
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
}

func TestMP3UploadedAsIs(t *testing.T) {
	h := newHarness(t)
	up, err := h.p.Process(context.Background(), h.bounce("nova kite - purr x3 (no vox) v1.0 12-07-26.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(up.Key, ".mp3") || h.store.Objects[up.Key].ContentType != "audio/mpeg" {
		t.Errorf("upload = %+v, object = %+v", up, h.store.Objects[up.Key])
	}
	if v := h.published().Tracks[0].Variant; v == nil || *v != "no vox" {
		t.Errorf("variant = %v", v)
	}
}

func TestNoSongNamesInKeys(t *testing.T) {
	h := newHarness(t)
	h.p.NewID = nil // real random IDs
	for _, n := range []string{"111 nova kite - PAPER MOON - v3.1 12-17-26.wav", "____GLASSWING - no vox - MOTH QUEEN v1.2 12-07-26.wav"} {
		if _, err := h.p.Process(context.Background(), h.bounce(n)); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range h.store.Keys() {
		if k != CatalogKey && !songKey.MatchString(k) {
			t.Errorf("key %q isn't songs/<random>", k)
		}
	}
}

func TestUnparseableListedNotUploaded(t *testing.T) {
	h := newHarness(t)
	up, err := h.p.Process(context.Background(), h.bounce("vox - MAIN #31.aif"))
	if err != nil || up != nil {
		t.Fatalf("Process = %+v, %v", up, err)
	}
	if keys := h.store.Keys(); len(keys) != 1 || keys[0] != CatalogKey {
		t.Errorf("keys = %v, want only the catalog", keys)
	}
	c := h.published()
	if len(c.Tracks) != 0 || len(c.Unsorted) != 1 || c.Unsorted[0].Source != "vox - MAIN #31.aif" ||
		c.Unsorted[0].Reason != "no known artist, no version" {
		t.Errorf("catalog = %+v", c)
	}
	if !strings.Contains(h.logs.String(), "unuploadable: vox - MAIN #31.aif") {
		t.Errorf("logs = %s", h.logs.String())
	}
}

func TestNoBucketDoesNotUpload(t *testing.T) {
	h := newHarness(t)
	h.p.Store = nil
	up, err := h.p.Process(context.Background(), h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav"))
	if err != nil || up != nil {
		t.Fatalf("Process = %+v, %v", up, err)
	}
	if len(h.p.Catalog.Tracks) != 0 {
		t.Error("catalog has a track with no upload")
	}
	if !strings.Contains(h.logs.String(), "not uploading") {
		t.Errorf("logs = %s", h.logs.String())
	}
}

func TestConvertFailureChangesNothing(t *testing.T) {
	h := newHarness(t)
	h.p.Converter = fakeConverter{t: t, err: errors.New("afconvert: disk full")}
	if _, err := h.p.Process(context.Background(), h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")); err == nil {
		t.Fatal("want error")
	}
	if len(h.store.Keys()) != 0 || len(h.p.Catalog.Tracks) != 0 {
		t.Errorf("keys = %v, tracks = %v", h.store.Keys(), h.p.Catalog.Tracks)
	}
}

func TestSongUploadFailureLeavesCatalogAlone(t *testing.T) {
	h := newHarness(t)
	h.store.Fail = func(key string) error {
		if strings.HasPrefix(key, "songs/") {
			return errors.New("network down")
		}
		return nil
	}
	if _, err := h.p.Process(context.Background(), h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav")); err == nil {
		t.Fatal("want error")
	}
	if len(h.store.Keys()) != 0 || len(h.p.Catalog.Tracks) != 0 {
		t.Errorf("keys = %v, tracks = %v", h.store.Keys(), h.p.Catalog.Tracks)
	}
}

func TestCatalogPublishFailureCatchesUpLater(t *testing.T) {
	h := newHarness(t)
	h.store.Fail = func(key string) error {
		if key == CatalogKey {
			return errors.New("network down")
		}
		return nil
	}
	up, err := h.p.Process(context.Background(), h.bounce("111 nova kite - PAPER MOON - v3.1 12-17-26.wav"))
	if err == nil || up == nil {
		t.Fatalf("Process = %+v, %v; want the upload and a publish error", up, err)
	}
	// Saved locally even though S3 failed.
	if local, err := catalog.Load(h.catPath); err != nil || len(local.Tracks) != 1 {
		t.Fatalf("local = %+v, %v", local, err)
	}
	h.store.Fail = nil
	if err := h.p.Publish(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c := h.published(); len(c.Tracks) != 1 || c.Tracks[0].Versions[0].Key != up.Key {
		t.Errorf("published = %+v", c)
	}
}

func TestRebounceSameVersionReplacesEntry(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	src := h.bounce("111 nova kite - PAPER MOON - v3.2 12-18-26.wav")
	first, err := h.p.Process(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.p.Process(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	vs := h.published().Tracks[0].Versions
	if len(vs) != 1 || vs[0].Key != second.Key {
		t.Errorf("versions = %+v", vs)
	}
	if !strings.Contains(h.logs.String(), "old object "+first.Key) {
		t.Errorf("logs = %s", h.logs.String())
	}
}
