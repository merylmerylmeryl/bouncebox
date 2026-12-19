// Command bouncebox watches Logic's bounce folder and prints "ready: <file>"
// once per finished bounce. Later milestones convert, upload and notify.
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
	}, seen, logger)

	if seen.FirstRun() {
		n, err := w.Baseline()
		if err != nil {
			logger.Fatalf("baseline: %v", err)
		}
		logger.Printf("first run: recorded %d existing files as already seen", n)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Printf("watching %s every %s (stable after %s)", *dir, *interval, *stable)
	w.Run(ctx, *interval, func(k watch.Key) {
		fmt.Printf("ready: %s\n", k.Path)
	})
}
