package command

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
)

func TestAgentInstancesReportsPublicPresenceOnly(t *testing.T) {
	host := newAttachTestHost(t)
	defer host.close()
	a, closeA := newAttachTestAgent(t, host.server.URL)
	defer closeA()
	b, closeB := newAttachTestAgent(t, host.server.URL)
	defer closeB()
	t.Setenv(httpAuthTokenEnvVar, "ctm_fixture")
	var output bytes.Buffer
	args := []string{"instances", "--endpoint", host.server.URL, "--agent", "CL-abcdef0123456789abcdef0123456789"}
	if err := runAgent(t.Context(), args, nil, &output); err != nil {
		t.Fatal(err)
	}
	var rows []app.ClientInstance
	if err := json.Unmarshal(output.Bytes(), &rows); err != nil || len(rows) != 2 || rows[0].ID == rows[1].ID {
		t.Fatalf("unexpected presence list: count %d, error %v", len(rows), err)
	}
	if strings.Contains(output.String(), a.proof.Secret) || strings.Contains(output.String(), b.proof.Secret) {
		t.Fatal("CLI output included a private proof")
	}
	t.Setenv(httpAuthTokenEnvVar, "fixture-agent")
	if err := runAgent(t.Context(), args, nil, &output); err == nil {
		t.Fatal("Agent credential accepted for operator command")
	}
}
