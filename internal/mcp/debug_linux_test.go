package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/channel"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	"github.com/akira-init1/ChannelTerm/internal/mcp/terminal"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sys/unix"
)

type debugFixture struct {
	shell *exec.Cmd
	mu    sync.Mutex
	tail  []byte

	terminal session.Session
	app      *app.Application
	client   *protocol.ClientSession
	proof    app.InstanceProof
	slave    *os.File
	original *unix.Termios
	elf      string
	records  config.TaskInterruptions
	owner    string
	id       string
	cursor   uint64
	sequence int
}

func newDebugFixture(t *testing.T) *debugFixture {
	t.Helper()
	if os.Getenv("CHANNELTERM_TEST_GDB") != "1" {
		t.Skip("opt-in real local GDB/gdbserver/PTY test: CHANNELTERM_TEST_GDB=1")
	}
	for _, name := range []string{"gdb", "gdbserver", "gcc", "bash", "setsid"} {
		if _, e := exec.LookPath(name); e != nil {
			t.Fatal(e)
		}
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "addition.c")
	elf := filepath.Join(dir, "addition")
	code := `#include <dirent.h>
#include <pthread.h>
#include <signal.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <sys/prctl.h>
#include <sys/stat.h>
volatile int done;
int no_new_privs;
/* A debugger interrupt pending during disconnect must not end this fixture. */
void handle_interrupt(int signal_number) { (void)signal_number; }
void *worker(void *p) { while (!done) usleep(1000); return 0; }
int plus(int a, int b) {
 int result = a + b;
 return result;
}
int add(int a, int b) {
 int sum = plus(a, b);
 return sum;
}
int main(int argc, char **argv) {
 no_new_privs = prctl(PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0);
 if (argc == 3 && (strcmp(argv[1], "wait") == 0 || strcmp(argv[1], "wait-retain-fd") == 0)) {
  int retained_fd = strcmp(argv[1], "wait-retain-fd") == 0 ? 3 : -1;
  /* The attach fixture must not inherit runner pipes, sockets or PTYs. */
  DIR *fds = opendir("/proc/self/fd");
  if (!fds) return 20;
  struct dirent *entry;
  while ((entry = readdir(fds)) != NULL) {
   int fd = atoi(entry->d_name);
   if (fd > 2 && fd != retained_fd && fd != dirfd(fds) && close(fd) != 0) return 21;
  }
  if (closedir(fds) != 0) return 22;
  struct sigaction action = {0};
  action.sa_handler = handle_interrupt;
  sigemptyset(&action.sa_mask);
  if (sigaction(SIGINT, &action, NULL) != 0) return 25;
  if (prctl(PR_SET_PTRACER, PR_SET_PTRACER_ANY, 0, 0, 0) != 0) return 23;
  /* mkdir publishes readiness without leaving a notification FD open. */
  if (mkdir(argv[2], 0700) != 0) return 24;
 }
 if (argc > 1) {
  unsigned int remaining = 60;
  while (remaining != 0) remaining = sleep(remaining);
  return 0;
 }
 pthread_t thread;
 pthread_create(&thread, 0, worker, 0);
 int result = add(3, 4);
 done = 1;
 pthread_join(thread, 0);
 return result == 7 ? 0 : 1;
}
`
	if e := os.WriteFile(source, []byte(code), 0600); e != nil {
		t.Fatal(e)
	}
	if out, e := exec.Command("gcc", "-g", "-O0", "-fno-omit-frame-pointer", "-pthread", "-o", elf, source).CombinedOutput(); e != nil {
		t.Fatalf("gcc: %v %s", e, out)
	}
	fd, e := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if e != nil {
		t.Fatal(e)
	}
	master := os.NewFile(uintptr(fd), "debug-pty")
	t.Cleanup(func() { master.Close() })
	if e = unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); e != nil {
		t.Fatal(e)
	}
	n, e := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if e != nil {
		t.Fatal(e)
	}
	slave, e := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { slave.Close() })
	shell := exec.Command("bash", "--noprofile", "--norc", "-i")
	shell.Stdin = slave
	shell.Stdout = slave
	shell.Stderr = slave
	shell.Env = append(os.Environ(), "PS1=CT_DEBUG_READY> ", "HISTFILE=/dev/null", "TERM=dumb")
	shell.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if e = shell.Start(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { shell.Process.Kill(); shell.Wait() })
	stream, e := channel.NewStream(master)
	if e != nil {
		t.Fatal(e)
	}
	s, e := session.New("debug-pty", stream)
	if e != nil {
		t.Fatal(e)
	}
	manager := session.NewManager()
	if e = manager.RegisterWithMetadata(s, session.SessionMetadata{Transport: "serial", Endpoint: "PTY-SIMULATION"}); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { manager.Close() })
	records := config.TaskInterruptions{Directory: filepath.Join(dir, "interruptions")}
	a, e := app.New(app.Dependencies{Manager: manager, TaskInterruptions: records})
	if e != nil {
		t.Fatal(e)
	}
	tools, e := terminal.NewTools(a)
	if e != nil {
		t.Fatal(e)
	}
	registry := tool.NewRegistry()
	for _, x := range tools {
		if e = registry.Register(x); e != nil {
			t.Fatal(e)
		}
	}
	client, proof, closeClient := connectTestClientWithProof(t, registry, testControlContext(t.Context()))
	t.Cleanup(closeClient)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cursor := session.OutputCursor(0)
	output := ""
	for !strings.Contains(output, "CT_DEBUG_READY>") {
		chunk, e := s.ReadOutput(ctx, cursor, 4096)
		if e != nil {
			t.Fatal(e)
		}
		output += string(chunk.Data)
		cursor = chunk.Next
	}
	original, e := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if e != nil {
		t.Fatal(e)
	}
	fixture := &debugFixture{shell: shell, terminal: s, app: a, client: client, proof: proof, slave: slave, original: original, elf: elf, records: records, owner: strings.Repeat("test-owner-", 4)}
	watch, stopWatch := context.WithCancel(context.Background())
	t.Cleanup(stopWatch)
	go func() {
		cur := cursor
		for {
			chunk, e := s.ReadOutput(watch, cur, 4096)
			if e != nil {
				return
			}
			cur = chunk.Next
			fixture.mu.Lock()
			fixture.tail = append(fixture.tail, chunk.Data...)
			if len(fixture.tail) > 4096 {
				fixture.tail = fixture.tail[len(fixture.tail)-4096:]
			}
			fixture.mu.Unlock()
		}
	}()
	return fixture
}
func (f *debugFixture) call(t *testing.T, name string, args map[string]any) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	result, e := f.client.CallTool(ctx, &protocol.CallToolParams{Name: name, Arguments: args})
	if e != nil {
		t.Fatal(e)
	}
	if result.IsError {
		data, _ := json.Marshal(result.Content)
		tail, _ := f.terminal.ReadRecent(1500)
		t.Logf("terminal tail: %q", tail.Data)
		t.Fatalf("%s: %s", name, data)
	}
	data, e := json.Marshal(result.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var out map[string]any
	if e = json.Unmarshal(data, &out); e != nil {
		t.Fatal(e)
	}
	return out
}
func (f *debugFixture) start(t *testing.T, pid int) {
	t.Helper()
	q := map[string]any{"session_id": "debug-pty", "owner": f.owner, "request_id": "start-addition", "elf": f.elf, "pid": pid}
	out := f.call(t, "debug_start", q)
	f.id = out["status"].(map[string]any)["debug_id"].(string)
	if marker, err := os.Stat(filepath.Join(f.records.Directory, f.id+".pending")); err != nil || !marker.Mode().IsRegular() || marker.Size() != 0 {
		t.Fatal("running GDB session has no durable interruption record", err)
	}
	again := f.call(t, "debug_start", q)
	if out["status"].(map[string]any)["debug_id"] != again["status"].(map[string]any)["debug_id"] {
		t.Fatalf("start retry changed result: %v / %v", out, again)
	}
	t.Cleanup(func() {
		if f.id != "" {
			callTool(t, f.client, "debug_stop", map[string]any{"debug_id": f.id, "owner": f.owner})
		}
	})
}
func (f *debugFixture) command(t *testing.T, action, argument string) map[string]any {
	t.Helper()
	f.sequence++
	return f.call(t, "debug_command", map[string]any{"debug_id": f.id, "owner": f.owner, "request_id": fmt.Sprint(f.sequence), "action": action, "argument": argument})
}
func (f *debugFixture) wait(t *testing.T, class string) map[string]any {
	t.Helper()
	for {
		out := f.call(t, "debug_events", map[string]any{"debug_id": f.id, "owner": f.owner, "cursor": f.cursor, "timeout_ms": 20000})
		f.cursor = uint64(out["next"].(float64))
		for _, value := range out["events"].([]any) {
			record := value.(map[string]any)["record"].(map[string]any)
			if record["kind"] == "lifecycle" {
				t.Logf("lifecycle: %v", record)
			}
			if record["class"] == class {
				return record
			}
		}
		status := out["status"].(map[string]any)
		if status["state"] == "failed" {
			f.mu.Lock()
			tail := string(f.tail)
			f.mu.Unlock()
			t.Logf("independent observer tail: %q", tail)
			t.Fatalf("debug failed: %v", status)
		}
	}
}
func (f *debugFixture) assertShell(t *testing.T) {
	t.Helper()
	current, e := unix.IoctlGetTermios(int(f.slave.Fd()), unix.TCGETS)
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(f.original, current) {
		t.Fatalf("termios not restored: before=%+v after=%+v", f.original, current)
	}
	if _, active, e := f.app.LeaseStatus("debug-pty"); e != nil || active {
		t.Fatalf("lease still active=%t err=%v", active, e)
	}
	if f.id != "" {
		if _, err := os.Stat(filepath.Join(f.records.Directory, f.id+".pending")); !os.IsNotExist(err) {
			t.Fatal("restored GDB task retained an interruption record", err)
		}
	}
	result, e := f.app.ExecuteTerminalCommand(app.WithLocalOperator(t.Context()), "debug-pty", "printf 'AFTER_DEBUG_UNIQUE_241809'")
	if e != nil || result.ExitCode != 0 {
		t.Fatalf("shell unusable: %+v %v", result, e)
	}
}

func TestGDBLocalMCPAddition(t *testing.T) {
	f := newDebugFixture(t)
	f.start(t, 0)
	if _, e := f.app.WriteSession(app.WithLocalOperator(context.Background()), "debug-pty", session.WriteRequest{Actor: session.ActorUser, Data: []byte("bad")}); e == nil {
		t.Fatal("ordinary write bypassed lease")
	}
	f.command(t, "break_insert", "add")
	// Discard the initial remote connection stop before continuing.
	f.wait(t, "stopped")
	f.command(t, "continue", "")
	f.wait(t, "stopped")
	for _, action := range []string{"arguments", "variables", "stack", "threads", "registers", "register_names"} {
		out := f.command(t, action, "")
		t.Logf("%s returned structured MI results", action)
		record := out["record"].(map[string]any)
		results := record["results"].(map[string]any)
		switch action {
		case "arguments":
			b, _ := json.Marshal(results)
			if !strings.Contains(string(b), `"name":"a","value":"3"`) || !strings.Contains(string(b), `"name":"b","value":"4"`) {
				t.Fatalf("arguments: %s", b)
			}
		case "variables":
			if len(results["variables"].([]any)) < 3 {
				t.Fatalf("variables: %v", results)
			}
		case "stack":
			if !strings.Contains(fmt.Sprint(results), "add") {
				t.Fatalf("stack: %v", results)
			}
		case "threads":
			if len(results["threads"].([]any)) != 2 {
				t.Fatalf("threads: %v", results)
			}
		case "registers":
			if len(results["register-values"].([]any)) < 16 {
				t.Fatalf("registers: %v", results)
			}
		case "register_names":
			if len(results["register-names"].([]any)) < 16 {
				t.Fatalf("register names: %v", results)
			}
		}
	}
	if out := f.command(t, "evaluate", "no_new_privs"); out["record"].(map[string]any)["results"].(map[string]any)["value"] != "1" {
		t.Fatal("launched program did not inherit no_new_privs", out)
	}
	if out := f.command(t, "evaluate", "a + b"); out["record"].(map[string]any)["results"].(map[string]any)["value"] != "7" {
		t.Fatalf("wrong addition: %v", out)
	}
	f.command(t, "step", "")
	if stop := f.wait(t, "stopped"); !strings.Contains(fmt.Sprint(stop), "plus") {
		t.Fatalf("step did not enter plus: %v", stop)
	}
	f.command(t, "next", "")
	f.wait(t, "stopped")
	f.command(t, "finish", "")
	f.wait(t, "stopped")
	// Returning from plus can stop before its return value is stored in sum.
	f.command(t, "next", "")
	f.wait(t, "stopped")
	if out := f.command(t, "evaluate", "sum"); out["record"].(map[string]any)["results"].(map[string]any)["value"] != "7" {
		t.Fatalf("wrong sum: %v", out)
	}
	f.command(t, "finish", "")
	f.wait(t, "stopped")
	f.command(t, "continue", "")
	// Automatic shell recovery releases control. Observe its completion before
	// fetching a fresh generation for the final MCP event read.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var cursor session.EventCursor
	recovered := false
	for !recovered {
		chunk, err := f.terminal.ReadEvents(ctx, cursor, 128)
		if err != nil {
			t.Fatalf("waiting for automatic shell recovery: %v", err)
		}
		cursor = chunk.Next
		for _, event := range chunk.Events {
			if event.Type == session.EventDebugState && event.Metadata["debug_id"] == f.id && event.Metadata["state"] == "closed" {
				recovered = true
				break
			}
		}
	}
	f.wait(t, "closed")
	out := f.call(t, "debug_stop", map[string]any{"debug_id": f.id, "owner": f.owner})
	if out["status"].(map[string]any)["state"] != "closed" {
		t.Fatalf("stop: %v", out)
	}
	f.assertShell(t)
}

// startAttachInferior waits until the disposable target has closed all extra
// descriptors and enabled ptrace. A fixed startup sleep cannot prove isolation.
// retainedFD deliberately preserves FD 3 for rejection tests, while still closing
// unrelated runner descriptors that could mask the expected rejection reason.
func (f *debugFixture) startAttachInferior(t *testing.T, retainedFD *os.File, extraFiles ...*os.File) *exec.Cmd {
	t.Helper()
	ready := filepath.Join(t.TempDir(), "ready")
	mode := "wait"
	wantFDs := 3
	if retainedFD != nil {
		mode = "wait-retain-fd"
		wantFDs++
		extraFiles = append([]*os.File{retainedFD}, extraFiles...)
	}
	inferior := exec.Command(f.elf, mode, ready)
	inferior.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	inferior.ExtraFiles = extraFiles
	if e := inferior.Start(); e != nil {
		t.Fatal(e)
	}
	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = inferior.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		inferior.Process.Kill()
		<-exited
		if t.Failed() {
			t.Logf("attach fixture exit: %v", waitErr)
		}
	})
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		select {
		case <-exited:
			t.Fatalf("attach fixture exited before readiness: %v", waitErr)
		case <-timeout.C:
			t.Fatal("attach fixture did not signal readiness")
		case <-ticker.C:
		}
	}
	fdDir := fmt.Sprintf("/proc/%d/fd", inferior.Process.Pid)
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != wantFDs {
		t.Fatalf("attach fixture retained extra descriptors: %v", entries)
	}
	for _, entry := range entries {
		if retainedFD != nil && entry.Name() == "3" {
			want, err := retainedFD.Stat()
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.Stat(filepath.Join(fdDir, entry.Name()))
			if err != nil || !os.SameFile(want, got) {
				t.Fatalf("attach fixture retained wrong FD: %v", err)
			}
			continue
		}
		target, err := os.Readlink(filepath.Join(fdDir, entry.Name()))
		if err != nil || target != "/dev/null" {
			t.Fatalf("attach fixture FD %s = %q: %v", entry.Name(), target, err)
		}
	}
	return inferior
}

// waitInferiorDetached observes kernel cleanup rather than assuming that sending
// SIGKILL to gdbserver synchronously clears the inferior's TracerPid.
func waitInferiorDetached(t *testing.T, inferior *exec.Cmd) {
	t.Helper()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", inferior.Process.Pid))
		if err != nil {
			t.Fatalf("attached process did not survive: %v", err)
		}
		if strings.Contains(string(status), "State:\tZ") || strings.Contains(string(status), "State:\tX") {
			t.Fatalf("attached process exited: %s", status)
		}
		if strings.Contains(string(status), "TracerPid:\t0\n") {
			return
		}
		select {
		case <-timeout.C:
			t.Fatalf("process still traced after cleanup deadline: %s", status)
		case <-ticker.C:
		}
	}
}

func TestGDBLocalMCPAttachDetach(t *testing.T) {
	f := newDebugFixture(t)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reader.Close(); writer.Close() })
	// Deliberately inherit both a pipe and the Session PTY. The child must close
	// them before signalling readiness; the production attach guard stays strict.
	inferior := f.startAttachInferior(t, nil, reader, f.slave)
	f.start(t, inferior.Process.Pid)
	if res := callTool(t, f.client, "debug_stop", map[string]any{"debug_id": f.id, "owner": f.owner, "terminate": true}); !res.IsError || !strings.Contains(resultText(t, res), "attached process") {
		t.Fatal("attached termination accepted")
	}
	f.command(t, "continue", "")
	f.call(t, "debug_stop", map[string]any{"debug_id": f.id, "owner": f.owner})
	waitInferiorDetached(t, inferior)
	f.assertShell(t)
}

func TestGDBLocalAndExternalBridgeExcludeEachOther(t *testing.T) {
	for _, managedFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("managed_first_%t", managedFirst), func(t *testing.T) {
			f := newDebugFixture(t)
			operator := app.WithLocalOperator(t.Context())
			q := app.BridgeStartRequest{SessionID: f.terminal.ID(), Owner: f.owner, RequestID: "bridge", ListenAddress: "127.0.0.1:0", AcknowledgeUnverifiedTarget: true}
			if managedFirst {
				f.start(t, 0)
				bridge, err := f.app.StartRSPBridge(operator, q)
				if !errors.Is(err, app.ErrSessionBusy) || bridge.Connection != nil {
					t.Fatal("external bridge admitted over managed lease", err)
				}
				f.call(t, "debug_stop", map[string]any{"debug_id": f.id, "owner": f.owner})
				f.assertShell(t)
				return
			}
			bridge, err := f.app.StartRSPBridge(operator, q)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = f.app.CloseRSPBridge(operator, bridge.Status.BridgeID, q.Owner) })
			_, err = f.app.StartDebug(operator, app.DebugStartRequest{SessionID: q.SessionID, Owner: f.owner, RequestID: "managed", ELF: f.elf})
			if !errors.Is(err, app.ErrSessionBusy) {
				t.Fatal("managed GDB admitted over external bridge lease", err)
			}
			if status, err := f.app.RSPBridgeStatus(operator, bridge.Status.BridgeID, q.Owner); err != nil || status.State != "listening" {
				t.Fatal("conflict disturbed the existing bridge", status.State, err)
			}
		})
	}
}

func TestGDBLocalHostShutdownDetachesInferior(t *testing.T) {
	f := newDebugFixture(t)
	inferior := f.startAttachInferior(t, nil)
	f.start(t, inferior.Process.Pid)
	f.command(t, "continue", "")
	grace, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := f.app.Shutdown(grace); err != nil {
		t.Fatal(err)
	}
	waitInferiorDetached(t, inferior)
	if _, err := os.Stat(filepath.Join(f.records.Directory, f.id+".pending")); !os.IsNotExist(err) {
		t.Fatalf("interruption marker after debugger cleanup: %v", err)
	}
}

func TestGDBLocalHumanTakeoverDetachesInferior(t *testing.T) {
	f := newDebugFixture(t)
	inferior := f.startAttachInferior(t, nil)
	f.start(t, inferior.Process.Pid)
	f.command(t, "continue", "")
	human := testControlContext(t.Context())
	_, instance, err := f.app.RegisterClientInstance(human, app.InstanceRegistration{Name: "operator", Entry: "test"})
	if err != nil {
		t.Fatal(err)
	}
	human, err = f.app.BindClientInstance(app.WithInstanceProof(human, instance), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	view, err := f.app.SessionControl(human, f.terminal.ID())
	if err != nil {
		t.Fatal(err)
	}
	proof := app.ControlProof{Version: view.Version, OperationID: view.OperationID}
	result, err := f.app.TakeControl(human, f.terminal.ID(), proof)
	deadline := time.Now().Add(15 * time.Second)
	for err == nil && result.Status == "stopping" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		result, err = f.app.ControlOutcome(human, f.terminal.ID(), proof)
	}
	if err != nil || result.Status != "taken_over" || result.Recovery != "restored" {
		t.Fatalf("takeover did not recover the debugger: %+v, %v", result, err)
	}
	waitInferiorDetached(t, inferior)
	f.assertShell(t)
}

func TestGDBLocalAgentCannotLaunchOrAttachWithoutTargetAuthority(t *testing.T) {
	f := newDebugFixture(t)
	inferior := f.startAttachInferior(t, nil)
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	identity, token, err := store.AddAgent("fixture", "Debugger")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetWriteAllowed(identity.ID, true); err != nil {
		t.Fatal(err)
	}
	host := app.NewHostCredentials(store)
	ctx, release, err := host.Authenticate(t.Context(), token)
	if err != nil || ctx == nil {
		t.Fatal("authentication", err)
	}
	defer release()
	_, proof, err := f.app.RegisterClientInstance(ctx, app.InstanceRegistration{Name: "fixture", Entry: "test"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err = f.app.BindClientInstance(app.WithInstanceProof(ctx, proof), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	ctx = app.ExternalControl(ctx)
	if _, err := f.app.SessionControl(ctx, f.terminal.ID()); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("control snapshot without observation grant: got %v, want ErrSessionNotFound", err)
	}
	// Supply the current version from the fixture operator so a stale proof
	// cannot account for the denials below. The Agent's grants stay unchanged.
	idle, err := f.app.SessionControl(app.WithLocalOperator(t.Context()), f.terminal.ID())
	if err != nil {
		t.Fatalf("operator control snapshot: %v", err)
	}
	control := app.ControlProof{Version: idle.Version}
	if _, err := f.app.BeginControl(ctx, f.terminal.ID(), control); !errors.Is(err, app.ErrTerminalWriteGrantRequired) {
		t.Fatal("debug fixture unexpectedly received a raw terminal grant", err)
	}
	ctx = app.WithControlProof(ctx, control)
	for _, pid := range []int{0, inferior.Process.Pid} {
		status, err := f.app.StartDebug(ctx, app.DebugStartRequest{SessionID: f.terminal.ID(), Owner: f.owner, RequestID: "start", ELF: f.elf, PID: pid})
		if !errors.Is(err, app.ErrManagedDebugTargetRequired) || status.DebugID != "" {
			t.Fatal("Agent admitted without program or process authority", status, err)
		}
	}
	waitInferiorDetached(t, inferior)
	f.assertShell(t)
}

func TestGDBLocalRejectsUnsafeAttachAndMismatchedELF(t *testing.T) {
	f := newDebugFixture(t)
	ctx := app.WithLocalOperator(t.Context())
	// A Bash process owns the very PTY used by this Session.
	bash, e := os.Readlink(fmt.Sprintf("/proc/%d/exe", f.shell.Process.Pid))
	if e != nil {
		t.Fatal(e)
	}
	_, e = f.app.StartDebug(ctx, app.DebugStartRequest{SessionID: "debug-pty", Owner: f.owner, RequestID: "unsafe-attach", ELF: bash, PID: f.shell.Process.Pid})
	if e == nil || !strings.Contains(e.Error(), "controlling terminal") {
		t.Fatalf("unsafe attach: %v", e)
	}
	reader, writer, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { reader.Close(); writer.Close() })
	for _, descriptor := range []struct {
		name, want string
		file       *os.File
	}{
		{"pipe", "pipe/socket", reader},
		{"pty", "character-device", f.slave},
	} {
		t.Run(descriptor.name, func(t *testing.T) {
			// No controlling terminal remains, so the retained FD must be rejected.
			inferior := f.startAttachInferior(t, descriptor.file)
			_, err := f.app.StartDebug(ctx, app.DebugStartRequest{SessionID: "debug-pty", Owner: f.owner, RequestID: "unsafe-" + descriptor.name, ELF: f.elf, PID: inferior.Process.Pid})
			if err == nil || !strings.Contains(err.Error(), descriptor.want) {
				t.Fatalf("attach with retained %s: %v", descriptor.name, err)
			}
		})
	}
	data, e := os.ReadFile(f.elf)
	if e != nil {
		t.Fatal(e)
	}
	data[18] = 0
	data[19] = 0
	bad := filepath.Join(t.TempDir(), "wrong-arch")
	if e = os.WriteFile(bad, data, 0700); e != nil {
		t.Fatal(e)
	}
	_, e = f.app.StartDebug(ctx, app.DebugStartRequest{SessionID: "debug-pty", Owner: f.owner, RequestID: "wrong-elf", ELF: bad})
	if e == nil || !strings.Contains(e.Error(), "architecture mismatch") {
		t.Fatalf("ELF mismatch: %v", e)
	}
	f.assertShell(t)
}

func TestGDBLocalLostShellFailsClosed(t *testing.T) {
	f := newDebugFixture(t)
	f.start(t, 0)
	// Keep the PTY slave open. Depending on when gdbserver detects the lost
	// shell, either detach or the subsequent shell verification can fail.
	if e := f.shell.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	res := callTool(t, f.client, "debug_stop", map[string]any{"debug_id": f.id, "owner": f.owner})
	if !res.IsError {
		t.Fatalf("missing shell falsely recovered: %s", resultText(t, res))
	}
	events := f.call(t, "debug_events", map[string]any{"debug_id": f.id, "owner": f.owner, "cursor": f.cursor})
	status := events["status"].(map[string]any)
	if status["state"] != "failed" || f.terminal.State() != session.StateClosed {
		t.Fatal("missing shell left run or Session active", status, f.terminal.State())
	}
	switch status["recovery_failure"] {
	case "detach", "footer", "shell_probe", "rsp", "session", "mi":
	default:
		t.Fatal("missing recovery failure stage", status)
	}
	cause, _ := status["error"].(string)
	if cause == "" || !strings.Contains(resultText(t, res), cause) {
		t.Fatal("Stop lost the retained diagnostic", status, resultText(t, res))
	}
	if _, e := f.app.WriteSession(app.WithLocalOperator(context.Background()), "debug-pty", session.WriteRequest{Actor: session.ActorUser, Data: []byte("printf should-not-run\n")}); e == nil {
		t.Fatal("ordinary input reopened after failed recovery")
	}
	if again := callTool(t, f.client, "debug_stop", map[string]any{"debug_id": f.id, "owner": f.owner}); !again.IsError || resultText(t, again) != resultText(t, res) {
		t.Fatal("repeat Stop changed the failure", resultText(t, again))
	}
	// A fresh Host can inspect the durable record without recreating the run.
	manager := session.NewManager()
	t.Cleanup(func() { manager.Close() })
	fresh, err := app.New(app.Dependencies{Manager: manager, TaskInterruptions: f.records})
	if err != nil {
		t.Fatal(err)
	}
	overview, err := fresh.DebugOverview(app.WithLocalOperator(t.Context()))
	if err != nil || len(overview.Operations) != 0 || len(fresh.ListSessions()) != 0 {
		t.Fatal("fresh Application revived interrupted work", overview, err)
	}
	rows, err := f.records.List(t.Context())
	if err != nil || len(rows) != 1 || rows[0].ID != f.id || rows[0].State != "interrupted" || rows[0].DeviceOutcome != "unknown" {
		t.Fatal("failed shell recovery did not leave a reviewable debugger record", rows, err)
	}
}

func TestGDBLocalMCPAuthorizationAndIdempotency(t *testing.T) {
	f := newDebugFixture(t)
	f.start(t, 0)
	q := map[string]any{"debug_id": f.id, "owner": f.owner, "request_id": "same-break", "action": "break_insert", "argument": "add"}
	first := f.call(t, "debug_command", q)
	again := f.call(t, "debug_command", q)
	if !reflect.DeepEqual(first, again) {
		t.Fatalf("command retry: %v / %v", first, again)
	}
	q["argument"] = "main"
	if res := callTool(t, f.client, "debug_command", q); !res.IsError {
		t.Fatal("conflicting command retry accepted")
	}
	q["owner"], q["request_id"] = "wrong", "bad-owner"
	if res := callTool(t, f.client, "debug_command", q); !res.IsError {
		t.Fatal("wrong command owner accepted")
	}
	if res := callTool(t, f.client, "debug_stop", map[string]any{"debug_id": f.id, "owner": "wrong"}); !res.IsError {
		t.Fatal("wrong stop owner accepted")
	}
	if res := callTool(t, f.client, "debug_events", map[string]any{"debug_id": f.id, "owner": "wrong", "cursor": 0}); !res.IsError {
		t.Fatal("wrong event owner accepted")
	}
	f.command(t, "renew", "")
	f.call(t, "debug_stop", map[string]any{"debug_id": f.id, "owner": f.owner, "terminate": true})
	f.assertShell(t)
}

func TestGDBLocalRenewalAndDisconnectPreservesAttachedProcess(t *testing.T) {
	f := newDebugFixture(t)
	inferior := f.startAttachInferior(t, nil)
	f.start(t, inferior.Process.Pid)
	before, active, e := f.app.LeaseStatus("debug-pty")
	if e != nil || !active {
		t.Fatalf("initial lease: %v", e)
	}
	// No incoming debug call is needed for the owned 30-second lease renewal.
	time.Sleep(11 * time.Second)
	after, active, e := f.app.LeaseStatus("debug-pty")
	if e != nil || !active || !after.ExpiresAt.After(before.ExpiresAt) {
		t.Fatalf("lease not renewed: %v %v", after, e)
	}
	f.command(t, "continue", "")
	if e = f.terminal.Close(); e != nil {
		t.Fatal(e)
	}
	f.wait(t, "failed")
	if res := callTool(t, f.client, "debug_stop", map[string]any{"debug_id": f.id, "owner": f.owner}); !res.IsError {
		t.Fatal("disconnect falsely recovered")
	}
	waitInferiorDetached(t, inferior)
}

func TestGDBLocalLiteralArgumentsAndELFPath(t *testing.T) {
	f := newDebugFixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "addition with spaces")
	data, e := os.ReadFile(f.elf)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, data, 0700); e != nil {
		t.Fatal(e)
	}
	marker := filepath.Join(dir, "must-not-exist")
	argument := "literal $(touch " + marker + ")"
	out := f.call(t, "debug_start", map[string]any{"session_id": "debug-pty", "owner": f.owner, "request_id": "literal-args", "elf": path, "args": []string{argument}})
	f.id = out["status"].(map[string]any)["debug_id"].(string)
	t.Cleanup(func() {
		callTool(t, f.client, "debug_stop", map[string]any{"debug_id": f.id, "owner": f.owner, "terminate": true})
	})
	f.wait(t, "stopped")
	f.command(t, "break_insert", "main")
	f.command(t, "continue", "")
	f.wait(t, "stopped")
	out = f.command(t, "evaluate", "argv[1]")
	if !strings.Contains(fmt.Sprint(out), argument) {
		t.Fatalf("argument was reinterpreted: %v", out)
	}
	if _, e = os.Stat(marker); !os.IsNotExist(e) {
		t.Fatalf("shell expanded inferior argument: %v", e)
	}
	f.call(t, "debug_stop", map[string]any{"debug_id": f.id, "owner": f.owner, "terminate": true})
	f.assertShell(t)
}
