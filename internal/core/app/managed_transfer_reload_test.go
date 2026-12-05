package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func transferOperator(ctx context.Context) context.Context {
	return WithClientAccess(WithClientIdentity(ctx, session.ClientIdentity{ID: "operator", Kind: "user"}), ClientAccess{Manage: true})
}

func TestRestartDoesNotPublishProfilePermissionsFromOrdinaryConfig(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	tag := config.CredentialGenerationTag("fixture-issuance")
	permission := config.FilePermission{ClientID: "CL-fixture", CredentialGeneration: tag, Protocol: "sftp", Direction: "send"}
	settings := config.FileTransfer{
		Root: t.TempDir(), SSH: map[string]config.FileTransferSSH{"board": {User: "fixture"}},
		ProfileGrants: map[string]config.ProfileFilePolicy{"board": {
			User: "fixture", HostKey: "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", Allow: []config.FilePermission{permission},
		}},
	}
	a, err := New(Dependencies{Manager: manager, FileTransfer: settings})
	if err != nil {
		t.Fatal(err)
	}
	agent := WithClientIdentity(t.Context(), session.ClientIdentity{Kind: "agent", ID: permission.ClientID})
	ctx := WithCredentialGeneration(WithClientAccess(agent, ClientAccess{Write: true}), tag)
	_, err = a.StartFileTransfer(ctx, TransferRequest{SSHProfile: "board", RequestID: "restored", Transport: "sftp", Direction: "send", Sources: []string{"fixture"}, Destination: "/out"})
	if !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatalf("restored profile permission admitted a new task: %v", err)
	}
}

func TestScopedManagementRevokesImportedProfileWithoutRepublishingOnReload(t *testing.T) {
	root := t.TempDir()
	a := managedTestApplication(t, root, managedFileServer(t, 1<<30, false))
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "auth", "agents.json")}
	agent, token, err := store.AddAgent("fixture", "profile user")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetWriteAllowed(agent.ID, true); err != nil {
		t.Fatal(err)
	}
	a.logins.clients = store
	ctx := WithCredentialGeneration(WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{Kind: "agent", ID: agent.ID}), ClientAccess{Write: true}), config.CredentialGenerationTag(token))
	grantTestProfileUpload(t, a, ctx)
	operator := transferOperator(t.Context())
	q := BusinessGrantRequest{SSHProfile: "board", AgentID: agent.ID, Action: "inspect"}
	view, err := a.ManageBusinessGrants(operator, q)
	if err != nil || view.BlockedBy != "master_valve_closed" || len(view.Effective) != 0 || !slices.Contains(view.Temporary, "file.sftp.send") {
		t.Fatalf("closed valve must preserve the record and suppress effective access: %+v, %v", view, err)
	}
	if _, err := a.ManageMasterValve(operator, "open"); err != nil {
		t.Fatal(err)
	}
	view, err = a.ManageBusinessGrants(operator, q)
	if err != nil || !slices.Equal(view.Effective, []string{"file.sftp.send"}) || view.ProfileTarget.HostKey == "" {
		t.Fatal(view, err)
	}
	pin := *view.ProfileTarget
	q.Action, q.Generation, q.Lifetime, q.Operation = "revoke", view.Generation, "all", "all"
	view, err = a.ManageBusinessGrants(operator, q)
	if err != nil || len(view.Effective)+len(view.Temporary) != 0 {
		t.Fatal(view, err)
	}
	if err := a.ReloadFileTransferConfig(operator); err != nil {
		t.Fatal(err)
	}
	transfer := TransferRequest{RequestID: "denied", Direction: "send", Transport: "sftp", SSHProfile: "board", Sources: []string{"fixture"}, Destination: "/out"}
	if _, err := a.StartFileTransfer(ctx, transfer); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("settings reload restored imported grant", err)
	}
	q.Action, q.Lifetime, q.Operation, q.Root, q.ProfileTarget = "grant", "temporary", "file.scp.receive", root, &pin
	view, err = a.ManageBusinessGrants(operator, q)
	if err != nil || !slices.Equal(view.Effective, []string{"file.scp.receive"}) {
		t.Fatal(view, err)
	}
	q.Root = t.TempDir()
	if _, err := a.ManageBusinessGrants(operator, q); err == nil {
		t.Fatal("accepted a different file root")
	}
}

func TestUnboundSessionGrantManagementFencesOldReader(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "auth", "agents.json")}
	agent, token, err := store.AddAgent("fixture", "observer")
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Dependencies{Manager: manager, LoginClients: store})
	if err != nil {
		t.Fatal(err)
	}
	board := newFakeConnectedSession("bench")
	if err := board.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(board, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
		t.Fatal(err)
	}
	_, ref, _ := manager.GetWithReference(board.ID())
	gen, _ := manager.RegistrationIdentity(board.ID(), ref)
	q := BusinessGrantRequest{Action: "grant", Lifetime: "temporary", Operation: "terminal.read", SessionID: board.ID(), Registration: gen, AgentID: agent.ID, Generation: config.CredentialGenerationTag(token)}
	operator := transferOperator(t.Context())
	if _, err := a.ManageMasterValve(operator, "open"); err != nil {
		t.Fatal(err)
	}
	view, err := a.ManageBusinessGrants(operator, q)
	if err != nil || !slices.Equal(view.Effective, []string{"terminal.read"}) {
		t.Fatal(view, err)
	}
	agentCtx := WithCredentialGeneration(WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{Kind: "agent", ID: agent.ID}), ClientAccess{}), q.Generation)
	_, finish, err := a.GuardTerminalReadCall(agentCtx, board.ID())
	if err != nil {
		t.Fatal(err)
	}
	q.Action, q.Lifetime, q.Operation = "revoke", "all", "all"
	view, err = a.ManageBusinessGrants(operator, q)
	if err != nil || len(view.Effective) != 0 || !errors.Is(finish(), ErrClientPermissionDenied) {
		t.Fatal(view, err)
	}
	q.Action, q.Lifetime, q.Operation = "grant", "temporary", "terminal.read"
	q.Registration = "stale"
	if _, err := a.ManageBusinessGrants(operator, q); !errors.Is(err, ErrChannelNotOwned) {
		t.Fatal("granted stale registration", err)
	}
}

func TestReloadFileTransferRevokesActiveAndPublishesWholeGrant(t *testing.T) {
	oldRoot, newRoot := t.TempDir(), t.TempDir()
	mustWriteDirectoryTestFile(t, filepath.Join(oldRoot, "old.txt"), []byte("old"))
	mustWriteDirectoryTestFile(t, filepath.Join(newRoot, "new.txt"), []byte("new"))
	a := managedTestApplication(t, oldRoot, fileServer(t, true))
	a.configPath = filepath.Join(t.TempDir(), "config.toml")
	server := managedFileServer(t, 1<<30, false)
	profile := config.FileTransferSSH{User: server.User, Host: server.Host, Port: server.Port, PrivateKey: server.PrivateKeyPath, KnownHosts: server.KnownHostsPath}
	file := config.File{FileTransfer: config.FileTransfer{Root: newRoot, SSH: map[string]config.FileTransferSSH{"board": profile, "added": profile}}}
	if err := config.Save(a.configPath, file); err != nil {
		t.Fatal(err)
	}
	ctx := WithLocalOperator(t.Context())
	operator := transferOperator(ctx)
	q := TransferRequest{RequestID: "original", Direction: "send", Transport: "sftp", SSHProfile: "board", Sources: []string{"old.txt"}, Destination: "/old.txt"}
	started, err := a.StartFileTransfer(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := a.ReloadFileTransferConfig(operator); err != nil {
				t.Errorf("reload with active transfer: %v", err)
			}
			if retry, err := a.StartFileTransfer(ctx, q); err != nil || retry.ID != started.ID || retry.StopReason != "permission_revoked" {
				t.Errorf("retry lost revoked transfer: %+v, %v", retry, err)
			}
		})
	}
	wg.Wait()
	if stopped, err := a.FileTransferStatus(ctx, started.ID, false, 10*time.Second); err != nil || stopped.State != "cancelled" {
		t.Fatalf("cancel: %+v, %v", stopped, err)
	}
	if err := a.ReloadFileTransferConfig(operator); err != nil {
		t.Fatal(err)
	}
	// Every rejected candidate must preserve both the published root and profiles.
	for _, invalid := range []config.FileTransfer{
		{Root: "relative"}, {Root: filepath.Join(oldRoot, "missing")}, {Root: filepath.Join(oldRoot, "old.txt")},
		{Root: oldRoot, SSH: map[string]config.FileTransferSSH{"broken": {}}},
	} {
		if err := config.Save(a.configPath, config.File{FileTransfer: invalid}); err != nil {
			t.Fatal(err)
		}
		if err := a.ReloadFileTransferConfig(operator); err == nil {
			t.Fatal("accepted invalid candidate")
		}
	}
	for _, name := range []string{"added", "board"} {
		q.RequestID, q.SSHProfile, q.Sources, q.Destination = name, name, []string{"new.txt"}, "/"+name
		if status := managedWait(t, a, ctx, q); status.State != "completed" {
			t.Fatalf("new grant: %+v", status)
		}
	}
	if err := os.WriteFile(a.configPath, []byte("[connection]\ndefault_policy='ask'"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.ReloadFileTransferConfig(operator); err != nil {
		t.Fatal(err)
	}
	if retained, err := a.StartFileTransfer(ctx, q); err != nil || retained.State != "completed" {
		t.Fatalf("retained retry: %+v, %v", retained, err)
	}
	q.RequestID = "disabled"
	if _, err := a.StartFileTransfer(ctx, q); err == nil {
		t.Fatal("admitted a new task after grant removal")
	}
}

func TestFileTransferReloadRequiresAuthenticatedHumanManagement(t *testing.T) {
	a := &Application{}
	ctx := t.Context()
	human := WithClientIdentity(ctx, session.ClientIdentity{Kind: "user", ID: "human"})
	agent := WithClientIdentity(ctx, session.ClientIdentity{Kind: "agent", ID: "agent"})
	child := WithClientIdentity(ctx, session.ClientIdentity{Kind: "user", ID: "human", ParentInstanceID: "parent"})
	for _, denied := range []context.Context{
		ctx, human, WithLocalOperator(ctx), WithClientAccess(human, ClientAccess{Write: true}),
		WithClientAccess(agent, ClientAccess{Manage: true}), WithClientAccess(child, ClientAccess{Manage: true}),
		WithInstanceProof(transferOperator(ctx), InstanceProof{}),
	} {
		if err := a.ReloadFileTransferConfig(denied); !errors.Is(err, ErrClientPermissionDenied) {
			t.Fatalf("expected permission denial before reading configuration, got %v", err)
		}
	}
}

func TestRevocationPublishesDuringCleanupAndPreservesOtherProfile(t *testing.T) {
	a := managedTestApplication(t, t.TempDir(), fileServer(t, true))
	a.configPath = filepath.Join(t.TempDir(), "config.toml")
	settings := a.transfers.settings
	settings.SSH["removed"] = settings.SSH["board"]
	settings.SSH["kept"] = settings.SSH["board"]
	register := func(profile string) (*transferRun, context.Context) {
		ctx, cancel := context.WithCancel(t.Context())
		run := &transferRun{
			owner:   resultOwner{local: true},
			request: TransferRequest{SSHProfile: profile, Transport: "sftp"},
			status:  TransferStatus{ID: profile, State: "running", Bytes: 4096},
			cancel:  cancel, done: make(chan struct{}),
		}
		return run, ctx
	}
	removed, removedCtx := register("removed")
	kept, keptCtx := register("kept")
	a.transfers.runs = map[string]*transferRun{"removed": removed, "kept": kept}
	defer close(removed.done)
	defer close(kept.done)
	next := config.FileTransfer{Root: settings.Root, SSH: map[string]config.FileTransferSSH{"kept": settings.SSH["kept"]}}
	publish := func(grants config.FileTransfer) {
		t.Helper()
		if err := config.Save(a.configPath, config.File{FileTransfer: grants}); err != nil {
			t.Fatal(err)
		}
		result := make(chan error, 1)
		go func() { result <- a.ImportFileGrants(transferOperator(t.Context())) }()
		select {
		case err := <-result:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("publication waited for an unfinished worker")
		}
	}
	publish(next)
	publish(settings)
	if removedCtx.Err() != context.Canceled || keptCtx.Err() != nil {
		t.Fatalf("removed=%v kept=%v", removedCtx.Err(), keptCtx.Err())
	}
	s := removed.snapshot()
	if s.State != "running" || s.StopReason != "permission_revoked" || s.Bytes != 4096 || kept.snapshot().StopReason != "" {
		t.Fatalf("unexpected cleanup state: removed=%+v kept=%+v", s, kept.snapshot())
	}
}

func TestProfileReloadWithdrawsOneDirectionFromActiveJobs(t *testing.T) {
	root := t.TempDir()
	mustWriteDirectoryTestFile(t, filepath.Join(root, "source"), []byte("fixture"))
	a := managedTestApplication(t, root, fileServer(t, true))
	agent := WithClientIdentity(t.Context(), session.ClientIdentity{ID: "CL-fixture", Kind: "agent"})
	ctx := WithCredentialGeneration(WithClientAccess(agent, ClientAccess{Write: true}), config.CredentialGenerationTag("fixture-agent"))
	grantTestProfileUpload(t, a, ctx)
	file, err := config.Load(a.configPath)
	if err != nil {
		t.Fatal(err)
	}
	policy := file.FileTransfer.ProfileGrants["board"]
	download := policy.Allow[0]
	download.Direction = "receive"
	policy.Allow = append(policy.Allow, download)
	publish := func() error {
		t.Helper()
		file.FileTransfer.ProfileGrants["board"] = policy
		if err := config.Save(a.configPath, file); err != nil {
			t.Fatal(err)
		}
		return a.ImportFileGrants(transferOperator(t.Context()))
	}
	if err := publish(); err != nil {
		t.Fatal(err)
	}
	send := TransferRequest{SSHProfile: "board", RequestID: "up", Transport: "sftp", Direction: "send", Sources: []string{"source"}, Destination: "/out"}
	receive := TransferRequest{SSHProfile: "board", RequestID: "down", Transport: "sftp", Direction: "receive", Sources: []string{"/in"}, Destination: "out"}
	up, err := a.StartFileTransfer(ctx, send)
	if err != nil {
		t.Fatal(err)
	}
	down, err := a.StartFileTransfer(ctx, receive)
	if err != nil {
		t.Fatal(err)
	}
	policy.Allow = []config.FilePermission{download}
	policy.User = "wrong-account"
	if err := publish(); err == nil {
		t.Fatal("published permissions for a different login")
	}
	policy.User = file.FileTransfer.SSH["board"].User
	if err := publish(); err != nil {
		t.Fatal(err)
	}
	send.RequestID = "new-upload"
	if _, err := a.StartFileTransfer(ctx, send); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("revoked upload admitted", err)
	}
	stopped, err := a.FileTransferStatus(ctx, up.ID, false, 5*time.Second)
	if err != nil || stopped.State != "cancelled" || stopped.StopReason != "permission_revoked" {
		t.Fatalf("upload after revocation: %+v %v", stopped, err)
	}
	running, err := a.FileTransferStatus(ctx, down.ID, false, 0)
	if err != nil || running.State != "running" || running.StopReason != "" {
		t.Fatalf("unrelated download: %+v %v", running, err)
	}
	if _, err := a.FileTransferStatus(ctx, down.ID, true, 5*time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestReloadCancelsOnlySerialJobsLosingTheirDirection(t *testing.T) {
	root := t.TempDir()
	a := managedTestApplication(t, root, fileServer(t, true))
	a.configPath = filepath.Join(t.TempDir(), "config.toml")
	tag := config.CredentialGenerationTag("fixture-issuance")
	permissions := map[string]config.LiveFilePolicy{}
	var uploads, downloads []*transferRun
	a.transfers.runs = map[string]*transferRun{}
	for _, id := range []string{"first", "second"} {
		board := newFakeConnectedSession(id)
		if err := board.Connect(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := a.manager.RegisterWithMetadata(board, session.SessionMetadata{Transport: "serial", Endpoint: id}); err != nil {
			t.Fatal(err)
		}
		_, ref, _ := a.manager.GetWithReference(id)
		generation, _ := a.manager.RegistrationIdentity(id, ref)
		policy := config.LiveFilePolicy{RegistrationGeneration: generation}
		for _, direction := range []string{"send", "receive"} {
			policy.Allow = append(policy.Allow, config.FilePermission{ClientID: "CL-test", CredentialGeneration: tag, Protocol: "serial", Direction: direction})
			_, stop := context.WithCancel(t.Context())
			r := &transferRun{owner: resultOwner{clientID: "CL-test", credential: tag},
				request: TransferRequest{SessionID: ref, Transport: "serial", Direction: direction},
				status:  TransferStatus{ID: id + direction, State: "running", Bytes: 1024}, cancel: stop, done: make(chan struct{})}
			a.transfers.runs[r.status.ID] = r
			defer close(r.done)
			defer stop()
			if direction == "send" {
				uploads = append(uploads, r)
			} else {
				downloads = append(downloads, r)
			}
		}
		permissions[id] = policy
	}
	publish := func() {
		t.Helper()
		if err := config.Save(a.configPath, config.File{FileTransfer: config.FileTransfer{Root: root, LiveSessions: permissions}}); err != nil {
			t.Fatal(err)
		}
		if err := a.ImportFileGrants(transferOperator(t.Context())); err != nil {
			t.Fatal(err)
		}
	}
	publish()
	first := permissions["first"]
	first.Allow = first.Allow[1:]
	permissions["first"] = first
	publish()
	if s := uploads[0].snapshot(); s.StopReason != "permission_revoked" || s.State != "running" || s.Bytes != 1024 {
		t.Fatalf("cancellation lost the original worker state: %+v", s)
	}
	for _, unaffected := range []*transferRun{uploads[1], downloads[0], downloads[1]} {
		if s := unaffected.snapshot(); s.StopReason != "" {
			t.Fatalf("unrelated job interrupted: %+v", s)
		}
	}
}

func TestFileTransferAdmissionRacingReload(t *testing.T) {
	root := t.TempDir()
	mustWriteDirectoryTestFile(t, filepath.Join(root, "payload"), []byte("fixture"))
	a := managedTestApplication(t, root, fileServer(t, true))
	a.configPath = filepath.Join(t.TempDir(), "config.toml")
	enabled := config.File{FileTransfer: a.transfers.settings}
	ctx := WithLocalOperator(t.Context())
	operator := transferOperator(ctx)
	for i := range 12 {
		if err := config.Save(a.configPath, enabled); err != nil {
			t.Fatal(err)
		}
		if err := a.ReloadFileTransferConfig(operator); err != nil {
			t.Fatal(err)
		}
		if err := config.Save(a.configPath, config.File{}); err != nil {
			t.Fatal(err)
		}
		gate := make(chan struct{})
		reload := make(chan error, 1)
		go func() {
			<-gate
			reload <- a.ReloadFileTransferConfig(operator)
		}()
		close(gate)
		status, startErr := a.StartFileTransfer(ctx, TransferRequest{RequestID: fmt.Sprint(i), Direction: "send", Transport: "sftp",
			SSHProfile: "board", Sources: []string{"payload"}, Destination: "/payload"})
		reloadErr := <-reload
		// Admission either loses the race or returns the exact worker that
		// publication fenced. Disabling the grant always succeeds.
		if startErr == nil {
			if reloadErr != nil {
				t.Fatalf("admitted job but reload returned %v", reloadErr)
			}
			if stopped, err := a.FileTransferStatus(ctx, status.ID, false, 10*time.Second); err != nil || stopped.State != "cancelled" || stopped.StopReason != "permission_revoked" {
				t.Fatalf("cancel: %+v %v", stopped, err)
			}
		} else if reloadErr != nil || !strings.Contains(startErr.Error(), "disabled") {
			t.Fatalf("start %v, reload %v", startErr, reloadErr)
		}
	}
}
