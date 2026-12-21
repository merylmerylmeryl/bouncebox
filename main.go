// Command bouncebox watches Logic's bounce folder and, once per finished
// bounce, converts it, uploads it to S3 under a random key, publishes the
// updated catalog.json and sends a tap-to-play notification through ntfy.
// It prints "ready: <file> -> <key>" per bounce once all of that is done.
//
// Every bounce is queued in a SQLite database before any of that starts,
// and each step is saved as it finishes, so a failure (offline, asleep,
// disk full) or a crash is retried with backoff instead of dropping it.
//
// -test-notify sends the notification for the newest version in the catalog
// and exits, to check the ntfy setup without bouncing.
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
	"bouncebox/internal/notify"
	"bouncebox/internal/pipeline"
	"bouncebox/internal/state"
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
	statePath := flag.String("state", filepath.Join(support, "state.db"), "state database (seen files and retry queue)")
	twin := flag.Duration("twin", 0, "how long a ready file waits for a same-name twin; use 10s if you bounce WAV and MP3 together")
	work := flag.String("work", filepath.Join(home, "Library", "Caches", "bouncebox"), "folder for converted files")
	cfgPath := flag.String("config", filepath.Join(support, "config.yaml"), "config file (artists, aliases, S3)")
	catPath := flag.String("catalog", filepath.Join(support, "catalog.json"), "local catalog (source of truth)")
	testNotify := flag.Bool("test-notify", false, "send the notification for the newest catalog version, then exit")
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

	pipe := &pipeline.Pipeline{
		Parser:      prs,
		Converter:   &convert.Converter{Dir: *work, Duration: watch.Duration},
		Store:       st,
		Catalog:     cat,
		CatalogPath: *catPath,
		Log:         logger,
		LinkExpiry:  cfg.Ntfy.LinkExpiry,
		HideNames:   cfg.Ntfy.HideNames,
		OpenPlayer:  cfg.Ntfy.OpenPlayer,
	}
	switch {
	case cfg.Ntfy.Topic == "":
		logger.Printf("no ntfy.topic in config: no notifications")
	case st == nil:
		logger.Printf("ntfy.topic is set but there's no bucket: nothing to link to, so no notifications")
	default:
		pipe.Notifier = &notify.Ntfy{Server: cfg.Ntfy.Server, Topic: cfg.Ntfy.Topic}
		names := "song names shown"
		if cfg.Ntfy.HideNames {
			names = "song names hidden"
		}
		tap := "a tap plays the song"
		if cfg.Ntfy.OpenPlayer {
			tap = "a tap opens the player"
		}
		logger.Printf("ntfy: notifying via %s (%s, %s, links work for %s)", cfg.Ntfy.Server, names, tap, cfg.Ntfy.LinkExpiry)
	}

	if *testNotify {
		if err := sendTestNotification(ctx, pipe); err != nil {
			logger.Fatalf("test notification: %v", err)
		}
		return
	}

	if fi, err := os.Stat(*dir); err != nil || !fi.IsDir() {
		logger.Fatalf("watch folder %s is not a directory: %v", *dir, err)
	}
	if _, err := os.ReadDir(*dir); errors.Is(err, fs.ErrPermission) {
		// macOS privacy (TCC) blocks it. A launchd job can't show the
		// prompt, so say where to grant it instead.
		exe, _ := os.Executable()
		logger.Printf("macOS won't let bouncebox read %s (%v). Add %s under System Settings > Privacy & Security > Full Disk Access", *dir, err, exe)
	}
	db, err := state.Open(*statePath)
	if err != nil {
		logger.Fatalf("%v", err)
	}
	defer db.Close()
	w := watch.New(watch.Config{
		Dir:        *dir,
		Extensions: watch.DefaultExtensions,
		Stable:     *stable,
		TwinWindow: *twin,
	}, db, logger)

	if db.FirstRun() {
		n, err := w.Baseline()
		if err != nil {
			logger.Fatalf("baseline: %v", err)
		}
		logger.Printf("first run: recorded %d existing files as already seen", n)
	}

	// A restart retries the whole queue now rather than after its backoff.
	if n, err := db.RetryNow(); err != nil {
		logger.Printf("state: %v", err)
	} else if n > 0 {
		logger.Printf("retry queue: %s left from the last run", bounces(n))
	}

	// Catch up in case the catalog in S3 is behind the local one.
	if st != nil {
		if err := pipe.Publish(ctx); err != nil {
			logger.Printf("%v", err)
		}
	}

	logger.Printf("watching %s every %s (stable after %s, twin window %s)", *dir, *interval, *stable, *twin)
	last := time.Now().Round(0) // wall clock: it keeps counting while the Mac sleeps
	w.Run(ctx, *interval, func() {
		// A long gap between polls means the Mac slept (or the loop was
		// stuck). The network may be back, so retry now, not after the
		// backoff that built up while it was away.
		if gap := time.Now().Round(0).Sub(last); gap > *interval+wakeGap {
			if n, err := db.RetryNow(); err != nil {
				logger.Printf("state: %v", err)
			} else if n > 0 {
				logger.Printf("woke after %s: retrying %s now", gap.Round(time.Second), bounces(n))
			}
		}
		for _, j := range pipe.Work(ctx, db) {
			fmt.Printf("ready: %s -> %s\n", j.Key.Path, j.S3Key)
		}
		last = time.Now().Round(0)
	})
}

func bounces(n int) string {
	if n == 1 {
		return "1 bounce"
	}
	return fmt.Sprintf("%d bounces", n)
}

// wakeGap is how much longer than the poll interval a gap must be to count
// as a wake from sleep.
const wakeGap = time.Minute

// sendTestNotification notifies about the most recently uploaded version.
func sendTestNotification(ctx context.Context, pipe *pipeline.Pipeline) error {
	if pipe.Notifier == nil {
		return errors.New("needs both s3.bucket and ntfy.topic in config")
	}
	var newest *catalog.Version
	var b pipeline.Bounce
	for _, t := range pipe.Catalog.Tracks {
		for i := range t.Versions {
			if v := &t.Versions[i]; newest == nil || v.Added.After(newest.Added) {
				newest = v
				b = pipeline.Bounce{Artist: t.Artist, Title: t.Title, Version: v.Version}
				if t.Variant != nil {
					b.Variant = *t.Variant
				}
			}
		}
	}
	if newest == nil {
		return errors.New("the catalog has no uploads yet")
	}
	return pipe.Notify(ctx, b, newest.Key)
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
