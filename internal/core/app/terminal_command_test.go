package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestExecuteTerminalCommandUsesIsolatedHistoryFreeShell(t *testing.T) {
	for _, actor := range []session.Actor{session.ActorUser, session.ActorAgent} {
		t.Run(string(actor), func(t *testing.T) { testCommandProvenance(t, actor) })
	}
}

func testCommandProvenance(t *testing.T, actor session.Actor) {
	t.Helper()
	manager := session.NewManager()
	terminal := newFakeConnectedSession("board")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM1"}); err != nil {
		t.Fatal(err)
	}
	application, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	application.interruptions.Directory = t.TempDir()

	terminal.onWrite = func(request session.WriteRequest) {
		if request.Actor != session.ActorSystem || len(request.Data) == 1 {
			return
		}
		terminal.mu.Lock()
		started := terminal.events[len(terminal.events)-1]
		terminal.mu.Unlock()
		token := strings.TrimPrefix(started.Metadata["command_id"].(string), "CMD-")
		startMarker := "\x1e\x1f" + token + "\x1f\x1e"
		endMarker := "\x1d\x1c" + token + ":7\x1c\x1d"
		terminal.emitOutput(append(append(append([]byte{}, request.Data...), []byte(startMarker)...), []byte("command output\r\n"+endMarker+"root# ")...))
	}

	ctx := WithLocalOperator(t.Context())
	if actor == session.ActorAgent {
		ctx = controlTestCommandAgent(t, application)
		proof, err := application.SessionControlProof(ctx, "board")
		if err != nil {
			t.Fatal(err)
		}
		ctx = WithControlProof(ctx, proof)
	}
	result, err := application.ExecuteTerminalCommand(ctx, "SER-1", "printf command-output")
	if err != nil {
		t.Fatalf("ExecuteTerminalCommand() error = %v", err)
	}
	if result.SessionID != "board" || result.ExitCode != 7 || result.OutputStart == 0 || result.OutputEnd <= result.OutputStart {
		t.Fatalf("ExecuteTerminalCommand() = %#v, want completed command cursor range and exit 7", result)
	}
	written := terminal.writtenData()
	if !strings.Contains(string(written), bashDeleteCurrentHistoryEntry) || !strings.Contains(string(written), `"$BASH" --noprofile --norc -c 'printf command-output'`) {
		t.Fatalf("terminal bootstrap = %q, want history deletion and isolated child command", written)
	}
	terminal.mu.Lock()
	activity := append([]session.SessionEvent(nil), terminal.activity...)
	events := append([]session.Event(nil), terminal.events...)
	terminal.mu.Unlock()
	if len(activity) != 1 || activity[0].Actor != session.ActorSystem {
		t.Fatalf("write activity = %#v, want one internal system write", activity)
	}
	wantTypes := []session.EventType{
		session.EventSessionCreated,
		session.EventLeaseAcquired,
		session.EventTerminalCommandStarted,
		session.EventTerminalCommandOutputStarted,
		session.EventTerminalCommandCompleted,
		session.EventLeaseReleased,
	}
	if len(events) != len(wantTypes) {
		t.Fatalf("events = %#v, want %v", events, wantTypes)
	}
	for index, want := range wantTypes {
		if events[index].Type != want {
			t.Errorf("event[%d] = %s, want %s", index, events[index].Type, want)
		}
	}
	for _, event := range events {
		switch event.Type {
		case session.EventTerminalCommandStarted, session.EventTerminalCommandCompleted:
			if event.Actor != string(actor) || event.Client != ClientIdentityFromContext(ctx) || event.Metadata["command_id"] != result.CommandID {
				t.Fatalf("incorrect command origin: %+v", event)
			}
		case session.EventTerminalCommandOutputStarted:
			if event.Actor != string(session.ActorSystem) {
				t.Fatalf("protocol event actor = %s", event.Actor)
			}
		}
	}
	if got := events[2].Metadata["command"]; got != "printf command-output" {
		t.Errorf("command presentation = %#v, want original command", got)
	}
	if _, active, err := application.LeaseStatus("SER-1"); err != nil || active {
		t.Errorf("LeaseStatus() = active:%t err:%v, want released", active, err)
	}
	if rows, err := application.interruptions.List(t.Context()); err != nil || len(rows) != 0 || result.RecordWarning != "" {
		t.Fatal("completed command retained its interruption record", rows, err, result.RecordWarning)
	}
}

type interruptedCommandWrite struct {
	*fakeConnectedSession
	accepted int
}

func (s interruptedCommandWrite) Write(request session.WriteRequest) (int, error) {
	request.Data = request.Data[:min(len(request.Data), s.accepted)]
	n, _ := s.fakeConnectedSession.Write(request)
	return n, io.ErrClosedPipe
}

func TestTerminalCommandStartupWriteFailureQuarantinesOnlySubmittedInput(t *testing.T) {
	for _, accepted := range []int{0, 3, MaxTerminalCommandBytes} {
		t.Run(fmt.Sprint(accepted), func(t *testing.T) {
			manager := session.NewManager()
			t.Cleanup(func() { _ = manager.Close() })
			terminal := interruptedCommandWrite{newFakeConnectedSession("board"), accepted}
			if err := manager.Register(terminal); err != nil {
				t.Fatal(err)
			}
			other := newFakeConnectedSession("other")
			if err := manager.Register(other); err != nil {
				t.Fatal(err)
			}
			a, err := New(Dependencies{Manager: manager})
			if err != nil {
				t.Fatal(err)
			}
			a.interruptions.Directory = t.TempDir()
			result, err := a.ExecuteTerminalCommand(WithLocalOperator(t.Context()), terminal.ID(), "pwd")
			if !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("original write failure lost: %v", err)
			}
			got := len(terminal.writtenData())
			if !strings.Contains(err.Error(), fmt.Sprintf("%d bootstrap bytes", got)) || !strings.Contains(err.Error(), result.CommandID) {
				t.Fatal("startup error lost the command ID or submitted count", err)
			}
			_, live := manager.Get(terminal.ID())
			if live != (accepted == 0) || (got == 0) != (accepted == 0) || other.State() != session.StateOpen {
				t.Fatalf("accepted=%d original live=%t other=%s", got, live, other.State())
			}
			rows, err := a.interruptions.List(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if accepted == 0 {
				if len(rows) != 0 {
					t.Fatal("unsubmitted operation marked interrupted", rows)
				}
			} else if len(rows) != 1 || rows[0].ID != result.CommandID || rows[0].DeviceOutcome != "unknown" {
				t.Fatal("missing unknown device outcome", rows)
			}
		})
	}
}

func TestExecuteTerminalCommandRejectsPendingInteractiveInputWithoutBootstrap(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeConnectedSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatal(err)
	}
	application, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := application.WriteSession(WithLocalOperator(context.Background()), "session-1", session.WriteRequest{Actor: session.ActorUser, Data: []byte("ls")}); err != nil {
		t.Fatal(err)
	}

	_, err = application.ExecuteTerminalCommand(WithLocalOperator(t.Context()), "session-1", "pwd")
	if !errors.Is(err, ErrTerminalCommandInputPending) {
		t.Fatalf("ExecuteTerminalCommand() error = %v, want ErrTerminalCommandInputPending", err)
	}
	if got := string(terminal.writtenData()); got != "ls" {
		t.Fatalf("terminal writes = %q, want no command bootstrap after pending input", got)
	}
	if _, active, err := application.LeaseStatus("session-1"); err != nil || active {
		t.Errorf("LeaseStatus() = active:%t err:%v, want released", active, err)
	}
}

func TestExecuteTerminalCommandRejectsNonBashParentAndReleasesLease(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeConnectedSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatal(err)
	}
	application, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	terminal.onWrite = func(request session.WriteRequest) {
		terminal.mu.Lock()
		started := terminal.events[len(terminal.events)-1]
		terminal.mu.Unlock()
		token := strings.TrimPrefix(started.Metadata["command_id"].(string), "CMD-")
		terminal.emitOutput([]byte("\x1d\x1c" + token + ":UNSUPPORTED\x1c\x1d"))
	}

	_, err = application.ExecuteTerminalCommand(WithLocalOperator(t.Context()), "session-1", "pwd")
	if !errors.Is(err, ErrTerminalCommandRequiresBash) {
		t.Fatalf("ExecuteTerminalCommand() error = %v, want ErrTerminalCommandRequiresBash", err)
	}
	if terminal.closed {
		t.Fatal("unsupported shell closed the Session")
	}
	if _, active, err := application.LeaseStatus("session-1"); err != nil || active {
		t.Errorf("LeaseStatus() = active:%t err:%v, want released", active, err)
	}
}

func TestExecuteTerminalCommandCancellationRestoresProtocolAndReleasesLease(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeConnectedSession("session-1")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(terminal); err != nil {
		t.Fatal(err)
	}
	application, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	var token string
	terminal.onWrite = func(request session.WriteRequest) {
		if len(request.Data) == 1 && request.Data[0] == 0x03 {
			terminal.emitOutput([]byte("\x1d\x1c" + token + ":130\x1c\x1droot# "))
			return
		}
		terminal.mu.Lock()
		started := terminal.events[len(terminal.events)-1]
		terminal.mu.Unlock()
		token = strings.TrimPrefix(started.Metadata["command_id"].(string), "CMD-")
		terminal.emitOutput([]byte("\x1e\x1f" + token + "\x1f\x1e"))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err = application.ExecuteTerminalCommand(WithLocalOperator(ctx), "session-1", "sleep 60")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ExecuteTerminalCommand() error = %v, want deadline exceeded", err)
	}
	if terminal.closed {
		t.Fatal("bounded Ctrl+C recovery closed a usable Session")
	}
	if !strings.HasSuffix(string(terminal.writtenData()), string([]byte{0x03})) {
		t.Fatalf("terminal writes = %q, want recovery Ctrl+C", terminal.writtenData())
	}
	if _, active, err := application.LeaseStatus("session-1"); err != nil || active {
		t.Errorf("LeaseStatus() = active:%t err:%v, want released", active, err)
	}
}

func TestTerminalCommandCancellationAfterReconnectPreservesReplacement(t *testing.T) {
	a, original := newSerialTestApplication(t)
	a.interruptions.Directory = t.TempDir()
	defer a.manager.Close()
	started := make(chan struct{}, 1)
	original.onWrite = func(session.WriteRequest) { started <- struct{}{} }
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := a.ExecuteTerminalCommand(WithLocalOperator(ctx), original.ID(), "pwd")
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("command never reached the original stream: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("command did not start")
	}
	// Hold the removed stream open until after cancellation so the old worker
	// observes the new registration during its failed recovery.
	taken, ref, ok := a.manager.RemoveWithReference(original.ID())
	if !ok {
		t.Fatal("original registration missing")
	}
	defer taken.Close()
	next := newFakeConnectedSession(original.ID())
	if err := next.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.Register(next); err != nil {
		t.Fatal(err)
	}
	oldLease, _ := a.leases.status(original.ID())
	request := session.WriteRequest{Actor: session.ActorUser, Data: []byte("stale")}
	if _, err := a.WriteSessionWithLease(WithLocalOperator(t.Context()), next.ID(), oldLease.Owner, request); !errors.Is(err, ErrLeaseNotOwned) {
		t.Fatalf("replacement accepted original lease: %v", err)
	}
	a.leases.removeRegistration(original.ID(), ref)
	lease, err := a.AcquireLease(WithLocalOperator(t.Context()), next.ID(), "next-owner", LeaseTypeTerminal)
	if err != nil {
		t.Fatal(err)
	}
	defer a.ReleaseLease(WithLocalOperator(t.Context()), next.ID(), lease.Owner)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled command returned %v", err)
	}
	if _, err := a.RenewLease(WithLocalOperator(t.Context()), next.ID(), lease.Owner); err != nil || next.State() != session.StateOpen || len(next.writtenData()) != 0 {
		t.Fatalf("replacement state=%v data=%q renew=%v", next.State(), next.writtenData(), err)
	}
	rows, err := a.interruptions.List(t.Context())
	if err != nil || len(rows) != 1 || rows[0].DeviceOutcome != "unknown" {
		t.Fatal("lost the original command's unconfirmed result", rows, err)
	}
}

func TestTerminalCommandBootstrapDeletesItsBashHistoryEntry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Bash history check is unavailable on Windows")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is unavailable")
	}
	bootstrap := terminalCommandBootstrap("printf AI_COMMAND_OUTPUT", "00112233445566778899aabb")
	command := exec.Command(bash, "--noprofile", "--norc", "-i")
	command.Env = append(os.Environ(), "HISTFILE=/dev/null")
	command.Stdin = strings.NewReader("echo USER_COMMAND_BEFORE_AGENT\n" + bootstrap + "\nhistory\nexit\n")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("interactive Bash history check error = %v, output = %q", err, output)
	}
	if regexp.MustCompile(`(?m)^\s*[0-9]+\s+.*ct_finish`).Match(output) {
		t.Fatalf("interactive Bash history retained terminal command bootstrap: %q", output)
	}
	if !strings.Contains(string(output), "echo USER_COMMAND_BEFORE_AGENT") {
		t.Fatalf("interactive Bash history lost prior user command: %q", output)
	}
}

func TestTerminalCommandBootstrapRestoresPTYEcho(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("util-linux script PTY check runs only on Linux")
	}
	bash, bashErr := exec.LookPath("bash")
	script, scriptErr := exec.LookPath("script")
	if bashErr != nil || scriptErr != nil {
		t.Skip("Bash or util-linux script is unavailable")
	}
	bootstrap := terminalCommandBootstrap("printf AI_PTY_OUTPUT", "00112233445566778899aabb")
	commandLine := fmt.Sprintf("HISTFILE=/dev/null %s --noprofile --norc -i", quoteTerminalCommand(bash))
	command := exec.Command(script, "-qfec", commandLine, "/dev/null")
	command.Stdin = strings.NewReader("echo USER_BEFORE_PTY_AGENT\n" + bootstrap + "\nprintf '__CTERM_STTY__ '; stty -a\nhistory\nexit\n")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("PTY Bash command error = %v, output = %q", err, output)
	}
	if !strings.Contains(string(output), "AI_PTY_OUTPUT") {
		t.Fatalf("PTY Bash output = %q, want child command output", output)
	}
	if !regexp.MustCompile(`__CTERM_STTY__[\s\S]*[ ;]echo[ ;]`).Match(output) {
		t.Fatalf("PTY Bash did not restore terminal echo: %q", output)
	}
	if regexp.MustCompile(`(?m)^\s*[0-9]+\s+.*ct_finish`).Match(output) {
		t.Fatalf("PTY Bash history retained terminal command bootstrap: %q", output)
	}
}

func TestValidateTerminalCommandRejectsUnsafeOrOversizedInput(t *testing.T) {
	tests := []struct {
		name    string
		command string
		want    error
	}{
		{name: "empty", command: "  ", want: ErrTerminalCommandRequired},
		{name: "multiline", command: "pwd\nwhoami", want: ErrTerminalCommandControlCharacter},
		{name: "escape", command: "printf \x1b", want: ErrTerminalCommandControlCharacter},
		{name: "too large", command: strings.Repeat("x", MaxTerminalCommandBytes+1), want: ErrTerminalCommandTooLarge},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := validateTerminalCommand(test.command); !errors.Is(err, test.want) {
				t.Fatalf("validateTerminalCommand() error = %v, want %v", err, test.want)
			}
		})
	}
}
