package convert

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bouncebox/internal/watch"
)

// fakeDurations returns a fixed length for every file, or per path.
func fakeDurations(def float64, per map[string]float64) func(string) (float64, error) {
	return func(path string) (float64, error) {
		if d, ok := per[path]; ok {
			if d < 0 {
				return 0, errors.New("unreadable")
			}
			return d, nil
		}
		return def, nil
	}
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// entries lists what's left in dir (temp dirs that weren't cleaned up).
func entries(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return names
}

func TestPassThroughCompressed(t *testing.T) {
	src := t.TempDir()
	for name, ct := range map[string]string{"Song.mp3": "audio/mpeg", "Song.M4A": "audio/mp4"} {
		p := filepath.Join(src, name)
		touch(t, p)
		c := &Converter{
			Dir:      filepath.Join(t.TempDir(), "work"),
			Duration: fakeDurations(12.5, nil),
			run: func(context.Context, ...string) ([]byte, error) {
				t.Fatal("afconvert should not run for", name)
				return nil, nil
			},
		}
		r, err := c.Convert(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		if r.Path != p || r.ContentType != ct || r.Converted || r.Duration != 12.5 {
			t.Errorf("%s: got %+v", name, r)
		}
		if err := r.Cleanup(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s: Cleanup removed the original bounce", name)
		}
	}
}

func TestConvertCallsAfconvertAndCleansUp(t *testing.T) {
	src := filepath.Join(t.TempDir(), "111 nova kite - PAPER MOON v1.0 12-07-26.wav")
	touch(t, src)
	work := filepath.Join(t.TempDir(), "work")
	var gotArgs []string
	c := &Converter{
		Dir:      work,
		Duration: fakeDurations(100, nil),
		run: func(_ context.Context, args ...string) ([]byte, error) {
			gotArgs = args
			return nil, os.WriteFile(args[len(args)-1], []byte("aac"), 0o644)
		},
	}
	r, err := c.Convert(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	want := "-f m4af -d aac@48000 -b 256000 " + src + " " + r.Path
	if strings.Join(gotArgs, " ") != want {
		t.Errorf("args = %q\nwant   %q", gotArgs, want)
	}
	if !r.Converted || r.ContentType != "audio/mp4" || r.Duration != 100 || filepath.Base(r.Path) != "bounce.m4a" {
		t.Errorf("got %+v", r)
	}
	if err := r.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if left := entries(t, work); len(left) != 0 {
		t.Errorf("left behind after Cleanup: %v", left)
	}
	if _, err := os.Stat(src); err != nil {
		t.Error("Cleanup removed the original bounce")
	}
}

func TestConvertFailuresLeaveNothing(t *testing.T) {
	src := filepath.Join(t.TempDir(), "Song.wav")
	touch(t, src)
	writeOut := func(_ context.Context, args ...string) ([]byte, error) {
		return nil, os.WriteFile(args[len(args)-1], []byte("aac"), 0o644)
	}
	cases := map[string]struct {
		run      func(context.Context, ...string) ([]byte, error)
		duration func(string) (float64, error)
		errHas   string
	}{
		"afconvert fails": {
			run: func(_ context.Context, args ...string) ([]byte, error) {
				os.WriteFile(args[len(args)-1], []byte("partial"), 0o644)
				return []byte("No space left on device"), errors.New("exit status 1")
			},
			duration: fakeDurations(100, nil),
			errHas:   "No space left on device",
		},
		"output unreadable": {
			run: writeOut,
			duration: func(p string) (float64, error) {
				if p == src {
					return 100, nil
				}
				return 0, errors.New("afinfo: no duration")
			},
			errHas: "checking output",
		},
		"output truncated": {
			run: writeOut,
			duration: func(p string) (float64, error) {
				if p == src {
					return 100, nil
				}
				return 60, nil
			},
			errHas: "output is 60.00s, source is 100.00s",
		},
		"source unreadable": {
			run:      writeOut,
			duration: fakeDurations(0, map[string]float64{src: -1}),
			errHas:   "unreadable",
		},
	}
	for name, tc := range cases {
		work := filepath.Join(t.TempDir(), "work")
		c := &Converter{Dir: work, Duration: tc.duration, run: tc.run}
		_, err := c.Convert(context.Background(), src)
		if err == nil || !strings.Contains(err.Error(), tc.errHas) {
			t.Errorf("%s: err = %v, want it to contain %q", name, err, tc.errHas)
		}
		if left := entries(t, work); len(left) != 0 {
			t.Errorf("%s: left behind: %v", name, left)
		}
	}
}

func TestUnsupportedType(t *testing.T) {
	src := filepath.Join(t.TempDir(), "notes.txt")
	touch(t, src)
	c := &Converter{Dir: t.TempDir(), Duration: fakeDurations(1, nil)}
	if _, err := c.Convert(context.Background(), src); err == nil {
		t.Fatal("want error for .txt")
	}
}

// writeWAV writes a 16-bit stereo 44.1 kHz sine wave.
func writeWAV(t *testing.T, path string, seconds float64) {
	t.Helper()
	const rate, channels, bits = 44100, 2, 16
	frames := int(seconds * rate)
	dataLen := frames * channels * bits / 8
	buf := make([]byte, 0, 44+dataLen)
	le := binary.LittleEndian
	buf = append(buf, "RIFF"...)
	buf = le.AppendUint32(buf, uint32(36+dataLen))
	buf = append(buf, "WAVEfmt "...)
	buf = le.AppendUint32(buf, 16)
	buf = le.AppendUint16(buf, 1) // PCM
	buf = le.AppendUint16(buf, channels)
	buf = le.AppendUint32(buf, rate)
	buf = le.AppendUint32(buf, rate*channels*bits/8)
	buf = le.AppendUint16(buf, channels*bits/8)
	buf = le.AppendUint16(buf, bits)
	buf = append(buf, "data"...)
	buf = le.AppendUint32(buf, uint32(dataLen))
	for i := 0; i < frames; i++ {
		s := int16(8000 * math.Sin(2*math.Pi*440*float64(i)/rate))
		buf = le.AppendUint16(buf, uint16(s))
		buf = le.AppendUint16(buf, uint16(s))
	}
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestConvertWithRealAfconvert(t *testing.T) {
	for _, tool := range []string{afconvertPath, "/usr/bin/afinfo"} {
		if _, err := os.Stat(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}
	src := filepath.Join(t.TempDir(), "111 nova kite - u never call ;( - no vox - v1.3 12-07-26.wav")
	writeWAV(t, src, 3)
	work := filepath.Join(t.TempDir(), "work")
	c := &Converter{Dir: work, Duration: watch.Duration}
	r, err := c.Convert(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Cleanup()
	if math.Abs(r.Duration-3) > 0.01 {
		t.Errorf("duration = %v, want 3", r.Duration)
	}
	srcInfo, _ := os.Stat(src)
	outInfo, err := os.Stat(r.Path)
	if err != nil {
		t.Fatal(err)
	}
	if outInfo.Size() == 0 || outInfo.Size() >= srcInfo.Size() {
		t.Errorf("m4a is %d bytes, WAV is %d", outInfo.Size(), srcInfo.Size())
	}
	if err := r.Cleanup(); err != nil {
		t.Fatal(err)
	}
	if left := entries(t, work); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
