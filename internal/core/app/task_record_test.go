package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestDeviceTaskRecordsSurviveOwnerExit(t *testing.T) {
	const directory = "CHANNELTERM_TEST_DEVICE_TASK_DIRECTORY"
	const kind = "CHANNELTERM_TEST_DEVICE_TASK_KIND"
	if dir := os.Getenv(directory); dir != "" {
		a, board := newSerialTestApplication(t)
		a.interruptions = config.TaskInterruptions{Directory: dir}
		board.onWrite = func(session.WriteRequest) { os.Exit(23) }
		ctx := WithLocalOperator(t.Context())
		switch os.Getenv(kind) {
		case "CMD":
			_, _ = a.ExecuteTerminalCommand(ctx, board.ID(), "pwd")
		case "RSP":
			request := bridgeRequest()
			request.SessionID = board.ID()
			if _, err := a.StartRSPBridge(ctx, request); err != nil {
				t.Fatal(err)
			}
			os.Exit(23)
		case "BOOT":
			request := bootTestRequest()
			request.Mode, request.RebootCommand = "reboot", "reboot"
			_, _ = a.EnterUBoot(ctx, board.ID(), request)
		}
		t.Fatal("child returned before the simulated Host exit")
	}
	for _, prefix := range []string{"CMD", "BOOT", "RSP"} {
		t.Run(prefix, func(t *testing.T) {
			store := config.TaskInterruptions{Directory: t.TempDir()}
			child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestDeviceTaskRecordsSurviveOwnerExit$")
			child.Env = append(os.Environ(), directory+"="+store.Directory, kind+"="+prefix)
			var exit *exec.ExitError
			if out, err := child.CombinedOutput(); !errors.As(err, &exit) || exit.ExitCode() != 23 {
				t.Fatalf("owner did not exit during device I/O: %v %s", err, out)
			}
			rows, err := store.List(t.Context())
			if err != nil || len(rows) != 1 || !strings.HasPrefix(rows[0].ID, prefix+"-") ||
				rows[0].State != "interrupted" || rows[0].DeviceOutcome != "unknown" {
				t.Fatalf("unexpected interrupted work: %+v %v", rows, err)
			}
			if err := store.Acknowledge(t.Context(), rows[0].ID); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDeviceTaskRecordFailurePreventsDeviceIO(t *testing.T) {
	a, board := newSerialTestApplication(t)
	a.interruptions.Directory = filepath.Join(t.TempDir(), "unavailable")
	if err := os.WriteFile(a.interruptions.Directory, []byte("operator data"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := WithLocalOperator(t.Context())
	if _, err := a.ExecuteTerminalCommand(ctx, board.ID(), "pwd"); err == nil {
		t.Fatal("unrecorded command accepted")
	}
	request := bootTestRequest()
	request.Mode, request.RebootCommand = "reboot", "reboot"
	if _, err := a.EnterUBoot(ctx, board.ID(), request); err == nil {
		t.Fatal("unrecorded boot operation accepted")
	}
	bridge := bridgeRequest()
	bridge.SessionID = board.ID()
	if result, err := a.StartRSPBridge(ctx, bridge); err == nil || result.Connection != nil {
		t.Fatal("unrecorded bridge issued a connection descriptor")
	}
	if _, active, err := a.LeaseStatus(board.ID()); active || err != nil || len(board.writtenData()) != 0 {
		t.Fatal("failed admission retained a lease or wrote to the device", err)
	}
}
