package terminal

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestSSHOpenErrorGuidesLocalLogin(t *testing.T) {
	cfg := sshtransport.Config{User: "user", Host: "board.example", Port: 2222}
	for _, tc := range []struct {
		stage string
		cause error
		want  string
	}{
		{"identity", os.ErrNotExist, "file is missing"},
		{"identity", sshtransport.ErrPassphraseRequired, "passphrase"},
		{"host-key", &knownhosts.KeyError{}, "local verification"},
		{"host-key", &knownhosts.KeyError{Want: []knownhosts.KnownKey{{}}}, "host key changed"},
		{"authentication", errors.New("denied"), "board password"},
	} {
		err := sshOpenError(cfg, &sshtransport.StageError{Stage: tc.stage, Err: tc.cause})
		if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "channelterm ssh user@board.example -p 2222") {
			t.Errorf("%s: %v", tc.stage, err)
		}
	}
	cfg.Host = "board$(example)"
	err := sshOpenError(cfg, &sshtransport.StageError{Stage: "identity", Err: os.ErrNotExist})
	if strings.Contains(err.Error(), cfg.Host) {
		t.Error("unsafe hostname was echoed into a local command")
	}
	for _, cause := range []error{context.Canceled, &sshtransport.StageError{Stage: "connect", Err: errors.New("connection refused")}} {
		if sshOpenError(cfg, cause) != cause {
			t.Errorf("lost original error: %v", cause)
		}
	}
}
