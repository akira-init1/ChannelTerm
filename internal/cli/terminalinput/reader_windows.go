//go:build windows

package terminalinput

import (
	"context"
	"fmt"
	"io"
	"runtime"
	"time"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

const windowsInputRecordBatch = 32

var (
	windowsKernel32         = windows.NewLazySystemDLL("kernel32.dll")
	windowsPeekConsoleInput = windowsKernel32.NewProc("PeekConsoleInputW")
	cancelSynchronousIO     = windowsKernel32.NewProc("CancelSynchronousIo")
	windowsReadConsoleInput = windowsKernel32.NewProc("ReadConsoleInputW")
)

// windowsConsoleReader preserves the console host's VT translation for normal
// input while intercepting a queued Esc key record before ReadConsole. Some
// Windows Console paths do not reliably surface a bare Esc through the stream
// API; the explicit record mapping guarantees byte 0x1b to the controller.
type windowsConsoleReader struct {
	events               windowsConsoleEventSource
	pendingBytes         []byte
	pendingHighSurrogate uint16
}

type windowsConsoleEventSource interface {
	Wait(context.Context) error
	Peek() ([]windowsInputRecord, error)
	Consume(int) error
	ReadUTF16(context.Context, int) ([]uint16, error)
}

type win32ConsoleEventSource struct {
	handle windows.Handle
}

func newWindowsConsoleReader(handle windows.Handle) io.Reader {
	return &windowsConsoleReader{events: win32ConsoleEventSource{handle: handle}}
}

func (r *windowsConsoleReader) Read(data []byte) (int, error) {
	return r.ReadContext(context.Background(), data)
}

// ReadContext preserves native VT translation and cancels an outstanding
// console wait or synchronous ReadConsole when the attachment ends.
func (r *windowsConsoleReader) ReadContext(ctx context.Context, data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if len(r.pendingBytes) > 0 {
			count := copy(data, r.pendingBytes)
			r.pendingBytes = r.pendingBytes[count:]
			return count, nil
		}

		if r.pendingHighSurrogate == 0 {
			if err := r.events.Wait(ctx); err != nil {
				return 0, err
			}
		}
		records, err := r.events.Peek()
		if err != nil {
			return 0, err
		}
		plan := windowsEscapePlan(records)
		if plan.escapeRepeats > 0 || plan.controlCRepeats > 0 {
			if err := r.events.Consume(plan.discardRecords); err != nil {
				return 0, err
			}
			repeats := plan.escapeRepeats
			value := byte(0x1B)
			if plan.controlCRepeats > 0 {
				repeats = plan.controlCRepeats
				value = 0x03
			}
			r.pendingBytes = make([]byte, repeats)
			for index := range r.pendingBytes {
				r.pendingBytes[index] = value
			}
			continue
		}
		readLimit := windowsInputRecordBatch
		if plan.readSingleUTF16 {
			readLimit = 1
		}
		if plan.discardRecords > 0 {
			if err := r.events.Consume(plan.discardRecords); err != nil {
				return 0, err
			}
			continue
		}
		characters, err := r.events.ReadUTF16(ctx, readLimit)
		if err != nil {
			return 0, err
		}
		r.appendUTF16(characters)
	}
}

// appendUTF16 converts complete console UTF-16 input to buffered UTF-8 while
// retaining a trailing high surrogate for the next ReadConsole result.
func (r *windowsConsoleReader) appendUTF16(characters []uint16) {
	if r.pendingHighSurrogate != 0 {
		characters = append([]uint16{r.pendingHighSurrogate}, characters...)
		r.pendingHighSurrogate = 0
	}
	if len(characters) > 0 && characters[len(characters)-1] >= 0xD800 && characters[len(characters)-1] <= 0xDBFF {
		r.pendingHighSurrogate = characters[len(characters)-1]
		characters = characters[:len(characters)-1]
	}
	for _, value := range utf16.Decode(characters) {
		r.pendingBytes = utf8.AppendRune(r.pendingBytes, value)
	}
}

func (s win32ConsoleEventSource) Wait(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		status, err := windows.WaitForSingleObject(s.handle, 50)
		if err != nil {
			return fmt.Errorf("wait for console input: %w", err)
		}
		if status != uint32(windows.WAIT_TIMEOUT) {
			return nil
		}
	}
}

func (s win32ConsoleEventSource) Peek() ([]windowsInputRecord, error) {
	records := make([]windowsInputRecord, windowsInputRecordBatch)
	var count uint32
	result, _, callErr := windowsPeekConsoleInput.Call(
		uintptr(s.handle),
		uintptr(unsafe.Pointer(&records[0])),
		uintptr(len(records)),
		uintptr(unsafe.Pointer(&count)),
	)
	if result == 0 {
		return nil, windowsConsoleCallError("peek console input", callErr)
	}
	return records[:count], nil
}

func (s win32ConsoleEventSource) Consume(count int) error {
	if count == 0 {
		return nil
	}
	records := make([]windowsInputRecord, count)
	var consumed uint32
	result, _, callErr := windowsReadConsoleInput.Call(
		uintptr(s.handle),
		uintptr(unsafe.Pointer(&records[0])),
		uintptr(len(records)),
		uintptr(unsafe.Pointer(&consumed)),
	)
	if result == 0 {
		return windowsConsoleCallError("read console input", callErr)
	}
	if consumed != uint32(count) {
		return fmt.Errorf("read console input: consumed %d of %d queued records", consumed, count)
	}
	return nil
}

func (s win32ConsoleEventSource) ReadUTF16(ctx context.Context, limit int) ([]uint16, error) {
	// A navigation or partial UTF-16 record can wake a wait without completing
	// ReadConsole. Cancel only this reader's synchronous I/O. Pin the thread
	// until its cancellation callback has joined so it cannot cancel later work.
	if ctx.Done() != nil {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		thread, err := windows.OpenThread(windows.THREAD_TERMINATE, false, windows.GetCurrentThreadId())
		if err != nil {
			return nil, err
		}
		defer windows.CloseHandle(thread)
		finished, joined := make(chan struct{}), make(chan struct{})
		stop := context.AfterFunc(ctx, func() {
			defer close(joined)
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			for {
				cancelSynchronousIO.Call(uintptr(thread))
				select {
				case <-finished:
					return
				case <-tick.C:
				}
			}
		})
		defer func() {
			close(finished)
			if !stop() {
				<-joined
			}
		}()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	characters := make([]uint16, limit)
	var count uint32
	if err := windows.ReadConsole(s.handle, &characters[0], uint32(len(characters)), &count, nil); err != nil {
		return nil, fmt.Errorf("read console input: %w", err)
	}
	return characters[:count], nil
}

func windowsConsoleCallError(operation string, err error) error {
	if err == nil || err == windows.ERROR_SUCCESS {
		return fmt.Errorf("%s failed", operation)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

// DiscardQueued runs after the sole console reader has joined. Clear both its
// UTF-8 tail and the native event queue before soliciting a fresh confirmation.
func (r *windowsConsoleReader) DiscardQueued(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.pendingBytes = nil
	r.pendingHighSurrogate = 0
	source, ok := r.events.(win32ConsoleEventSource)
	if !ok {
		return fmt.Errorf("native console queue unavailable")
	}
	result, _, err := flushConsoleInput.Call(uintptr(source.handle))
	if result == 0 {
		return windowsConsoleCallError("discard queued console input", err)
	}
	return nil
}
