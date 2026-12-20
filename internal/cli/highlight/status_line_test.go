package highlight

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"
)

func TestStatusLineKeepsScrollRegionAndRestoresConsole(t *testing.T) {
	var out bytes.Buffer
	bar := NewStatusLine(&out, StatusFields{Reference: "SSH-1", Target: "test@board:22"})
	if err := bar.Resize(30, 8); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "\x1b[1;6r\x1b[7;1H\x1b[0m\x1b[2K\x1b[8;1H") || !strings.Contains(out.String(), "test@board:22") {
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
	if !strings.Contains(out.String(), "\x1b[2K\x1b[J\x1bD\x1b[A\x1b[A\x1b7\x1b[1;8r\x1b[9;1H") {
		t.Fatalf("resize %q", out.String())
	}
	out.Reset()
	if err := bar.Resize(15, 6); err != nil || !strings.HasPrefix(out.String(), "\x1b7\x1b[r\x1b8\x1bD\x1b[2K\x1b[J\x1bD\x1b[A\x1b[A") {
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
	bar := NewStatusLine(&out, StatusFields{Reference: "SSH-1"})
	defer bar.Close()
	if err := bar.Resize(60, 8); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if _, err := io.WriteString(bar, "\x1b[3"); err != nil {
		t.Fatal(err)
	}
	if err := bar.SetFields(StatusFields{Reference: "SSH-1", Label: "imx6ull"}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "\x1b[3" {
		t.Fatalf("fragment interrupted: %q", out.String())
	}
	if _, err := io.WriteString(bar, "1m"); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, " imx6ull ") || strings.Contains(got, "\x1b[r") || strings.Contains(got, "\x1bD") {
		t.Fatalf("update: %q", got)
	}
}

func TestStatusLineRepaintsAtSafeBoundaries(t *testing.T) {
	var out bytes.Buffer
	bar := NewStatusLine(&out, StatusFields{Reference: "SER-1"})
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
	const shellSizeProbe = "\x1b7\x1b[r\x1b[999;999H\x1b[6n\x1b8"
	if _, err := io.WriteString(bar, shellSizeProbe); err != nil || !strings.Contains(out.String(), "\x1b[r\x1b[1;8r") || !strings.Contains(out.String(), "\x1b[8d\x1b[6n") || strings.Count(out.String(), "\x1b7") != 1 {
		t.Fatalf("probe %q, %v", out.String(), err)
	}
	out.Reset()
	if _, err := io.WriteString(bar, "\x1b[2;7r\x1b[9;2Hhi\x1b[2;10r"); err != nil || out.String() != "\x1b[2;7r\x1b[9;2H\x1b[8dhi\x1b[2;10r\x1b[2;8r" {
		t.Fatalf("absolute position %q, %v", out.String(), err)
	}
}

func TestStatusLineTinyWindowAndUntrustedText(t *testing.T) {
	var out bytes.Buffer
	bar := NewStatusLine(&out, StatusFields{Reference: "A\n\x1b\u754CBC"})
	for _, size := range [][2]uint16{{80, 2}, {1, 8}} {
		if err := bar.Resize(size[0], size[1]); err != nil || out.Len() != 0 {
			t.Fatalf("tiny window %q, %v", out.String(), err)
		}
	}
	if err := bar.Resize(6, 3); err != nil || !strings.Contains(out.String(), "mA??\u754C\x1b[0m") {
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

func TestStatusLineLayout(t *testing.T) {
	for _, tt := range []struct {
		name   string
		fields StatusFields
		cols   int
		want   string
		menu   bool
	}{
		{"named", StatusFields{Label: "imx6ull", Reference: "SSH-1", Target: "root@board:22"}, 90, " imx6ull  SSH-1 | root@board:22", true},
		{"no label", StatusFields{Reference: "SSH-1", Target: "root@board:22"}, 90, " SSH-1  root@board:22", true},
		{"narrow", StatusFields{Reference: "SSH-1", Target: "root@192.168.123.170:22"}, 32, " SSH-1  root@192.168.123.170:22", false},
		{"no partial port", StatusFields{Reference: "SSH-1", Target: "root@192.168.123.170:22"}, 31, " SSH-1 ", false},
		{"private first", StatusFields{Label: "lab", Reference: "SSH-1", Target: "root@board:22", Private: true}, 16, " SSH-1  private", false},
		{"serial", StatusFields{Label: "ＤＥＶ", Reference: "SER-2", Target: "COM8 | 115200", Private: true}, 80, " ＤＥＶ  SER-2 | COM8 | 115200 | private", true},
		{"long label", StatusFields{Label: strings.Repeat("Ｗ", 60), Reference: "SER-2", Target: "COM8"}, 22, " SER-2  COM8", false},
		{"untrusted", StatusFields{Label: "bad\x1b[2J", Reference: "SER-1", Target: "A\nB"}, 24, " SER-1  A?B", false},
		{"duplicate", StatusFields{Label: "SSH-1", Reference: "SSH-1", Target: "board"}, 23, " SSH-1  board", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var buf strings.Builder
			tt.fields.render(&buf, tt.cols-1)
			got := buf.String()
			if !strings.Contains(got, "48;2;30;43;56") || !strings.Contains(got, "48;2;143;200;247") {
				t.Fatalf("missing background or badge: %q", got)
			}
			text, hint, found := strings.Cut(got, fmt.Sprintf("\x1b[%dG", tt.cols-len("Ctrl+] Menu")))
			if found != tt.menu || found && !strings.HasSuffix(hint, "Ctrl+] Menu") {
				t.Fatalf("menu position: %q", got)
			}
			if plain := regexp.MustCompile("\x1b\\[[0-9;]*[mK]").ReplaceAllString(text, ""); plain != tt.want {
				t.Fatalf("left side = %q, want %q", plain, tt.want)
			}
		})
	}
}

func TestContentRows(t *testing.T) {
	for _, tt := range [][3]uint16{{1, 24, 24}, {80, 2, 2}, {80, 3, 2}, {80, 4, 2}, {80, 24, 22}} {
		if got := ContentRows(tt[0], tt[1]); got != tt[2] {
			t.Errorf("ContentRows(%d,%d) = %d, want %d", tt[0], tt[1], got, tt[2])
		}
	}
}
