package terminalinput

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"
)

// ReadLine reads one local terminal response, with optional echo suppression.
// It requires an actual terminal, restores its original mode on every exit,
// and supports Ctrl+C, EOF, backspace, and context cancellation. It starts no
// background input reader and does not consume bytes beyond the response.
// The caller owns and should clear the returned bytes when they are secret.
func ReadLine(ctx context.Context, input *os.File, output io.Writer, prompt string, secret bool) (value []byte, err error) {
	return readConsoleLine(ctx, input, output, prompt, secret, ignoreEscape)
}

// ErrPromptEscape means the operator cancelled the current local Matrix input.
var ErrPromptEscape = errors.New("local input cancelled")

// ReadMatrixLine reads one local management command. Esc discards the pending
// line immediately. The original console mode is restored before returning.
func ReadMatrixLine(ctx context.Context, input *os.File, output io.Writer, prompt string) ([]byte, error) {
	return readConsoleLine(ctx, input, output, prompt, false, editEscape)
}

// Confirm discards input queued before displaying a local confirmation.
// Only a freshly submitted y or Y authorizes the caller to proceed.
func Confirm(ctx context.Context, input *os.File, output io.Writer, prompt string) (yes bool, err error) {
	line, err := ReadFreshMatrixLine(ctx, input, output, prompt)
	if errors.Is(err, ErrPromptEscape) {
		return false, nil
	}
	return strings.EqualFold(line, "y"), err
}

// ReadFreshMatrixLine discards queued input before showing a decision that
// needs a fresh operator response. Esc remains distinguishable from refusal.
func ReadFreshMatrixLine(ctx context.Context, input *os.File, output io.Writer, prompt string) (value string, err error) {
	if input == nil || !term.IsTerminal(int(input.Fd())) {
		return "", errors.New("confirmation requires a terminal")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	_, restore, err := MakeRaw(input)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, restore()) }()
	if err := discardQueuedInput(ctx, input); err != nil {
		return "", err
	}
	if _, err := io.WriteString(output, prompt); err != nil {
		return "", err
	}
	line, err := ReadDecisionResponse(ctx, promptByteReader(ctx, input, false), output)
	_, newlineErr := io.WriteString(output, "\r\n")
	return string(line), errors.Join(err, newlineErr)
}

func readConsoleLine(ctx context.Context, input *os.File, output io.Writer, prompt string, secret bool, escape escapeMode) (value []byte, err error) {
	if input == nil || !term.IsTerminal(int(input.Fd())) {
		return nil, errors.New("interactive input requires a terminal on stdin")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	_, restore, err := MakeRaw(input)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, restore()) }()
	if _, err := io.WriteString(output, prompt); err != nil {
		return nil, err
	}
	defer func() {
		_, newlineErr := io.WriteString(output, "\r\n")
		err = errors.Join(err, newlineErr)
	}()
	return readPromptLine(ctx, promptByteReader(ctx, input, false), output, secret, escape)
}

// ReadMatrixResponse edits a local line from an already owned raw input stream.
// The attachment controls its reader, cancellation and display serialization.
func ReadMatrixResponse(ctx context.Context, readByte func() (byte, error), output io.Writer) (string, error) {
	line, err := readPromptLine(ctx, readByte, output, false, editEscape)
	return string(line), err
}

type escapeMode uint8

const (
	ignoreEscape escapeMode = iota
	editEscape
	cancelDecision
)

// ReadDecisionResponse reads a fresh decision from an owned raw stream.
// Esc cancels even after partially typing an answer. Only Enter submits it.
func ReadDecisionResponse(ctx context.Context, readByte func() (byte, error), output io.Writer) (string, error) {
	line, err := readPromptLine(ctx, readByte, output, false, cancelDecision)
	return string(line), err
}

func readPromptLine(ctx context.Context, readByte func() (byte, error), output io.Writer, secret bool, escape escapeMode) ([]byte, error) {
	// A fixed backing array can be fully cleared even after backspace. Never
	// include this buffer in diagnostics or leave a secret in an input pump.
	var storage [4096]byte
	defer clear(storage[:])
	length := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		value, err := readByte()
		if err != nil {
			return nil, err
		}
		switch value {
		case 27:
			if escape != ignoreEscape {
				if length > 0 && escape == editEscape {
					return nil, nil
				}
				return nil, ErrPromptEscape
			}
		case '\r', '\n':
			return append([]byte(nil), storage[:length]...), nil
		case 3:
			return nil, context.Canceled
		case 4, 26:
			return nil, io.EOF
		case 8, 127:
			if length > 0 {
				_, size := utf8.DecodeLastRune(storage[:length])
				clear(storage[length-size : length])
				length -= size
				if !secret {
					if _, err := io.WriteString(output, "\b \b"); err != nil {
						return nil, err
					}
				}
			}
		default:
			if value < 32 {
				continue
			}
			if length == len(storage) {
				return nil, errors.New("terminal response exceeds 4096 bytes")
			}
			storage[length] = value
			length++
			if !secret {
				if _, err := output.Write([]byte{value}); err != nil {
					return nil, err
				}
			}
		}
	}
}
