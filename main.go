// Command bouncebox watches Logic's bounce folder and, once per finished
// bounce, converts it, uploads it to S3 under a random key, and publishes
// the updated catalog.json. It prints "ready: <file> -> <key>" per bounce.
// A later milestone sends the phone notification.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"bouncebox/internal/catalog"
	"bouncebox/internal/config"
	"bouncebox/internal/convert"
	"bouncebox/internal/pipeline"
	"bouncebox/internal/store"
	"bouncebox/internal/watch"
)

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}
	support := filepath.Join(home, "Library", "Application Support", "bouncebox")
	dir := flag.String("dir", filepath.Join(home, "Music", "Logic", "Bounces"), "folder Logic bounces into")
	interval := flag.Duration("interval", 2*time.Second, "how often to poll the folder")
	stable := flag.Duration("stable", 5*time.Second, "how long size and mtime must be unchanged")
	state := flag.String("state", filepath.Join(support, "seen.json"), "seen-set file")
	twin := flag.Duration("twin", 10*time.Second, "how long a ready file waits for a same-name twin (WAV+MP3)")
	work := flag.String("work", filepath.Join(home, "Library", "Caches", "bouncebox"), "folder for converted files")
	cfgPath := flag.String("config", filepath.Join(support, "config.yaml"), "config file (artists, aliases, S3)")
	catPath := flag.String("catalog", filepath.Join(support, "catalog.json"), "local catalog (source of truth)")
	flag.Parse()

	logger := log.New(os.Stderr, "", log.LstdFlags)

	cfg, err := config.Load(*cfgPath)
	if errors.Is(err, fs.ErrNotExist) {
		logger.Fatalf("no config at %s: copy config.example.yaml there and edit it", *cfgPath)
	}
	if err != nil {
		logger.Fatalf("config: %v", err)
	}
	prs, err := cfg.Parser()
	if err != nil {
		logger.Fatalf("config: %v", err)
	}

	if fi, err := os.Stat(*dir); err != nil || !fi.IsDir() {
		logger.Fatalf("watch folder %s is not a directory: %v", *dir, err)
	}
	seen, err := watch.OpenSeen(*state)
	if err != nil {
		logger.Fatalf("open seen set: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var st store.Store
	if cfg.S3.Bucket != "" {
		s3, err := store.NewS3(ctx, store.S3Config{Bucket: cfg.S3.Bucket, Region: cfg.S3.Region, Profile: cfg.S3.Profile})
		if err != nil {
			logger.Fatalf("%v", err)
		}
		// Not fatal: the network may be down at login. Uploads log their own errors.
		if err := s3.Check(ctx); err != nil {
			logger.Printf("warning: %v", err)
		} else {
			logger.Printf("s3: bucket %s is reachable", cfg.S3.Bucket)
		}
		st = s3
	} else {
		logger.Printf("no s3.bucket in config: bounces are parsed and converted, not uploaded")
	}

	cat, err := loadCatalog(ctx, *catPath, st)
	if err != nil {
		logger.Fatalf("catalog: %v", err)
	}

	w := watch.New(watch.Config{
		Dir:        *dir,
		Extensions: watch.DefaultExtensions,
		Stable:     *stable,
		TwinWindow: *twin,
	}, seen, logger)
	pipe := &pipeline.Pipeline{
		Parser:      prs,
		Converter:   &convert.Converter{Dir: *work, Duration: watch.Duration},
		Store:       st,
		Catalog:     cat,
		CatalogPath: *catPath,
		Log:         logger,
	}

	if seen.FirstRun() {
		n, err := w.Baseline()
		if err != nil {
			logger.Fatalf("baseline: %v", err)
		}
		logger.Printf("first run: recorded %d existing files as already seen", n)
	}

	// Catch up if the last run's catalog publish failed.
	if st != nil {
		if err := pipe.Publish(ctx); err != nil {
			logger.Printf("%v", err)
		}
	}

	logger.Printf("watching %s every %s (stable after %s, twin window %s)", *dir, *interval, *stable, *twin)
	w.Run(ctx, *interval, func(k watch.Key) {
		// TODO(night 6): on error the bounce is already marked seen, so it
		// isn't retried; the SQLite retry queue fixes that.
		up, err := pipe.Process(ctx, k.Path)
		if err != nil {
			logger.Printf("%v", err)
		}
		if up != nil {
			fmt.Printf("ready: %s -> %s\n", k.Path, up.Key)
		}
	})
}

// loadCatalog reads the local catalog. If there's none yet, it starts from
// the one in S3, so a fresh install (or a lost local file) never publishes
// an empty catalog over the phone's library.
func loadCatalog(ctx context.Context, path string, st store.Store) (*catalog.Catalog, error) {
	c, err := catalog.Load(path)
	if err == nil {
		return c, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if st == nil {
		return catalog.New(), nil
	}
	data, err := st.Get(ctx, pipeline.CatalogKey)
	if errors.Is(err, store.ErrNotFound) {
		return catalog.New(), nil
	}
	if err != nil {
		// Fatal on purpose: starting empty would overwrite the remote
		// catalog. launchd restarts the daemon to try again.
		return nil, fmt.Errorf("no local catalog and can't read the one in S3: %w", err)
	}
	return catalog.Unmarshal(data)
}
