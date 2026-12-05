package command

import (
	"bytes"
	"strings"
	"testing"
)

func TestViewChangeFlushesPartialCharacterAndBlocksHexInput(t *testing.T) {
	var output bytes.Buffer
	p := newTerminalPresentation(&output, &output, nil, attachmentDisplay{})
	if err := p.setDisplay("e", "gbk"); err != nil {
		t.Fatal(err)
	}
	if err := p.writeTerminal([]byte{0xc4}); err != nil {
		t.Fatal(err)
	}
	if b, err := p.codec.input([]byte{0xe4}); err != nil || len(b) != 0 {
		t.Fatal(b, err)
	}
	if err := p.setDisplay("v", "binary"); err == nil || p.codec.hex || len(p.codec.inputTail) != 1 {
		t.Fatal("invalid setting changed the decoder")
	}
	if err := p.setDisplay("v", "hex"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "�") || !strings.Contains(output.String(), "Incomplete local input") {
		t.Fatal(output.String())
	}
	if b, err := p.codec.input([]byte("x")); err == nil || len(b) != 0 {
		t.Fatal(b, err)
	}
	if err := p.writeTerminal([]byte{0xc4, 0xe3}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "c4 e3") {
		t.Fatal(output.String())
	}
	if err := p.setDisplay("v", "text"); err != nil {
		t.Fatal(err)
	}
	if b, err := p.codec.input([]byte("你")); err != nil || !bytes.Equal(b, []byte{0xc4, 0xe3}) {
		t.Fatal(b, err)
	}
}

func TestFooterToggleRetainsRemoteControlSafety(t *testing.T) {
	var out bytes.Buffer
	bar := testStatusBar(&out)
	if err := bar.setEnabled(false); err != nil {
		t.Fatal(err)
	}
	if _, err := bar.Write([]byte("long unstyled line\r\n")); err != nil {
		t.Fatal(err)
	}
	if err := bar.setEnabled(true); err != nil || !bar.enabled() {
		t.Fatal(err)
	}
	if err := bar.setEnabled(false); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	for _, s := range []string{"\x1b[", "?1049h", "hello"} {
		if _, err := bar.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if out.String() != "\x1b[?1049hhello" {
		t.Fatal(out.String())
	}
	if err := bar.setEnabled(true); err == nil || bar.enabled() {
		t.Fatal("reserved row inside alternate screen")
	}
}
