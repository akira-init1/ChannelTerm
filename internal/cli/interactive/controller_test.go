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
		for _, tc := range []struct {
			line   string
			kind   ActionKind
			number byte
		}{
			{"1", ActionLocalPage, 1}, {"6", ActionLocalPage, 6}, {"10", ActionUnknownEscape, 0}, {"t", ActionTakeControl, 0}, {"r", ActionRefresh, 0}, {"3", ActionFileTransfer, 0}, {"09", ActionUnknownEscape, 0}, {"s", ActionUnknownEscape, 0}, {"?", ActionHelp, 0}, {"q", ActionQuit, 0}, {"]", ActionRemote, 0},
		} {
			c := NewController(prefix)
			a := c.Process([]byte{'a', prefix})
			if len(a) != 2 || !bytes.Equal(a[0].Data, []byte("a")) || a[1].Kind != ActionEscapePending {
				t.Fatal(a)
			}
			for _, a := range c.Process([]byte(tc.line)) {
				if a.Kind != ActionMenuEcho {
					t.Fatal(tc, a)
				}
			}
			a = c.Process([]byte("\rtail"))
			last := a[len(a)-1]
			if last.Kind != tc.kind || last.Command != tc.number || c.MenuOpen() != (tc.kind != ActionRemote) {
				t.Fatal(tc, a)
			}
			if tc.kind == ActionRemote && !bytes.Equal(last.Data, []byte{prefix}) {
				t.Fatal(a)
			}
		}
	}
}
func TestMenuCancelAndEditStayLocal(t *testing.T) {
	c := NewController(0)
	c.Process([]byte("\x1d10"))
	c.Process([]byte("\x7f"))
	a := c.Process([]byte("\r"))
	if a[len(a)-1].Command != 1 {
		t.Fatal(a)
	}
	c.Process([]byte("1"))
	a = c.Process([]byte("\x1btail"))
	if !c.MenuOpen() || len(a) != 1 || a[0].Kind != ActionMenuEcho {
		t.Fatal(a)
	}
	a = c.Process([]byte("\x1btail"))
	if c.MenuOpen() || len(a) != 1 || a[0].Kind != ActionCancelEscape {
		t.Fatal(a)
	}
	a = c.Process([]byte("next"))
	if string(a[0].Data) != "next" {
		t.Fatal(a)
	}
}
