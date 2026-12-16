package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/cli/highlight"
	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func TestEncodingPagesAndStableChoices(t *testing.T) {
	names := strings.Fields("UTF-8 ASCII ISO-8859-1 Windows-1252 GBK GB18030 Big5 Shift_JIS EUC-KR Windows-1251 CP437 CP850 " +
		"ISO-8859-2 ISO-8859-3 ISO-8859-4 ISO-8859-5 ISO-8859-6 ISO-8859-7 ISO-8859-8 ISO-8859-9 ISO-8859-10 ISO-8859-13 ISO-8859-14 ISO-8859-15 ISO-8859-16 " +
		"Windows-874 Windows-1250 Windows-1253 Windows-1254 Windows-1255 Windows-1256 Windows-1257 Windows-1258 EUC-JP KOI8-R KOI8-U CP866")
	if len(terminalEncodings) != len(names) {
		t.Fatal("wrong encoding count")
	}
	for i, name := range names {
		item := encodingChoice(strconv.Itoa(i + 1))
		if item == nil || item.name != name || findEncoding(strings.ToLower(name)) != item {
			t.Fatal(i+1, name)
		}
		for _, alias := range strings.Fields(item.aliases) {
			if findEncoding(alias) != item {
				t.Fatal(alias)
			}
		}
		// All selectable encodings must preserve ordinary terminal control bytes.
		c := newTerminalCodec(item)
		raw := []byte("\r\n\x03\x1b[0mhello\x1d")
		wire, err := c.encode(raw)
		if err != nil || !bytes.Equal(wire, raw) {
			t.Fatal(name, wire, err)
		}
		got, err := c.decode(raw, true)
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatal(name, got, err)
		}
	}
	for page, bounds := range [][2]int{{1, 12}, {13, 25}, {26, 37}} {
		v := menuView{info: connectionInfo{reference: "SER-1", encoding: names[bounds[0]-1]}, input: interactive.MenuInput{Page: interactive.MenuEncoding, EncodingPage: page}}
		if encodingPage(v.info.encoding) != page {
			t.Fatal("current page", page)
		}
		for _, size := range [][2]int{{79, 24}, {52, 20}, {46, 12}} {
			view, full := v.render(size[0], size[1])
			if !full || !strings.Contains(view, fmt.Sprintf("%d/3", page+1)) || strings.Count(view, "●") != 1 || strings.Count(view, "\n") >= size[1] {
				t.Fatal(size, view)
			}
			for n := 1; n <= 37; n++ {
				if strings.Contains(view, fmt.Sprintf("[%d]", n)) != (n >= bounds[0] && n <= bounds[1]) {
					t.Fatal(n, view)
				}
			}
			if size[0] == 79 {
				t.Log("\n" + view)
			}
		}
		if view, full := v.render(20, 1); full || strings.Contains(view, "\n") || !strings.Contains(view, "Encoding>") {
			t.Fatal(view)
		}
	}
}

func TestTerminalCodecStreamingAndRejection(t *testing.T) {
	for _, tt := range []struct{ name, plain, encoded string }{
		{"GBK", "ＯＫ", "\xa3\xcf\xa3\xcb"}, {"GB18030", "ＯＫ😀", "\xa3\xcf\xa3\xcb\x949\xfc6"},
		{"Shift_JIS", "Ａ", "\x82\x60"}, {"Windows-1252", "€", "\x80"}, {"ISO-8859-1", "é", "\xe9"},
		{"UTF-8", "\xff\xab", "\xff\xab"},
	} {
		c := newTerminalCodec(findEncoding(tt.name))
		var input, output bytes.Buffer
		for _, b := range []byte(tt.plain) {
			got, err := c.encode([]byte{b})
			if err != nil {
				t.Fatal(tt.name, err)
			}
			input.Write(got)
		}
		for _, b := range []byte(tt.encoded) {
			got, err := c.decode([]byte{b}, false)
			if err != nil {
				t.Fatal(tt.name, err)
			}
			output.Write(got)
		}
		if input.String() != tt.encoded || output.String() != tt.plain {
			t.Fatalf("%s %x %q", tt.name, input.Bytes(), output.String())
		}
	}
	for _, name := range []string{"ASCII", "GBK"} {
		c := newTerminalCodec(findEncoding(name))
		if got, err := c.encode([]byte("cmd 😀\r")); err == nil || len(got) != 0 {
			t.Fatal(name, got, err)
		}
		if got, err := c.encode([]byte("ok")); err != nil || string(got) != "ok" {
			t.Fatal(name, got, err)
		}
	}
}

func TestEncodingMenuLocalAndSaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	var output, remote, decoded bytes.Buffer
	info := connectionInfo{configPath: path, private: true, reference: "SSH-1", target: "root@board:22", name: "lab"}
	display := &connectionDisplay{StatusLine: highlight.NewStatusLine(&output, info.fields()), info: info}
	if err := display.Resize(80, 24); err != nil {
		t.Fatal(err)
	}
	defer display.Close()
	var mu sync.Mutex
	prompts := newPromptTimestampRenderer(func(b []byte) error { _, err := decoded.Write(b); return err }, nil, nil)
	menu := newTerminalMenu(display, &mu, prompts)
	d := &attachInputDispatcher{ctx: context.Background(), menu: menu, writeRemote: func(b []byte) error { _, err := remote.Write(b); return err }, writeLocal: func([]byte) error { return nil }}
	send := func(keys string) {
		t.Helper()
		if !d.dispatch([]byte(keys)) {
			t.Fatal(keys)
		}
	}
	send("\x1de")
	send("\x1b")
	send("[")
	send("C")
	if menu.input.EncodingPage != 1 {
		t.Fatal(menu.input)
	}
	send("\x1bOC\x1b[C")
	if menu.input.EncodingPage != 2 {
		t.Fatal(menu.input)
	}
	send("\x1b[D")
	send("38\r")
	if menu.input.EncodingPage != 1 || menu.notice == "" || menu.info.encoding != "UTF-8" {
		t.Fatal(menu.input)
	}
	send("5\rignored")
	if menu.info.encoding != "GBK" || menu.input.Page != interactive.MenuHome {
		t.Fatal(menu.info)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("encoding persisted before save", err)
	}
	send("\x1b")
	expireMenuEscape(t, d)
	send("Ａ")
	send("😀")
	if remote.String() != "\xa3\xc1" || !strings.Contains(output.String(), " | GBK") {
		t.Fatal(remote.String(), output.String())
	}
	if err := menu.writeTerminal(prompts, []byte("\xa3\xc1\xa3"), false); err != nil {
		t.Fatal(err)
	}
	send("\x1de=cp1251\r")
	if decoded.String() != "Ａ�" {
		t.Fatal(decoded.String())
	}
	send("e=cp936\r")
	send("s")
	send("y")
	if !menu.review.saved || info.withEncoding("").encoding != "GBK" {
		t.Fatal(menu.notice, menu.review)
	}
	other := info
	other.target = "root@other:22"
	if other.withEncoding("").encoding != "UTF-8" {
		t.Fatal("unrelated target inherited encoding")
	}
	send("e=37\r")
	send("e")
	if menu.input.EncodingPage != 2 {
		t.Fatal(menu.input)
	}
	send("\x1d")
	send("s")
	send("\r")
	if info.withEncoding("").encoding != "GBK" {
		t.Fatal("overwrite without confirmation")
	}
	if menu.input.Page != interactive.MenuSave {
		t.Fatal("Enter left the overwrite review")
	}
	send("y")
	if info.withEncoding("").encoding != "CP866" {
		t.Fatal("overwrite failed", menu.notice)
	}
	send("e=1\r")
	send("s")
	send("y")
	if info.withEncoding("").encoding != "UTF-8" || !menu.review.saved {
		t.Fatal("reset failed", menu.notice)
	}

	serial := connectionInfo{configPath: path, reference: "SER-1", target: "COM4", name: "lab", encoding: "GB18030", serial: &config.SerialProfile{Port: "COM4", BaudRate: 115200, DataBits: 8, Parity: "none", StopBits: "1", FlowControl: "none"}}
	review, err := reviewProfile(serial)
	if err != nil || review.exists {
		t.Fatal(review, err)
	}
	if err := review.save(serial); err != nil {
		t.Fatal(err)
	}
	serial.name = "reused"
	if serial.withEncoding("lab").encoding != "GB18030" || info.withEncoding("").encoding != "UTF-8" {
		t.Fatal("alias namespaces or reuse")
	}
	saved, err := config.Load(path)
	if err != nil || saved.Serial.Profiles["lab"] != *serial.serial {
		t.Fatal(saved, err)
	}
}
