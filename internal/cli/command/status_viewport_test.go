package command

import (
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestStatusViewportPromptAfterBrokenUTF8(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("CLICOLOR_FORCE", "1")
	const prompt = "root@ATK-IMX6U:~#"
	for _, tc := range []struct{ name, prefix, visible string }{
		{"plain", "", ""},
		{"valid", "中", "中"},
		{"short", "\xc2", "�"},
		{"partial", "\xe4\xb8", "�"},
		{"four-byte", "\xf0\x9f\x98", "�"},
		{"followed-by-text", "\xe4\xb8X", "�X"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.prefix + "\x1b[1;31m" + prompt + "\x1b[0m")
			for split := 0; split <= len(data); split++ {
				bar := testStatusBar(io.Discard)
				screen := newTerminalPresentation(io.Discard, bar, bar, attachmentDisplay{highlight: true})
				for _, part := range [][]byte{data[:split], data[split:]} {
					if err := screen.writeTerminal(part); err != nil {
						t.Fatal(err)
					}
				}
				got := strings.TrimRight(bar.device.String(), "\n")
				last := bar.device.CellAt(bar.device.CursorPosition().X-1, 0)
				styled := last != nil && last.Style.Fg != nil
				if err := bar.Close(); err != nil {
					t.Fatal(err)
				}
				if got != tc.visible+prompt || !styled {
					t.Fatalf("split %d: screen %q, prompt colored %t", split, got, styled)
				}
			}
		})
	}
}

func TestStatusViewportPreservesControlPayloads(t *testing.T) {
	v := newStatusViewport(40, 4)
	defer v.close()
	var payload string
	v.RegisterDcsHandler('z', func(_ ansi.Params, data []byte) bool {
		payload = string(data)
		return true
	})
	const opaque = "\xc2X\xe4\xb8"
	// Raw DCS data is opaque, and a standalone 8-bit CSI can set a color.
	data := []byte("\x1bPz" + opaque + "\x1b\\\x9b31mX")
	for i := range data {
		if err := v.writeDevice(data[i : i+1]); err != nil {
			t.Fatal(err)
		}
	}
	if payload != opaque || strings.TrimRight(v.String(), "\n") != "X" || v.CellAt(0, 0).Style.Fg == nil {
		t.Fatalf("DCS payload %x, screen %q", payload, v.String())
	}
}
