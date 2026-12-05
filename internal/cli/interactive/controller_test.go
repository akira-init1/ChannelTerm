package interactive

import (
	"bytes"
	"testing"
)

func TestControllerProcessesTerminalInput(t *testing.T) {
	for _, ordinary := range []string{"echo ok\r", "\x03", "\x1b[A\x1b[B\x1b[C\x1b[D\x1b[H\x1b[F"} {
		c := NewController(0)
		got := c.Process([]byte(ordinary))
		if len(got) != 1 || got[0].Kind != ActionRemote || string(got[0].Data) != ordinary {
			t.Fatal(got)
		}
	}
	for _, prefix := range []byte{DefaultEscapeByte, '~'} {
		for _, test := range []struct {
			key  byte
			kind ActionKind
			open bool
		}{
			{'q', ActionQuit, true}, {'?', ActionHelp, true}, {'f', ActionFileTransfer, false}, {']', ActionRemote, false}, {3, ActionCancelEscape, false}, {27, ActionCancelEscape, false}, {'x', ActionUnknownEscape, true},
		} {
			c := NewController(prefix)
			got := c.Process([]byte{'a', prefix, test.key, 't', 'a', 'i', 'l'})
			if len(got) != 3 || !bytes.Equal(got[0].Data, []byte{'a'}) || got[1].Kind != ActionEscapePending || got[2].Kind != test.kind || c.MenuOpen() != test.open {
				t.Fatalf("key %x: %+v, open=%v", test.key, got, c.MenuOpen())
			}
			if test.key == ']' && !bytes.Equal(got[2].Data, []byte{prefix}) {
				t.Fatal(got)
			}
		}
	}
}

func TestMenuRemainsLocalAcrossReads(t *testing.T) {
	c := NewController(0)
	c.Process([]byte{DefaultEscapeByte})
	for _, key := range []byte("pgvculsi") {
		a := c.Process([]byte{key})
		if len(a) != 1 || a[0].Kind != ActionLocalPage || a[0].Command != key || !c.MenuOpen() {
			t.Fatal(key, a)
		}
	}
	for _, k := range []byte{'?', 'z'} {
		a := c.Process([]byte{k})
		if a[0].Kind == ActionRemote || !c.MenuOpen() {
			t.Fatal(a)
		}
	}
	a := c.Process([]byte{27})
	if a[0].Kind != ActionCancelEscape || c.MenuOpen() {
		t.Fatal(a)
	}
	a = c.Process([]byte("next"))
	if a[0].Kind != ActionRemote || string(a[0].Data) != "next" {
		t.Fatal(a)
	}
}
