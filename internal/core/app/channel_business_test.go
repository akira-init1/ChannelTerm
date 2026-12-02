package app

import (
	"path/filepath"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func TestBusinessFileGrantRequiresExactPublishedRoot(t *testing.T) {
	root := t.TempDir()
	send := config.FilePermission{ClientID: "agent", CredentialGeneration: "issuance", Protocol: "sftp", Direction: "send"}
	receive := send
	receive.Direction = "receive"
	manual := fileGrant{receive: true}
	active := map[string]activeBusinessGrant{"agent": {generation: "issuance", grant: config.SSHBusinessGrant{Root: root, SFTPSend: true}}}
	for _, tc := range []struct {
		root string
		send bool
	}{
		{root, true}, {t.TempDir(), false}, {"", false},
		{root + string(filepath.Separator) + "alias" + string(filepath.Separator) + "..", false},
	} {
		live := combinedFileGrant(manual, active, tc.root)
		if live[send] != tc.send || !live[receive] || manual[send] {
			t.Fatal("root or manual grant changed", tc, live)
		}
	}
}

func TestManualAndBusinessTerminalGrantHaveContinuousLifetime(t *testing.T) {
	const ref = "SSH-1"
	p := connectionAccess{business: map[string]map[string]activeBusinessGrant{
		ref: {"agent": {generation: "issuance", grant: config.SSHBusinessGrant{Read: true}}},
	}}
	manual := config.TerminalAccessRule{Read: map[string]string{"agent": "issuance"}}
	p.publishTerminalPolicyLocked(ref, manual, nil)
	both := p.terminalPolicies[ref].grant("agent", "issuance", terminalObservation)
	if both == nil {
		t.Fatal("missing read permission")
	}
	delete(p.business, ref)
	p.publishTerminalPolicyLocked(ref, manual, nil)
	if both.revoked() || p.terminalPolicies[ref].grant("agent", "issuance", terminalObservation) != both {
		t.Fatal("continuous manual permission was interrupted")
	}
	p.publishTerminalPolicyLocked(ref, config.TerminalAccessRule{}, nil)
	if !both.revoked() {
		t.Fatal("queued work retained the withdrawn permission")
	}
}
