package command

import (
	"bytes"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
)

func TestMenuRegionReleasesUncertainRowsAndReceipts(t *testing.T) {
	size := terminalinput.Size{Rows: 12, Columns: 40}
	var b bytes.Buffer
	r := matrixRegion{out: &b, inline: true, color: true, measure: func() (terminalinput.Size, error) { return size, nil }}
	draw := func(body string) string {
		t.Helper()
		b.Reset()
		if err := r.frame(body); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	first := draw("[ChannelTerm] 日本語\n行 e\u0301\n\n")
	if !strings.Contains(first, "\x1b[1;36m") || strings.Contains(first, "\x1b[1A") {
		t.Fatal(first)
	}
	echo := matrixEcho{&r}
	for range 10 {
		for _, s := range []string{"ChannelTerm> ", "r", "\r\n"} {
			if _, err := echo.Write([]byte(s)); err != nil {
				t.Fatal(err)
			}
		}
		if got := draw("row\nrow\n\n"); strings.Count(got, "\x1b[1A") != 4 {
			t.Fatal(got)
		}
	}
	if got := draw("small\n"); strings.Count(got, "\x1b[2K") != 3 {
		t.Fatal(got)
	}
	size.Columns = 80
	if got := draw("resize\n"); strings.Contains(got, "\x1b[1A") {
		t.Fatal(got)
	}
	draw(strings.Repeat("界", 42) + "\n")
	if got := draw("new\n"); strings.Count(got, "\x1b[1A") != 2 {
		t.Fatal(got)
	}
	for _, old := range []string{strings.Repeat("line\n", 12), "unexpected\x1b[H\n"} {
		draw(old)
		if got := draw("new\n"); strings.Contains(got, "\x1b[1A") {
			t.Fatal(got)
		}
	}
	if _, err := r.Write([]byte("saved\n")); err != nil {
		t.Fatal(err)
	}
	if got := draw("new\n"); strings.Contains(got, "\x1b[1A") {
		t.Fatal(got)
	}
	r.inline = false
	r.owned = false
	r.color = false
	if got := draw("[ChannelTerm] plain\n"); strings.Contains(got, "\x1b") {
		t.Fatal(got)
	}
}
