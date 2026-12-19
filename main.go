// Command bouncebox watches Logic's bounce folder and, once per finished
// bounce, converts it for upload and prints "ready: <file> -> <upload file>".
// Later milestones upload and notify.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"bouncebox/internal/convert"
	"bouncebox/internal/watch"
)

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}
	dir := flag.String("dir", filepath.Join(home, "Music", "Logic", "Bounces"), "folder Logic bounces into")
	interval := flag.Duration("interval", 2*time.Second, "how often to poll the folder")
	stable := flag.Duration("stable", 5*time.Second, "how long size and mtime must be unchanged")
	state := flag.String("state", filepath.Join(home, "Library", "Application Support", "bouncebox", "seen.json"), "seen-set file")
	twin := flag.Duration("twin", 10*time.Second, "how long a ready file waits for a same-name twin (WAV+MP3)")
	work := flag.String("work", filepath.Join(home, "Library", "Caches", "bouncebox"), "folder for converted files")
	keep := flag.Bool("keep", false, "keep converted files (until upload exists, they're deleted after printing)")
	flag.Parse()

	logger := log.New(os.Stderr, "", log.LstdFlags)

	if fi, err := os.Stat(*dir); err != nil || !fi.IsDir() {
		logger.Fatalf("watch folder %s is not a directory: %v", *dir, err)
	}
	seen, err := watch.OpenSeen(*state)
	if err != nil {
		logger.Fatalf("open seen set: %v", err)
	}

	w := watch.New(watch.Config{
		Dir:        *dir,
		Extensions: watch.DefaultExtensions,
		Stable:     *stable,
		TwinWindow: *twin,
	}, seen, logger)
	conv := &convert.Converter{Dir: *work, Duration: watch.Duration}

	if seen.FirstRun() {
		n, err := w.Baseline()
		if err != nil {
			logger.Fatalf("baseline: %v", err)
		}
		logger.Printf("first run: recorded %d existing files as already seen", n)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Printf("watching %s every %s (stable after %s, twin window %s)", *dir, *interval, *stable, *twin)
	w.Run(ctx, *interval, func(k watch.Key) {
		// TODO(night 6): a failed conversion is logged but the bounce is
		// already marked seen; the SQLite retry queue fixes that.
		start := time.Now()
		r, err := conv.Convert(ctx, k.Path)
		if err != nil {
			logger.Printf("%v", err)
			return
		}
		fi, err := os.Stat(r.Path)
		if err != nil {
			logger.Printf("stat %s: %v", r.Path, err)
			r.Cleanup()
			return
		}
		logger.Printf("converted in %s: %.1fs, %d bytes, %s", time.Since(start).Round(time.Millisecond), r.Duration, fi.Size(), r.ContentType)
		fmt.Printf("ready: %s -> %s\n", k.Path, r.Path)
		if !*keep {
			if err := r.Cleanup(); err != nil {
				logger.Printf("cleanup: %v", err)
			}
		}
	})
}
