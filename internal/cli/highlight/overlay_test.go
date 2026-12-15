package highlight

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestOverlayRestoresOutputAndLabel(t *testing.T) {
	var out bytes.Buffer
	line := NewStatusLine(&out, StatusFields{Reference: "SSH-1", Target: "user@host:22"})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(line.Resize(80, 24))
	render := func(cols, rows int) string { return fmt.Sprintf("menu %d %d", cols, rows) }
	_, err := line.Write([]byte("prompt\x1b["))
	must(err)
	must(line.Overlay(render))
	if strings.Contains(out.String(), "menu ") {
		t.Fatal("split remote escape sequence")
	}
	_, err = line.Write([]byte("0mdeferred"))
	must(err)
	must(line.SetLabel("board"))
	must(line.SetTarget("user@127.0.0.1:22"))
	must(line.Resize(100, 30))
	if strings.Contains(out.String(), "deferred") || !strings.Contains(out.String(), "menu 99 30") {
		t.Fatal(out.String())
	}
	must(line.Overlay(nil))
	s := out.String()
	if strings.Count(s, "\x1b[?1049h") != 1 || strings.Count(s, "\x1b[?1049l") != 1 || !strings.HasSuffix(s, "deferred") || !strings.Contains(s, " board ") || !strings.Contains(s, "user@127.0.0.1:22") {
		t.Fatal(s)
	}
	must(line.Overlay(render))
	must(line.Close())
	must(line.Close())
	if strings.Count(out.String(), "\x1b[?1049l") != 2 {
		t.Fatal("missing screen restoration")
	}
}

func TestOverlayDoesNotClearRemoteAlternateScreen(t *testing.T) {
	var out bytes.Buffer
	line := NewStatusLine(&out, StatusFields{Reference: "SER-1"})
	if err := line.Resize(80, 24); err != nil {
		t.Fatal(err)
	}
	if _, err := line.Write([]byte("\x1b[?1049h")); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := line.Overlay(func(cols, rows int) string { return fmt.Sprintf("menu %d", rows) }); err != nil {
		t.Fatal(err)
	}
	if _, err := line.Write(make([]byte, (1<<20)+1)); err != nil {
		t.Fatal(err)
	}
	if err := line.Overlay(nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "?1049") || !strings.Contains(out.String(), "menu 1") || !strings.Contains(out.String(), "Output skipped") {
		t.Fatal(out.String())
	}
}
