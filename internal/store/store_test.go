package store

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeS3 is just enough of S3's REST API (path-style) for the real SDK client.
type fakeS3 struct {
	mu      sync.Mutex
	bucket  string
	objects map[string][]byte
	headers map[string]http.Header
	authz   []string

	denyDelete bool
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.authz = append(f.authz, r.Header.Get("Authorization"))
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if bucket != f.bucket {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `<Error><Code>NoSuchBucket</Code></Error>`)
		return
	}
	switch {
	case r.Method == http.MethodHead && key == "":
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		f.objects[key] = body
		f.headers[key] = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodGet:
		body, ok := f.objects[key]
		if !ok {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>The specified key does not exist.</Message></Error>`)
			return
		}
		w.Write(body)
	case r.Method == http.MethodDelete && key != "":
		if f.denyDelete {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `<Error><Code>AccessDenied</Code></Error>`)
			return
		}
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent) // also for a missing key, like S3
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func newFake(t *testing.T) (*fakeS3, *S3) {
	t.Helper()
	f := &fakeS3{bucket: "test-bucket", objects: map[string][]byte{}, headers: map[string]http.Header{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	s, err := NewS3(context.Background(), S3Config{
		Bucket: "test-bucket", Region: "us-east-1", Endpoint: srv.URL,
		AccessKeyID: "AKIDTEST", SecretAccessKey: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	return f, s
}

func TestS3PutFileAndGet(t *testing.T) {
	f, s := newFake(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bounce.m4a")
	if err := os.WriteFile(path, []byte("aac bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.PutFile(ctx, "songs/abc.m4a", path, "audio/mp4"); err != nil {
		t.Fatal(err)
	}
	if got := string(f.objects["songs/abc.m4a"]); got != "aac bytes" {
		t.Errorf("stored %q", got)
	}
	h := f.headers["songs/abc.m4a"]
	if h.Get("Content-Type") != "audio/mp4" {
		t.Errorf("Content-Type = %q", h.Get("Content-Type"))
	}
	if h.Get("Content-Disposition") != "" {
		t.Errorf("Content-Disposition set: %q", h.Get("Content-Disposition"))
	}
	if !strings.Contains(f.authz[len(f.authz)-1], "AWS4-HMAC-SHA256") {
		t.Error("request not signed")
	}

	data, err := s.Get(ctx, "songs/abc.m4a")
	if err != nil || string(data) != "aac bytes" {
		t.Errorf("Get = %q, %v", data, err)
	}
}

func TestS3Presign(t *testing.T) {
	f, s := newFake(t)
	f.objects["songs/abc.m4a"] = []byte("aac bytes")
	u, err := s.Presign(context.Background(), "songs/abc.m4a", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/test-bucket/songs/abc.m4a?", "X-Amz-Expires=900", "X-Amz-Signature=", "X-Amz-Credential=AKIDTEST"} {
		if !strings.Contains(u, want) {
			t.Errorf("presigned URL %q lacks %q", u, want)
		}
	}
	// Plain GET, no credentials: the URL alone is enough.
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "aac bytes" {
		t.Errorf("GET presigned = %q", body)
	}
}

func TestS3PutCatalogNoCache(t *testing.T) {
	f, s := newFake(t)
	if err := s.Put(context.Background(), "catalog.json", []byte(`{}`), "application/json"); err != nil {
		t.Fatal(err)
	}
	h := f.headers["catalog.json"]
	if h.Get("Cache-Control") != "no-cache" || h.Get("Content-Type") != "application/json" {
		t.Errorf("headers = %v", h)
	}
}

func TestS3GetMissingIsNotFound(t *testing.T) {
	_, s := newFake(t)
	if _, err := s.Get(context.Background(), "catalog.json"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestS3Delete(t *testing.T) {
	f, s := newFake(t)
	ctx := context.Background()
	f.objects["songs/a.m4a"], f.objects["songs/b.m4a"] = []byte("a"), []byte("b")
	for i := 0; i < 2; i++ { // the second time it's already gone
		if err := s.Delete(ctx, "songs/a.m4a"); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.objects) != 1 || f.objects["songs/b.m4a"] == nil {
		t.Errorf("objects = %v, want only b", f.objects)
	}
	f.denyDelete = true
	if err := s.Delete(ctx, "songs/b.m4a"); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Errorf("err = %v, want AccessDenied", err)
	}
}

func TestS3Check(t *testing.T) {
	_, s := newFake(t)
	if err := s.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.bucket = "other"
	if err := s.Check(context.Background()); err == nil {
		t.Fatal("Check passed for a missing bucket")
	}
}

func TestNewS3RequiresBucketAndRegion(t *testing.T) {
	if _, err := NewS3(context.Background(), S3Config{Bucket: "b"}); err == nil {
		t.Error("no error without region")
	}
}

func TestMem(t *testing.T) {
	m := NewMem()
	ctx := context.Background()
	if _, err := m.Get(ctx, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	m.Fail = func(key string) error {
		if key == "bad" {
			return errors.New("boom")
		}
		return nil
	}
	if err := m.Put(ctx, "bad", nil, ""); err == nil {
		t.Error("Fail not applied")
	}
	if err := m.Put(ctx, "ok", []byte("1"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	if keys := m.Keys(); len(keys) != 1 || keys[0] != "ok" {
		t.Errorf("Keys = %v", keys)
	}
}
