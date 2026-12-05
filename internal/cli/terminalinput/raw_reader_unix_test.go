//go:build !windows

package terminalinput

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestCancelledTerminalReadLeavesNextInputAvailable(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	reader := rawTerminalReader{Reader: r, fd: int(r.Fd())}
	ctx, cancel := context.WithCancel(t.Context())
	var b [8]byte
	done := make(chan error, 1)
	go func() { _, err := reader.ReadContext(ctx, b[:]); done <- err }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("console read remained blocked")
	}
	if _, err = w.WriteString("next"); err != nil {
		t.Fatal(err)
	}
	n, err := reader.ReadContext(t.Context(), b[:])
	if err != nil || string(b[:n]) != "next" {
		t.Fatal(n, err)
	}
}
