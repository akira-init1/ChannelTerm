//go:build !windows

package terminalinput

import (
	"context"
	"io"

	"golang.org/x/term"
)

// MakeRaw disables local line editing, echo, and signal processing for an
// interactive input terminal. It returns the reader to use while raw mode is
// active and a function that restores the exact prior state.
//
// The returned restore function must run exactly once on every exit path after
// MakeRaw succeeds. Non-terminal readers are unchanged and receive a no-op
// restore function.
func MakeRaw(input io.Reader) (io.Reader, func() error, error) {
	terminal, ok := input.(fileDescriptorReader)
	if !ok {
		return input, func() error { return nil }, nil
	}
	fd := int(terminal.Fd())
	if !term.IsTerminal(fd) {
		return input, func() error { return nil }, nil
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return nil, nil, err
	}
	return rawTerminalReader{Reader: input, fd: fd}, func() error { return term.Restore(fd, state) }, nil
}

type rawTerminalReader struct {
	io.Reader
	fd int
}

// ReadContext stops polling on cancellation before another prompt takes stdin.
func (r rawTerminalReader) ReadContext(ctx context.Context, data []byte) (int, error) {
	return readTerminal(ctx, r.fd, data)
}

// DiscardQueued drops bytes typed before a sensitive local prompt.
func (r rawTerminalReader) DiscardQueued(ctx context.Context) error {
	return discardTerminalBytes(ctx, r.fd)
}
