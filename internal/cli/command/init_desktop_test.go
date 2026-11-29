package command

import (
	"bytes"
	"context"
	"encoding/json"

	"strings"
	"testing"
)

func TestDesktopInitRejectsMalformedAndUnboundedRequests(t *testing.T) {
	for _, data := range []string{`{`, `{"action":"apply","arbitrary_command":"secret"}`, strings.Repeat(" ", 16385), `{"action":"preview","target":{"client":"codex","scope":"user"},"endpoint":"https://example.test"}`} {
		var output bytes.Buffer
		if err := runDesktopInit(context.Background(), nil, strings.NewReader(data), &output); err != nil {
			t.Fatal(err)
		}
		var response desktopInitReply
		if err := json.Unmarshal(output.Bytes(), &response); err != nil || response.OK {
			t.Fatalf("accepted malformed request: %s", output.String())
		}
		if strings.Contains(output.String(), "secret") {
			t.Fatal("request echoed in error")
		}
	}
}
