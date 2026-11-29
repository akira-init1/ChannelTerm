package terminalinput

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

// TestReadSelectionKeyboard verifies both VT arrow encodings, bounds, and
// leaving subsequent input for the confirmation prompt.
func TestReadSelectionKeyboard(t *testing.T) {
	input := strings.NewReader("\x1b[A\x1b[B\x1bOB\x1b[B\x1b[1;2A\x1b[C\ryes\r")
	var visited []int
	index, err := readSelection(input.ReadByte, 3, func(index int) error {
		visited = append(visited, index)
		return nil
	})
	if err != nil || index != 1 || !slices.Equal(visited, []int{0, 1, 2, 1}) {
		t.Fatalf("selection=%d, visited=%v, err=%v", index, visited, err)
	}
	remaining, err := io.ReadAll(input)
	if err != nil || string(remaining) != "yes\r" {
		t.Fatalf("remaining input=%q, err=%v", remaining, err)
	}
}

// TestReadSelectionAbort covers keyboard cancellation and interrupted input.
func TestReadSelectionAbort(t *testing.T) {
	for _, tc := range []struct {
		input string
		err   error
	}{
		{"\x1b[Bq\r", nil},
		{"\x1b[\x03", context.Canceled},
		{"\x04", io.EOF},
		{"\x1b[", io.EOF},
	} {
		index, err := readSelection(strings.NewReader(tc.input).ReadByte, 3, func(int) error { return nil })
		if index != -1 || !errors.Is(err, tc.err) {
			t.Errorf("input=%q, selection=%d, err=%v", tc.input, index, err)
		}
	}
}
