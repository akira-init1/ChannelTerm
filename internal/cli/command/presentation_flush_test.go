package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
	"github.com/akira-init1/ChannelTerm/internal/presentation"
)

func TestPresentationFlushUnknownPromptKeepsEchoStreaming(t *testing.T) {
	for _, colors := range []bool{false, true} {
		for _, timestamps := range []bool{false, true} {
			t.Run(fmt.Sprintf("colors=%t/timestamps=%t", colors, timestamps), func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var output lockedBuffer
				var mu sync.Mutex
				var highlighter *presentation.Renderer
				if colors {
					highlighter = presentation.New(&output)
				}
				renderer := newTerminalOutput(&output, highlighter, nil, fixedPromptTimestampClock)
				if timestamps {
					if _, err := renderer.Toggle(); err != nil {
						t.Fatal(err)
					}
				}
				if err := renderer.Write([]byte("Choose action? ")); err != nil {
					t.Fatal(err)
				}
				stop := startPresentationFlush(ctx, &mu, renderer, cancel)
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
	for _, input := range []string{"\x1b[32mcustom ? \x1b[0m", "\x1b]0;title\aEnter amount (€): ", "Choose ✓ or ✗: ", "\x1b[?1049hmenu\x1b[?1049l"} {
		var output bytes.Buffer
		highlighter := presentation.New(&output)
		renderer := newTerminalOutput(&output, highlighter, nil, fixedPromptTimestampClock)
		if _, err := renderer.Toggle(); err != nil {
			t.Fatal(err)
		}
		for _, value := range []byte(input) {
			if err := renderer.Write([]byte{value}); err != nil {
				t.Fatal(err)
			}
			if err := renderer.prompts.ReleasePending(); err != nil {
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
			var highlighter *presentation.Renderer
			if colors {
				highlighter = presentation.New(output)
			}
			renderer := newTerminalOutput(output, highlighter, nil, fixedPromptTimestampClock)
			if _, err := renderer.Toggle(); err != nil {
				t.Fatal(err)
			}
			if err := renderer.Write([]byte("Choose action? ")); err != nil {
				t.Fatal(err)
			}
			stop := startPresentationFlush(ctx, &mu, renderer, cancel)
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
	highlighter := presentation.New(&output)
	renderer := newTerminalOutput(&output, highlighter, nil, fixedPromptTimestampClock)
	if err := renderer.Write([]byte("Choose action? ")); err != nil {
		t.Fatal(err)
	}
	cancel()
	stop := startPresentationFlush(ctx, &mu, renderer, cancel)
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
	t.Setenv("NO_COLOR", "")
	t.Setenv("CLICOLOR_FORCE", "1")
	for _, mode := range []string{"serial", "attach"} {
		t.Run(mode, func(t *testing.T) {
			var serialArgs []string
			if mode == "serial" {
				serialArgs = serialArgsWithConfig(t, "serial", "--port", "COM8")
			}
			// Drive the flush timer and deadline with the same virtual clock
			// so slow setup on a busy runner cannot expire the test early.
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				input, writer := io.Pipe()
				defer input.Close()
				defer writer.Close()
				var output pendingFailureOutput
				var err error
				if mode == "serial" {
					terminal := &fakeCLISession{outputData: []byte("Choose action? ")}
					err = runWithIO(ctx, serialArgs, input, &output, func(serialtransport.Config) (cliSession, error) { return terminal, nil })
					if closes := terminal.closeCount(); closes != 1 {
						t.Fatalf("serial closes = %d, want 1 (connects = %d, CLI error = %v)", closes, terminal.connectCount(), err)
					}
				} else {
					attached := &fakeAttachSession{recentData: []byte("Choose action? ")}
					err = runAttachSession(ctx, []string{"SER-1"}, input, &output, func(context.Context, string, string) (attachSession, error) { return attached, nil })
				}
				if ctx.Err() != nil {
					t.Fatalf("CLI reached the deadline before reporting the output failure: %v", err)
				}
				if !errors.Is(err, io.ErrClosedPipe) {
					t.Fatalf("CLI error = %v, want output failure", err)
				}
			})
		})
	}
}

func fixedPromptTimestampClock() time.Time {
	return time.Date(2026, time.August, 23, 14, 5, 1, 328000000, time.Local)
}

func TestPresentationDeadlines(t *testing.T) {
	for _, stamps := range []bool{false, true} {
		t.Run(fmt.Sprintf("timestamps=%t", stamps), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var mu sync.Mutex
				var out bytes.Buffer
				stream := newTerminalOutput(&out, presentation.New(&out), nil, time.Now)
				if stamps {
					if _, err := stream.Toggle(); err != nil {
						t.Fatal(err)
					}
				}
				stop := startPresentationFlush(ctx, &mu, stream, cancel)
				defer stop()
				write := func(s string) {
					mu.Lock()
					defer mu.Unlock()
					if err := stream.Write([]byte(s)); err != nil {
						t.Fatal(err)
					}
				}
				check := func(ms int, want string) {
					t.Helper()
					time.Sleep(time.Duration(ms) * time.Millisecond)
					synctest.Wait()
					mu.Lock()
					defer mu.Unlock()
					if out.String() != want {
						t.Fatalf("got %q, want %q", out.String(), want)
					}
				}
				// The previous 50 ms tick would fall just after this first read.
				check(49, "")
				write("Ask")
				check(19, "")
				write("? ")
				check(19, "")
				check(1, "Ask? ")
				write("y\n")
				check(0, "Ask? y\n")
				for _, c := range []string{"a", "b", "c", "d"} {
					write(c)
					check(12, "Ask? y\n")
				}
				write("e")
				check(1, "Ask? y\n")
				check(1, "Ask? y\nabcde")
				write("\n")
				// Finishing one record starts a new deadline for the next.
				write("input? ")
				check(15, "Ask? y\nabcde\n")
				write("yes\nnext? ")
				check(19, "Ask? y\nabcde\ninput? yes\n")
				check(1, "Ask? y\nabcde\ninput? yes\nnext? ")
			})
		})
	}
}

func TestBootStatusAfterLongPause(t *testing.T) {
	for _, stamps := range []bool{false, true} {
		t.Run(fmt.Sprintf("timestamps=%t", stamps), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				var mu sync.Mutex
				var out, whole bytes.Buffer
				stream := newTerminalOutput(&out, presentation.New(&out), nil, time.Now)
				if stamps {
					if _, err := stream.Toggle(); err != nil {
						t.Fatal(err)
					}
				}
				stop := startPresentationFlush(ctx, &mu, stream, cancel)
				defer stop()
				write := func(s string) {
					mu.Lock()
					defer mu.Unlock()
					if err := stream.Write([]byte(s)); err != nil {
						t.Fatal(err)
					}
				}
				for _, pause := range []time.Duration{83 * time.Millisecond, 2633 * time.Millisecond, time.Minute, 10 * time.Minute} {
					const prefix = "Starting network ... "
					const suffix = "FAILED\r\n"
					write(prefix)
					time.Sleep(21 * time.Millisecond)
					synctest.Wait()
					mu.Lock()
					visible := out.Len() > whole.Len()
					waiting := !stream.deadline.next().IsZero()
					mu.Unlock()
					if !visible || waiting {
						t.Fatal("idle release still waiting")
					}
					time.Sleep(pause)
					write(suffix)
					if _, err := presentation.New(&whole).Write([]byte(prefix + suffix)); err != nil {
						t.Fatal(err)
					}
					mu.Lock()
					got := out.String()
					mu.Unlock()
					if got != whole.String() {
						t.Fatalf("after %v got %q want %q", pause, got, whole.String())
					}
				}
			})
		})
	}
}
