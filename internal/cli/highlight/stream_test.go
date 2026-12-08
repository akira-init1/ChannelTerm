package highlight

import (
	"bytes"
	"io"
	"math/rand"
	"regexp"
	"strings"
	"testing"
)

const ethernetRecord = "    link/ether aa:6d:56:8a:5a:42 brd ff:ff:ff:ff:ff:ff\n"

func TestStreamReleaseAtEveryByte(t *testing.T) {
	plain := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	for split := 0; split <= len(ethernetRecord); split++ {
		var out bytes.Buffer
		r := New(&out)
		r.Write([]byte(ethernetRecord[:split]))
		for range 3 {
			if err := r.ReleasePending(); err != nil {
				t.Fatal(err)
			}
		}
		r.Write([]byte(ethernetRecord[split:]))
		if got := plain.ReplaceAllString(out.String(), ""); got != ethernetRecord {
			t.Fatalf("split %d: changed text %q", split, got)
		}
		for _, mac := range []string{"aa:6d:56:8a:5a:42", "ff:ff:ff:ff:ff:ff"} {
			start := strings.Index(ethernetRecord, mac)
			if split > start && split < start+len(mac) {
				continue
			}
			if !strings.Contains(out.String(), string(defaultTheme.style(tokenAddress))+mac+string(styleReset)) {
				t.Errorf("split %d: missing intact %s", split, mac)
			}
		}
	}
}

func TestStreamChunkInvariant(t *testing.T) {
	const record = ethernetRecord + "[    0.000000] Booting Linux on 核心 0x0\r\n"
	var whole bytes.Buffer
	New(&whole).Write([]byte(record))
	for seed := 0; seed < len(record); seed++ {
		var out bytes.Buffer
		r := New(&out)
		r.Write([]byte(record[:seed]))
		var pair bytes.Buffer
		two := New(&pair)
		two.Write([]byte(record[:seed]))
		two.Write([]byte(record[seed:]))
		if pair.String() != whole.String() {
			t.Fatalf("two chunks at %d changed the rendered record", seed)
		}
		random := rand.New(rand.NewSource(int64(seed)))
		for pos := seed; pos < len(record); {
			size := 1
			if seed != 0 {
				size += random.Intn(9)
			}
			end := min(pos+size, len(record))
			r.Write([]byte(record[pos:end]))
			pos = end
		}
		if out.String() != whole.String() {
			t.Fatalf("split %d: got %q want %q", seed, out.String(), whole.String())
		}
	}
}

func BenchmarkHighlightStream(b *testing.B) {
	for _, tc := range []struct {
		name, input string
		size        int
	}{
		{"record", ethernetRecord, 4096},
		{"byte", ethernetRecord, 1},
		{"burst", strings.Repeat(ethernetRecord, 64), 4096},
		{"prompt", "root@ATK-IMX6U:~# ", 1},
		{"long", strings.Repeat("x", 4096) + "\n", 1},
	} {
		b.Run(tc.name, func(b *testing.B) {
			r := New(io.Discard)
			data := []byte(tc.input)
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				for offset := 0; offset < len(data); offset += tc.size {
					if _, err := r.Write(data[offset:min(offset+tc.size, len(data))]); err != nil {
						b.Fatal(err)
					}
				}
				if err := r.Flush(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestStreamNativeControlsAtEverySplit(t *testing.T) {
	for _, raw := range []string{
		"plain \x1b[38;2;1;2;3mERROR\n123\x1b[0m end\n",
		"\x1b]0;title\nERROR 192.0.2.1\x1b\\\n",
		"\x1bPdata\nERROR 0x42\x1b\\\n",
		"\x1b[?1049h\x1b[2J\x1b[HERROR\n\b\r123\x1b[?1049l\n",
		"\x1b[" + strings.Repeat("0;", 100) + "31m\nERROR\n\x1b[0m\n",
		"\x1b[12\n34HERROR\n",
		"\x1b[?25l\x1b[H\x1b[0mTasks: 29\n123 ERROR\n\x1b[?25h\n",
		"progress 20%\rprogress 30%\b \b\n",
	} {
		for split := 0; split <= len(raw); split++ {
			var out bytes.Buffer
			r := New(&out)
			r.Write([]byte(raw[:split]))
			// Remote protocols own every byte from ESC until a safe boundary.
			if strings.Contains(raw[:split], "\x1b") {
				r.ReleasePending()
			}
			r.Write([]byte(raw[split:] + "ERROR\n"))
			want := raw + string(styleError) + "ERROR" + string(styleReset) + "\n"
			if out.String() != want {
				t.Fatalf("split %d: got %q want %q", split, out.String(), want)
			}
		}
	}
}

func TestStreamReleasedUnitDoesNotBecomeANewMatch(t *testing.T) {
	for _, parts := range [][2]string{
		{"link/ether aa:6d:", "56:8a:5a:42"},
		{"inet 192.168.", "123.170/24"},
		{"inet6 fe80::8a6d:", "56ff:fe8a:5a42/64"},
		{"flags <LOWER_", "UP>"},
		{"wordWITH", "ERROR"},
	} {
		var out bytes.Buffer
		r := New(&out)
		r.Write([]byte(parts[0]))
		r.ReleasePending()
		n := out.Len()
		r.Write([]byte(parts[1] + " ERROR\n"))
		want := parts[1] + " " + string(styleError) + "ERROR" + string(styleReset) + "\n"
		if got := out.String()[n:]; got != want {
			t.Errorf("after %q got %q want %q", parts[0], got, want)
		}
	}
}

func TestStreamCapacityAndUTF8AcrossRelease(t *testing.T) {
	for _, prefix := range []string{strings.Repeat("X", 3*maxPendingBytes+7), "\u5b57", "\U0001f642"} {
		var out bytes.Buffer
		r := New(&out)
		for i := range len(prefix) {
			r.Write([]byte(prefix[i : i+1]))
			if strings.HasPrefix(prefix, "X") {
				if cap(r.pending) > maxPendingBytes || len(r.pending) >= maxPendingBytes || len(r.history) > maxHistoryBytes {
					t.Fatal("window exceeded bound")
				}
			} else {
				r.ReleasePending()
			}
		}
		r.Write([]byte(" ERROR\n"))
		if want := prefix + " " + string(styleError) + "ERROR" + string(styleReset) + "\n"; out.String() != want {
			t.Fatalf("lost bytes or later style after %d bytes", len(prefix))
		}
	}
}

func TestStreamToggleDiscardsReleasedTokenContext(t *testing.T) {
	var out bytes.Buffer
	r := New(&out)
	r.Write([]byte("partial"))
	if err := r.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	r.Write([]byte("\n\x1b]0;"))
	if err := r.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	r.Write([]byte("ERROR\a\nERROR\n"))
	want := "partial\n\x1b]0;ERROR\a\n" + string(styleError) + "ERROR" + string(styleReset) + "\n"
	if out.String() != want {
		t.Fatalf("toggle changed device state or lost fresh-line color: %q", out.String())
	}
}

func TestStreamNetworkVocabulary(t *testing.T) {
	for _, tc := range []struct {
		line, token string
		kind        tokenKind
	}{
		{"4: lo: <UP,LOWER_UP>", "lo", tokenInterface},
		{"4: sit0@NONE: <UP,LOWER_UP>", "sit0@NONE", tokenInterface},
		{"<BROADCAST,UP,LOWER_UP>", "LOWER_UP", tokenSuccess},
		{"<DOWN,NO-CARRIER>", "DOWN", tokenWarning},
		{"    inet 192.168.123.170/24", "192.168.123.170/24", tokenAddress},
		{"    inet6 fe80::8a6d:56ff:fe8a:5a42/64", "fe80::8a6d:56ff:fe8a:5a42/64", tokenAddress},
		{"wlan0 sit0 enp3s0 ens33", "enp3s0", tokenInterface},
		{"wlan0 sit0 enp3s0 ens33", "ens33", tokenInterface},
		{"link/ether link/can link/sit link/loopback", "link/loopback", tokenInterface},
	} {
		var out bytes.Buffer
		New(&out).Write([]byte(tc.line + "\n"))
		if !strings.Contains(out.String(), string(defaultTheme.style(tc.kind))+tc.token+string(styleReset)) {
			t.Errorf("missing %q in %q", tc.token, out.String())
		}
	}
}

func TestPromptProbeUsesRealBoundary(t *testing.T) {
	for _, shell := range []bool{true, false} {
		start, marker := "uart:", "$"
		if shell {
			start, marker = "[user@host ", "]#"
		}
		prompt := start + strings.Repeat("x", maxPromptPrefix-len(start)-len(marker)) + marker
		for _, suffix := range []string{"cmd ERROR\n", " cmd ERROR\n"} {
			for _, split := range []int{0, maxPromptPrefix - 1, maxPromptPrefix, maxPromptPrefix + 1} {
				var out bytes.Buffer
				r := New(&out)
				line := prompt + suffix
				for _, part := range []string{line[:split], line[split:]} {
					if _, err := r.Write([]byte(part)); err != nil {
						t.Fatal(err)
					}
				}
				wantColor := suffix[0] != ' '
				if strings.Contains(out.String(), string(styleError)+"ERROR"+string(styleReset)) != wantColor {
					t.Errorf("prefix %q suffix %q split %d: expected ERROR color=%t", start, suffix, split, wantColor)
				}
			}
		}
	}
}

func TestCapacityPreservesTrailingToken(t *testing.T) {
	prefix := strings.Repeat("x", maxPendingBytes-3) + " "
	var out bytes.Buffer
	r := New(&out)
	if _, err := r.Write([]byte(prefix + "ER")); err != nil {
		t.Fatal(err)
	}
	if out.String() != prefix || string(r.pending) != "ER" {
		t.Fatal("capacity release split or discarded the trailing word")
	}
	if _, err := r.Write([]byte("ROR\n")); err != nil {
		t.Fatal(err)
	}
	if out.String() != prefix+string(styleError)+"ERROR"+string(styleReset)+"\n" {
		t.Fatal("retained word lost its style or byte order")
	}
}

func TestIndentationHistoryBoundary(t *testing.T) {
	for _, n := range []int{4, maxHistoryBytes - 1, maxHistoryBytes, maxHistoryBytes + 1} {
		var out bytes.Buffer
		r := New(&out)
		indent := strings.Repeat("\t", n)
		r.Write([]byte(indent))
		if out.String() != indent {
			t.Fatal("indentation withheld")
		}
		r.Write([]byte("Label: ERROR\n"))
		label := "Label:"
		if n <= maxHistoryBytes {
			label = string(defaultTheme.style(tokenField)) + label + string(styleReset)
		}
		if out.String() != indent+label+" "+string(styleError)+"ERROR"+string(styleReset)+"\n" {
			t.Errorf("unexpected field or later status style after %d tabs", n)
		}
	}
}

func TestNetworkMatchBoundaries(t *testing.T) {
	for _, line := range []string{"lo", "UP DOWN", "text,UP,more", "<X> text,DOWN,more", "inet 999.1.1.1", "192.168.1.1/99", "cabinet 192.168.1.1", "telnet 192.168.1.1", "path/inet 192.168.1.1"} {
		r := New(nil)
		if got := r.networkMatches(nil, []byte(line), 0, 0, len(line)); len(got) != 0 {
			t.Errorf("unexpected semantic network match for %q: %v", line, got)
		}
	}
	for _, prefix := range []string{"inet ", "inet\t", "brd ", "via "} {
		r := New(nil)
		line := prefix + "192.168.1.1"
		got := r.networkMatches(nil, []byte(line), 0, 0, len(line))
		if len(got) != 1 || got[0].start != len(prefix) || got[0].end != len(line) || got[0].style != r.theme.style(tokenAddress) {
			t.Errorf("expected address after %q, got %v", prefix, got)
		}
	}
}
