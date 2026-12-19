package watch

import (
	"bufio"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestHasOtherWriter(t *testing.T) {
	const self = 100
	tests := []struct {
		name string
		out  string
		want bool
	}{
		{"nothing open", "", false},
		{"other reader", "p200\nf3\nar\n", false},
		{"other writer", "p200\nf3\naw\n", true},
		{"other read-write", "p200\nf3\nau\n", true},
		{"self writer", "p100\nf3\naw\n", false},
		{"unknown mode", "p200\nf3\na \n", false},
		{"self writes, other reads", "p100\nf3\naw\np200\nf5\nar\n", false},
		{"reader then writer fd", "p200\nf3\nar\nf4\naw\n", true},
		{"self then other writer", "p100\nf3\naw\np200\nf9\naw\n", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasOtherWriter([]byte(tt.out), self); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func requireTool(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Skipf("%s not available", path)
	}
}

// holdOpen starts a child shell that opens path with the given redirection
// (">>" to write, "<" to read) and keeps it open until the test ends.
func holdOpen(t *testing.T, redirect, path string) {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", `exec 3`+redirect+`"$1"; echo open; exec sleep 60`, "sh", path)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if line, _ := bufio.NewReader(stdout).ReadString('\n'); line != "open\n" {
		t.Fatalf("child didn't open file: %q", line)
	}
}

func TestOpenForWritingWithRealLsof(t *testing.T) {
	requireTool(t, lsofPath)
	path := filepath.Join(t.TempDir(), "Song.wav")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	check := func(want bool) {
		t.Helper()
		got, err := OpenForWriting(path)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("OpenForWriting = %v, want %v", got, want)
		}
	}

	check(false) // nothing has it open

	// Our own write handle doesn't count.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	check(false)
	f.Close()

	t.Run("other reader", func(t *testing.T) {
		holdOpen(t, "<", path)
		check(false)
	})
	t.Run("other writer", func(t *testing.T) {
		holdOpen(t, ">>", path)
		check(true)
	})
}

func TestOpenForWritingMissingFile(t *testing.T) {
	requireTool(t, lsofPath)
	if _, err := OpenForWriting(filepath.Join(t.TempDir(), "gone.wav")); err == nil {
		t.Fatal("expected an error for a missing file")
	}
}

func TestParseDuration(t *testing.T) {
	tests := []struct {
		out     string
		want    float64
		wantErr bool
	}{
		{"File: x\nestimated duration: 0.716553 sec\naudio bytes: 31600\n", 0.716553, false},
		{"estimated duration: 241.5 sec\n", 241.5, false},
		{"estimated duration: 0.000000 sec\n", 0, true}, // header not finished
		{"File: x\n", 0, true},
	}
	for _, tt := range tests {
		got, err := parseDuration([]byte(tt.out))
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("parseDuration(%q) = %v, %v; want %v, err=%v", tt.out, got, err, tt.want, tt.wantErr)
		}
	}
}

// writeWAV writes a silent 16-bit stereo 44.1 kHz WAV of the given length.
func writeWAV(t *testing.T, path string, seconds float64) {
	t.Helper()
	const rate, channels, bits = 44100, 2, 16
	dataLen := uint32(math.Round(seconds*rate)) * channels * bits / 8
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	le := binary.LittleEndian
	f.WriteString("RIFF")
	binary.Write(f, le, 36+dataLen)
	f.WriteString("WAVEfmt ")
	binary.Write(f, le, uint32(16))
	binary.Write(f, le, uint16(1)) // PCM
	binary.Write(f, le, uint16(channels))
	binary.Write(f, le, uint32(rate))
	binary.Write(f, le, uint32(rate*channels*bits/8))
	binary.Write(f, le, uint16(channels*bits/8))
	binary.Write(f, le, uint16(bits))
	f.WriteString("data")
	binary.Write(f, le, dataLen)
	if _, err := f.Write(make([]byte, dataLen)); err != nil {
		t.Fatal(err)
	}
}

func TestDurationWithRealAfinfo(t *testing.T) {
	requireTool(t, afinfoPath)
	dir := t.TempDir()

	good := filepath.Join(dir, "Song.wav")
	writeWAV(t, good, 2)
	secs, err := Duration(good)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(secs-2) > 0.01 {
		t.Fatalf("duration = %v, want 2", secs)
	}

	junk := filepath.Join(dir, "Junk.wav")
	if err := os.WriteFile(junk, []byte("not audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Duration(junk); err == nil {
		t.Fatal("expected an error for a non-audio file")
	}
}
