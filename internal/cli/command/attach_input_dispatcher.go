package command

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// attachInputMode defines the one local interpretation of console input while
// an attachment is active. Only attachInputDispatcher changes modes, so a byte
// cannot be forwarded to the board and used as a local transfer command.
type attachInputMode uint8

const (
	attachInputModeAttach attachInputMode = iota
	attachInputModeFileMenu
	attachInputModeSendLocalPath
	attachInputModeSendRemotePath
	attachInputModeReceiveRemotePath
	attachInputModeReceiveLocalPath
	attachInputModeFileTransfer
	attachInputModeFileTransferCancelConfirm
	attachInputModeDirectoryChoice
	attachInputModeControlConfirm
	attachInputModeControlWait
	attachInputModeResumeJob
)

const controlCRecoveryWindow = 500 * time.Millisecond

// attachTransferRunner performs one attach shortcut transfer after the input
// dispatcher has entered file-transfer mode.
type attachTransferRunner func(context.Context, attachSession, io.Writer, func() bool, string, string, string) error

type fileTransferCancelController interface {
	BeginFileTransferCancel(context.Context) (requestID string, active bool, err error)
	ResolveFileTransferCancel(context.Context, string, bool) (state string, err error)
}

type fileTransferCancelPromptPresenter interface {
	fileTransferCancelPromptStarted()
	fileTransferCancelPromptFinished()
}

type terminalCommandActivity interface {
	terminalCommandActive() bool
}

// attachInputDispatcher owns all local interpretation of one attach console.
// attachInputPump is its sole stdin/Console reader; menu, path, and transfer
// modes consume only the pump's ordered results and never read stdin directly.
type attachInputDispatcher struct {
	pendingWrites      func() bool
	menuView           *attachmentMenuView
	paused             *pausedOutput
	keepCheckpoint     bool
	listingCheckpoints bool
	controlInputPaused bool
	controlDraft       *attachControlRequest
	controlLast        *attachControlRequest
	controlDone        <-chan attachControlReply
	discardBefore      time.Time
	ctx                context.Context
	pump               *attachInputPump
	interrupts         <-chan os.Signal
	terminal           attachSession
	console            io.Writer
	writeLocal         func([]byte) error
	writeStatus        func([]byte) error
	// writeRemote optionally schedules owner input without blocking local
	// escape processing. Ordinary attachments retain synchronous writes.
	writeRemote                  func([]byte) error
	togglePromptTimestamp        func() error
	stopAttach                   context.CancelFunc
	controller                   *interactive.Controller
	mode                         attachInputMode
	line                         []byte
	skipLineFeed                 bool
	localPath                    string
	remotePath                   string
	directoryMode                string
	directoryRequests            chan chan string
	directoryAnswer              chan string
	transferDone                 <-chan error
	transferCancellation         *fileTransferCancellation
	transferSummary              *fileTransferSummaryBuffer
	externalCancelRequest        string
	externalCancelTimer          *time.Timer
	externalCancelDeadline       time.Time
	inputIgnoredAnnounced        bool
	commandInputIgnoredAnnounced bool
	// ignoreControlCUntil prevents keyboard auto-repeat and the duplicate
	// Windows CTRL_C_EVENT from escaping transfer mode after a cancellation.
	// Those events can otherwise reach the board after the worker has restored
	// its TTY, or write through a lease whose MCP client is closing.
	ignoreControlCUntil time.Time
	transferRunner      attachTransferRunner
}

func newAttachInputDispatcherWithPump(ctx context.Context, pump *attachInputPump, terminal attachSession, writeLocal func([]byte) error, togglePromptTimestamp func() error, cancel context.CancelFunc, runner attachTransferRunner) *attachInputDispatcher {
	return newAttachInputDispatcherWithPumpAndInterrupts(ctx, pump, terminal, writeLocal, togglePromptTimestamp, cancel, runner, nil)
}

func newAttachInputDispatcherWithPumpAndInterrupts(ctx context.Context, pump *attachInputPump, terminal attachSession, writeLocal func([]byte) error, togglePromptTimestamp func() error, cancel context.CancelFunc, runner attachTransferRunner, interrupts <-chan os.Signal) *attachInputDispatcher {
	return &attachInputDispatcher{
		ctx:                   ctx,
		pump:                  pump,
		interrupts:            interrupts,
		terminal:              terminal,
		writeLocal:            writeLocal,
		writeStatus:           writeLocal,
		togglePromptTimestamp: togglePromptTimestamp,
		stopAttach:            cancel,
		controller:            interactive.NewController(interactive.DefaultEscapeByte),
		mode:                  attachInputModeAttach,
		directoryRequests:     make(chan chan string),
		transferRunner:        runner,
	}
}

// run keeps dispatching input while a transfer worker runs independently. It
// is the only consumer of attachInputPump results for the production attach
// path, and therefore the only place that routes Ctrl+C.
func (d *attachInputDispatcher) run() {
	defer d.abandonExternalTransferCancellation()
	for {
		if d.mode == attachInputModeAttach && !d.controller.MenuOpen() {
			if err := d.paused.resume(); err != nil {
				d.cancelAttach()
				return
			}
		}
		if d.transferDone != nil {
			select {
			case answer := <-d.directoryRequests:
				d.directoryAnswer = answer
				d.presentDirectoryChoice()
			case err := <-d.transferDone:
				d.finishTransfer(err)
				continue
			case result, ok := <-d.pump.results:
				if !ok || result.err != nil {
					d.requestTransferCancellation()
					d.finishTransfer(<-d.transferDone)
					return
				}
				if !d.dispatchResult(result) {
					return
				}
			case interrupt := <-d.interrupts:
				if !d.dispatchInterrupt(interrupt) {
					return
				}
			case <-d.ctx.Done():
				// A process-level interruption must not abandon an active raw
				// chunk. Request the same safe cancellation used for byte 0x03.
				d.requestTransferCancellation()
				d.finishTransfer(<-d.transferDone)
				return
			}
			continue
		}

		select {
		case reply := <-d.controlDone:
			d.finishControlRequest(reply)
		case <-d.externalConfirmationTimeout():
			d.expireExternalConfirmation()
		case interrupt := <-d.interrupts:
			if !d.dispatchInterrupt(interrupt) {
				return
			}
		case <-d.ctx.Done():
			return
		case result, ok := <-d.pump.results:
			if !ok || result.err != nil || !d.dispatchResult(result) {
				return
			}
		}
	}
}

// dispatchInterrupt routes a process-level Console interruption through the
// same mode decision used for byte 0x03. This covers Windows hosts that emit
// CTRL_C_EVENT instead of (or in addition to) a raw console key event.
func (d *attachInputDispatcher) dispatchInterrupt(interrupt os.Signal) bool {
	if interrupt == nil {
		return true
	}
	if interrupt != os.Interrupt {
		d.cancelAttach()
		return false
	}
	return d.handleControlC()
}

// handleControlC is the single mode-aware Ctrl+C decision for both a raw byte
// and a process-level Console interruption.
func (d *attachInputDispatcher) handleControlC() bool {
	if d.mode == attachInputModeControlConfirm {
		d.confirmControlRequest(false)
		return true
	}
	if d.mode == attachInputModeAttach && !d.controller.MenuOpen() && d.terminalCommandInputActive() {
		return d.ignoreTerminalCommandInput()
	}
	if d.mode != attachInputModeFileTransfer && time.Now().Before(d.ignoreControlCUntil) {
		return true
	}
	switch d.mode {
	case attachInputModeDirectoryChoice:
		d.answerDirectoryChoice(0x1b)
	case attachInputModeAttach:
		if d.controller.MenuOpen() {
			return d.dispatchAttach([]byte{3})
		}
		if d.beginExternalTransferCancellationConfirmation() {
			return true
		}
		return d.dispatchAttach([]byte{0x03})
	case attachInputModeFileTransfer:
		d.beginTransferCancellationConfirmation()
	case attachInputModeFileTransferCancelConfirm:
		// A duplicate raw ETX or Windows CTRL_C_EVENT belongs to the gesture
		// that opened this prompt. Only an explicit y/Y confirms cancellation.
		return true
	}
	return true
}

// dispatchResult discards application-buffered input captured before rejection.
// Local controls remain available in subsequent input; no old bytes are retried.
func (d *attachInputDispatcher) dispatchResult(result attachInputResult) bool {
	if !result.readAt.IsZero() && result.readAt.Before(d.discardBefore) {
		return true
	}
	return d.dispatch(result.data)
}

func (d *attachInputDispatcher) dispatch(data []byte) bool {
	// A Windows Ctrl+C can leave both an ETX and a plain C key record queued
	// behind the CTRL_C_EVENT. While confirmation or cancellation is active,
	// neither representation is user input for the remote shell.
	// Discard the whole queued result during the short recovery window so a
	// delayed C cannot be forwarded through a lease that is being released.
	if d.mode == attachInputModeAttach && time.Now().Before(d.ignoreControlCUntil) {
		return true
	}
	if d.mode == attachInputModeFileTransferCancelConfirm && time.Now().Before(d.ignoreControlCUntil) && len(data) > 0 && (data[0] == 'c' || data[0] == 'C') {
		return true
	}
	if !d.terminalCommandInputActive() {
		d.commandInputIgnoredAnnounced = false
	}
	for len(data) > 0 {
		if data[0] == 0x03 {
			if d.mode == attachInputModeAttach && d.controller.MenuOpen() {
				return d.dispatchAttach(data)
			}
			previous := d.mode
			if !d.handleControlC() {
				return false
			}
			if d.mode != previous || previous != attachInputModeAttach {
				return true
			}
			data = data[1:]
			continue
		}
		switch d.mode {
		case attachInputModeControlConfirm:
			d.confirmControlRequest(data[0] == 'y' || data[0] == 'Y')
			return true // Never forward a confirmation or its pasted tail.
		case attachInputModeControlWait:
			return d.dispatchAttach(data)
		case attachInputModeDirectoryChoice:
			d.answerDirectoryChoice(data[0])
			return true // Never replay pasted tails into the terminal.
		case attachInputModeAttach:
			return d.dispatchAttach(data)
		case attachInputModeFileMenu:
			d.dispatchFileMenuByte(data[0])
		case attachInputModeResumeJob:
			if data[0] == 0x1b {
				d.cancelFileShortcut()
				return true
			}
			if !d.dispatchPathByte(data[0]) {
				return false
			}
			if d.mode == attachInputModeAttach {
				// Empty input cancels locally, including the rest of this paste.
				return true
			}
		case attachInputModeSendLocalPath, attachInputModeSendRemotePath, attachInputModeReceiveRemotePath, attachInputModeReceiveLocalPath:
			if !d.dispatchPathByte(data[0]) {
				return false
			}
		case attachInputModeFileTransfer:
			return d.dispatchAttach(data)
		case attachInputModeFileTransferCancelConfirm:
			answer := data[0]
			if answer >= 0x20 && answer != 0x7f && d.writeLocal != nil {
				// Raw terminal input is not echoed by the OS. Keep the selected
				// answer on the prompt line so the decision remains visible.
				_ = d.writeLocal([]byte{answer})
			}
			d.resolveTransferCancellationConfirmation(answer == 'y' || answer == 'Y')
			// One key answers the prompt. Discard any CR/LF or pasted tail in
			// this input batch rather than treating it as transfer input.
			return true
		}
		if d.mode == attachInputModeAttach {
			return true
		} // A cancelled local prompt owns the remaining paste.
		data = data[1:]
	}
	return true
}

func (d *attachInputDispatcher) dispatchAttach(data []byte) bool {
	remote := make([]byte, 0, len(data))
	flushRemote := func() bool {
		if len(remote) == 0 {
			return true
		}
		write := d.writeRemote
		if write == nil {
			write = func(data []byte) error { return writeSession(d.terminal, session.ActorUser, data) }
		}
		payload := remote
		if d.mode == attachInputModeControlWait || d.controlInputPaused {
			remote = nil
			return true
		}
		if d.mode == attachInputModeFileTransfer {
			remote = nil
			return d.ignoreTransferInput()
		}
		if d.terminalCommandInputActive() {
			remote = nil
			return d.ignoreTerminalCommandInput()
		}
		remote = nil // A failed batch must never be appended and retried at the next local escape.
		if err := write(payload); err != nil {
			d.discardControlInput()
			return d.writeLocal != nil && d.writeLocal(writeFailureText(err)) == nil
		}
		remote = remote[:0]
		return true
	}
	_, checksExternalTransfer := d.terminal.(fileTransferCancelController)
	for index, value := range data {
		wasMenu := d.controller.MenuOpen()
		if value == 3 && !wasMenu && len(data) > 1 && (checksExternalTransfer || d.mode != attachInputModeAttach) {
			if !flushRemote() {
				return false
			}
			previous := d.mode
			if !d.handleControlC() {
				return false
			}
			if previous != attachInputModeAttach || d.mode != previous {
				return true
			}
			continue
		}
		for _, action := range d.controller.Process([]byte{value}) {
			switch action.Kind {
			case interactive.ActionRemote:
				remote = append(remote, action.Data...)
				if wasMenu {
					return flushRemote()
				}
			case interactive.ActionEscapePending:
				d.paused.pause()
				if !flushRemote() || d.writeLocal == nil || d.drawMenu() != nil {
					d.cancelAttach()
					return false
				}
			case interactive.ActionCancelEscape:
				if !flushRemote() || d.writeLocal == nil || d.writeLocal(escapeCancelledText) != nil {
					d.cancelAttach()
					return false
				}
				return true
			case interactive.ActionQuit:
				if d.mode == attachInputModeFileTransfer {
					d.beginTransferCancellationConfirmation()
					return true
				}
				if !flushRemote() {
					d.cancelAttach()
					return false
				}
				if d.menuView != nil && d.menuView.quitImpact != "" {
					yes, err := d.localConsole().confirm(d.ctx, d.menuView.quitImpact+" [y/N] ")
					if err != nil || !yes {
						return d.afterPage(err)
					}
				}
				d.cancelAttach()
				return false
			case interactive.ActionHelp:
				if !flushRemote() || d.writeLocal == nil || d.writeLocal(localEscapeHelp(d.console)) != nil {
					d.cancelAttach()
					return false
				}
				return true
			case interactive.ActionLocalPage:
				if !flushRemote() {
					return false
				}
				return d.openManagementPage(action.Command)
			case interactive.ActionFileTransfer:
				if d.terminal == nil {
					if !flushRemote() || d.writeLocal == nil || d.writeLocal(fileTransferUnavailableText) != nil {
						d.cancelAttach()
						return false
					}
					return true
				}
				if d.mode != attachInputModeAttach || d.controlInputPaused || d.terminalCommandInputActive() {
					return true
				}
				if !flushRemote() || !d.enterFileMenu() {
					return false
				}
				return d.dispatch(data[index+1:])
			case interactive.ActionUnknownEscape:
				if !flushRemote() || d.writeLocal == nil || d.writeLocal(unknownEscapeText(action.Command)) != nil {
					d.cancelAttach()
					return false
				}
				return true
			}
		}
	}
	return flushRemote()
}

func (d *attachInputDispatcher) terminalCommandInputActive() bool {
	command, ok := d.terminal.(terminalCommandActivity)
	return ok && command.terminalCommandActive()
}

func (d *attachInputDispatcher) ignoreTerminalCommandInput() bool {
	if d.commandInputIgnoredAnnounced {
		return true
	}
	d.commandInputIgnoredAnnounced = true
	return d.writeLocal != nil && d.writeLocal(terminalCommandInputIgnoredText) == nil
}

func (d *attachInputDispatcher) enterFileMenu() bool {
	d.keepCheckpoint = false
	d.directoryMode = "tar"
	d.mode = attachInputModeFileMenu
	return d.writeLocal != nil && d.writeLocal(fileTransferMenuText) == nil
}

func (d *attachInputDispatcher) dispatchFileMenuByte(value byte) {
	switch value {
	case 'k', 'K':
		d.keepCheckpoint = !d.keepCheckpoint
		state := "OFF"
		if d.keepCheckpoint {
			state = "ON (directories use TAR; per-file mode is unavailable)"
		}
		if d.writeLocal == nil || d.writeLocal([]byte("\r\nKeep serial checkpoint: "+state+"\r\nSelect: ")) != nil {
			d.cancelAttach()
		}
	case 'j', 'J':
		d.startTransfer("jobs", "", "")
	case 0x1b:
		d.cancelFileShortcut()
	case 's', 'S', 'u', 'U', 'f', 'F':
		if value == 'f' || value == 'F' {
			d.directoryMode = "preferred"
		}
		if value == 'u' || value == 'U' {
			d.directoryMode = "files"
		}
		if d.writeLocal == nil || d.writeLocal([]byte{value}) != nil {
			d.cancelAttach()
			return
		}
		d.mode = attachInputModeSendLocalPath
		d.line = d.line[:0]
		if d.writeLocal([]byte("\r\nLocal path: ")) != nil {
			d.cancelAttach()
		}
	case 'r', 'R', 'd', 'D', 'g', 'G':
		if value == 'g' || value == 'G' {
			d.directoryMode = "preferred"
		}
		if value == 'd' || value == 'D' {
			d.directoryMode = "files"
		}
		if d.writeLocal == nil || d.writeLocal([]byte{value}) != nil {
			d.cancelAttach()
			return
		}
		d.mode = attachInputModeReceiveRemotePath
		d.line = d.line[:0]
		if d.writeLocal([]byte("\r\nRemote path: ")) != nil {
			d.cancelAttach()
		}
	}
}

func (d *attachInputDispatcher) dispatchPathByte(value byte) bool {
	if d.skipLineFeed {
		d.skipLineFeed = false
		if value == '\n' {
			return true
		}
	}
	switch value {
	case 0x1b:
		d.cancelFileShortcut()
	case '\r', '\n':
		if value == '\r' {
			d.skipLineFeed = true
		}
		if d.writeLocal == nil || d.writeLocal([]byte("\r\n")) != nil {
			return false
		}
		d.finishPathLine()
	case 0x7f, '\b':
		if len(d.line) > 0 {
			d.line = d.line[:len(d.line)-1]
			if d.writeLocal == nil || d.writeLocal([]byte("\b \b")) != nil {
				return false
			}
		}
	default:
		if d.mode != attachInputModeResumeJob || len(d.line) < 25 {
			d.line = append(d.line, value)
		}
		if d.writeLocal == nil || d.writeLocal([]byte{value}) != nil {
			return false
		}
	}
	return true
}

func (d *attachInputDispatcher) finishPathLine() {
	value := string(d.line)
	d.line = d.line[:0]
	switch d.mode {
	case attachInputModeResumeJob:
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			d.cancelFileShortcut()
			return
		}
		if decoded, err := hex.DecodeString(value); err != nil || len(decoded) != 12 {
			d.mode = attachInputModeFileMenu
			if d.writeLocal != nil {
				_ = d.writeLocal([]byte("Invalid checkpoint ID; no transfer started.\r\nSelect: "))
			}
			return
		}
		d.startTransfer("resume", value, "")
	case attachInputModeSendLocalPath:
		value = normalizeShortcutLocalPath(value)
		if strings.TrimSpace(value) == "" {
			d.cancelFileShortcut()
			return
		}
		d.localPath = value
		d.mode = attachInputModeSendRemotePath
		defaultRemote := defaultRemoteTransferPath(value)
		if d.writeLocal == nil || d.writeLocal([]byte("Remote path ["+defaultRemote+"]: ")) != nil {
			d.cancelAttach()
		}
	case attachInputModeSendRemotePath:
		if strings.TrimSpace(value) == "" {
			value = defaultRemoteTransferPath(d.localPath)
		}
		d.startTransfer("send", d.localPath, value)
	case attachInputModeReceiveRemotePath:
		if strings.TrimSpace(value) == "" {
			d.cancelFileShortcut()
			return
		}
		d.remotePath = value
		d.mode = attachInputModeReceiveLocalPath
		defaultLocal := defaultLocalTransferPath(value)
		if d.writeLocal == nil || d.writeLocal([]byte("Local path ["+defaultLocal+"]: ")) != nil {
			d.cancelAttach()
		}
	case attachInputModeReceiveLocalPath:
		value = normalizeShortcutLocalPath(value)
		if strings.TrimSpace(value) == "" {
			value = defaultLocalTransferPath(d.remotePath)
		}
		d.startTransfer("receive", d.remotePath, value)
	}
}

func (d *attachInputDispatcher) startTransfer(direction, firstPath, secondPath string) {
	// The mode changes before the worker starts, so a Ctrl+C read concurrently
	// with setup is always a transfer cancellation and is never sent remotely.
	d.mode = attachInputModeFileTransfer
	d.listingCheckpoints = direction == "jobs"
	d.ignoreControlCUntil = time.Time{}
	d.inputIgnoredAnnounced = false
	d.transferCancellation = newFileTransferCancellation()
	d.transferSummary = &fileTransferSummaryBuffer{}
	if d.writeLocal == nil {
		d.cancelAttach()
		return
	}
	startText := fileTransferStartedText(time.Now(), direction, firstPath, secondPath)
	if d.listingCheckpoints {
		startText = []byte("\r\nLoading retained serial checkpoints...\r\n")
	}
	if d.writeTransferStatus(startText) != nil {
		d.cancelAttach()
		return
	}
	done := make(chan error, 1)
	d.transferDone = done
	cancellation := d.transferCancellation
	directoryMode := d.directoryMode
	keepCheckpoint := d.keepCheckpoint
	go func() {
		// Detaching still requests the same safe cancellation through the latch,
		// but an explicit confirmed cancellation also closes the worker Context.
		// This releases protocol-marker waits that would otherwise never reach
		// their next polling boundary. Raw-block error paths retain independent
		// cleanup contexts so they can restore the remote TTY before lease release.
		workerCtx, cancelWorker := context.WithCancel(context.WithoutCancel(d.ctx))
		cancelWatchDone := make(chan struct{})
		go func() {
			select {
			case <-cancellation.ch:
				cancelWorker()
			case <-cancelWatchDone:
			}
		}()
		choose := func(ctx context.Context) (string, error) {
			if directoryMode != "preferred" {
				return directoryMode, nil
			}
			return choosePreferredDirectory(ctx, d.directoryRequests)
		}
		err := d.transferRunner(workerCtx, nonClosingAttachSession{attachSession: d.terminal, cancellation: cancellation, directoryMode: directoryMode, chooseDirectory: choose, keepCheckpoint: keepCheckpoint}, localOutputWriter{
			write:                          d.writeLocal,
			suppressFileTransferResultText: true,
			deferredSummary:                d.transferSummary,
		}, cancellation.Requested, direction, firstPath, secondPath)
		close(cancelWatchDone)
		cancelWorker()
		done <- err
	}()
}

// prepareConfirmation consumes queued native input before a fresh decision.
func (d *attachInputDispatcher) prepareConfirmation() bool {
	if d.pump != nil && d.pump.restart != nil {
		if err := d.pump.restart(d.pump); err != nil {
			d.controlNotice("Could not prepare console confirmation.")
			d.cancelAttach()
			return false
		}
	}
	d.discardControlInput()
	return true
}

// beginTransferCancellationConfirmation pauses the worker at its next safe
// block boundary and asks locally before converting that pause into a cancel.
// The file-transfer lease remains held while the answer is pending.
func (d *attachInputDispatcher) beginTransferCancellationConfirmation() {
	if d.transferCancellation == nil || !d.prepareConfirmation() || !d.transferCancellation.BeginConfirmation() {
		return
	}
	d.mode = attachInputModeFileTransferCancelConfirm
	d.ignoreControlCUntil = time.Now().Add(controlCRecoveryWindow)
	if d.writeLocal == nil || d.writeLocal(fileTransferCancelConfirmationText) != nil {
		d.requestTransferCancellation()
		d.cancelAttach()
	}
}

// beginExternalTransferCancellationConfirmation handles a transfer owned by
// another MCP/CLI process. The Host checks the active lease atomically, so an
// ordinary terminal Ctrl+C still reaches the remote endpoint as byte 0x03.
func (d *attachInputDispatcher) beginExternalTransferCancellationConfirmation() bool {
	controller, ok := d.terminal.(fileTransferCancelController)
	if !ok {
		return false
	}
	// Start the local presentation deadline before the RPC. The Host remains
	// authoritative; network latency must not extend this client's answer window.
	deadline := time.Now().Add(app.FileTransferCancelConfirmationTimeout)
	requestID, active, err := controller.BeginFileTransferCancel(d.ctx)
	if err != nil {
		if d.writeLocal != nil {
			_ = d.writeLocal([]byte("\r\n[ChannelTerm] File transfer cancellation check failed: " + err.Error() + "\r\n"))
		}
		return true
	}
	if !active {
		return false
	}
	d.externalCancelRequest = requestID
	if !d.prepareConfirmation() {
		d.abandonExternalTransferCancellation()
		return true
	}
	d.externalCancelDeadline = deadline
	d.externalCancelTimer = time.NewTimer(time.Until(deadline))
	d.mode = attachInputModeFileTransferCancelConfirm
	d.ignoreControlCUntil = time.Now().Add(controlCRecoveryWindow)
	presenter, presentsProgress := d.terminal.(fileTransferCancelPromptPresenter)
	if presentsProgress {
		// Close the redraw gate before writing the prompt. Progress events are
		// delivered concurrently, so setting it afterwards leaves a window in
		// which one acknowledged block can overwrite the [y/N] question.
		presenter.fileTransferCancelPromptStarted()
	}
	notice := []byte(fmt.Sprintf("\r\n[ChannelTerm] Confirmation limit: %s; unanswered requests are withdrawn.\r\n", app.FileTransferCancelConfirmationTimeout))
	if d.writeLocal == nil || d.writeLocal(notice) != nil || d.writeLocal(fileTransferCancelConfirmationText) != nil {
		d.abandonExternalTransferCancellation()
		d.cancelAttach()
	}
	return true
}

// resolveTransferCancellationConfirmation consumes exactly one local answer.
// Only y/Y requests cancellation; every other byte resumes the paused worker.
func (d *attachInputDispatcher) resolveTransferCancellationConfirmation(cancel bool) {
	if d.mode != attachInputModeFileTransferCancelConfirm {
		return
	}
	if d.transferCancellation == nil {
		d.resolveExternalTransferCancellationConfirmation(cancel)
		return
	}
	d.mode = attachInputModeFileTransfer
	d.ignoreControlCUntil = time.Time{}
	d.transferCancellation.ResolveConfirmation(cancel)
	if d.writeLocal == nil {
		return
	}
	if cancel {
		_ = d.writeLocal([]byte("\r\n"))
		return
	}
	_ = d.writeLocal(fileTransferResumedText)
	d.presentDirectoryChoice()
}

// presentDirectoryChoice never replaces a pending cancellation confirmation.
// The worker remains cancellable while its directory decision is deferred.
func (d *attachInputDispatcher) presentDirectoryChoice() {
	if d.directoryAnswer == nil || d.mode != attachInputModeFileTransfer {
		return
	}
	d.mode = attachInputModeDirectoryChoice
	if d.writeLocal == nil || d.writeLocal([]byte("\r\nDirectory transfer: [Enter/t] TAR (uncompressed, auto-extract), [f] per-file; [T/F] remember for CLI and GUI; Esc cancel: ")) != nil {
		d.requestTransferCancellation()
	}
}

func (d *attachInputDispatcher) resolveExternalTransferCancellationConfirmation(cancel bool) {
	controller, ok := d.terminal.(fileTransferCancelController)
	requestID := d.externalCancelRequest
	if !ok || requestID == "" {
		d.mode = attachInputModeAttach
		return
	}
	if !time.Now().Before(d.externalCancelDeadline) {
		d.expireExternalConfirmation()
		return
	}
	d.stopExternalConfirmationTimer()
	if d.writeLocal != nil && cancel {
		_ = d.writeLocal([]byte("\r\n"))
	}
	state, err := controller.ResolveFileTransferCancel(d.ctx, requestID, cancel)
	d.externalCancelRequest = ""
	d.mode = attachInputModeAttach
	d.ignoreControlCUntil = time.Now().Add(controlCRecoveryWindow)
	if d.writeLocal == nil {
		return
	}
	if err != nil {
		if presenter, ok := d.terminal.(fileTransferCancelPromptPresenter); ok {
			presenter.fileTransferCancelPromptFinished()
		}
		_ = d.writeLocal([]byte("\r\n[ChannelTerm] Cancellation answer could not be confirmed (the request may have expired or ended): " + err.Error() + "\r\n"))
		return
	}
	switch {
	case !cancel && state == "resumed":
		_ = d.writeLocal(fileTransferResumedText)
	case state == "completed":
		_ = d.writeLocal([]byte("\r\n[ChannelTerm] File transfer already completed.\r\n"))
	case state == "revoked" || state == "expired":
		_ = d.writeLocal([]byte("\r\n[ChannelTerm] File-transfer lease " + state + ". Device outcome is unconfirmed.\r\n"))
	default:
		return
	}
	if presenter, ok := d.terminal.(fileTransferCancelPromptPresenter); ok {
		presenter.fileTransferCancelPromptFinished()
	}
}

// externalConfirmationTimeout only wakes the input dispatcher for presentation.
// Host correctness never depends on this timer or on a successful cleanup RPC.
func (d *attachInputDispatcher) externalConfirmationTimeout() <-chan time.Time {
	if d.externalCancelTimer == nil {
		return nil
	}
	return d.externalCancelTimer.C
}

func (d *attachInputDispatcher) stopExternalConfirmationTimer() {
	if d.externalCancelTimer != nil {
		d.externalCancelTimer.Stop()
		d.externalCancelTimer = nil
	}
}

// expireExternalConfirmation invalidates the local question before cleanup.
// Keep confirmation input mode until one key dismisses the notice, so a late
// y/Y or pasted answer cannot become remote shell input after expiry.
func (d *attachInputDispatcher) expireExternalConfirmation() {
	requestID := d.externalCancelRequest
	d.externalCancelRequest = ""
	d.stopExternalConfirmationTimer()
	if requestID == "" {
		return
	}
	state := ""
	var err error
	if controller, ok := d.terminal.(fileTransferCancelController); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		state, err = controller.ResolveFileTransferCancel(ctx, requestID, false)
		cancel()
	}
	if presenter, ok := d.terminal.(fileTransferCancelPromptPresenter); ok {
		presenter.fileTransferCancelPromptFinished()
	}
	if d.writeLocal != nil {
		status := "Transfer status is unconfirmed."
		if err != nil {
			status += " " + err.Error()
		} else if state == "completed" {
			status = "File transfer already completed."
		} else if state == "resumed" {
			status = "Pending request withdrawn; the transfer may continue."
		}
		_ = d.writeLocal([]byte("\r\n[ChannelTerm] Cancellation confirmation window ended. " + status + " Press any key to dismiss.\r\n"))
	}
}

func (d *attachInputDispatcher) abandonExternalTransferCancellation() {
	d.stopExternalConfirmationTimer()
	if d.externalCancelRequest == "" {
		return
	}
	if controller, ok := d.terminal.(fileTransferCancelController); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = controller.ResolveFileTransferCancel(ctx, d.externalCancelRequest, false)
		cancel()
	}
	if presenter, ok := d.terminal.(fileTransferCancelPromptPresenter); ok {
		presenter.fileTransferCancelPromptFinished()
	}
	d.externalCancelRequest = ""
}

// ignoreTransferInput keeps ordinary keyboard bytes out of the normal
// terminal_write path while this attachment owns a file-transfer lease. The
// one-time local hint confirms the lock without obscuring transfer progress.
func (d *attachInputDispatcher) ignoreTransferInput() bool {
	if d.inputIgnoredAnnounced {
		return true
	}
	d.inputIgnoredAnnounced = true
	return d.writeLocal != nil && d.writeLocal(fileTransferInputIgnoredText) == nil
}

func (d *attachInputDispatcher) requestTransferCancellation() {
	if (d.mode != attachInputModeFileTransfer && d.mode != attachInputModeFileTransferCancelConfirm && d.mode != attachInputModeDirectoryChoice) || d.transferCancellation == nil {
		return
	}
	d.transferCancellation.Request()
}

func (d *attachInputDispatcher) finishTransfer(err error) {
	cancelled := d.transferCancellation != nil && d.transferCancellation.Cancelled()
	confirmationPending := d.mode == attachInputModeFileTransferCancelConfirm || d.mode == attachInputModeDirectoryChoice
	progress := fileTransferCancellationSnapshot{}
	if d.transferCancellation != nil {
		progress = d.transferCancellation.Progress()
		// A transfer can finish its final verification before observing a newly
		// opened prompt. Wake any waiter and discard that stale confirmation.
		d.transferCancellation.ResolveConfirmation(false)
	}
	verificationSummary := ""
	if d.transferSummary != nil {
		verificationSummary = d.transferSummary.take()
	}
	d.transferDone = nil
	d.directoryAnswer = nil
	d.transferCancellation = nil
	d.transferSummary = nil
	d.inputIgnoredAnnounced = false
	d.mode = attachInputModeAttach
	// Start the recovery window only after the worker has completed its raw
	// block and released its lease. On slow links the active 8 KiB block can
	// outlast the window that started when Ctrl+C was first received. The same
	// guard consumes a pending prompt answer when the transfer ended first.
	if cancelled || confirmationPending {
		d.ignoreControlCUntil = time.Now().Add(controlCRecoveryWindow)
	}
	listingCheckpoints := d.listingCheckpoints
	d.listingCheckpoints = false
	if d.writeLocal == nil {
		return
	}
	if listingCheckpoints {
		if err != nil || cancelled {
			if err != nil {
				_ = d.writeTransferStatus(fileTransferFailedText(time.Now(), err))
			}
			return
		}
		d.mode = attachInputModeResumeJob
		d.line = d.line[:0]
		d.skipLineFeed = false
		_ = d.writeLocal([]byte("Resume only after checking the saved source and target. Publishing state must be inspected manually.\r\nCheckpoint ID (empty/Esc cancels): "))
		return
	}
	if err == nil {
		if d.writeTransferStatus(fileTransferCompletedText(time.Now())) != nil {
			return
		}
		if verificationSummary != "" {
			_, _ = (localOutputWriter{write: d.writeLocal}).Write([]byte(verificationSummary))
		}
		return
	}
	// Unconfirmed recovery may close the Session and cancel the attachment.
	// Preserve that failure instead of blaming the user for the resulting cancel.
	if (cancelled || errors.Is(err, context.Canceled)) && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, app.ErrFileTransferRecoveryUnconfirmed) {
		_ = d.writeTransferStatus(fileTransferCancelledSummaryText(time.Now(), progress))
		return
	}
	_ = d.writeTransferStatus(fileTransferFailedText(time.Now(), err))
}

func (d *attachInputDispatcher) cancelFileShortcut() {
	d.mode = attachInputModeAttach
	d.line = d.line[:0]
	if d.writeLocal != nil {
		_ = d.writeTransferStatus(fileTransferCancelledText(time.Now()))
	}
}

func (d *attachInputDispatcher) writeTransferStatus(data []byte) error {
	if d.writeStatus != nil {
		return d.writeStatus(data)
	}
	if d.writeLocal != nil {
		return d.writeLocal(data)
	}
	return nil
}

func (d *attachInputDispatcher) cancelAttach() {
	d.abandonExternalTransferCancellation()
	if d.stopAttach != nil {
		d.stopAttach()
	}
}

// runAttachShortcutFileTransfer adapts the existing file command to the
// dispatcher's transfer-runner contract without opening a second attachment.
func runAttachShortcutFileTransfer(ctx context.Context, attached attachSession, output io.Writer, cancelRequested func() bool, direction, firstPath, secondPath string) error {
	keeper, keep := attached.(interface{ keepFileCheckpoint() bool })
	if direction == "jobs" || direction == "resume" || (keep && keeper.keepFileCheckpoint()) {
		return runAttachCheckpoint(ctx, attached, output, cancelRequested, direction, firstPath, secondPath)
	}
	dependencies := fileCommandDependencies{
		newAttach: func(context.Context, string, string) (attachSession, error) {
			return attached, nil
		},
		listSessions: func(context.Context, string) ([]mcpListedSession, error) {
			return nil, errors.New("unexpected Session listing")
		},
		transferCancelRequested: cancelRequested,
	}
	if chooser, ok := attached.(interface {
		chooseFileDirectoryMode(context.Context) (string, error)
	}); ok {
		dependencies.chooseDirectoryMode = chooser.chooseFileDirectoryMode
	}
	if direction == "send" {
		return runFileSend(ctx, shortcutTransferArguments(attached, firstPath, secondPath), output, dependencies)
	}
	if direction == "receive" {
		return runFileReceive(ctx, shortcutTransferArguments(attached, firstPath, secondPath), output, dependencies)
	}
	return fmt.Errorf("unsupported attach shortcut transfer direction %q", direction)
}

func shortcutTransferArguments(attached attachSession, first, second string) []string {
	args := []string{first, second, "--session", "attached"}
	mode := "tar"
	if selected, ok := attached.(interface{ fileTransferDirectoryMode() string }); ok && selected.fileTransferDirectoryMode() == "files" {
		mode = "files"
	}
	args = append(args, "--directory-mode", mode)
	return args
}

// choosePreferredDirectory keeps console reads in the dispatcher. Cancellation
// releases the worker even while it is waiting for a local choice under a lease.
func choosePreferredDirectory(ctx context.Context, requests chan<- chan string) (string, error) {
	preference, err := config.LoadTransferPreferences("")
	if err != nil {
		return "", err
	}
	mode, err := preference.Mode()
	if err != nil || mode != "ask" {
		return mode, err
	}
	answer := make(chan string, 1)
	select {
	case requests <- answer:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	var choice string
	select {
	case choice = <-answer:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if choice == "" {
		return "", context.Canceled
	}
	mode = "tar"
	if choice == "f" || choice == "F" {
		mode = "files"
	}
	if choice == "T" || choice == "F" {
		path, err := config.DefaultPath()
		if err != nil {
			return "", err
		}
		if err := config.SaveTransferPreferences(ctx, path, config.TransferPreferences{DirectoryMode: mode}); err != nil {
			return "", err
		}
	}
	return mode, nil
}

func (d *attachInputDispatcher) answerDirectoryChoice(value byte) {
	choice := string(value)
	switch value {
	case '\r', '\n':
		choice = "t"
	case 0x1b:
		choice = ""
		d.requestTransferCancellation()
	case 't', 'T', 'f', 'F':
	default:
		return
	}
	if d.directoryAnswer != nil {
		d.directoryAnswer <- choice
		d.directoryAnswer = nil
	}
	d.mode = attachInputModeFileTransfer
	if d.writeLocal != nil {
		_ = d.writeLocal([]byte("\r\n"))
	}
}
