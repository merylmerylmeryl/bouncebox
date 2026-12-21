// Package pipeline takes queued bounces through their steps: parse the
// name, convert, upload under a random key, add to the catalog, publish the
// catalog and notify the phone. Progress is saved after every step, so a
// failure or crash resumes where it stopped. Songs that a newer version
// replaced are deleted from S3 afterwards.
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
	"regexp"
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
	HideNames  bool           // the time (HH:MM) instead of the song name
	OpenPlayer bool           // a tap opens the iPhone player, and the play link is a button
	Loc        *time.Location // for the time in generic titles; nil means local

	// Swapped out in tests.
	Now   func() time.Time
	NewID func() string // 32 random hex chars

	// Failures in a row to delete replaced songs, and when to try again.
	// Not saved: a restart retries right away.
	deleteAttempts int
	deleteNext     time.Time
}

// Queue is the persistent job list (state.DB).
type Queue interface {
	Due(now time.Time) ([]state.Job, error)
	Save(j *state.Job) error

	DeleteLater(s3Keys []string, due time.Time) error
	ToDelete(now time.Time) ([]string, error)
	DeletionDone(s3Key string) error
}

// AttemptTimeout bounds one try at a job, so a hung connection can't stall
// the poll loop.
const AttemptTimeout = 10 * time.Minute

// MaxBackoff caps the wait between tries. Nothing tells the daemon that the
// network is back, so this is also the longest a bounce sits after that.
const MaxBackoff = 5 * time.Minute

// Backoff is how long to wait after the nth failure in a row: 30s, doubling,
// at most MaxBackoff. There's no give-up: a bounce is never dropped, and a
// restart or wake retries right away.
func Backoff(n int) time.Duration {
	d := 30 * time.Second
	for i := 1; i < n && d < MaxBackoff; i++ {
		d *= 2
	}
	return min(d, MaxBackoff)
}

// Work takes every due job as far as it can go, saving after each step.
// A failed job is saved with its error and a backoff and tried again by a
// later call. Then it deletes replaced songs that are due. It returns the
// jobs that finished with an upload.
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
	p.deleteReplaced(ctx, q)
	return delivered
}

// deleteReplaced deletes the replaced songs that are due. It's separate from
// the jobs: a failure here never holds up a bounce.
func (p *Pipeline) deleteReplaced(ctx context.Context, q Queue) {
	if p.Store == nil || p.now().Before(p.deleteNext) {
		return
	}
	keys, err := q.ToDelete(p.now())
	if err != nil {
		p.Log.Printf("state: %v", err)
		return
	}
	if len(keys) == 0 {
		return
	}
	actx, cancel := context.WithTimeout(ctx, AttemptTimeout)
	defer cancel()
	err = p.deleteSongs(actx, q, keys)
	if ctx.Err() != nil {
		return // shutting down; they're still queued
	}
	if err != nil {
		p.deleteAttempts++
		wait := Backoff(p.deleteAttempts)
		p.deleteNext = p.now().Add(wait)
		p.Log.Printf("deleting old versions: %v (attempt %d, retrying in %s)", err, p.deleteAttempts, wait)
		return
	}
	p.deleteAttempts, p.deleteNext = 0, time.Time{}
}

// deletable is the only kind of key that's ever deleted.
var deletable = regexp.MustCompile(`^songs/[0-9a-f]{32}\.(m4a|mp3)$`)

// deleteSongs deletes keys, but only those that neither the local catalog nor
// the one in S3 points at. It reads the one in S3 rather than trusting that
// it was published, so the phone is never sent to a file that's gone.
func (p *Pipeline) deleteSongs(ctx context.Context, q Queue, keys []string) error {
	data, err := p.Store.Get(ctx, CatalogKey)
	if err != nil {
		return fmt.Errorf("read the published catalog: %w", err)
	}
	published, err := catalog.Unmarshal(data)
	if err != nil {
		return err
	}
	var errs []error
	for _, key := range keys {
		switch {
		case !deletable.MatchString(key):
			p.Log.Printf("not deleting %q: it isn't a song", key)
		case p.Catalog.HasKey(key):
			// Queued, but the catalog change was lost in a crash. The job
			// repeats that step and queues it again.
			p.Log.Printf("not deleting %s: it's still in use", key)
		case published.HasKey(key):
			errs = append(errs, fmt.Errorf("%s is still in the published catalog", key))
			continue
		default:
			if err := p.Store.Delete(ctx, key); err != nil {
				errs = append(errs, err)
				continue
			}
			p.Log.Printf("deleted old version %s from S3", key)
		}
		if err := q.DeletionDone(key); err != nil {
			errs = append(errs, fmt.Errorf("state: %w", err))
		}
	}
	return errors.Join(errs...)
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
			err = p.addToCatalog(q, j)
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

// addToCatalog adds the uploaded version to the catalog, drops the versions
// it replaces, and saves the catalog locally. Repeating it replaces the entry
// with an identical one.
func (p *Pipeline) addToCatalog(q Queue, j *state.Job) error {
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
	// Queued before the catalog forgets them, so a crash can't orphan them.
	// They're kept until the last link sent for them has expired.
	old := p.Catalog.Superseded(r.Artist, r.Title, r.Variant, v)
	if len(old) > 0 {
		var keys []string
		for _, o := range old {
			keys = append(keys, o.Key)
		}
		if err := q.DeleteLater(keys, p.now().Add(p.LinkExpiry)); err != nil {
			return fmt.Errorf("state: %w", err)
		}
	}
	p.Catalog.AddVersion(r.Artist, r.Title, r.Variant, v)
	p.Catalog.Drop(old)
	p.Catalog.Updated = p.now()
	if err := p.saveCatalog(); err != nil {
		return err
	}
	for _, o := range old {
		p.Log.Printf("replaced %s / %s v%s with v%s (%s will be deleted from S3)", r.Artist, displayTitle(r), o.Version, r.Version, o.Key)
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
	if !j.Notified && j.S3Key != "" && !p.Catalog.HasKey(j.S3Key) {
		// A newer version arrived while this notification was failing. Its
		// song is about to be deleted, and the newer one sends its own.
		p.Log.Printf("not notifying about %s: a newer version replaced it", filepath.Base(j.Key.Path))
		j.Notified = true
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

// name is the song as the notification shows it: "PAPER MOON (no vox) v1.2".
func (b Bounce) name() string {
	s := b.Title
	if b.Variant != "" {
		s += " (" + b.Variant + ")"
	}
	return s + " v" + b.Version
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
	if p.OpenPlayer {
		// The player may still have to download the song, and only does so on
		// Wi-Fi by default, so the play link stays one press away.
		m.Click = PlayerURL
		m.Links = []notify.Link{{Label: "Play in Safari", URL: link}}
	}
	if err := p.Notifier.Send(ctx, m); err != nil {
		return err
	}
	p.Log.Printf("notified: %s", b.name())
	return nil
}

// PlayerURL opens the iPhone player, which then syncs. It says nothing about
// the song, and the player ignores everything after the scheme.
const PlayerURL = "bouncebox://sync"

// Message builds the notification. With hideNames, nothing in it names the
// song: only the time and the link (whose S3 key is random).
func Message(b Bounce, link string, expiry time.Duration, at time.Time, hideNames bool) notify.Message {
	m := notify.Message{Title: "fresh bounce!! 🍜", Click: link}
	works := "link works for " + humanDuration(expiry)
	if hideNames {
		m.Body = "ready at " + at.Format("15:04") + ", come listen\n" + works
		return m
	}
	m.Body = b.name() + " is ready, come listen\n" + b.Artist + " · " + works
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
