package watch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Absolute paths: launchd's PATH is only /usr/bin:/bin:/usr/sbin:/sbin.
const (
	lsofPath   = "/usr/sbin/lsof"
	afinfoPath = "/usr/bin/afinfo"
)

const toolTimeout = 15 * time.Second

// OpenForWriting reports whether a process other than this one has path open
// with access mode w or u. Read-only opens don't count: Logic can keep a
// finished bounce open read-only (e.g. "Add to Project Audio Files").
func OpenForWriting(path string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), toolTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, lsofPath, "-w", "-F", "pa", "--", path).Output()
	if err != nil {
		// lsof exits 1 with no output both when nothing has the file open
		// and when the file doesn't exist; stat to tell them apart.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && len(out) == 0 {
			if _, statErr := os.Stat(path); statErr != nil {
				return false, statErr
			}
			return false, nil
		}
		return false, fmt.Errorf("lsof %s: %w", path, err)
	}
	return hasOtherWriter(out, os.Getpid()), nil
}

// hasOtherWriter parses `lsof -F pa` output: a "p<pid>" line starts each
// process, followed by "f<fd>" and "a<mode>" lines for each open descriptor.
func hasOtherWriter(out []byte, self int) bool {
	pid := 0
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
		case 'a':
			mode := strings.TrimSpace(line[1:])
			if pid != self && (mode == "w" || mode == "u") {
				return true
			}
		}
	}
	return false
}

var durationRE = regexp.MustCompile(`(?m)^estimated duration: ([0-9.]+) sec`)

// Duration returns the length in seconds that afinfo reads from the file.
// A file whose header isn't finished reads as an error or as 0 seconds.
func Duration(path string) (float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), toolTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, afinfoPath, path).Output()
	if err != nil {
		return 0, fmt.Errorf("afinfo: %w", err)
	}
	return parseDuration(out)
}

func parseDuration(out []byte) (float64, error) {
	m := durationRE.FindSubmatch(out)
	if m == nil {
		return 0, errors.New("afinfo: no duration in output")
	}
	secs, err := strconv.ParseFloat(string(m[1]), 64)
	if err != nil {
		return 0, fmt.Errorf("afinfo: %w", err)
	}
	if secs <= 0 {
		return 0, errors.New("afinfo: duration is 0")
	}
	return secs, nil
}
