package app

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
)

type managedStorageLister struct {
	sftp.FileCmder
	blocks  uint64
	unknown bool
}

func (l managedStorageLister) StatVFS(*sftp.Request) (*sftp.StatVFS, error) {
	if l.unknown {
		return nil, errors.New("no capacity extension")
	}
	return &sftp.StatVFS{Bavail: l.blocks, Frsize: 4096, Files: 100000, Favail: 99999}, nil
}

func managedFileServer(t *testing.T, blocks uint64, unknown bool) sshtransport.Config {
	t.Helper()
	h := sftp.InMemHandler()
	h.FileCmd = managedStorageLister{h.FileCmd, blocks, unknown}
	return fileServerWithHandler(t, false, func(ch gossh.Channel) {
		server := sftp.NewRequestServer(ch, h)
		_ = server.Serve()
		_ = server.Close()
	})
}

func managedTestApplication(t *testing.T, root string, ssh sshtransport.Config) *Application {
	t.Helper()
	manager := session.NewManager()
	a, err := New(Dependencies{Manager: manager, TaskInterruptions: config.TaskInterruptions{Directory: t.TempDir()}, FileTransfer: config.FileTransfer{Root: root, SSH: map[string]config.FileTransferSSH{"board": {User: ssh.User, Host: ssh.Host, Port: ssh.Port, PrivateKey: ssh.PrivateKeyPath, KnownHosts: ssh.KnownHostsPath}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := a.CloseFileTransfers(ctx); err != nil {
			t.Error(err)
		}
		_ = manager.Close()
	})
	return a
}

// Publish the fixture's SFTP upload permission through the real reload boundary.
func grantTestProfileUpload(t *testing.T, a *Application, ctx context.Context) {
	t.Helper()
	settings := a.transfers.settings
	p := settings.SSH["board"]
	trust, err := os.ReadFile(p.KnownHosts)
	if err != nil {
		t.Fatal(err)
	}
	_, _, key, _, _, err := gossh.ParseKnownHosts(trust)
	if err != nil {
		t.Fatal(err)
	}
	allow := config.FilePermission{ClientID: ClientIdentityFromContext(ctx).ID, CredentialGeneration: credentialGeneration(ctx), Protocol: "sftp", Direction: "send"}
	settings.ProfileGrants = map[string]config.ProfileFilePolicy{"board": {User: p.User, HostKey: gossh.FingerprintSHA256(key), Allow: []config.FilePermission{allow}}}
	if a.configPath == "" {
		a.configPath = filepath.Join(t.TempDir(), "config.toml")
	}
	if err := config.Save(a.configPath, config.File{FileTransfer: settings}); err != nil {
		t.Fatal(err)
	}
	if err := a.ImportFileGrants(transferOperator(t.Context())); err != nil {
		t.Fatal(err)
	}
}

func managedWait(t *testing.T, a *Application, ctx context.Context, q TransferRequest) TransferStatus {
	t.Helper()
	s, err := a.StartFileTransfer(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	s, err = a.FileTransferStatus(ctx, s.ID, false, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if s.State == "running" {
		t.Fatalf("task did not finish: %+v", s)
	}
	return s
}

func TestManagedTransferRecordsBeforeReturningAndDropsMarkerAfterCleanup(t *testing.T) {
	root := t.TempDir()
	mustWriteDirectoryTestFile(t, filepath.Join(root, "source"), []byte("fixture"))
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var unblock sync.Once
	resume := func() { unblock.Do(func() { close(release) }) }
	defer resume()
	handlers := sftp.InMemHandler()
	handlers.FileCmd = managedStorageLister{handlers.FileCmd, 1 << 30, false}
	server := fileServerWithHandler(t, false, func(ch gossh.Channel) {
		once.Do(func() { close(entered) })
		<-release
		h := sftp.NewRequestServer(ch, handlers)
		_ = h.Serve()
		_ = h.Close()
	})
	a := managedTestApplication(t, root, server)
	ctx := WithLocalOperator(t.Context())
	q := TransferRequest{RequestID: "record", Direction: "send", Transport: "sftp", SSHProfile: "board", Sources: []string{"source"}, Destination: "/out", Mode: "files"}
	job, err := a.StartFileTransfer(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	store := a.interruptions
	path := filepath.Join(store.Directory, job.ID+".pending")
	if st, err := os.Stat(path); err != nil || st.Size() != 0 {
		t.Fatal("admitted without a private marker", err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("SFTP worker never started")
	}
	if err := store.Acknowledge(ctx, job.ID); err == nil {
		t.Fatal("acknowledged a live transfer")
	}
	if duplicate, err := a.StartFileTransfer(ctx, q); err != nil || duplicate.ID != job.ID {
		t.Fatal("duplicate admission", duplicate, err)
	}
	resume()
	final, err := a.FileTransferStatus(ctx, job.ID, false, 10*time.Second)
	if err != nil || final.State != "completed" || final.RecordWarning != "" || final.SHA256 == "" {
		t.Fatal(final, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("normal cleanup retained marker", err)
	}
}

func TestSerialTransferAdmissionFailureReleasesOnlyItsPreparation(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("existing-explicit-%t", existing), func(t *testing.T) {
			manager := session.NewManager()
			t.Cleanup(func() { _ = manager.Close() })
			stream := newFakeConnectedSession("board")
			if err := manager.RegisterWithMetadata(stream, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
				t.Fatal(err)
			}
			a, err := New(Dependencies{Manager: manager})
			if err != nil {
				t.Fatal(err)
			}
			agent := controlTestWriter(t, a, "board")
			user := controlTestClient(t, a, "CL-human", "user")
			ref, _ := manager.Reference("board")
			owner, _ := resultOwnerFromContext(agent)
			a.transfers.settings.Root = t.TempDir()
			perm := config.FilePermission{ClientID: owner.clientID, CredentialGeneration: owner.credential, Protocol: "serial", Direction: "send"}
			a.transfers.live = map[string]fileGrant{ref: {perm: true}}
			before, err := a.SessionControl(user, "board")
			if err != nil {
				t.Fatal(err)
			}
			if existing {
				before, err = a.BeginControl(agent, "board", controlProof(before))
				if err != nil {
					t.Fatal(err)
				}
			}
			var reached bool
			deny := func(context.Context, config.ManualConnection) (context.Context, func() error, error) {
				reached = true
				return nil, nil, ErrManualOnly
			}
			task, err := a.reserveFileTransfer(WithControlProof(agent, controlProof(before)), TransferRequest{SessionID: ref, Transport: "serial", RequestID: "fixture", Direction: "send"}, "fixture", deny)
			if !reached || task != nil || !errors.Is(err, ErrManualOnly) {
				t.Fatalf("worker admission reached=%t task=%v err=%v", reached, task, err)
			}
			after, err := a.SessionControl(user, "board")
			if err != nil || after.State != before.State || after.OperationID != before.OperationID || after.AIPaused != before.AIPaused {
				t.Fatal("preparation changed control", before, after, err)
			}
			if len(stream.writtenData()) != 0 || len(a.transfers.runs) != 0 {
				t.Fatal("failed admission published work")
			}
			if _, held, err := a.LeaseStatus(ref); err != nil || held {
				t.Fatal("failed admission retained lease", err)
			}
			next := newFakeConnectedSession("board")
			released := false
			replace := func(ctx context.Context, _ config.ManualConnection) (context.Context, func() error, error) {
				old, ok := manager.TakeRegistrationForClose("board", ref)
				if !ok {
					t.Fatal("original registration missing")
				}
				if err := manager.CloseRemoved(old, ref, "replacement"); err != nil {
					t.Fatal(err)
				}
				if err := manager.Register(next); err != nil {
					t.Fatal(err)
				}
				return ctx, func() error { released = true; return nil }, nil
			}
			task, err = a.reserveFileTransfer(WithControlProof(agent, controlProof(before)), TransferRequest{SessionID: ref, Transport: "serial", RequestID: "replacement", Direction: "send"}, "replacement", replace)
			if task != nil || err == nil || !released || len(next.writtenData()) != 0 || len(a.transfers.runs) != 0 {
				t.Fatal("replacement received stale preparation", task, err, released)
			}
			status, err := a.SessionControl(user, "board")
			if err != nil || status.State != "idle" || status.Version == before.Version {
				t.Fatal(status, err)
			}
		})
	}
}

func TestManagedTransferRefusesWorkWhenInterruptionStorageFails(t *testing.T) {
	root := t.TempDir()
	mustWriteDirectoryTestFile(t, filepath.Join(root, "source"), []byte("fixture"))
	a := managedTestApplication(t, root, managedFileServer(t, 1<<30, false))
	a.interruptions.Directory = filepath.Join(root, "source")
	ctx := WithLocalOperator(t.Context())
	q := TransferRequest{RequestID: "refused", Direction: "send", Transport: "sftp", SSHProfile: "board", Sources: []string{"source"}, Destination: "/out", Mode: "files"}
	for range 2 {
		if job, err := a.StartFileTransfer(ctx, q); err == nil || job.ID != "" {
			t.Fatal("unrecorded task admitted", job, err)
		}
	}
	if err := a.CloseFileTransfers(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestTransferRevokedBeforeDurableAdmissionReportsPermissionDenial(t *testing.T) {
	worker, stop := context.WithCancel(t.Context())
	defer stop()
	r := &transferRun{admitted: make(chan struct{}), cancel: stop, status: TransferStatus{State: "running"}}
	r.requestStop("permission_revoked")
	_, err := r.confirmAdmission(t.Context(), worker, config.TaskInterruptions{}, "unused")
	if !errors.Is(err, ErrClientPermissionDenied) || !errors.Is(err, context.Canceled) || r.admissionErr != err {
		t.Fatal("lost revocation while preparing transfer", err)
	}
	if state, _ := r.outcome(worker, err); state != "cancelled" {
		t.Fatal("incorrect outcome for unstarted transfer", state)
	}
}

func TestManagedTransferRetainsInstanceAfterCallerEnds(t *testing.T) {
	root := t.TempDir()
	mustWriteDirectoryTestFile(t, filepath.Join(root, "one.txt"), []byte("provenance"))
	a := managedTestApplication(t, root, managedFileServer(t, 1<<30, false))
	ctx := WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: "CL-test", Kind: "agent"}), ClientAccess{Write: true})
	ctx = WithCredentialGeneration(ctx, config.CredentialGenerationTag("test-issuance"))
	grantTestProfileUpload(t, a, ctx)
	_, proof := registerInstance(t, a, ctx)
	bound, err := a.BindClientInstance(WithInstanceProof(ctx, proof), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	started, err := a.StartFileTransfer(bound, TransferRequest{RequestID: "origin", Direction: "send", Transport: "sftp", SSHProfile: "board", Sources: []string{"one.txt"}, Destination: "/output", Mode: "files"})
	if err != nil {
		t.Fatal(err)
	}
	if err = a.EndClientInstance(ctx, proof); err != nil {
		t.Fatal(err)
	}
	finished, err := a.FileTransferStatus(ctx, started.ID, false, 10*time.Second)
	if err != nil || finished.State != "completed" {
		t.Fatalf("instance end stopped accepted transfer: %+v, %v", finished, err)
	}
	if finished.Client != started.Client || finished.Client.InstanceID != proof.ID || finished.Client.OperationID == "" || finished.Client.Kind != "agent" {
		t.Fatalf("transfer origin changed: %+v", finished.Client)
	}
}

func TestManagedTransferSFTPRoundTripSelectionAndArchives(t *testing.T) {
	for _, mode := range []string{"auto", "files", "tar", "tar.gz"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			mustWriteDirectoryTestFile(t, filepath.Join(root, "one.txt"), []byte("one"))
			mustWriteDirectoryTestFile(t, filepath.Join(root, "a folder", "two.txt"), []byte("two"))
			if err := os.Mkdir(filepath.Join(root, "a folder", "empty"), 0700); err != nil {
				t.Fatal(err)
			}
			a := managedTestApplication(t, root, managedFileServer(t, 1<<30, false))
			ctx := WithLocalOperator(t.Context())
			q := TransferRequest{RequestID: "send", Direction: "send", Transport: "sftp", SSHProfile: "board", Sources: []string{"one.txt", "a folder"}, Destination: "/output", Mode: mode}
			sent := managedWait(t, a, ctx, q)
			if sent.State != "completed" || sent.SHA256 == "" {
				t.Fatalf("send: %+v", sent)
			}
			q = TransferRequest{RequestID: "receive", Direction: "receive", Transport: "sftp", SSHProfile: "board", Sources: []string{"/output"}, Destination: "received", Mode: "auto"}
			received := managedWait(t, a, ctx, q)
			if received.State != "completed" {
				t.Fatalf("receive: %+v", received)
			}
			if mode == "tar" || mode == "tar.gz" {
				if sent.ChecksumScope != "archive" || sent.FilesVerified != 1 {
					t.Fatalf("archive status: %+v", sent)
				}
				f, err := os.Open(filepath.Join(root, "received"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				var reader io.Reader = f
				if mode == "tar.gz" {
					gz, err := gzip.NewReader(f)
					if err != nil {
						t.Fatal(err)
					}
					defer gz.Close()
					reader = gz
				}
				archive := tar.NewReader(reader)
				files := map[string]string{}
				for {
					h, err := archive.Next()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					b, err := io.ReadAll(archive)
					if err != nil {
						t.Fatal(err)
					}
					files[h.Name] = string(b)
				}
				if files["one.txt"] != "one" || files["a folder/two.txt"] != "two" {
					t.Fatalf("archive: %+v", files)
				}
			} else {
				for name, want := range map[string]string{"one.txt": "one", "a folder/two.txt": "two"} {
					b, err := os.ReadFile(filepath.Join(root, "received", name))
					if err != nil || string(b) != want {
						t.Fatalf("%s: %s %v", name, b, err)
					}
				}
				if _, err := os.Stat(filepath.Join(root, "received", "a folder", "empty")); err != nil {
					t.Fatal(err)
				}
				if received.FilesVerified != 2 || received.ChecksumScope != "manifest" {
					t.Fatalf("tree: %+v", received)
				}
			}
			// An already existing archive in auto is a file, never implicitly unpacked.
			if sent.SHA256 != received.SHA256 {
				t.Fatalf("round-trip hashes: %s %s", sent.SHA256, received.SHA256)
			}
		})
	}
}

func TestManagedTransferReceiveMultipleAsCompressedArchive(t *testing.T) {
	root := t.TempDir()
	mustWriteDirectoryTestFile(t, filepath.Join(root, "source"), []byte("payload"))
	a := managedTestApplication(t, root, managedFileServer(t, 1<<30, false))
	for _, name := range []string{"a", "b"} {
		s := managedWait(t, a, WithLocalOperator(t.Context()), TransferRequest{RequestID: name, Direction: "send", Transport: "sftp", SSHProfile: "board", Sources: []string{"source"}, Destination: "/" + name})
		if s.State != "completed" {
			t.Fatal(s)
		}
	}
	s := managedWait(t, a, WithLocalOperator(t.Context()), TransferRequest{RequestID: "bundle", Direction: "receive", Transport: "sftp", SSHProfile: "board", Sources: []string{"/a", "/b"}, Destination: "out.tar.gz", Mode: "tar.gz"})
	if s.State != "completed" || s.ChecksumScope != "archive" {
		t.Fatal(s)
	}
}

func TestManagedTransferRejectsUnknownOrInsufficientCapacityBeforeUpload(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(fmt.Sprint(unknown), func(t *testing.T) {
			root := t.TempDir()
			mustWriteDirectoryTestFile(t, filepath.Join(root, "source"), []byte("payload"))
			cfg := managedFileServer(t, 0, unknown)
			a := managedTestApplication(t, root, cfg)
			s := managedWait(t, a, WithLocalOperator(t.Context()), TransferRequest{RequestID: "space", Direction: "send", Transport: "sftp", SSHProfile: "board", Sources: []string{"source"}, Destination: "/target"})
			if s.State != "failed" || !strings.Contains(s.Error, "storage space") {
				t.Fatal(s)
			}
			_, err := RunSSHFiles(context.Background(), SSHFilesRequest{Config: cfg, Protocol: "sftp", Operation: "stat", Remote: "/target"})
			if err == nil {
				t.Fatal("capacity refusal created destination")
			}
		})
	}
}

func TestManagedTransferRetryOwnershipCancellationAndShutdown(t *testing.T) {
	root := t.TempDir()
	mustWriteDirectoryTestFile(t, filepath.Join(root, "source"), []byte("payload"))
	a := managedTestApplication(t, root, fileServer(t, true))
	ctx := WithClientAccess(WithClientIdentity(context.Background(), session.ClientIdentity{ID: "client-a", Kind: "agent"}), ClientAccess{Write: true})
	ctx = WithCredentialGeneration(ctx, config.CredentialGenerationTag("client-a-issuance"))
	grantTestProfileUpload(t, a, ctx)
	q := TransferRequest{RequestID: "retry", Direction: "send", Transport: "sftp", SSHProfile: "board", Sources: []string{"source"}, Destination: "/target"}
	var wg sync.WaitGroup
	ids := make(chan string, 12)
	for range 12 {
		wg.Go(func() {
			s, err := a.StartFileTransfer(ctx, q)
			if err != nil {
				t.Error(err)
			}
			ids <- s.ID
		})
	}
	wg.Wait()
	close(ids)
	id := ""
	for got := range ids {
		if id != "" && id != got {
			t.Fatal("duplicate task")
		}
		id = got
	}
	q.Destination = "/different"
	if _, err := a.StartFileTransfer(ctx, q); err == nil {
		t.Fatal("conflicting retry accepted")
	}
	other := WithClientIdentity(ctx, session.ClientIdentity{ID: "client-b", Kind: "agent"})
	if _, err := a.FileTransferStatus(other, id, true, 0); err == nil {
		t.Fatal("cross-client cancellation")
	}
	readOnly := WithClientAccess(ctx, ClientAccess{})
	if _, err := a.FileTransferStatus(readOnly, id, false, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.FileTransferStatus(readOnly, id, true, 0); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal(err)
	}
	s, err := a.FileTransferStatus(ctx, id, true, 10*time.Second)
	if err != nil || s.State != "cancelled" {
		t.Fatalf("cancel: %+v %v", s, err)
	}
	for range 2 {
		if err := a.CloseFileTransfers(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.StartFileTransfer(ctx, q); err == nil {
		t.Fatal("admitted after shutdown")
	}
}

func TestManagedTransferDisabledAndRootContainment(t *testing.T) {
	q := TransferRequest{RequestID: "safety", Direction: "send", Transport: "sftp", SSHProfile: "board", Sources: []string{"file"}, Destination: "/target"}
	a := managedTestApplication(t, "", sshtransport.Config{})
	if _, err := a.StartFileTransfer(WithLocalOperator(t.Context()), q); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatal(err)
	}
	for _, source := range []string{"../outside", filepath.Join(t.TempDir(), "absolute")} {
		q.Sources = []string{source}
		if err := validateTransferRequest(q); err == nil {
			t.Fatalf("accepted %s", source)
		}
	}
	root := t.TempDir()
	outside := t.TempDir()
	mustWriteDirectoryTestFile(t, filepath.Join(outside, "secret"), []byte("secret"))
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	handle, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if _, _, err := scanManagedSources(context.Background(), handle, []string{"link"}); err == nil {
		t.Fatal("accepted symlink")
	}
	if _, _, err := scanManagedSources(context.Background(), handle, []string{"link/secret"}); err == nil {
		t.Fatal("escaped root")
	}
}

func TestManagedTransferSerialAutoBundleAndPerFileVerification(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux POSIX shell fixture")
	}
	for _, mode := range []string{"auto", "files"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			source := t.TempDir()
			parent := t.TempDir()
			for i := range 17 {
				mustWriteDirectoryTestFile(t, filepath.Join(source, fmt.Sprintf("file %02d", i)), []byte(fmt.Sprint(i)))
			}
			r := &transferRun{request: TransferRequest{Mode: mode, Destination: filepath.Join(parent, "out")}}
			if err := r.sendSerial(ctx, directoryFilesShell(t, ctx), source, false); err != nil {
				t.Fatal(err)
			}
			s := r.snapshot()
			want := "files"
			if mode == "auto" {
				want = "tar"
			}
			if s.WireMode != want || s.FilesVerified != 17 || s.ChecksumScope != "manifest" {
				t.Fatal(s)
			}
			a, _ := localDirectoryManifest(ctx, source)
			b, err := localDirectoryManifest(ctx, s.ResolvedPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := compareDirectoryManifests(a, b); err != nil {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(parent)
			if err != nil || len(entries) != 1 {
				t.Fatalf("staging leaked: %v %v", entries, err)
			}
		})
	}
}

// progressTestPeer samples the activity view between real protocol blocks,
// without depending on a wall-clock polling interval.
type progressTestPeer struct {
	*fileTransferTestSession
	observe func()
}

// Write observes the preceding block's acknowledgement before forwarding input.
func (p progressTestPeer) Write(q session.WriteRequest) (int, error) {
	p.observe()
	return p.fileTransferTestSession.Write(q)
}

// TestManagedSerialSingleFileActivityAdvancesDuringTransfer checks the sidebar's
// snapshot after start returns and before the worker finishes.
func TestManagedSerialSingleFileActivityAdvancesDuringTransfer(t *testing.T) {
	const size = 2 * FileTransferChunkSize
	for _, direction := range []string{"send", "receive"} {
		t.Run(direction, func(t *testing.T) {
			root, tree := t.TempDir(), t.TempDir()
			payload := make([]byte, size)
			source := filepath.Join(root, "payload")
			mustWriteDirectoryTestFile(t, source, payload)
			r := &transferRun{
				request: TransferRequest{Direction: direction, Sources: []string{"/board/file"}, Destination: "dest"},
				status:  TransferStatus{ID: "FT-test", State: "running", Transport: "serial", Client: session.ClientIdentity{ID: "agent"}},
			}
			view := AgentActivitySnapshot{Recent: []AgentCallActivity{{AgentID: "agent", TransferID: "FT-test", Status: AgentCallCompleted}}}
			var sawHalf bool
			peer := progressTestPeer{newFileTransferTestSession(payload), func() {
				view.AddTransferProgress([]TransferSummary{r.summary()})
				progress := view.Recent[0].Progress
				if progress.JobState == "running" && progress.Bytes == size/2 && progress.Total == size {
					sawHalf = true
				}
			}}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if direction == "send" {
				r.request.Destination = "/board/out"
				if err := r.sendSerial(ctx, peer, source, true); err != nil {
					t.Fatal(err)
				}
			} else if _, err := r.receiveSerial(ctx, peer, tree, root); err != nil {
				t.Fatal(err)
			}
			if !sawHalf {
				t.Fatal("activity never showed the first confirmed block of the running job")
			}
		})
	}
}

// managedSerialFixture keeps the real application lease/event lifecycle while
// replacing only the POSIX peer. It never opens a physical serial endpoint.
type managedSerialFixture struct {
	*fakeConnectedSession
	peer *fileTransferTestSession
}

func (s managedSerialFixture) HasPendingInput() bool { return false }
func (s managedSerialFixture) ReadRecent(limit int) (session.OutputChunk, error) {
	return s.peer.ReadRecent(context.Background(), limit)
}
func (s managedSerialFixture) ReadOutput(ctx context.Context, cursor session.OutputCursor, limit int) (session.OutputChunk, error) {
	return s.peer.ReadOutput(ctx, cursor, limit)
}
func (s managedSerialFixture) Write(q session.WriteRequest) (int, error) { return s.peer.Write(q) }

func TestManagedFileTransferBySavedChannelUsesExactLiveGrant(t *testing.T) {
	root := t.TempDir()
	mustWriteDirectoryTestFile(t, filepath.Join(root, "source"), []byte("channel fixture"))
	a := managedTestApplication(t, root, sshtransport.Config{})
	a.configPath = filepath.Join(t.TempDir(), "config.toml")
	a.catalog = config.ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	base := newFakeConnectedSession("board")
	if err := base.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	peer := newFileTransferTestSession(nil)
	peer.wire = FileTransferWireBase64
	if err := a.manager.RegisterWithMetadata(managedSerialFixture{base, peer}, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
		t.Fatal(err)
	}
	operator := transferOperator(t.Context())
	saved, err := a.catalog.Create(operator, "bench", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	client := session.ClientIdentity{ID: "agent-fixture", Kind: "agent"}
	generation := config.CredentialGenerationTag("fixture-issued")
	ctx := WithCredentialGeneration(WithClientAccess(WithClientIdentity(t.Context(), client), ClientAccess{Write: true}), generation)
	q := TransferRequest{ChannelID: saved.ID, RequestID: "saved", Transport: "serial", Direction: "send", Sources: []string{"source"}, Destination: "/out"}
	ref, _ := a.manager.Reference(base.ID())
	deny := func(q TransferRequest) {
		t.Helper()
		if _, err := a.StartFileTransfer(ctx, q); !errors.Is(err, ErrClientPermissionDenied) {
			t.Fatal("expected file permission denial", err)
		}
	}
	deny(q)
	registration, _ := a.manager.RegistrationIdentity(base.ID(), ref)
	if err := a.BindSavedChannel(operator, saved.ID, base.ID(), registration); err != nil {
		t.Fatal(err)
	}
	deny(q)
	policy := config.LiveFilePolicy{RegistrationGeneration: registration, Allow: []config.FilePermission{{ClientID: client.ID, CredentialGeneration: generation, Protocol: "serial", Direction: "send"}}}
	if err := config.Save(a.configPath, config.File{FileTransfer: config.FileTransfer{Root: root, LiveSessions: map[string]config.LiveFilePolicy{base.ID(): policy}}}); err != nil {
		t.Fatal(err)
	}
	if err := a.ImportFileGrants(operator); err != nil {
		t.Fatal(err)
	}
	receive := TransferRequest{ChannelID: saved.ID, RequestID: "download", Transport: "serial", Direction: "receive", Sources: []string{"/in"}, Destination: "received"}
	deny(receive)
	receive.ChannelID, receive.SessionID = "", base.ID()
	deny(receive)
	if err := a.catalog.Rename(operator, saved.ID, "renamed", ""); err != nil {
		t.Fatal(err)
	}
	q.Transport = ""
	status := managedWait(t, a, ctx, q)
	if status.State != "completed" || status.SessionID != base.ID() || status.Transport != "serial" {
		t.Fatalf("transfer through verified binding: %+v", status)
	}
	if err := a.catalog.Remove(operator, saved.ID); err != nil {
		t.Fatal(err)
	}
	retry, err := a.StartFileTransfer(ctx, q)
	if err != nil || retry.ID != status.ID || retry.State != "completed" {
		t.Fatal("lost original result for exact retry", err)
	}
	q.RequestID = "removed"
	deny(q)
}

func TestManagedTransferSerialCompletionReleasesLeaseAndRestoresShell(t *testing.T) {
	for _, failInit := range []bool{false, true} {
		t.Run(fmt.Sprint(failInit), func(t *testing.T) {
			root := t.TempDir()
			mustWriteDirectoryTestFile(t, filepath.Join(root, "source"), []byte("payload"))
			a := managedTestApplication(t, root, sshtransport.Config{})
			base := newFakeConnectedSession("board")
			_ = base.Connect(context.Background())
			peer := newFileTransferTestSession(nil)
			peer.wire = FileTransferWireBase64
			peer.failInitialization = failInit
			terminal := managedSerialFixture{base, peer}
			if err := a.manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "fake"}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(WithLocalOperator(t.Context()))
			s, err := a.StartFileTransfer(ctx, TransferRequest{RequestID: "serial", Direction: "send", Transport: "serial", SessionID: "board", Sources: []string{"source"}, Destination: "/out"})
			cancel() // Accepted work survives loss of its initiating MCP request.
			if err != nil {
				t.Fatal(err)
			}
			s, err = a.FileTransferStatus(WithLocalOperator(t.Context()), s.ID, false, 10*time.Second)
			want := "completed"
			if failInit {
				want = "failed"
			}
			if err != nil || s.State != want {
				t.Fatalf("%+v %v", s, err)
			}
			if _, active, err := a.LeaseStatus("board"); err != nil || active {
				t.Fatalf("lease active=%v %v", active, err)
			}
			if peer.shellActive {
				t.Fatal("child shell remains active")
			}
			chunk, err := base.ReadRecentEvents(100)
			if err != nil {
				t.Fatal(err)
			}
			if len(chunk.Events) < 3 || chunk.Events[len(chunk.Events)-1].Type != session.EventLeaseReleased {
				t.Fatalf("events=%+v", chunk.Events)
			}
			if s.SessionTransferID == "" {
				t.Fatal("missing CLI-compatible correlation")
			}
		})
	}
}

func TestManagedTransferSCPOnlyRoundTripAndSourceChange(t *testing.T) {
	root := t.TempDir()
	payload := []byte("fixture payload")
	local := filepath.Join(root, "source")
	mustWriteDirectoryTestFile(t, local, payload)
	var mu sync.Mutex
	var stored []byte
	var untilChange int
	cfg := fileServerWithRequests(t, false, func(ch gossh.Channel, request *gossh.Request) {
		if request.Type == "subsystem" {
			t.Error("managed SCP requested a subsystem")
			return
		}
		var command struct{ Command string }
		if err := gossh.Unmarshal(request.Payload, &command); err != nil {
			t.Error(err)
			return
		}
		defer func() { _, _ = ch.SendRequest("exit-status", false, gossh.Marshal(struct{ Status uint32 }{0})) }()
		switch {
		case strings.Contains(command.Command, "stat -f -c"):
			_, _ = io.WriteString(ch, "100000 4096 99999 100000\n")
		case strings.Contains(command.Command, "stat -c"):
			mu.Lock()
			defer mu.Unlock()
			if stored == nil {
				_, _ = io.WriteString(ch, "missing")
			} else {
				_, _ = fmt.Fprintf(ch, "8180 %d\n", len(stored))
			}
		case command.Command == "command -v sha256sum >/dev/null":
			return
		case strings.HasPrefix(command.Command, "if test -d "):
			_, _ = io.WriteString(ch, "f")
		case strings.HasPrefix(command.Command, "sha256sum < "):
			mu.Lock()
			defer mu.Unlock()
			if untilChange > 0 {
				untilChange--
				if untilChange == 0 {
					stored[0] ^= 1
				}
			}
			_, _ = fmt.Fprintf(ch, "%x  -\n", sha256.Sum256(stored))
		case strings.Contains(command.Command, "scp -t "):
			reader := bufio.NewReader(ch)
			_, _ = ch.Write([]byte{0})
			if _, err := reader.ReadString('\n'); err != nil {
				t.Error(err)
				return
			}
			_, _ = ch.Write([]byte{0})
			data := make([]byte, len(payload)+1)
			if _, err := io.ReadFull(reader, data); err != nil || string(data[:len(payload)]) != string(payload) {
				t.Errorf("SCP payload: %q %v", data, err)
				return
			}
			mu.Lock()
			stored = append([]byte(nil), data[:len(payload)]...)
			mu.Unlock()
			_, _ = ch.Write([]byte{0})
			_, _ = io.Copy(io.Discard, reader)
		case strings.Contains(command.Command, "scp -f "):
			reader := bufio.NewReader(ch)
			if _, err := reader.ReadByte(); err != nil {
				return
			}
			_, _ = fmt.Fprintf(ch, "C0600 %d target\n", len(payload))
			if _, err := reader.ReadByte(); err != nil {
				return
			}
			mu.Lock()
			_, _ = ch.Write(stored)
			mu.Unlock()
			_, _ = ch.Write([]byte{0})
			_, _ = reader.ReadByte()
		default:
			t.Errorf("unexpected SCP command: %s", command.Command)
		}
	})
	a := managedTestApplication(t, root, cfg)
	sent := managedWait(t, a, WithLocalOperator(t.Context()), TransferRequest{RequestID: "scp-send", Direction: "send", Transport: "scp", SSHProfile: "board", Sources: []string{"source"}, Destination: "/target"})
	if sent.State != "completed" || sent.FilesVerified != 1 {
		t.Fatal(sent)
	}
	got := managedWait(t, a, WithLocalOperator(t.Context()), TransferRequest{RequestID: "scp-receive", Direction: "receive", Transport: "scp", SSHProfile: "board", Sources: []string{"/target"}, Destination: "received"})
	if got.State != "completed" || got.SHA256 != sent.SHA256 {
		t.Fatal(got)
	}
	// Change the source only at the final remote manifest. The copied file
	// has passed its individual verification and must still not be published.
	mu.Lock()
	untilChange = 3
	mu.Unlock()
	changed := managedWait(t, a, WithLocalOperator(t.Context()), TransferRequest{RequestID: "changed", Direction: "receive", Transport: "scp", SSHProfile: "board", Sources: []string{"/target"}, Destination: "unstable"})
	if changed.State != "failed" {
		t.Fatal(changed)
	}
	if _, err := os.Lstat(filepath.Join(root, "unstable")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published unstable source: %v", err)
	}
}

func TestManagedTransferArchiveSizingHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	count := &countingWriter{}
	p := directoryPlan{entries: []directoryEntry{{head: tar.Header{Name: "large", Typeflag: tar.TypeReg, Mode: 0600, Size: 1 << 40}}}}
	done := make(chan error, 1)
	go func() { done <- p.writeToContext(ctx, count) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("archive sizing ignored cancellation")
	}
}

func TestManagedTransferSSHCapacityWithoutInodeAccounting(t *testing.T) {
	v := sshtransport.FileStorage{AvailableBlocks: 10000, BlockSize: 4096, AvailableFiles: ^uint64(0)}
	if err := checkManagedSSHStorage("/out", transferFootprint{bytes: 1024, entries: 2}, v); err != nil {
		t.Fatal(err)
	}
	v.TotalFiles = 100
	if err := checkManagedSSHStorage("/out", transferFootprint{}, v); !errors.Is(err, ErrTransferSpaceUnavailable) {
		t.Fatal(err)
	}
	v.TotalFiles = 0
	v.AvailableBlocks = 0
	if err := checkManagedSSHStorage("/out", transferFootprint{}, v); !errors.Is(err, ErrTransferSpaceInsufficient) {
		t.Fatal(err)
	}
}
