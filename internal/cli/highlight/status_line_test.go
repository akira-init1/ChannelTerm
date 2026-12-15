package highlight

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestStatusLineKeepsScrollRegionAndRestoresConsole(t *testing.T) {
	var out bytes.Buffer
	bar := NewStatusLine(&out, "SSH-1 | test@board:22")
	if err := bar.Resize(30, 8); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "\x1b[1;7r\x1b[8;1H") || !strings.Contains(out.String(), "SSH-1 | test@board:22") {
		t.Fatalf("initial display %q", out.String())
	}
	out.Reset()
	data := strings.Repeat("scroll\r\n", 50)
	if _, err := io.WriteString(bar, data); err != nil || out.String() != data {
		t.Fatalf("ordinary output %q, %v", out.String(), err)
	}
	out.Reset()
	if err := bar.Resize(15, 10); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "\x1b[2K\x1b[J\x1b[A\x1b7\x1b[1;9r\x1b[10;1H") {
		t.Fatalf("resize %q", out.String())
	}
	out.Reset()
	if err := bar.Resize(15, 6); err != nil || !strings.HasPrefix(out.String(), "\x1b7\x1b[r\x1b8\x1bD\x1b[2K\x1b[J\x1b[A") {
		t.Fatalf("shrink did not make room for the active prompt: %q, %v", out.String(), err)
	}
	out.Reset()
	for range 2 {
		if err := bar.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if out.String() != "\x1b7\x1b[r\x1b[6;1H\x1b[2K\x1b8" {
		t.Fatalf("restore %q", out.String())
	}
	if err := bar.Resize(30, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := bar.Write([]byte("late")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("late write: %v", err)
	}
}

func TestStatusLineUpdatesWithoutMovingPrompt(t *testing.T) {
	var out bytes.Buffer
	bar := NewStatusLine(&out, "SSH-1")
	defer bar.Close()
	if err := bar.Resize(60, 8); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if _, err := io.WriteString(bar, "\x1b[3"); err != nil {
		t.Fatal(err)
	}
	if err := bar.SetText("SSH-1 | imx6ull"); err != nil {
		t.Fatal(err)
	}
	if out.String() != "\x1b[3" {
		t.Fatalf("fragment interrupted: %q", out.String())
	}
	if _, err := io.WriteString(bar, "1m"); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "SSH-1 | imx6ull") || strings.Contains(got, "\x1b[r") || strings.Contains(got, "\x1bD") {
		t.Fatalf("update: %q", got)
	}
}

func TestStatusLineRepaintsAtSafeBoundaries(t *testing.T) {
	var out bytes.Buffer
	bar := NewStatusLine(&out, "SER-1")
	if err := bar.Resize(24, 10); err != nil {
		t.Fatal(err)
	}
	defer bar.Close()
	for _, parts := range [][2]string{
		{"\x1b[2", "J"}, {"\x1b]0;title", "\x07"}, {"\xe4\xb8", "\xad"}, {"\x1b[?1049", "h"}, {"\x1b[?1049", "l"},
	} {
		out.Reset()
		if _, err := io.WriteString(bar, parts[0]); err != nil {
			t.Fatal(err)
		}
		if err := bar.Resize(24, 10); err != nil {
			t.Fatal(err)
		}
		if out.String() != parts[0] {
			t.Fatalf("resize interrupted %q", out.String())
		}
		if _, err := io.WriteString(bar, parts[1]); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(out.String(), parts[0]+parts[1]) || !strings.Contains(out.String(), "SER-1") {
			t.Fatalf("incomplete redraw %q", out.String())
		}
	}
	for _, control := range []string{"\x1b[2J", "\x1b[?1049h", "\x1b[?1049l", "\x1bc"} {
		out.Reset()
		if _, err := io.WriteString(bar, control); err != nil || !strings.Contains(out.String(), "SER-1") {
			t.Fatalf("redraw %q, %v", out.String(), err)
		}
	}
	out.Reset()
	if _, err := io.WriteString(bar, shellSizeProbe); err != nil || !strings.Contains(out.String(), "\x1b[r\x1b[1;9r") || !strings.Contains(out.String(), "\x1b[9d\x1b[6n") || strings.Count(out.String(), "\x1b7") != 1 {
		t.Fatalf("probe %q, %v", out.String(), err)
	}
	out.Reset()
	if _, err := io.WriteString(bar, "\x1b[2;7r\x1b[10;2Hhi\x1b[2;10r"); err != nil || out.String() != "\x1b[2;7r\x1b[10;2H\x1b[9dhi\x1b[2;10r\x1b[2;9r" {
		t.Fatalf("absolute position %q, %v", out.String(), err)
	}
}

func TestStatusLineTinyWindowAndUntrustedText(t *testing.T) {
	var out bytes.Buffer
	bar := NewStatusLine(&out, "A\n\x1b\u754CBC")
	for _, size := range [][2]uint16{{80, 2}, {1, 8}} {
		if err := bar.Resize(size[0], size[1]); err != nil || out.Len() != 0 {
			t.Fatalf("tiny window %q, %v", out.String(), err)
		}
	}
	if err := bar.Resize(6, 3); err != nil || !strings.Contains(out.String(), "\x1b[7mA??\u754C\x1b[0m") {
		t.Fatalf("clipped text %q, %v", out.String(), err)
	}
	out.Reset()
	if err := bar.Resize(80, 2); err != nil || !strings.Contains(out.String(), "\x1b[r") {
		t.Fatalf("unreserve %q, %v", out.String(), err)
	}
	if err := bar.Close(); err != nil {
		t.Fatal(err)
	}
}
