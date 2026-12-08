package command

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestPromptTimestampRendererDefaultsOffAndToggles(t *testing.T) {
	var output bytes.Buffer
	renderer := newPromptTimestampRenderer(func(data []byte) error {
		_, err := output.Write(data)
		return err
	}, nil, fixedPromptTimestampClock)

	if renderer.Enabled() {
		t.Fatal("renderer starts enabled, want disabled")
	}
	if err := renderer.Write([]byte("root@board:~# ")); err != nil {
		t.Fatalf("Write() while disabled error = %v", err)
	}
	if got, want := output.String(), "root@board:~# "; got != want {
		t.Errorf("disabled output = %q, want %q", got, want)
	}
	if enabled, err := renderer.Toggle(); err != nil || !enabled {
		t.Errorf("first Toggle() = %t, %v; want true, nil", enabled, err)
	}
	if enabled, err := renderer.Toggle(); err != nil || enabled {
		t.Errorf("second Toggle() = %t, %v; want false, nil", enabled, err)
	}
}

func TestPromptTimestampRendererAddsTimestampOnlyToPrompts(t *testing.T) {
	tests := []struct {
		name   string
		chunks [][]byte
		want   string
	}{
		{name: "ordinary output", chunks: [][]byte{[]byte("Linux version\r\nCPU: arm\r\n")}, want: "Linux version\r\nCPU: arm\r\n"},
		{name: "root prompt", chunks: [][]byte{[]byte("root@board:~# ")}, want: "[14:05:01] root@board:~# "},
		{name: "user prompt", chunks: [][]byte{[]byte("user@host:/path$ ")}, want: "[14:05:01] user@host:/path$ "},
		{name: "busybox prompt", chunks: [][]byte{[]byte("/ # ")}, want: "[14:05:01] / # "},
		{name: "bracket prompt", chunks: [][]byte{[]byte("[root@board ~]# ")}, want: "[14:05:01] [root@board ~]# "},
		{name: "init shell prompt", chunks: [][]byte{[]byte("sh-5.1# ")}, want: "[14:05:01] sh-5.1# "},
		{name: "prompt and echo in one read", chunks: [][]byte{[]byte("root@board:~# ls")}, want: "[14:05:01] root@board:~# ls"},
		{name: "init shell prompt and echo in one read", chunks: [][]byte{[]byte("sh-5.1# ls")}, want: "[14:05:01] sh-5.1# ls"},
		{name: "prompt split across reads", chunks: [][]byte{[]byte("\r\nroot@pd"), []byte("prj:~"), []byte("# ")}, want: "\r\n[14:05:01] root@pdprj:~# "},
		{name: "colored prompt preserves bytes", chunks: [][]byte{[]byte("\x1b[32mroot@board\x1b[0m:~# ")}, want: "[14:05:01] \x1b[32mroot@board\x1b[0m:~# "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			renderer := newPromptTimestampRenderer(func(data []byte) error {
				_, err := output.Write(data)
				return err
			}, nil, fixedPromptTimestampClock)
			if enabled, err := renderer.Toggle(); err != nil || !enabled {
				t.Fatalf("Toggle() = %t, %v; want true, nil", enabled, err)
			}
			for _, chunk := range tt.chunks {
				if err := renderer.Write(chunk); err != nil {
					t.Fatalf("Write(%q) error = %v", chunk, err)
				}
			}
			if got := output.String(); got != tt.want {
				t.Errorf("rendered output = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPromptTimestampRendererPassesScreenControlThrough(t *testing.T) {
	const screen = "\x1b[2J\x1b[Htop output\rnext frame"
	var output bytes.Buffer
	renderer := newPromptTimestampRenderer(func(data []byte) error {
		_, err := output.Write(data)
		return err
	}, nil, fixedPromptTimestampClock)
	if _, err := renderer.Toggle(); err != nil {
		t.Fatalf("Toggle() error = %v", err)
	}
	if err := renderer.Write([]byte(screen)); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if got := output.String(); got != screen {
		t.Errorf("screen output = %q, want unchanged %q", got, screen)
	}
}

func TestPromptTimestampRendererRecognizesPromptAfterCREchoTerminator(t *testing.T) {
	var output bytes.Buffer
	renderer := newPromptTimestampRenderer(func(data []byte) error {
		_, err := output.Write(data)
		return err
	}, nil, fixedPromptTimestampClock)
	if _, err := renderer.Toggle(); err != nil {
		t.Fatalf("Toggle() error = %v", err)
	}
	for _, chunk := range [][]byte{[]byte("root@board:~# "), []byte("top\r"), []byte("\nroot@board:~# ")} {
		if err := renderer.Write(chunk); err != nil {
			t.Fatalf("Write(%q) error = %v", chunk, err)
		}
	}
	want := "[14:05:01] root@board:~# top\r\n[14:05:01] root@board:~# "
	if got := output.String(); got != want {
		t.Errorf("rendered output = %q, want %q", got, want)
	}
}

func TestPromptTimestampRendererFlushResetsPromptEchoStateBeforeLocalStatus(t *testing.T) {
	var output bytes.Buffer
	renderer := newPromptTimestampRenderer(func(data []byte) error {
		_, err := output.Write(data)
		return err
	}, nil, fixedPromptTimestampClock)
	if _, err := renderer.Toggle(); err != nil {
		t.Fatalf("Toggle() error = %v", err)
	}
	for index := 0; index < 2; index++ {
		if err := renderer.Write([]byte("root@board:~# ")); err != nil {
			t.Fatalf("prompt %d Write() error = %v", index+1, err)
		}
		if index == 0 {
			if err := renderer.Flush(); err != nil {
				t.Fatalf("Flush() error = %v", err)
			}
		}
	}
	if got := strings.Count(output.String(), "[14:05:01]"); got != 2 {
		t.Errorf("timestamp count = %d, want 2 after local presentation boundary; output = %q", got, output.String())
	}
}

func TestPromptTimestampRenderersKeepStateIndependent(t *testing.T) {
	var first, second bytes.Buffer
	one := newPromptTimestampRenderer(func(data []byte) error { _, err := first.Write(data); return err }, nil, fixedPromptTimestampClock)
	two := newPromptTimestampRenderer(func(data []byte) error { _, err := second.Write(data); return err }, nil, fixedPromptTimestampClock)
	if _, err := one.Toggle(); err != nil {
		t.Fatalf("first Toggle() error = %v", err)
	}
	for _, renderer := range []*promptTimestampRenderer{one, two} {
		if err := renderer.Write([]byte("root@board:~# ")); err != nil {
			t.Fatalf("Write() error = %v", err)
		}
	}
	if got, want := first.String(), "[14:05:01] root@board:~# "; got != want {
		t.Errorf("first output = %q, want %q", got, want)
	}
	if got, want := second.String(), "root@board:~# "; got != want {
		t.Errorf("second output = %q, want %q", got, want)
	}
}

func fixedPromptTimestampClock() time.Time {
	return time.Date(2026, time.August, 23, 14, 5, 1, 328000000, time.Local)
}

func TestPromptTimestampLongControlIsImmediate(t *testing.T) {
	for _, control := range []byte{'\r', '\b', 0x00, '\t', 0x1b, 0x7f} {
		for _, split := range []int{0, 250, 257} {
			var out bytes.Buffer
			r := newPromptTimestampRenderer(func(p []byte) error { _, err := out.Write(p); return err }, nil, nil)
			r.enabled = true
			line := append(bytes.Repeat([]byte("x"), 257), control)
			for _, p := range [][]byte{line[:split], line[split:]} {
				if err := r.Write(p); err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Equal(out.Bytes(), line) {
				t.Errorf("control %#x after split %d still pending", control, split)
			}
		}
	}
}

func TestLongTimestampCandidateReleasesEarlierUnfinishedEscape(t *testing.T) {
	var out bytes.Buffer
	r := newPromptTimestampRenderer(func(p []byte) error { _, err := out.Write(p); return err }, nil, nil)
	r.enabled = true
	first := strings.Repeat("x", maxTimestampProbeBytes-2) + "\x1b["
	for _, part := range []string{first, "3", "1m"} {
		if err := r.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	if out.String() != first+"31m" {
		t.Fatalf("held split device escape: %q", out.String())
	}
}

func TestPromptTimestampDoesNotStampCutoffAsLineEnd(t *testing.T) {
	prefix := "[user@host " + strings.Repeat("x", maxTimestampProbeBytes-len("[user@host ]#")) + "]#"
	for _, suffix := range []string{"cmd ERROR", " cmd ERROR"} {
		var out bytes.Buffer
		r := newPromptTimestampRenderer(func(p []byte) error { _, err := out.Write(p); return err }, nil, fixedPromptTimestampClock)
		r.enabled = true
		for _, part := range []string{prefix, suffix, "\n"} {
			if err := r.Write([]byte(part)); err != nil {
				t.Fatal(err)
			}
		}
		want := prefix + suffix + "\n"
		if suffix[0] == ' ' {
			want = "[14:05:01] " + want
		}
		if out.String() != want {
			t.Fatalf("timestamp at probe limit: got %q want %q", out.String(), want)
		}
	}
}
