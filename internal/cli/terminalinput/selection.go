package terminalinput

import (
	"context"
	"errors"
	"io"
	"os"

	"golang.org/x/term"
)

// ReadSelection reports the initial (first) and newly highlighted indices to
// display. Up/Down move through the choices and Enter accepts the current one.
// It returns -1 on q, propagates Ctrl+C or EOF, and restores the console mode
// before the caller reads any further input.
func ReadSelection(ctx context.Context, input *os.File, count int, display func(index int) error) (index int, err error) {
	if count <= 0 {
		return -1, errors.New("terminal selection requires at least one choice")
	}
	if input == nil || !term.IsTerminal(int(input.Fd())) {
		return -1, errors.New("interactive selection requires a terminal on stdin")
	}
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	_, restore, err := MakeRaw(input)
	if err != nil {
		return -1, err
	}
	defer func() { err = errors.Join(err, restore()) }()
	return readSelection(promptByteReader(ctx, input, true), count, display)
}

func readSelection(readByte func() (byte, error), count int, display func(index int) error) (int, error) {
	index := 0
	if err := display(index); err != nil {
		return -1, err
	}
	var introducer byte
	for {
		key, err := readByte()
		if err != nil {
			return -1, err
		}
		switch key {
		case 3:
			return -1, context.Canceled
		case 4, 26:
			return -1, io.EOF
		case 0x1b:
			introducer = key
			continue
		}
		if introducer == 0x1b {
			introducer = 0
			if key == '[' || key == 'O' {
				introducer = key
				continue
			}
		}
		next := index
		if introducer != 0 {
			if key >= 0x20 && key < 0x40 {
				continue
			}
			introducer = 0
			switch key {
			case 'A':
				next = max(0, index-1)
			case 'B':
				next = min(count-1, index+1)
			}
		} else {
			switch key {
			case 'q', 'Q':
				return -1, nil
			case '\r', '\n':
				return index, nil
			}
		}
		if next != index {
			index = next
			if err := display(index); err != nil {
				return -1, err
			}
		}
	}
}
