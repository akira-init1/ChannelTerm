package command

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestEventsSnapshotReturnsOneBoundedBatch(t *testing.T) {
	host := newAttachTestHost(t)
	defer host.close()
	board, _ := host.manager.Get("board")
	board.PublishEvent(session.Event{Type: session.EventFileTransferStarted})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var out bytes.Buffer
	if err := runEvents(ctx, []string{"board", "--snapshot", "--endpoint", host.server.URL, "--max-events", "1"}, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if ctx.Err() != nil || len(lines) != 1 || !json.Valid([]byte(lines[0])) {
		t.Fatalf("unexpected snapshot: %q", out.String())
	}
}
