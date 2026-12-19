// Package pipeline takes queued bounces through their steps: parse the
// name, convert, upload under a random key, add to the catalog, publish the
// catalog and notify the phone. Progress is saved after every step, so a
// failure or crash resumes where it stopped.
package pipeline

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"bouncebox/internal/catalog"
	"bouncebox/internal/convert"
	"bouncebox/internal/notify"
	"bouncebox/internal/state"
	"bouncebox/internal/store"
	"bouncebox/internal/watch"
	"bouncebox/parser"
)

// CatalogKey is where the phone reads the catalog.
const CatalogKey = "catalog.json"

type Converter interface {
	Convert(ctx context.Context, src string) (convert.Result, error)
}

type Notifier interface {
	Send(ctx context.Context, m notify.Message) error
}

type Pipeline struct {
	Parser      *parser.Parser
	Converter   Converter
	Store       store.Store // nil: parse and convert, but don't upload
	Catalog     *catalog.Catalog
	CatalogPath string // local copy, the source of truth
	Log         *log.Logger

	Notifier   Notifier       // nil: no notification
	LinkExpiry time.Duration  // how long the tap-to-play link works
	HideNames  bool           // generic "New bounce HH:MM" instead of the song name
	Loc        *time.Location // for the time in generic titles; nil means local

	// Swapped out in tests.
	Now   func() time.Time
	NewID func() string // 32 random hex chars
}

// Queue is the persistent job list (state.DB).
type Queue interface {
	Due(now time.Time) ([]state.Job, error)
	Save(j *state.Job) error
}

// AttemptTimeout bounds one try at a job, so a hung connection can't stall
// the poll loop.
const AttemptTimeout = 10 * time.Minute

// Backoff is how long to wait after the nth failure in a row: 30s, doubling,
// at most an hour. There's no give-up: a bounce is never dropped, and a
// restart or wake retries right away.
func Backoff(n int) time.Duration {
	d := 30 * time.Second
	for i := 1; i < n && d < time.Hour; i++ {
		d *= 2
	}
	return min(d, time.Hour)
}

// Work takes every due job as far as it can go, saving after each step.
// A failed job is saved with its error and a backoff and tried again by a
// later call. It returns the jobs that finished with an upload.
func (p *Pipeline) Work(ctx context.Context, q Queue) (delivered []state.Job) {
	jobs, err := q.Due(p.now())
	if err != nil {
		p.Log.Printf("state: %v", err)
		return nil
	}
	for i := range jobs {
		j := &jobs[i]
		actx, cancel := context.WithTimeout(ctx, AttemptTimeout)
		err := p.advance(actx, q, j)
		cancel()
		if ctx.Err() != nil {
			return delivered // shutting down; the job resumes after the restart
		}
		if err != nil {
			j.Attempts++
			wait := Backoff(j.Attempts)
			j.NextTry = p.now().Add(wait)
			j.LastError = err.Error()
			p.Log.Printf("%s: %v (attempt %d, retrying in %s)", filepath.Base(j.Key.Path), err, j.Attempts, wait)
			if err := q.Save(j); err != nil {
				p.Log.Printf("state: %v", err)
			}
			continue
		}
		if j.Status == state.Done && j.S3Key != "" {
			delivered = append(delivered, *j)
		}
	}
	return delivered
}

// advance runs steps until the job is finished or a step fails. Every step
// is safe to repeat, because a crash can land between its effect and the
// save that records it.
func (p *Pipeline) advance(ctx context.Context, q Queue, j *state.Job) error {
	for j.Status.Queued() {
		var err error
		switch j.Status {
		case state.Pending:
			err = p.upload(ctx, q, j)
		case state.Uploaded:
			err = p.addToCatalog(j)
		case state.Cataloged:
			err = p.deliver(ctx, j)
		}
		if err != nil {
			return err
		}
		j.Attempts, j.NextTry, j.LastError = 0, time.Time{}, ""
		if err := q.Save(j); err != nil {
			return fmt.Errorf("state: %w", err)
		}
	}
	return nil
}

// upload parses, converts and uploads the song. The song goes up before
// the catalog that points at it, so the phone never sees an entry whose
// file is missing. An unparseable name goes straight to the catalog's
// unsorted list instead.
func (p *Pipeline) upload(ctx context.Context, q Queue, j *state.Job) error {
	name := filepath.Base(j.Key.Path)
	r := p.Parser.Parse(name)
	if !r.OK {
		p.Log.Printf("unuploadable: %s (%s)", name, r.Reason)
		p.Catalog.AddUnsorted(catalog.Unsorted{Source: name, Reason: r.Reason, Added: p.now()})
		p.Catalog.Updated = p.now()
		if err := p.saveCatalog(); err != nil {
			return err
		}
		j.Status = state.Cataloged
		return nil
	}

	// A retry may come after a re-bounce replaced the file. The new file
	// is its own job, so this one is over.
	if changed, err := changedSince(j.Key); err != nil {
		return err
	} else if changed {
		p.Log.Printf("gone: %s changed or was deleted before it was uploaded", name)
		j.Status = state.Gone
		return nil
	}

	res, err := p.Converter.Convert(ctx, j.Key.Path)
	if err != nil {
		return err
	}
	defer func() {
		if err := res.Cleanup(); err != nil {
			p.Log.Printf("cleanup: %v", err)
		}
	}()

	desc := fmt.Sprintf("%s / %s v%s", r.Artist, displayTitle(r), r.Version)
	if p.Store == nil {
		p.Log.Printf("not uploading (no bucket configured): %s", desc)
		j.Status = state.Done
		return nil
	}

	fi, err := os.Stat(res.Path)
	if err != nil {
		return err
	}
	if j.S3Key == "" {
		ext := ".m4a"
		if res.ContentType == "audio/mpeg" {
			ext = ".mp3"
		}
		// Random, not the song name: the key ends up in presigned URLs.
		j.S3Key = "songs/" + p.newID() + ext
		// Saved before the upload, so a retry overwrites this object
		// instead of leaving an orphan.
		if err := q.Save(j); err != nil {
			return fmt.Errorf("state: %w", err)
		}
	}
	if err := p.Store.PutFile(ctx, j.S3Key, res.Path, res.ContentType); err != nil {
		return err
	}
	p.Log.Printf("uploaded %s as %s (%d bytes)", desc, j.S3Key, fi.Size())

	if j.VersionID == "" {
		j.VersionID = "ver_" + p.newID()[:12]
	}
	j.Duration, j.Bytes, j.Uploaded = res.Duration, fi.Size(), p.now()
	j.Status = state.Uploaded
	return nil
}

// changedSince reports whether the file at k.Path is no longer the one k
// describes.
func changedSince(k watch.Key) (bool, error) {
	fi, err := os.Stat(k.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return fi.Size() != k.Size || fi.ModTime().UnixNano() != k.ModTime, nil
}

// addToCatalog adds the uploaded version to the catalog and saves it
// locally. Repeating it replaces the entry with an identical one.
func (p *Pipeline) addToCatalog(j *state.Job) error {
	name := filepath.Base(j.Key.Path)
	r, err := p.parse(name)
	if err != nil {
		return err
	}
	v := catalog.Version{
		ID:       j.VersionID,
		Version:  r.Version.String(),
		Key:      j.S3Key,
		Duration: j.Duration,
		Bytes:    j.Bytes,
		Source:   name,
		Added:    j.Uploaded,
	}
	if !r.Date.IsZero() {
		d := r.Date.Format("2006-01-02")
		v.Date = &d
	}
	if old := p.Catalog.AddVersion(r.Artist, r.Title, r.Variant, v); old != nil && old.Key != j.S3Key {
		p.Log.Printf("replaced %s / %s v%s (old object %s stays in the bucket)", r.Artist, displayTitle(r), r.Version, old.Key)
	}
	p.Catalog.Updated = p.now()
	if err := p.saveCatalog(); err != nil {
		return err
	}
	j.Status = state.Cataloged
	return nil
}

// deliver publishes the catalog and notifies the phone. Each is tried even
// if the other fails (the link plays the song without the catalog), and
// each is recorded once it works, so a retry only redoes what failed.
func (p *Pipeline) deliver(ctx context.Context, j *state.Job) error {
	var errs []error
	if !j.Published {
		if err := p.Publish(ctx); err != nil {
			errs = append(errs, err)
		} else {
			j.Published = true
		}
	}
	if !j.Notified && j.S3Key != "" { // unsorted bounces have nothing to play
		r, err := p.parse(filepath.Base(j.Key.Path))
		if err == nil {
			err = p.Notify(ctx, Bounce{Artist: r.Artist, Title: r.Title, Variant: r.Variant, Version: r.Version.String()}, j.S3Key)
		}
		if err != nil {
			errs = append(errs, err)
		} else {
			j.Notified = true
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	j.Status = state.Done
	return nil
}

// parse re-parses a name that parsed when the bounce was uploaded.
func (p *Pipeline) parse(name string) (parser.Result, error) {
	r := p.Parser.Parse(name)
	if !r.OK {
		return r, fmt.Errorf("%s no longer parses (%s); did config.yaml change?", name, r.Reason)
	}
	return r, nil
}

func (p *Pipeline) saveCatalog() error {
	if err := p.Catalog.Save(p.CatalogPath); err != nil {
		return fmt.Errorf("save catalog: %w", err)
	}
	return nil
}

// Bounce is what a notification says about an upload.
type Bounce struct {
	Artist, Title, Variant, Version string
}

// Notify sends the phone a tap-to-play link for key. It does nothing
// without a Notifier.
func (p *Pipeline) Notify(ctx context.Context, b Bounce, key string) error {
	if p.Notifier == nil {
		return nil
	}
	link, err := p.Store.Presign(ctx, key, p.LinkExpiry)
	if err != nil {
		return err
	}
	loc := p.Loc
	if loc == nil {
		loc = time.Local
	}
	m := Message(b, link, p.LinkExpiry, p.now().In(loc), p.HideNames)
	if err := p.Notifier.Send(ctx, m); err != nil {
		return err
	}
	p.Log.Printf("notified: %s", m.Title)
	return nil
}

// Message builds the notification. With hideNames, nothing in it names the
// song: only the time and the link (whose S3 key is random).
func Message(b Bounce, link string, expiry time.Duration, at time.Time, hideNames bool) notify.Message {
	m := notify.Message{
		Click: link,
		Tags:  []string{"musical_note"},
		Body:  "Tap to play. The link works for " + humanDuration(expiry) + ".",
	}
	if hideNames {
		m.Title = "New bounce " + at.Format("15:04")
		return m
	}
	m.Title = b.Title
	if b.Variant != "" {
		m.Title += " (" + b.Variant + ")"
	}
	m.Title += " · v" + b.Version
	m.Body = b.Artist + " · " + m.Body
	return m
}

func humanDuration(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0:
		return plural(int(d/(24*time.Hour)), "day")
	case d%time.Hour == 0:
		return plural(int(d/time.Hour), "hour")
	case d%time.Minute == 0:
		return fmt.Sprintf("%d min", int(d/time.Minute))
	}
	return d.String()
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// Publish saves the local catalog and, with a bucket, uploads it. A single
// S3 PUT replaces the object atomically, so the phone reads either the old
// catalog or the new one, never half of one.
func (p *Pipeline) Publish(ctx context.Context) error {
	if err := p.saveCatalog(); err != nil {
		return err
	}
	if p.Store == nil {
		return nil
	}
	data, err := p.Catalog.Marshal()
	if err != nil {
		return err
	}
	if err := p.Store.Put(ctx, CatalogKey, data, "application/json"); err != nil {
		return fmt.Errorf("publish catalog: %w", err)
	}
	return nil
}

func displayTitle(r parser.Result) string {
	if r.Variant == "" {
		return r.Title
	}
	return r.Title + " (" + r.Variant + ")"
}

func (p *Pipeline) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now().UTC()
}

func (p *Pipeline) newID() string {
	if p.NewID != nil {
		return p.NewID()
	}
	return RandomID()
}

// RandomID returns 128 random bits as 32 hex chars.
func RandomID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand doesn't fail on macOS
	}
	return hex.EncodeToString(b)
}
