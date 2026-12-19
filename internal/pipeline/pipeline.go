// Package pipeline handles one finished bounce: parse the name, convert,
// upload under a random key, add it to the catalog and publish the catalog.
package pipeline

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"bouncebox/internal/catalog"
	"bouncebox/internal/convert"
	"bouncebox/internal/store"
	"bouncebox/parser"
)

// CatalogKey is where the phone reads the catalog.
const CatalogKey = "catalog.json"

type Converter interface {
	Convert(ctx context.Context, src string) (convert.Result, error)
}

type Pipeline struct {
	Parser      *parser.Parser
	Converter   Converter
	Store       store.Store // nil: parse and convert, but don't upload
	Catalog     *catalog.Catalog
	CatalogPath string // local copy, the source of truth
	Log         *log.Logger

	// Swapped out in tests.
	Now   func() time.Time
	NewID func() string // 32 random hex chars
}

// Upload is what Process did with a bounce that was uploaded.
type Upload struct {
	Key     string // S3 key, e.g. songs/<random>.m4a
	TrackID string
	Version string
}

// Process handles one ready bounce. It returns a nil *Upload when nothing
// was uploaded: the name didn't parse (listed in the catalog's unsorted
// list instead) or no bucket is configured.
//
// The song is uploaded before the catalog that points at it, so the phone
// never sees an entry whose file is missing.
func (p *Pipeline) Process(ctx context.Context, path string) (*Upload, error) {
	name := filepath.Base(path)
	now := p.now()

	r := p.Parser.Parse(name)
	if !r.OK {
		p.Log.Printf("unuploadable: %s (%s)", name, r.Reason)
		p.Catalog.AddUnsorted(catalog.Unsorted{Source: name, Reason: r.Reason, Added: now})
		p.Catalog.Updated = now
		return nil, p.Publish(ctx)
	}

	res, err := p.Converter.Convert(ctx, path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := res.Cleanup(); err != nil {
			p.Log.Printf("cleanup: %v", err)
		}
	}()

	desc := fmt.Sprintf("%s / %s v%s", r.Artist, displayTitle(r), r.Version)
	if p.Store == nil {
		p.Log.Printf("not uploading (no bucket configured): %s", desc)
		return nil, nil
	}

	fi, err := os.Stat(res.Path)
	if err != nil {
		return nil, err
	}
	ext := ".m4a"
	if res.ContentType == "audio/mpeg" {
		ext = ".mp3"
	}
	// Random, not the song name: the key ends up in presigned URLs.
	key := "songs/" + p.newID() + ext
	if err := p.Store.PutFile(ctx, key, res.Path, res.ContentType); err != nil {
		return nil, err
	}
	p.Log.Printf("uploaded %s as %s (%d bytes)", desc, key, fi.Size())

	v := catalog.Version{
		ID:       "ver_" + p.newID()[:12],
		Version:  r.Version.String(),
		Key:      key,
		Duration: res.Duration,
		Bytes:    fi.Size(),
		Source:   name,
		Added:    now,
	}
	if !r.Date.IsZero() {
		d := r.Date.Format("2006-01-02")
		v.Date = &d
	}
	if old := p.Catalog.AddVersion(r.Artist, r.Title, r.Variant, v); old != nil {
		p.Log.Printf("replaced %s (old object %s stays in the bucket)", desc, old.Key)
	}
	p.Catalog.Updated = now
	up := &Upload{Key: key, TrackID: catalog.TrackID(r.Artist, r.Title, r.Variant), Version: v.Version}
	return up, p.Publish(ctx)
}

// Publish saves the local catalog and, with a bucket, uploads it. A single
// S3 PUT replaces the object atomically, so the phone reads either the old
// catalog or the new one, never half of one.
func (p *Pipeline) Publish(ctx context.Context) error {
	if err := p.Catalog.Save(p.CatalogPath); err != nil {
		return fmt.Errorf("save catalog: %w", err)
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
