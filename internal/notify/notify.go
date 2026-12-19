// Package notify sends the phone notification through ntfy.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Message is one notification. Click is the URL opened on tap.
type Message struct {
	Title string
	Body  string
	Click string
	Tags  []string // ntfy shortcodes shown as emoji, e.g. "musical_note"
}

// Ntfy publishes to one topic. It uses ntfy's JSON API, so titles with
// emoji, accents or punctuation arrive intact (HTTP headers can't carry them).
type Ntfy struct {
	Server string // e.g. https://ntfy.sh
	Topic  string
	Client *http.Client // nil: 15s timeout
}

func (n *Ntfy) Send(ctx context.Context, m Message) error {
	body, err := json.Marshal(struct {
		Topic   string   `json:"topic"`
		Title   string   `json:"title,omitempty"`
		Message string   `json:"message"`
		Click   string   `json:"click,omitempty"`
		Tags    []string `json:"tags,omitempty"`
	}{n.Topic, m.Title, m.Body, m.Click, m.Tags})
	if err != nil {
		return err
	}
	// JSON publishing posts to the server root; the topic is in the body,
	// so it never shows up in a URL in error messages or logs.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(n.Server, "/")+"/", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := n.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("ntfy: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("ntfy: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}
