package command

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

type writeReceiptClient struct {
	reply *protocol.CallToolResult
	err   error
	calls []string
}

func (c *writeReceiptClient) CallTool(_ context.Context, request *protocol.CallToolParams) (*protocol.CallToolResult, error) {
	c.calls = append(c.calls, request.Name)
	return c.reply, c.err
}

func (*writeReceiptClient) Close() error { return nil }

func TestAttachmentWritePreservesConfirmedBytesWithoutReplay(t *testing.T) {
	receipt := func(n any) map[string]any { return map[string]any{"bytes_written": n} }
	for _, tc := range []struct {
		name                 string
		count                any
		failed, disconnected bool
		want                 int
		diagnostic           string
	}{
		{"complete", 3, false, false, 3, ""},
		{"confirmed prefix", 1, true, false, 1, "device error"},
		{"all accepted before failure", 3, true, false, 3, "device error"},
		{"before admission", nil, true, false, 0, "device error"},
		{"short success", 2, false, false, 2, io.ErrShortWrite.Error()},
		{"impossible count", 4, true, false, 0, "invalid Host write receipt"},
		{"negative", -1, false, false, 0, "invalid Host write receipt"},
		{"connection lost", nil, false, true, 0, "disconnected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, owner := range []string{"", "fixture-owner"} {
				client := &writeReceiptClient{reply: &protocol.CallToolResult{StructuredContent: receipt(tc.count), IsError: tc.failed}}
				if tc.failed {
					failure := map[string]any{}
					if tc.count != nil {
						failure["result"] = receipt(tc.count)
					}
					client.reply.StructuredContent = failure
					client.reply.Content = []protocol.Content{&protocol.TextContent{Text: "device error"}}
				}
				if tc.disconnected {
					client.err = errors.New("disconnected")
				}
				attachment := &mcpAttachSession{reference: "board", client: client, leaseOwner: owner}
				n, err := attachment.WriteContext(t.Context(), session.WriteRequest{Actor: session.ActorUser, Data: []byte("abc")})
				if n != tc.want || (err == nil) != (tc.diagnostic == "") || err != nil && !strings.Contains(err.Error(), tc.diagnostic) {
					t.Fatalf("returned %d bytes and %v", n, err)
				}
				toolName := "terminal_write"
				if owner != "" {
					toolName = "terminal_write_leased"
				}
				if len(client.calls) != 1 || client.calls[0] != toolName {
					t.Fatal("unexpected device calls", client.calls)
				}
			}
		})
	}
}
