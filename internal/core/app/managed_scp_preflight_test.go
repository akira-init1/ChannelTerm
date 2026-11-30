package app

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"
)

// TestManagedSCPPreflightFailsBeforePayload checks capacity and collision
// failures at the managed worker boundary. No sink channel may be opened.
func TestManagedSCPPreflightFailsBeforePayload(t *testing.T) {
	for _, tc := range []struct {
		name, stat, space string
		exit              uint32
		want              string
	}{
		{"capacity unavailable", "missing", "", 127, ErrTransferSpaceUnavailable.Error()},
		{"capacity insufficient", "missing", "0 4096 100 100", 0, ErrTransferSpaceInsufficient.Error()},
		{"dangling symlink", "a1ff 3", "", 0, "already exists"},
		{"existing regular file", "8180 1", "", 0, "already exists"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			mustWriteDirectoryTestFile(t, filepath.Join(root, "source"), []byte("fixture"))
			cfg := fileServerWithRequests(t, false, func(ch gossh.Channel, req *gossh.Request) {
				var command struct{ Command string }
				if req.Type != "exec" || gossh.Unmarshal(req.Payload, &command) != nil {
					t.Error("unexpected SSH request")
					return
				}
				var status uint32
				switch {
				case strings.Contains(command.Command, "stat -f -c"):
					status = tc.exit
					_, _ = io.WriteString(ch, tc.space)
				case strings.Contains(command.Command, "stat -c"):
					_, _ = io.WriteString(ch, tc.stat)
				default:
					t.Errorf("unexpected payload or metadata command")
					status = 1
				}
				_, _ = ch.SendRequest("exit-status", false, gossh.Marshal(struct{ Status uint32 }{status}))
			})
			a := managedTestApplication(t, root, cfg)
			got := managedWait(t, a, context.Background(), TransferRequest{RequestID: "preflight", Direction: "send", Transport: "scp", SSHProfile: "board", Sources: []string{"source"}, Destination: "/out"})
			if got.State != "failed" || !strings.Contains(got.Error, tc.want) {
				t.Fatalf("%s: %s", got.State, got.Error)
			}
		})
	}
}
