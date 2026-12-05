//go:build windows

package terminalinput

import (
	"bytes"
	"context"
	"os"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

var flushConsoleInput = windowsKernel32.NewProc("FlushConsoleInputBuffer")

func discardQueuedInput(ctx context.Context, input *os.File) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ok, _, err := flushConsoleInput.Call(input.Fd())
	if ok == 0 {
		return err
	}
	return nil
}

// Read input records directly so Ctrl+C is local cancellation and a bounded
// wait can observe ctx. No blocked ReadConsole or worker survives the prompt.
func promptByteReader(ctx context.Context, input *os.File, navigation bool) func() (byte, error) {
	handle := windows.Handle(input.Fd())
	source := win32ConsoleEventSource{handle: handle}
	var pending []byte
	var high uint16
	return func() (byte, error) {
		for {
			if err := ctx.Err(); err != nil {
				clear(pending)
				return 0, err
			}
			if len(pending) > 0 {
				value := pending[0]
				pending[0] = 0
				pending = pending[1:]
				return value, nil
			}
			status, err := windows.WaitForSingleObject(handle, 50)
			if err != nil {
				return 0, err
			}
			if status == uint32(windows.WAIT_TIMEOUT) {
				continue
			}
			records, err := source.Peek()
			if err != nil {
				return 0, err
			}
			if len(records) == 0 {
				continue
			}
			record := records[0]
			if err := source.Consume(1); err != nil {
				return 0, err
			}
			if record.eventType != windowsKeyEvent || record.key.keyDown == 0 {
				continue
			}
			if windowsControlCKey(record.key) {
				return 3, nil
			}
			value := record.key.unicodeChar
			if value == 0 && record.key.virtualKeyCode == windowsVirtualKeyEscape {
				return 27, nil
			}
			if value == 0 {
				if navigation {
					// Console arrow records have a virtual key but no text.
					repeats := max(1, int(record.key.repeatCount))
					switch record.key.virtualKeyCode {
					case windowsVirtualKeyUp:
						pending = bytes.Repeat([]byte("\x1b[A"), repeats)
					case windowsVirtualKeyDown:
						pending = bytes.Repeat([]byte("\x1b[B"), repeats)
					}
				}
				continue
			}
			if value >= 0xD800 && value <= 0xDBFF {
				high = value
				continue
			}
			r := rune(value)
			if high != 0 {
				r = utf16.DecodeRune(rune(high), r)
				high = 0
			}
			for i := 0; i < max(1, int(record.key.repeatCount)); i++ {
				pending = utf8.AppendRune(pending, r)
			}
		}
	}
}
