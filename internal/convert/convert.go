// Package convert turns a finished bounce into the file that gets uploaded:
// uncompressed audio becomes a 256 kbps AAC .m4a via afconvert, and .m4a or
// .mp3 bounces are used as they are.
package convert

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Absolute path: launchd's PATH is only /usr/bin:/bin:/usr/sbin:/sbin.
const afconvertPath = "/usr/bin/afconvert"

// Converter writes converted files to temp dirs under Dir.
type Converter struct {
	Dir     string        // parent of the per-file temp dirs; created if missing
	Timeout time.Duration // per afconvert run; 0 means 5 minutes

	// Duration reads a file's length in seconds (watch.Duration in the
	// daemon). It checks the output and fills Result.Duration.
	Duration func(path string) (float64, error)

	// Swapped out in tests.
	run func(ctx context.Context, args ...string) ([]byte, error)
}

// Result is the file to upload.
type Result struct {
	Path        string
	ContentType string  // "audio/mp4" or "audio/mpeg"
	Duration    float64 // seconds
	Converted   bool    // false if Path is the original bounce
	tmpDir      string
}

// Cleanup removes the converted file and its temp dir. It never touches an
// original bounce. Call it once the file has been uploaded.
func (r Result) Cleanup() error {
	if r.tmpDir == "" {
		return nil
	}
	return os.RemoveAll(r.tmpDir)
}

// maxDrift is how far the output's duration may differ from the source's.
// AAC adds a little encoder delay; anything more means a truncated file.
const maxDrift = 0.5

// Convert prepares src for upload. On error, nothing is left behind.
func (c *Converter) Convert(ctx context.Context, src string) (Result, error) {
	srcDur, err := c.Duration(src)
	if err != nil {
		return Result{}, fmt.Errorf("convert %s: %w", filepath.Base(src), err)
	}

	switch ext := strings.ToLower(filepath.Ext(src)); ext {
	case ".m4a":
		return Result{Path: src, ContentType: "audio/mp4", Duration: srcDur}, nil
	case ".mp3":
		return Result{Path: src, ContentType: "audio/mpeg", Duration: srcDur}, nil
	case ".wav", ".aif", ".aiff", ".caf":
	default:
		return Result{}, fmt.Errorf("convert %s: unsupported type %q", filepath.Base(src), ext)
	}

	if err := os.MkdirAll(c.Dir, 0o755); err != nil {
		return Result{}, err
	}
	tmp, err := os.MkdirTemp(c.Dir, "convert-*")
	if err != nil {
		return Result{}, err
	}
	res := Result{
		// Generic name: the temp dir is local, but nothing downstream
		// should need the song name from this path.
		Path:        filepath.Join(tmp, "bounce.m4a"),
		ContentType: "audio/mp4",
		Converted:   true,
		tmpDir:      tmp,
	}
	fail := func(err error) (Result, error) {
		res.Cleanup()
		return Result{}, fmt.Errorf("convert %s: %w", filepath.Base(src), err)
	}

	timeout := c.Timeout
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	run := c.run
	if run == nil {
		run = runAfconvert
	}
	if out, err := run(ctx, "-f", "m4af", "-d", "aac@48000", "-b", "256000", src, res.Path); err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
		return fail(fmt.Errorf("afconvert: %w", err))
	}

	outDur, err := c.Duration(res.Path)
	if err != nil {
		return fail(fmt.Errorf("checking output: %w", err))
	}
	if math.Abs(outDur-srcDur) > maxDrift {
		return fail(fmt.Errorf("output is %.2fs, source is %.2fs", outDur, srcDur))
	}
	res.Duration = srcDur
	return res, nil
}

func runAfconvert(ctx context.Context, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, afconvertPath, args...).CombinedOutput()
	if ctx.Err() != nil {
		return out, errors.Join(err, ctx.Err())
	}
	return out, err
}
