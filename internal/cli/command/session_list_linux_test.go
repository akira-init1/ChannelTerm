//go:build linux

package command

import (
	"context"
	"io"
	"strings"

	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// Use real PTY keystrokes and authenticated loopback control, but no hardware.
func TestInteractiveSessionListPTY(t *testing.T) {
	delay := 15
	ctx, _, h, record, _ := testLocalHost(t, config.Host{IdleTimeout: &delay}, "alpha", "beta")
	for _, verb := range []string{"keep", "unkeep"} {
		if err := Run(ctx, []string{verb, "SER-1", "--endpoint", record.endpoint()}, nil, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
		if h.info().Usage["alpha"].Kept != (verb == "keep") {
			t.Fatal("incorrect Keep setting")
		}
	}
	// Simulate abrupt window loss without running the normal detach path.
	window := startSSHPTYProcess(t, []string{"attach", "SER-1", "--endpoint", record.endpoint()})
	window.wait(0, "Ctrl+]")
	if h.info().Usage["alpha"].Terminals != 1 {
		t.Fatal("terminal absent")
	}
	if err := window.command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-window.done
	deadline := time.Now().Add(5 * time.Second)
	for h.info().Usage["alpha"].Remaining == nil {
		if time.Now().After(deadline) {
			t.Fatalf("disconnected terminal or tool still busy: %+v", h.info())
		}
		time.Sleep(20 * time.Millisecond)
	}

	p := startSSHPTYProcess(t, []string{"list", "-i", "--endpoint", record.endpoint()})
	p.wait(0, "> SER-1")
	step := func(keys, want string) {
		t.Helper()
		start := len(p.output.String())
		p.write(keys)
		p.wait(start, want)
	}
	step("\x1b[B", "> SER-2")
	step("k", "Keep On")
	if !h.info().Usage["beta"].Kept {
		t.Fatal("wrong row kept")
	}
	step("\r", "Ctrl+]")
	if h.info().Usage["beta"].Terminals != 1 {
		t.Fatal("attachment not registered")
	}
	step("\x1d", "ChannelTerm>")
	step("k", "Keep: Off")
	step("q", "> SER-2")
	if h.info().Usage["beta"].Kept {
		t.Fatal("Keep not cleared")
	}
	step("x", "Close for all clients")
	step("n", "[Enter] Attach")
	step("x", "Close for all clients")
	step("y", "> SER-1")
	if len(h.app.ListSessions()) != 1 {
		t.Fatal("close failed")
	}
	step("\r", "Ctrl+]")
	step("\x1dx", "Close for everyone?")
	step("y", "No matching Sessions")
	p.write("q")
	p.waitExit(true)
	if len(h.app.ListSessions()) != 0 {
		t.Fatal("menu close failed")
	}

}

func TestZeroDelayExitPTY(t *testing.T) {
	for _, mode := range []string{"detach", "kill", "interrupt", "keep", "list-detach", "list-close", "list-unkeep", "list-menu-close"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel, h, record, done := testLocalHost(t, config.Host{}, "alpha")
			go h.watch(ctx, cancel)
			args := []string{"attach", "SER-1"}
			list := strings.HasPrefix(mode, "list-")
			if list {
				args = []string{"list", "-i"}
			}
			if mode == "list-unkeep" && !h.setKeep("alpha", true) {
				t.Fatal("keep failed")
			}
			p := startSSHPTYProcess(t, append(args, "--endpoint", record.endpoint()))
			if list {
				p.wait(0, "> SER-1")
				if mode == "list-detach" || mode == "list-menu-close" {
					p.write("\r")
				}
			}
			key := "\x1dq"
			switch mode {
			case "list-close":
				p.write("x")
				p.wait(0, "Close for all clients")
				key = "y"
			case "list-unkeep":
				key = "k"
			default:
				p.wait(0, "Ctrl+]")
				if mode == "list-menu-close" {
					p.write("\x1dx")
					p.wait(0, "Close for everyone?")
					key = "y"
				}
			}
			if mode == "interrupt" || mode == "kill" || mode == "keep" {
				if _, err := h.app.AcquireLease("alpha", "test", app.LeaseTypeFileTransfer); err != nil {
					t.Fatal(err)
				}
				if mode != "kill" {
					p.write("\x1dqq")
					p.wait(0, "Active task")
					start := len(p.output.String())
					p.write("\x1b")
					p.wait(start, "ChannelTerm>")
					start = len(p.output.String())
					p.write("q")
					p.wait(start, "Active task")
					key = "q"
					if mode == "keep" {
						p.write("k")
						p.waitExit(true)
						if !h.info().Usage["alpha"].Kept || ctx.Err() != nil || !h.app.HasSessionWork("alpha") {
							t.Fatal("kept task lost")
						}
						if err := h.app.ReleaseLease("alpha", "test"); err != nil {
							t.Fatal(err)
						}
						if !h.setKeep("alpha", false) {
							t.Fatal("unkeep failed")
						}
						h.notifyIdle()
						<-done
						return
					}
				}
			}
			start := time.Now()
			if mode == "kill" {
				if err := p.command.Process.Kill(); err != nil {
					t.Fatal(err)
				}
			} else {
				p.write(key)
			}
			select {
			case <-done:
				t.Logf("exit %s %d us", mode, time.Since(start).Microseconds())
				if ctx.Err() != context.Canceled || len(h.app.ListSessions()) != 0 || h.app.HasPendingWork() {
					t.Fatal("work left behind")
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("Host still running: %+v", h.info())
			}
			if mode != "kill" {
				p.waitExit(true)
			}
		})
	}
}
