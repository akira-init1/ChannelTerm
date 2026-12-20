package presentation

import (
	"bytes"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// TestFileTransferPresentationRetainedRefreshDoesNotAccumulateRanges covers
// repeated history refreshes before raw rendering after multiple transfers.
func TestFileTransferPresentationRetainedRefreshDoesNotAccumulateRanges(t *testing.T) {
	var presentation Visibility
	for repeat := 0; repeat < 100; repeat++ {
		for _, cursor := range []uint64{2, 4, 6, 8} {
			typ := session.EventLeaseAcquired
			if cursor == 4 || cursor == 8 {
				typ = session.EventLeaseReleased
			}
			presentation.Observe(session.Event{Type: typ, Metadata: map[string]any{
				"type": "file-transfer", "output_cursor": cursor,
			}})
		}
	}
	if got := len(presentation.ranges); got != 2 {
		t.Fatalf("retained refresh accumulated %d ranges, want 2", got)
	}
	if visible := bytes.Join(presentation.VisibleParts(0, []byte("abXXcdYYef")), nil); string(visible) != "abcdef" {
		t.Fatalf("visible history = %q", visible)
	}
}

func TestVisibilityOverlappingRanges(t *testing.T) {
	var v Visibility
	for _, pair := range [][2]uint64{{6, 10}, {2, 5}, {4, 7}, {10, 11}} {
		v.Observe(session.Event{Type: session.EventTerminalCommandCompleted, Metadata: map[string]any{"hidden_start": pair[0], "hidden_end": pair[1]}})
	}
	for _, tc := range []struct {
		start      session.OutputCursor
		data, want string
	}{
		{0, "abcdefghijklm", "ablm"}, {3, "defghijklm", "lm"}, {1, "bcdef", "b"}, {8, "ijk", ""}, {11, "lm", "lm"},
	} {
		if got := bytes.Join(v.VisibleParts(tc.start, []byte(tc.data)), nil); string(got) != tc.want {
			t.Errorf("offset %d got %q want %q", tc.start, got, tc.want)
		}
	}
}
