package app

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestAnonymousObserverCannotReadLocalOperatorTransfer(t *testing.T) {
	a, _, _ := instanceFixture(t)
	const id = "FT-private-test"
	a.transfers.runs = map[string]*transferRun{id: {owner: resultOwner{local: true}, status: TransferStatus{ID: id, ResolvedPath: "/private/fixture"}}}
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

func TestSerialFilesRequireTheCurrentRegistrationAndDirection(t *testing.T) {
	root := t.TempDir()
	a := managedTestApplication(t, root, managedFileServer(t, 1<<30, false))
	a.configPath = filepath.Join(t.TempDir(), "file.toml")
	peer := newFileTransferTestSession(nil)
	peer.wire = FileTransferWireBase64
	board := managedSerialFixture{newFakeConnectedSession("board"), peer}
	if err := board.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.RegisterWithMetadata(board, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
		t.Fatal(err)
	}
	_, ref, _ := a.manager.GetWithReference("board")
	registration, _ := a.manager.RegistrationIdentity("board", ref)
	tag := config.CredentialGenerationTag("test-issuance")
	ctx := WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: "CL-test", Kind: "agent"}), ClientAccess{Write: true})
	ctx = WithCredentialGeneration(ctx, tag)
	_, proof := registerInstance(t, a, ctx)
	ctx, err := a.BindClientInstance(WithInstanceProof(ctx, proof), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	ctx = ExternalControl(ctx)
	mustWriteDirectoryTestFile(t, filepath.Join(root, "source"), []byte("serial fixture"))
	q := TransferRequest{RequestID: "ungranted", Direction: "send", Transport: "serial", SessionID: "board", Sources: []string{"source"}, Destination: "/out"}
	for _, target := range []string{"absent", "board"} {
		q.SessionID = target
		if result, err := a.StartFileTransfer(ctx, q); !errors.Is(err, ErrClientPermissionDenied) || result.ID != "" {
			t.Fatalf("Host write alone returned %+v, %v for %q", result, err, target)
		}
	}
	grant := config.FilePermission{ClientID: "CL-test", CredentialGeneration: tag, Protocol: "serial", Direction: "send"}
	publish := func(generation string, permission config.FilePermission) error {
		t.Helper()
		cfg := config.File{FileTransfer: config.FileTransfer{Root: root, LiveSessions: map[string]config.LiveFilePolicy{
			"board": {RegistrationGeneration: generation, Allow: []config.FilePermission{permission}},
		}}}
		if err := config.Save(a.configPath, cfg); err != nil {
			t.Fatal(err)
		}
		return a.ImportFileGrants(transferOperator(t.Context()))
	}
	if err := publish(registration, grant); err != nil {
		t.Fatal(err)
	}
	idle, err := a.SessionControlProof(ctx, "board")
	if err != nil {
		t.Fatal(err)
	}
	ctx = WithControlProof(ctx, idle)
	wrong := grant
	wrong.Protocol = "sftp"
	if err := publish(registration, wrong); err == nil {
		t.Fatal("accepted an SSH protocol for a serial resource")
	}
	if err := publish("SER-stale", grant); err == nil {
		t.Fatal("accepted a stale registration")
	}
	for _, id := range []string{"board", ref} {
		q.SessionID, q.Direction = id, "receive"
		q.Sources, q.Destination = []string{"/out"}, "received"
		if _, err := a.StartFileTransfer(ctx, q); !errors.Is(err, ErrClientPermissionDenied) {
			t.Fatal("download inherited upload permission", err)
		}
		q.Direction = "send"
		q.Sources, q.Destination = []string{"source"}, "/out"
		if _, err := a.StartFileTransfer(WithCredentialGeneration(ctx, config.CredentialGenerationTag("rotated")), q); !errors.Is(err, ErrClientPermissionDenied) {
			t.Fatal("replacement credential inherited upload permission", err)
		}
	}
	q.RequestID = "granted"
	if s := managedWait(t, a, ctx, q); s.State != "completed" {
		t.Fatalf("explicit upload permission failed: %+v", s)
	}
	old, ok := a.manager.Remove("board")
	if !ok {
		t.Fatal("original registration missing")
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	next := newFakeConnectedSession("board")
	if err := next.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.RegisterWithMetadata(next, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
		t.Fatal(err)
	}
	q.RequestID, q.SessionID = "replacement", "board"
	if _, err := a.StartFileTransfer(ctx, q); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("replacement serial registration inherited file permission", err)
	}
}

func TestOrdinarySerialFileStartOwnsOnlyItsOriginalTask(t *testing.T) {
	root := t.TempDir()
	a := managedTestApplication(t, root, managedFileServer(t, 0, false))
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	agent, token, err := store.AddAgent("test", "serial files")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetWriteAllowed(agent.ID, true); err != nil {
		t.Fatal(err)
	}
	ctx, finish, err := NewHostCredentials(store).Authenticate(t.Context(), token)
	if err != nil || ctx == nil {
		t.Fatal(err)
	}
	defer finish()
	ctx = ExternalControl(ctx)
	peer := newFileTransferTestSession(nil)
	peer.wire = FileTransferWireBase64
	board := managedSerialFixture{newFakeConnectedSession("board"), peer}
	if err := board.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.RegisterWithMetadata(board, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
		t.Fatal(err)
	}
	ref, _ := a.manager.Reference(board.ID())
	mustWriteDirectoryTestFile(t, filepath.Join(root, "source"), []byte("fixture"))
	q := TransferRequest{RequestID: "standard", SessionID: ref, Direction: "send", Transport: "serial", Sources: []string{"source"}, Destination: "/out"}
	if _, err := a.StartFileTransfer(ctx, q); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("missing direction grant", err)
	}
	grant := config.FilePermission{ClientID: agent.ID, CredentialGeneration: credentialGeneration(ctx), Protocol: "serial", Direction: "send"}
	a.transfers.live = map[string]fileGrant{ref: {grant: true}}
	if _, err := a.StartFileTransfer(WithControlProof(ctx, ControlProof{Version: "obsolete"}), q); err == nil {
		t.Fatal("discarded an explicit constraint")
	}
	if err := a.CheckSessionControl(ctx, ref); !errors.Is(err, ErrControlRequired) {
		t.Fatal("file grant authorized terminal control", err)
	}
	user := controlTestClient(t, a, "human", "user")
	changeGeneration := func(ctx context.Context, key config.ManualConnection) (context.Context, func() error, error) {
		idle, err := a.SessionControl(user, ref)
		if err != nil {
			t.Fatal(err)
		}
		active, err := a.BeginControl(user, ref, controlProof(idle))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.EndControl(user, ref, controlProof(active)); err != nil {
			t.Fatal(err)
		}
		return a.guardConnection(ctx, key)
	}
	if r, err := a.reserveFileTransfer(ctx, q, "queued", changeGeneration); !errors.Is(err, ErrControlStale) || r != nil {
		t.Fatal("queued file submission crossed a control generation", r, err)
	}
	status := managedWait(t, a, ctx, q)
	if status.State != "completed" || status.Client.ID != agent.ID || status.Client.InstanceID != "" || status.SHA256 == "" {
		t.Fatalf("ordinary file task: %+v", status)
	}
	if got, err := a.StartFileTransfer(ctx, q); err != nil || got.ID != status.ID {
		t.Fatal("unexpected replay", got, err)
	}
	if _, held, err := a.LeaseStatus(ref); err != nil || held || peer.shellActive {
		t.Fatal("file worker failed to release its stream", err)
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
	secondToken, _, err := store.RotateAgent(agent.ID)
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
	parentOwner, ok := resultOwnerFromContext(ctx)
	if !ok {
		t.Fatal("parent has no owner identity")
	}
	childOwner := parentOwner
	childOwner.delegation = child.ID
	ref, _ := a.manager.Reference("board")
	a.transfers.runs = map[string]*transferRun{
		"parent": {owner: parentOwner, request: TransferRequest{SessionID: ref}, status: TransferStatus{ID: "parent"}},
		"child":  {owner: childOwner, request: TransferRequest{SessionID: ref}, status: TransferStatus{ID: "child"}},
	}
	list, err := a.ListFileTransfers(delegated)
	if err != nil || len(list) != 1 || list[0].ID != "child" {
		t.Fatal("delegated inventory crossed task ownership", list, err)
	}
	if _, err := a.FileTransferStatus(delegated, "parent", false, 0); err == nil {
		t.Fatal("delegation inherited parent task details")
	}
}

func TestTransferResultsRespectTheCurrentOperationRegistration(t *testing.T) {
	a, _, _ := instanceFixture(t)
	admin := WithClientIdentity(t.Context(), session.ClientIdentity{ID: "manager", Kind: "user"})
	admin = WithCredentialGeneration(WithClientAccess(admin, ClientAccess{Write: true, Manage: true}), "issued")
	_, proof := registerInstance(t, a, admin)
	use, err := a.SetClientUse(admin, proof, "work", "board", "operation")
	if err != nil {
		t.Fatal(err)
	}
	operationProof := proof
	operationProof.UseID = use.ID
	scoped, err := a.BindClientInstance(WithInstanceProof(admin, operationProof), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	board, _ := a.manager.Reference("board")
	other, _ := a.manager.Reference("other")
	owner, _ := resultOwnerFromContext(admin)
	retry := TransferRequest{RequestID: "profile", Transport: "sftp", Direction: "send", SSHProfile: "independent", Destination: "/out", Sources: []string{"file"}}
	args, err := json.Marshal(retry)
	if err != nil {
		t.Fatal(err)
	}
	admitted := make(chan struct{})
	close(admitted)
	a.transfers.runs = map[string]*transferRun{
		"board":   {owner: owner, request: TransferRequest{SessionID: board}, status: TransferStatus{ID: "board"}},
		"other":   {owner: owner, request: TransferRequest{SessionID: other}, status: TransferStatus{ID: "other"}},
		"profile": {owner: owner, request: retry, fingerprint: string(args), admitted: admitted, status: TransferStatus{ID: "profile"}},
		"foreign": {owner: resultOwner{clientID: "other"}, request: TransferRequest{SessionID: board}, status: TransferStatus{ID: "foreign"}},
	}
	for _, r := range a.transfers.runs {
		r.cancel = func() { t.Fatal("out-of-scope transfer was cancelled") }
	}
	rows, err := a.ListFileTransfers(admin)
	if err != nil || len(rows) != 4 {
		t.Fatalf("account inventory: %v, %v", rows, err)
	}
	rows, err = a.ListFileTransfers(scoped)
	if err != nil || len(rows) != 1 || rows[0].ID != "board" {
		t.Fatalf("operation inventory: %v, %v", rows, err)
	}
	if s, err := a.FileTransferStatus(scoped, "board", false, 0); err != nil || s.ID != "board" {
		t.Fatal("original result unavailable", err)
	}
	for _, id := range []string{"profile", "other", "foreign", "absent"} {
		for _, cancel := range []bool{false, true} {
			if _, err := a.FileTransferStatus(scoped, id, cancel, 0); !errors.Is(err, errUnknownTransfer) {
				t.Fatalf("id=%s cancel=%v: %v", id, cancel, err)
			}
		}
	}
	if _, err := a.StartFileTransfer(scoped, retry); !errors.Is(err, errUnknownTransfer) {
		t.Fatalf("scoped request retrieved an independent profile receipt: %v", err)
	}
	if s, err := a.StartFileTransfer(admin, retry); err != nil || s.ID != "profile" {
		t.Fatal("credential-level retry lost its receipt", err)
	}
	synctest.Test(t, func(t *testing.T) {
		run := a.transfers.runs["board"]
		run.done = make(chan struct{})
		result := make(chan error, 1)
		go func() {
			status, err := a.FileTransferStatus(context.WithoutCancel(scoped), "board", false, time.Second)
			if status.ID != "" {
				t.Errorf("wait returned private status after its operation ended")
			}
			result <- err
		}()
		synctest.Wait()
		if err := a.EndClientUse(admin, proof, use.ID); err != nil {
			t.Fatal(err)
		}
		close(run.done)
		if err := <-result; !errors.Is(err, ErrClientInstance) {
			t.Fatalf("scope lost while waiting: %v", err)
		}
	})
	if rows, err := a.ListFileTransfers(scoped); !errors.Is(err, ErrClientInstance) || len(rows) != 0 {
		t.Fatal("ended operation returned an inventory", rows, err)
	}
}
