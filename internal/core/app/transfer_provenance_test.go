package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestTransferSummaryManagementProjectionDoesNotGrantPrivateStatus(t *testing.T) {
	root := t.TempDir()
	mustWriteDirectoryTestFile(t, filepath.Join(root, "secret-source.txt"), []byte("test"))
	a := managedTestApplication(t, root, managedFileServer(t, 1<<30, false))
	creator := WithClientIdentity(context.Background(), session.ClientIdentity{ID: "CL-agent", Name: "Agent", Kind: "agent", InstanceID: "CI-origin", OperationID: "CU-origin", Entry: "mcp", DeclaredEntry: "cli"})
	creator = WithClientAccess(creator, ClientAccess{Write: true})
	creator = WithCredentialGeneration(creator, config.CredentialGenerationTag("creator-issuance"))
	grantTestProfileUpload(t, a, creator)
	// Direct composition uses a real registered instance, as adapters do.
	_, proof := registerInstance(t, a, creator)
	creator, err := a.BindClientInstance(WithInstanceProof(creator, proof), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	status := managedWait(t, a, creator, TransferRequest{RequestID: "source", Direction: "send", Transport: "sftp", SSHProfile: "board", Sources: []string{"secret-source.txt"}, Destination: "/private-destination", Mode: "files"})
	reader := WithCredentialGeneration(WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: "CL-reader", Kind: "user"}), ClientAccess{Manage: true}), "reader-issuance")
	if rows, err := a.ListFileTransfers(WithClientAccess(reader, ClientAccess{})); err != nil || len(rows) != 0 {
		t.Fatalf("ordinary reader received another owner's inventory: %+v %v", rows, err)
	}
	summaries, err := a.ListFileTransfers(reader)
	if err != nil || len(summaries) != 1 || summaries[0].Client != status.Client || summaries[0].ID != status.ID {
		t.Fatalf("summary: %+v %v", summaries, err)
	}
	data, _ := json.Marshal(summaries)
	for _, secret := range []string{"secret-source", "private-destination", root, "ssh_profile", proof.Secret} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("leaked %q", secret)
		}
	}
	if _, err = a.FileTransferStatus(reader, status.ID, false, 0); err == nil {
		t.Fatal("public listing granted private status")
	}
	if _, err = a.FileTransferStatus(reader, status.ID, true, 0); err == nil {
		t.Fatal("public listing granted cancellation")
	}
	summaries[0].Client.Name = "mutated"
	again, _ := a.ListFileTransfers(reader)
	if again[0].Client.Name == "mutated" {
		t.Fatal("snapshot aliases state")
	}
}

func TestTransferReporterKeepsLeaseInitiatorAcrossRequests(t *testing.T) {
	a, _, _ := instanceFixture(t)
	ctx := controlTestClient(t, a, "CL-original", "agent")
	origin := ClientIdentityFromContext(ctx)
	idle, err := a.SessionControl(ctx, "board")
	if err != nil {
		t.Fatal(err)
	}
	ctx = WithControlProof(ctx, controlProof(idle))
	lease, err := a.AcquireLease(ctx, "board", "owner", LeaseTypeFileTransfer)
	if err != nil {
		t.Fatal(err)
	}
	defer a.ReleaseLease(WithLocalOperator(t.Context()), "board", "owner")
	otherInstance := WithControlProof(controlTestClient(t, a, origin.ID, origin.Kind), lease.Control)
	for _, rejected := range []context.Context{t.Context(), ctx, otherInstance, WithClientAccess(ctx, ClientAccess{})} {
		if err := a.ReportFileTransferEvent(rejected, "board", "owner", lease.TransferID, session.EventFileTransferProgress, "user", map[string]any{"sent": int64(999)}); err == nil {
			t.Fatal("report accepted without the active writer's instance and control")
		}
	}
	active := WithControlProof(ctx, lease.Control)
	later := origin
	later.OperationID = "CU-later"
	active = WithClientIdentity(active, later)
	err = a.ReportFileTransferEvent(active, "board", "owner", lease.TransferID, session.EventFileTransferProgress, "system", map[string]any{"sent": int64(1)})
	if err != nil {
		t.Fatal(err)
	}
	observer := WithLocalOperator(t.Context())
	events, err := a.ReadSessionEvents(observer, "board", nil, 20)
	if err != nil || events.Events[len(events.Events)-1].Client != origin || events.Events[len(events.Events)-1].Actor != origin.Kind {
		t.Fatalf("origin replaced: %+v %v", events, err)
	}
	metadata := map[string]any{"checkpoint_id": strings.Repeat("a", 24), "checkpoint_origin": map[string]any{"client_id": "CL-earlier", "kind": "user", "secret": "private-secret"}, "resumed": true}
	if err = a.ReportFileTransferEvent(active, "board", "owner", lease.TransferID, session.EventFileTransferProgress, "user", metadata); err != nil {
		t.Fatal(err)
	}
	events, _ = a.ReadSessionEvents(observer, "board", nil, 20)
	last := events.Events[len(events.Events)-1]
	if last.Client != origin {
		t.Fatal("checkpoint report replaced current initiator")
	}
	encoded, _ := json.Marshal(last)
	if strings.Contains(string(encoded), "private-secret") || !strings.Contains(string(encoded), "CL-earlier") {
		t.Fatal("unsafe checkpoint projection")
	}
}

func TestTransferReportRejectsStaleRegistrationAndExpiredLease(t *testing.T) {
	a, _, _ := instanceFixture(t)
	ctx := WithLocalOperator(t.Context())
	lease, err := a.AcquireLease(ctx, "board", "owner", LeaseTypeFileTransfer)
	if err != nil {
		t.Fatal(err)
	}
	defer a.ReleaseLease(ctx, "board", "owner")
	terminal, ref, _ := a.manager.GetWithReference("board")
	metadata := map[string]any{"transferred": int64(5)}
	if err := a.reportTransferEvent(terminal, ref+"-old", clientLeaseOwner("owner"), lease.TransferID, session.EventFileTransferProgress, "system", metadata, nil); !errors.Is(err, ErrLeaseNotOwned) {
		t.Fatalf("report on old registration: %v", err)
	}
	// Delay the timer callback so wall-clock expiry alone must reject the report.
	a.leases.mu.Lock()
	a.leases.stopExpiryLocked("board")
	lease.ExpiresAt = time.Now().Add(-time.Second)
	a.leases.leases["board"] = lease
	a.leases.mu.Unlock()
	if err := a.ReportFileTransferEvent(ctx, "board", "owner", lease.TransferID, session.EventFileTransferProgress, "user", metadata); !errors.Is(err, ErrLeaseNotOwned) {
		t.Fatalf("report on expired lease: %v", err)
	}
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	if got := a.leases.fileTransfers["board"].transferred; got != 0 {
		t.Fatalf("rejected report changed progress to %d", got)
	}
}

func TestCheckpointOriginSurvivesReloadAndRejectsUnboundedClaims(t *testing.T) {
	root := filepath.Join(t.TempDir(), "jobs")
	source := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(source, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	origin := session.ClientIdentity{ID: "CL-agent", Name: "Original", Kind: "agent", InstanceID: "CI-original", OperationID: "CU-original"}
	ctx := WithClientIdentity(context.Background(), origin)
	c, err := CreateTransferCheckpoint(ctx, root, "send", source, "/tmp/output", "test-peer", CheckpointTarget{Registration: "ABCDEFGHIJKLMNOPQRSTUVWXYZ"}, FileTransferWireBase64)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := ReadTransferCheckpoint(root, c.ID)
	if err != nil || saved.Origin != origin {
		t.Fatalf("origin lost: %+v %v", saved, err)
	}
	saved.Origin.Name = strings.Repeat("x", 129)
	if err = saveTransferCheckpoint(filepath.Join(root, c.ID), saved); err != nil {
		t.Fatal(err)
	}
	if _, err = ReadTransferCheckpoint(root, c.ID); err == nil {
		t.Fatal("oversize local claim accepted")
	}
	saved.Origin = session.ClientIdentity{}
	if err = saveTransferCheckpoint(filepath.Join(root, c.ID), saved); err != nil {
		t.Fatal(err)
	}
	if old, err := ReadTransferCheckpoint(root, c.ID); err != nil || old.Origin != (session.ClientIdentity{}) {
		t.Fatal("legacy unknown origin", err)
	}
}

func TestCheckpointEventMetadataRejectsMalformedClaims(t *testing.T) {
	for name, metadata := range map[string]map[string]any{
		"invalid ID":         {"checkpoint_id": "bad"},
		"invalid resumed":    {"resumed": "true"},
		"missing checkpoint": {"checkpoint_origin": session.ClientIdentity{}},
		"wrong origin type":  {"checkpoint_id": strings.Repeat("a", 24), "checkpoint_origin": "bad"},
		"unbounded origin":   {"checkpoint_id": strings.Repeat("a", 24), "checkpoint_origin": map[string]any{"name": strings.Repeat("x", 129)}},
		"unsafe label":       {"checkpoint_id": strings.Repeat("a", 24), "checkpoint_origin": map[string]any{"name": "bad\nlabel"}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := normalizeCheckpointEventMetadata(metadata); err == nil {
				t.Fatal("malformed checkpoint claim accepted")
			}
		})
	}
}

func TestHumanInterruptSSHTransferIsExactAndPublic(t *testing.T) {
	a, _, _ := instanceFixture(t)
	user := controlTestClient(t, a, "CL-human", "user")
	agent := controlTestClient(t, a, "CL-agent", "agent")
	id := "FT-abcdefghijklmnopqrst"
	var cancelled atomic.Int32
	a.transfers.runs = map[string]*transferRun{id: {status: TransferStatus{ID: id, State: "running", Transport: "sftp", ResolvedPath: "/private/path"}, request: TransferRequest{Transport: "sftp", Direction: "send"}, owner: resultOwner{clientID: "CL-agent", credential: "agent-issuance"}, cancel: func() { cancelled.Add(1) }}}
	for _, ctx := range []context.Context{agent, WithClientAccess(user, ClientAccess{Write: true}), context.Background()} {
		if _, err := a.InterruptSSHFileTransfer(ctx, id); !errors.Is(err, ErrClientPermissionDenied) {
			t.Fatalf("permission: %v", err)
		}
	}
	if cancelled.Load() != 0 {
		t.Fatal("unauthorized cancellation")
	}
	for range 2 {
		result, err := a.InterruptSSHFileTransfer(user, id)
		if err != nil || result.State != "running" || result.StopReason != "user_interrupted" {
			t.Fatalf("%+v %v", result, err)
		}
		data, _ := json.Marshal(result)
		if strings.Contains(string(data), "private") {
			t.Fatal("private path exposed")
		}
	}
	// A late cancellation stays on the old immutable ID, never the new worker.
	a.transfers.runs[id].update(func(s *TransferStatus) { s.State = "completed" })
	a.transfers.runs["FT-successorabcdefghijk"] = &transferRun{cancel: func() { t.Error("successor cancelled") }}
	result, err := a.InterruptSSHFileTransfer(user, id)
	if err != nil || result.State != "completed" {
		t.Fatalf("completion race: %+v %v", result, err)
	}
	a.transfers.runs[id].request.Transport = "serial"
	if _, err = a.InterruptSSHFileTransfer(user, id); err == nil {
		t.Fatal("serial bypassed Session takeover")
	}
	if _, err = a.InterruptSSHFileTransfer(user, "FT-missingabcdefghijkl"); err == nil {
		t.Fatal("unknown task accepted")
	}
}
