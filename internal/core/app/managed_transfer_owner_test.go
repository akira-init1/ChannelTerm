package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestAnonymousObserverCannotReadLocalOperatorTransfer(t *testing.T) {
	a, _, _ := instanceFixture(t)
	const id = "FT-private-test"
	a.transfers.runs = map[string]*transferRun{id: {owner: transferOwner{local: true}, status: TransferStatus{ID: id, ResolvedPath: "/private/fixture"}}}
	observer := WithStdioObserver(t.Context())
	summaries, err := a.ListFileTransfers(observer)
	if err != nil || len(summaries) != 0 {
		t.Fatalf("stdio received local operator inventory: %+v, %v", summaries, err)
	}
	if _, err := a.FileTransferStatus(observer, id, false, 0); err == nil {
		t.Fatal("stdio received private local operator status")
	}
	if status, err := a.FileTransferStatus(WithLocalOperator(t.Context()), id, false, 0); err != nil || status.ID != id {
		t.Fatal("local operator lost its task", status, err)
	}
}

func TestProfileConnectionSettingsDoNotAuthorizeAnExternalTransfer(t *testing.T) {
	a := managedTestApplication(t, t.TempDir(), fileServer(t, false))
	ctx := WithClientIdentity(t.Context(), session.ClientIdentity{ID: "CL-fixture", Kind: "agent"})
	ctx = WithCredentialGeneration(WithClientAccess(ctx, ClientAccess{Write: true}), config.CredentialGenerationTag("fixture"))
	q := TransferRequest{RequestID: "ungranted", Direction: "receive", Transport: "sftp", SSHProfile: "board", Sources: []string{"/private"}, Destination: "out"}
	if _, err := a.StartFileTransfer(ctx, q); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatalf("admission without a profile permission returned %v", err)
	}
}

func TestRotatedCredentialCannotReadRetainedTransfer(t *testing.T) {
	a := managedTestApplication(t, t.TempDir(), managedFileServer(t, 1<<30, false))
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	agent, firstToken, err := store.AddAgent("test", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	identity := session.ClientIdentity{ID: agent.ID, Kind: "agent"}
	client := WithClientAccess(WithClientIdentity(t.Context(), identity), ClientAccess{Write: true})
	original := WithCredentialGeneration(client, config.CredentialGenerationTag(firstToken))
	grantTestProfileUpload(t, a, original)
	// A missing source completes admission and produces a private preflight error.
	q := TransferRequest{RequestID: "same", Direction: "send", Transport: "sftp", SSHProfile: "board", Sources: []string{"missing"}, Destination: "/out"}
	first := managedWait(t, a, original, q)
	secondToken, err := store.RotateAgent(agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, accepted, err := store.Authenticate(firstToken); err != nil || accepted {
		t.Fatal("old credential still authenticates", err)
	}
	if current, accepted, err := store.Authenticate(secondToken); err != nil || !accepted || current.ID != agent.ID {
		t.Fatal("expected a new credential for the original client", err)
	}
	replacement := WithCredentialGeneration(client, config.CredentialGenerationTag(secondToken))
	if _, err := a.FileTransferStatus(replacement, first.ID, false, 0); err == nil {
		t.Fatal("replacement credential inherited private status")
	}
	if _, err := a.StartFileTransfer(replacement, q); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatalf("replacement credential inherited the profile grant: %v", err)
	}
	grantTestProfileUpload(t, a, replacement)
	second := managedWait(t, a, replacement, q)
	if first.ID == second.ID {
		t.Fatal("request ID crossed credential generations")
	}
	for _, reader := range []struct {
		ctx context.Context
		id  string
	}{{original, first.ID}, {replacement, second.ID}} {
		list, err := a.ListFileTransfers(reader.ctx)
		if err != nil || len(list) != 1 || list[0].ID != reader.id {
			t.Fatalf("wrong scoped inventory: %+v, %v", list, err)
		}
	}
	if _, err := a.StartFileTransfer(client, q); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("missing credential issuance admitted", err)
	}
}

func TestDelegatedTaskInventoryCannotSeeParentTasks(t *testing.T) {
	a, ctx, _ := instanceFixture(t)
	ctx = WithCredentialGeneration(WithClientAccess(ctx, ClientAccess{Write: true}), "issued")
	_, proof := registerInstance(t, a, ctx)
	use, err := a.SetClientUse(ctx, proof, "task", "board", "operation")
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := a.DelegateClientInstance(ctx, proof, use.ID)
	if err != nil {
		t.Fatal(err)
	}
	child, cp, err := a.RegisterClientInstance(ctx, InstanceRegistration{Name: "child", Entry: "cli", Delegation: ticket})
	if err != nil {
		t.Fatal(err)
	}
	delegated, err := a.BindClientInstance(WithInstanceProof(ctx, cp), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	parentOwner, ok := transferOwnerFromContext(ctx)
	if !ok {
		t.Fatal("parent has no owner identity")
	}
	childOwner := parentOwner
	childOwner.delegation = child.ID
	a.transfers.runs = map[string]*transferRun{
		"parent": {owner: parentOwner, status: TransferStatus{ID: "parent"}},
		"child":  {owner: childOwner, status: TransferStatus{ID: "child"}},
	}
	list, err := a.ListFileTransfers(delegated)
	if err != nil || len(list) != 1 || list[0].ID != "child" {
		t.Fatal("delegated inventory crossed task ownership", list, err)
	}
	if _, err := a.FileTransferStatus(delegated, "parent", false, 0); err == nil {
		t.Fatal("delegation inherited parent task details")
	}
}
