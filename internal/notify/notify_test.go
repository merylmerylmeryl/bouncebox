package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendJSON(t *testing.T) {
	var got map[string]any
	var path, ctype string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, ctype = r.URL.Path, r.Header.Get("Content-Type")
		data, _ := io.ReadAll(r.Body)
		json.Unmarshal(data, &got)
		io.WriteString(w, `{"id":"abc","event":"message"}`)
	}))
	defer srv.Close()

	n := &Ntfy{Server: srv.URL + "/", Topic: "bouncebox-test"}
	err := n.Send(context.Background(), Message{
		Title: "u never call ;( (no vox) · v1.6 ☆ café",
		Body:  "Nova Kite · tap to play",
		Click: "https://bucket.s3.amazonaws.com/songs/x.m4a?X-Amz-Signature=abc&X-Amz-Expires=900",
		Tags:  []string{"musical_note"},
		Links: []Link{{Label: "Play in Safari", URL: "https://bucket.s3.amazonaws.com/songs/x.m4a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/" || ctype != "application/json" {
		t.Errorf("path = %q, content type = %q", path, ctype)
	}
	if got["topic"] != "bouncebox-test" || got["title"] != "u never call ;( (no vox) · v1.6 ☆ café" ||
		got["message"] != "Nova Kite · tap to play" || !strings.Contains(got["click"].(string), "X-Amz-Expires=900") {
		t.Errorf("published %v", got)
	}
	if tags, _ := got["tags"].([]any); len(tags) != 1 || tags[0] != "musical_note" {
		t.Errorf("tags = %v", got["tags"])
	}
	if a, _ := json.Marshal(got["actions"]); string(a) != `[{"action":"view","label":"Play in Safari","url":"https://bucket.s3.amazonaws.com/songs/x.m4a"}]` {
		t.Errorf("actions = %s", a)
	}
}

func TestSendErrorDoesNotLeakTopic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"code":42901,"error":"limit reached"}`)
	}))
	defer srv.Close()
	err := (&Ntfy{Server: srv.URL, Topic: "secret-topic-name"}).Send(context.Background(), Message{Body: "x"})
	if err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "secret-topic-name") {
		t.Errorf("error leaks the topic: %v", err)
	}
}

func TestSendUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	err := (&Ntfy{Server: srv.URL, Topic: "secret-topic-name"}).Send(context.Background(), Message{Body: "x"})
	if err == nil || strings.Contains(err.Error(), "secret-topic-name") {
		t.Errorf("err = %v", err)
	}
}
