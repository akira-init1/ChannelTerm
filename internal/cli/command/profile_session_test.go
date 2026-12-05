package command

import (
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"testing"
)

func TestProfileAttachmentRequiresMatchingReceiptAndEndpoint(t *testing.T) {
	p := config.SSHConnection{ProfileHeader: config.ProfileHeader{ID: "CP-ssh-0123456789abcdef0123456789abcdef"}, User: "fixture", Host: "example.test"}
	origin := resolvedOrigin(config.UserDefaults{}, p)
	target := sshProfileEndpoint(config.UserDefaults{}, p)
	row := mcpListedSession{ProfileOrigin: origin, Transport: "ssh", Endpoint: target, State: "open", Generation: "first"}
	check := func(rows []mcpListedSession, matched, refused bool) {
		t.Helper()
		got, err := reviewProfileSession(origin, "ssh", target, rows)
		if (got != nil) != matched || (err != nil) != refused {
			t.Fatalf("matched=%t err=%v", got != nil, err)
		}
	}
	check([]mcpListedSession{row}, true, false)
	check([]mcpListedSession{row, row}, false, true)
	other := row
	other.Endpoint = "fixture@other.test:22"
	check([]mcpListedSession{other}, false, true)
	p.Term = new("vt100")
	other = row
	other.ProfileOrigin = resolvedOrigin(config.UserDefaults{}, p)
	check([]mcpListedSession{other}, false, true)
	other.ProfileOrigin = ""
	check([]mcpListedSession{other}, false, false)
}
