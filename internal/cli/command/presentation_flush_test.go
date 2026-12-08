package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/highlight"
)

func TestPresentationFlushUnknownPromptKeepsEchoStreaming(t *testing.T) {
	for _, colors := range []bool{false, true} {
		for _, timestamps := range []bool{false, true} {
			t.Run(fmt.Sprintf("colors=%t/timestamps=%t", colors, timestamps), func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var output lockedBuffer
				var mu sync.Mutex
				var highlighter *highlight.Renderer
				if colors {
					highlighter = highlight.New(&output)
				}
				renderer := newPromptTimestampRenderer(terminalOutputWriter(&output, highlighter), terminalOutputFlusher(highlighter), fixedPromptTimestampClock)
				if timestamps {
					if _, err := renderer.Toggle(); err != nil {
						t.Fatal(err)
					}
				}
				if err := renderer.Write([]byte("Choose action? ")); err != nil {
					t.Fatal(err)
				}
				stop := startPresentationFlush(ctx, &mu, renderer, highlighter, cancel)
				defer stop()
				waitSSHOutput(t, &output, "Choose action? ")
				// Stop the timer: every following key must still be forwarded without
				// a periodic flush, a newline, or a local echo implementation.
				if err := stop(); err != nil {
					t.Fatal(err)
				}
				want := "Choose action? "
				for _, echo := range []string{"e", "cho ERROR", "\b \b", "\r", "\n"} {
					if err := renderer.Write([]byte(echo)); err != nil {
						t.Fatal(err)
					}
					want += echo
					if output.String() != want {
						t.Fatalf("got %q want %q", output.String(), want)
					}
				}
				if err := renderer.Write([]byte("ERROR\n")); err != nil {
					t.Fatal(err)
				}
				if !strings.HasSuffix(output.String(), "ERROR\n") && !colors {
					t.Fatal("lost next line")
				}
				if colors && !strings.Contains(output.String()[len(want):], "\x1b[") {
					t.Fatal("highlighting did not recover")
				}
			})
		}
	}
}

func TestPresentationFlushPreservesSplitRemoteBytes(t *testing.T) {
	for _, input := range []string{"\x1b[32mcustom ? \x1b[0m", "\x1b]0;title\a请输入: ", "请选择: ", "\x1b[?1049hmenu\x1b[?1049l"} {
		var output bytes.Buffer
		highlighter := highlight.New(&output)
		renderer := newPromptTimestampRenderer(terminalOutputWriter(&output, highlighter), terminalOutputFlusher(highlighter), fixedPromptTimestampClock)
		if _, err := renderer.Toggle(); err != nil {
			t.Fatal(err)
		}
		for _, value := range []byte(input) {
			if err := renderer.Write([]byte{value}); err != nil {
				t.Fatal(err)
			}
			if err := renderer.releasePending(); err != nil {
				t.Fatal(err)
			}
			if err := highlighter.ReleasePending(); err != nil {
				t.Fatal(err)
			}
		}
		if output.String() != input {
			t.Fatalf("remote bytes changed: got %q want %q", output.String(), input)
		}
	}
}

type presentationFailWriter struct{ calls int }

func (w *presentationFailWriter) Write([]byte) (int, error) {
	w.calls++
	return 0, io.ErrClosedPipe
}

func TestPresentationFlushFailureCancelsAndJoins(t *testing.T) {
	for _, colors := range []bool{false, true} {
		t.Run(fmt.Sprintf("colors=%t", colors), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			output := &presentationFailWriter{}
			var mu sync.Mutex
			var highlighter *highlight.Renderer
			if colors {
				highlighter = highlight.New(output)
			}
			renderer := newPromptTimestampRenderer(terminalOutputWriter(output, highlighter), terminalOutputFlusher(highlighter), fixedPromptTimestampClock)
			if _, err := renderer.Toggle(); err != nil {
				t.Fatal(err)
			}
			if err := renderer.Write([]byte("Choose action? ")); err != nil {
				t.Fatal(err)
			}
			stop := startPresentationFlush(ctx, &mu, renderer, highlighter, cancel)
			defer stop()
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
				t.Fatal("write failure did not cancel the owner")
			}
			for range 2 {
				if err := stop(); !errors.Is(err, io.ErrClosedPipe) {
					t.Fatalf("stop error = %v", err)
				}
			}
			if output.calls != 1 {
				t.Fatalf("retried failed write %d times", output.calls)
			}
		})
	}
}

func TestPresentationFlushCancellationLeavesFinalFlushToOwner(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var output bytes.Buffer
	var mu sync.Mutex
	highlighter := highlight.New(&output)
	renderer := newPromptTimestampRenderer(terminalOutputWriter(&output, highlighter), terminalOutputFlusher(highlighter), fixedPromptTimestampClock)
	if err := renderer.Write([]byte("Choose action? ")); err != nil {
		t.Fatal(err)
	}
	cancel()
	stop := startPresentationFlush(ctx, &mu, renderer, highlighter, cancel)
	for range 2 {
		if err := stop(); err != nil {
			t.Fatal(err)
		}
	}
	if output.Len() != 0 {
		t.Fatal("cancelled worker wrote pending output")
	}
	if err := renderer.Flush(); err != nil {
		t.Fatal(err)
	}
	if output.String() != "Choose action? " {
		t.Fatalf("final output = %q", output.String())
	}
}

// pendingFailureOutput accepts status text, but fails the delayed remote write.
type pendingFailureOutput struct{ lockedBuffer }

func (w *pendingFailureOutput) Write(data []byte) (int, error) {
	if bytes.Contains(data, []byte("Choose action?")) {
		return 0, io.ErrClosedPipe
	}
	return w.lockedBuffer.Write(data)
}

func TestPendingOutputFailureReachesCLI(t *testing.T) {
	for _, mode := range []string{"serial", "attach"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("NO_COLOR", "")
			t.Setenv("CLICOLOR_FORCE", "1")
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			input, writer := io.Pipe()
			defer input.Close()
			defer writer.Close()
			var output pendingFailureOutput
			var err error
			if mode == "serial" {
				terminal := &fakeCLISession{outputData: []byte("Choose action? ")}
				err = runWithIO(ctx, serialArgsWithConfig(t, "serial", "--private", "COM8"), input, &output, terminal.open)
				if terminal.closeCount() != 1 {
					t.Fatal("serial owner did not close")
				}
			} else {
				attached := &fakeAttachSession{recentData: []byte("Choose action? ")}
				err = runAttach(ctx, []string{"SER-1"}, input, &output, func(context.Context, string, string) (attachSession, error) { return attached, nil })
			}
			if !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("CLI error = %v, want output failure", err)
			}
		})
	}
}

func TestPresentationDeadlines(t *testing.T) {
	for _, timestamps := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var out lockedBuffer
			var mu sync.Mutex
			color := highlight.New(&out)
			stamps := newPromptTimestampRenderer(terminalOutputWriter(&out, color), color.Flush, time.Now)
			stamps.enabled = timestamps
			stop := startPresentationFlush(ctx, &mu, stamps, color, cancel)
			defer stop()
			write := func(s string) {
				mu.Lock()
				defer mu.Unlock()
				if err := stamps.Write([]byte(s)); err != nil {
					t.Fatal(err)
				}
			}
			write("custom PS1")
			time.Sleep(19 * time.Millisecond)
			synctest.Wait()
			if out.String() != "" {
				t.Fatal("early idle release")
			}
			time.Sleep(time.Millisecond)
			synctest.Wait()
			if out.String() != "custom PS1" {
				t.Fatal("stacked timers delayed prompt")
			}
			write("\n")
			for range 5 {
				write("x")
				time.Sleep(10 * time.Millisecond)
			}
			synctest.Wait()
			if out.String() != "custom PS1\nxxxxx" {
				t.Fatal("continuous reads postponed the age limit")
			}
			write(" ERROR\n")
			synctest.Wait()
			if !strings.Contains(out.String(), "\x1b[") {
				t.Fatal("lost independent match after age release")
			}
		})
	}
}

func TestTimestampCannotDecorateInsideDeviceControls(t *testing.T) {
	for _, controls := range []string{"\x1b]0;title\nroot@board:~# \x07\n", "\x1bPpayload\nroot@board:~# \x1b\\\n", "\x1b[?1049h\nroot@board:~# \x1b[?1049l\n"} {
		var out bytes.Buffer
		r := newPromptTimestampRenderer(func(p []byte) error { _, err := out.Write(p); return err }, nil, fixedPromptTimestampClock)
		r.enabled = true
		for i := 0; i < len(controls); i++ {
			if err := r.Write([]byte(controls[i : i+1])); err != nil {
				t.Fatal(err)
			}
		}
		r.Flush()
		if out.String() != controls {
			t.Errorf("control payload changed: %q", out.String())
		}
	}
}

func TestPresentationNewLineRestartsDeadline(t *testing.T) {
	for _, timestamps := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var out lockedBuffer
			var mu sync.Mutex
			color := highlight.New(&out)
			stamps := newPromptTimestampRenderer(terminalOutputWriter(&out, color), color.Flush, time.Now)
			stamps.enabled = timestamps
			stop := startPresentationFlush(ctx, &mu, stamps, color, cancel)
			defer stop()
			write := func(s string) {
				mu.Lock()
				defer mu.Unlock()
				if err := stamps.Write([]byte(s)); err != nil {
					t.Fatal(err)
				}
			}
			for range 4 {
				write("a")
				time.Sleep(10 * time.Millisecond)
			}
			write("\nb")
			for range 4 {
				time.Sleep(10 * time.Millisecond)
				synctest.Wait()
				if out.String() != "aaaa\n" {
					t.Fatalf("new line released early: %q", out.String())
				}
				write("b")
			}
			time.Sleep(10 * time.Millisecond)
			synctest.Wait()
			if out.String() != "aaaa\nbbbbb" {
				t.Fatalf("new line missed its age limit: %q", out.String())
			}
		})
	}
}

func TestPresentationPacedSerialReplay(t *testing.T) {
	const line = "    link/ether aa:6d:56:8a:5a:42 brd ff:ff:ff:ff:ff:ff\r\n"
	for _, baud := range []int{1200, 9600, 115200, 921600} {
		t.Run(fmt.Sprint(baud), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var out bytes.Buffer
				var mu sync.Mutex
				color := highlight.New(&out)
				stamps := newPromptTimestampRenderer(terminalOutputWriter(&out, color), color.Flush, time.Now)
				stop := startPresentationFlush(ctx, &mu, stamps, color, cancel)
				defer stop()
				for i := range len(line) {
					mu.Lock()
					err := stamps.Write([]byte(line[i : i+1]))
					mu.Unlock()
					if err != nil {
						t.Fatal(err)
					}
					time.Sleep(10 * time.Second / time.Duration(baud)) // 8N1, ten bits per character.
				}
				if err := stop(); err != nil {
					t.Fatal(err)
				}
				got := out.String()
				if regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(got, "") != line {
					t.Fatal("paced replay changed device text")
				}
				for _, mac := range []string{"aa:6d:56:8a:5a:42", "ff:ff:ff:ff:ff:ff"} {
					colored := strings.Contains(got, "m"+mac+"\x1b[0m")
					t.Logf("%d baud %s complete color=%t", baud, mac, colored)
					if baud >= 115200 && !colored {
						t.Fatal("short complete record lost its color")
					}
				}
			})
		})
	}
}
