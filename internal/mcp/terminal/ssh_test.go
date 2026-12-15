package terminal

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestSSHOpenErrorGuidesLocalLogin(t *testing.T) {
	cfg := sshtransport.Config{User: "user", Host: "board.example", Port: 2222}
	endpoint := "http://127.0.0.1:37999/mcp"
	for _, tc := range []struct {
		stage      string
		cause      error
		code, want string
		handoff    bool
	}{
		{"identity", &config.MissingSSHIdentity{Name: "vendor_key"}, "ssh_identity_missing", "vendor_key", false},
		{"identity", sshtransport.ErrNoLoginIdentity, "ssh_login_required", "password", true},
		{"identity", sshtransport.ErrPassphraseRequired, "ssh_passphrase_required", "passphrase", true},
		{"identity", errors.New("malformed"), "ssh_identity_invalid", "unusable", false},
		{"host-key", &knownhosts.KeyError{}, "ssh_host_key_unknown", "verification", true},
		{"host-key", os.ErrNotExist, "ssh_host_key_unknown", "verification", true},
		{"host-key", &knownhosts.KeyError{Want: []knownhosts.KnownKey{{}}}, "ssh_host_key_changed", "host key changed", true},
		{"host-key", errors.New("revoked"), "ssh_host_key_invalid", "trust", false},
		{"authentication", errors.New("denied"), "ssh_authentication_failed", "board password", true},
		{"connect", errors.New("connection refused"), "ssh_connect_failed", "refused", false},
		{"dns", errors.New("no such host"), "ssh_dns_failed", "board.example:2222", false},
		{"connect", context.DeadlineExceeded, "timeout", "board.example:2222", false},
	} {
		err := sshOpenError(cfg, endpoint, &sshtransport.StageError{Stage: tc.stage, Err: tc.cause})
		var coded interface{ ErrorCode() string }
		if !errors.As(err, &coded) || coded.ErrorCode() != tc.code || !errors.Is(err, tc.cause) || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "channelterm ssh user@board.example -p 2222 --endpoint 37999") != tc.handoff {
			t.Errorf("%s: %v", tc.code, err)
		}
	}
	if got := localSSHCommand(cfg, "http://127.0.0.1:37099/mcp"); got != "channelterm ssh user@board.example -p 2222" {
		t.Error(got)
	}
	if got := localSSHCommand(cfg, "http://[::1]:37999/lab"); !strings.HasSuffix(got, "--endpoint 'http://[::1]:37999/lab'") {
		t.Error(got)
	}
	cfg.Host = "board$(example)"
	if got := localSSHCommand(cfg, endpoint); got != "" {
		t.Fatal(got)
	}
	if err := sshOpenError(cfg, endpoint, context.Canceled); err != context.Canceled {
		t.Fatal(err)
	}
}
