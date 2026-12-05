package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	posixpath "path"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

const (
	mcpRemoteFileDirectory  = "/tmp/cterm/mcp-files"
	userRemoteFileDirectory = "/tmp/cterm/user-files"
)

// attachInputPump gives the attach controller exclusive, ordered ownership of
// raw console input. During a file transfer it continues receiving bytes so a
// local Ctrl+C can cancel only that transfer without ending the attachment.
type attachInputPump struct {
	results <-chan attachInputResult
	stop    func()
	restart func(*attachInputPump) error
}

type attachInputResult struct {
	readAt time.Time
	data   []byte
	err    error
}

func newAttachInputPump(input io.Reader) attachInputPump {
	return newAttachInputPumpContext(context.Background(), input)
}

// newAttachInputPumpContext isolates a potentially blocking Reader while
// allowing result delivery to stop with its owning command Context.
func newAttachInputPumpContext(ctx context.Context, input io.Reader) attachInputPump {
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	results := make(chan attachInputResult)
	done := make(chan struct{})
	contextReader, cancellable := input.(interface {
		ReadContext(context.Context, []byte) (int, error)
	})
	read := input.Read
	if cancellable {
		read = func(data []byte) (int, error) { return contextReader.ReadContext(ctx, data) }
	}
	go func() {
		defer close(done)
		defer close(results)
		buffer := make([]byte, 4*1024)
		for {
			if ctx.Err() != nil {
				return
			}
			n, err := read(buffer)
			if n > 0 {
				data := append([]byte(nil), buffer[:n]...)
				if !sendAttachInputResult(ctx, results, attachInputResult{data: data, readAt: time.Now()}) {
					return
				}
			}
			if err != nil || n == 0 {
				sendAttachInputResult(ctx, results, attachInputResult{err: err})
				return
			}
		}
	}()
	pump := attachInputPump{results: results, stop: func() {
		cancel()
		// An embedded caller can supply an arbitrary blocking io.Reader. Real
		// consoles support cancellation and must release stdin before we return.
		if cancellable {
			<-done
		}
	}}
	if console, ok := input.(interface{ DiscardQueued(context.Context) error }); cancellable && ok {
		pump.restart = func(p *attachInputPump) error {
			p.stop()
			if err := console.DiscardQueued(parent); err != nil {
				return err
			}
			*p = newAttachInputPumpContext(parent, input)
			return nil
		}
	}
	return pump
}

// sendAttachInputResult prevents a completed attachment or direct serial
// command from leaving its input reader blocked while publishing a final
// result. The underlying Read may remain blocked for an arbitrary io.Reader,
// but after it returns the pump no longer touches command-owned state.
func sendAttachInputResult(ctx context.Context, results chan<- attachInputResult, result attachInputResult) bool {
	select {
	case results <- result:
		return true
	case <-ctx.Done():
		return false
	}
}

// forwardAttachInput extends the normal local escape controller with the
// attach-only file shortcut. It batches ordinary remote bytes from each input
// read, while stopping at local actions so their following bytes stay local.
func forwardAttachInput(ctx context.Context, input io.Reader, terminal attachSession, writeLocal func([]byte) error, togglePromptTimestamp func() error, cancel context.CancelFunc) {
	forwardAttachInputWithInterrupts(ctx, input, terminal, writeLocal, togglePromptTimestamp, cancel, nil)
}

// forwardAttachInputWithInterrupts routes both raw console bytes and optional
// process-level Console interruptions through one attach input dispatcher.
func forwardAttachInputWithInterrupts(ctx context.Context, input io.Reader, terminal attachSession, writeLocal func([]byte) error, togglePromptTimestamp func() error, cancel context.CancelFunc, interrupts <-chan os.Signal) {
	forwardAttachInputWithPresentation(ctx, input, terminal, nil, writeLocal, writeLocal, togglePromptTimestamp, cancel, interrupts, nil, nil)
}

// forwardAttachInputWithPresentation routes input while keeping ordinary local
// UI text distinct from status blocks that must begin at a line boundary.
func forwardAttachInputWithPresentation(ctx context.Context, input io.Reader, terminal attachSession, console io.Writer, writeLocal func([]byte) error, writeStatus func([]byte) error, togglePromptTimestamp func() error, cancel context.CancelFunc, interrupts <-chan os.Signal, view *attachmentMenuView, remoteWriter func([]byte) error) {
	pump := newAttachInputPumpContext(ctx, input)
	defer func() { pump.stop() }()
	dispatcher := newAttachInputDispatcherWithPumpAndInterrupts(ctx, &pump, terminal, writeLocal, togglePromptTimestamp, cancel, runAttachShortcutFileTransfer, interrupts)
	dispatcher.writeStatus = writeStatus
	dispatcher.setMenuView(view)
	dispatcher.console = console
	dispatcher.writeRemote = remoteWriter
	dispatcher.run()
}

// normalizeShortcutLocalPath accepts the double quotes Windows terminals add
// when dropping a local file. Strip only one enclosing pair, without shell
// unescaping or expansion; backslashes and spaces belong to the path. Other
// platforms retain literal quotes, which are valid filename characters there.
func normalizeShortcutLocalPath(value string) string {
	if runtime.GOOS == "windows" && len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		return value[1 : len(value)-1]
	}
	return value
}

func defaultRemoteTransferPath(localPath string) string {
	return defaultUserRemoteTransferPath(localPath)
}

func defaultMCPRemoteTransferPath(localPath string) string {
	return posixpath.Join(mcpRemoteFileDirectory, filepath.Base(localPath))
}

func defaultUserRemoteTransferPath(localPath string) string {
	return posixpath.Join(userRemoteFileDirectory, filepath.Base(localPath))
}

func defaultLocalTransferPath(remotePath string) string {
	return "." + string(filepath.Separator) + posixpath.Base(remotePath)
}

type localOutputWriter struct {
	write                          func([]byte) error
	suppressFileTransferResultText bool
	deferredSummary                *fileTransferSummaryBuffer
}

// fileTransferSummaryBuffer transfers a successful regular-file summary from
// the worker to the input dispatcher. The worker completion channel provides
// ordering; the mutex also keeps test and future callers safe if that changes.
type fileTransferSummaryBuffer struct {
	mu   sync.Mutex
	text string
}

func (b *fileTransferSummaryBuffer) store(text string) {
	b.mu.Lock()
	b.text = text
	b.mu.Unlock()
}

func (b *fileTransferSummaryBuffer) take() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	text := b.text
	b.text = ""
	return text
}

func (w localOutputWriter) Write(data []byte) (int, error) {
	// The attached terminal can be in a mode where LF advances a row without
	// returning to column zero. File-transfer output follows an in-place
	// progress frame, so make its ordinary line endings explicit before writing
	// them locally. Preserve existing CRLF sequences from callers.
	local := make([]byte, 0, len(data)+2)
	for index, value := range data {
		if value == '\n' && (index == 0 || data[index-1] != '\r') {
			local = append(local, '\r')
		}
		local = append(local, value)
	}
	if err := w.write(local); err != nil {
		return 0, err
	}
	return len(data), nil
}

func (w localOutputWriter) suppressFileTransferResult() bool {
	return w.suppressFileTransferResultText
}

func (w localOutputWriter) deferFileTransferVerificationSummary(text string) bool {
	if w.deferredSummary == nil {
		return false
	}
	w.deferredSummary.store(text)
	return true
}

// fileTransferCancellation coordinates a local confirmation prompt with the
// file-transfer worker. Requested blocks at a safe transfer boundary while a
// decision is pending, without cancelling the attachment context or MCP client.
type fileTransferCancellation struct {
	mu           sync.Mutex
	state        fileTransferCancellationState
	stateChanged chan struct{}
	done         sync.Once
	ch           chan struct{}
	progress     fileTransferCancellationSnapshot
}

type fileTransferCancellationSnapshot struct {
	transferred int64
	total       int64
	percent     float64
}

type fileTransferCancellationState uint8

const (
	fileTransferCancellationRunning fileTransferCancellationState = iota
	fileTransferCancellationConfirming
	fileTransferCancellationCancelled
)

func newFileTransferCancellation() *fileTransferCancellation {
	return &fileTransferCancellation{ch: make(chan struct{}), stateChanged: make(chan struct{})}
}

// BeginConfirmation asks boundary probes to pause until ResolveConfirmation.
func (c *fileTransferCancellation) BeginConfirmation() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != fileTransferCancellationRunning {
		return false
	}
	c.state = fileTransferCancellationConfirming
	c.signalStateChangeLocked()
	return true
}

// ResolveConfirmation either converts a pending confirmation into a durable
// cancellation or lets boundary probes continue the transfer.
func (c *fileTransferCancellation) ResolveConfirmation(cancel bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != fileTransferCancellationConfirming {
		return
	}
	if cancel {
		c.state = fileTransferCancellationCancelled
		c.done.Do(func() { close(c.ch) })
	} else {
		c.state = fileTransferCancellationRunning
	}
	c.signalStateChangeLocked()
}

// Request forces cancellation for attachment shutdown and input failure paths
// where waiting for an interactive confirmation is no longer possible.
func (c *fileTransferCancellation) Request() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == fileTransferCancellationCancelled {
		return
	}
	c.state = fileTransferCancellationCancelled
	c.done.Do(func() { close(c.ch) })
	c.signalStateChangeLocked()
}

// Requested waits out a pending confirmation and reports the chosen result.
func (c *fileTransferCancellation) Requested() bool {
	c.mu.Lock()
	for c.state == fileTransferCancellationConfirming {
		changed := c.stateChanged
		c.mu.Unlock()
		<-changed
		c.mu.Lock()
	}
	cancelled := c.state == fileTransferCancellationCancelled
	c.mu.Unlock()
	return cancelled
}

// Cancelled reports the terminal state without blocking on a pending prompt.
func (c *fileTransferCancellation) Cancelled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state == fileTransferCancellationCancelled
}

// ObserveProgress retains the most recent confirmed byte counts for the local
// cancellation result. It does not affect the transfer decision state.
func (c *fileTransferCancellation) ObserveProgress(metadata map[string]any) {
	transferred := fileTransferEventTransferred(metadata)
	total := max(0, fileTransferEventInteger(metadata, "total"))
	percent := fileTransferEventPercent(metadata, transferred, total)
	c.mu.Lock()
	c.progress = fileTransferCancellationSnapshot{transferred: transferred, total: total, percent: percent}
	c.mu.Unlock()
}

// Progress returns the latest confirmed transfer snapshot without blocking on
// a pending confirmation.
func (c *fileTransferCancellation) Progress() fileTransferCancellationSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.progress
}

func (c *fileTransferCancellation) signalStateChangeLocked() {
	close(c.stateChanged)
	c.stateChanged = make(chan struct{})
}

// nonClosingAttachSession lets the existing file CLI implementation operate
// on the current attachment without turning a completed shortcut into a detach.
type nonClosingAttachSession struct {
	attachSession
	keepCheckpoint  bool
	cancellation    *fileTransferCancellation
	directoryMode   string
	chooseDirectory func(context.Context) (string, error)
}

// chooseFileDirectoryMode runs only after the source is known to be a directory.
func (s nonClosingAttachSession) chooseFileDirectoryMode(ctx context.Context) (string, error) {
	if s.chooseDirectory != nil {
		return s.chooseDirectory(ctx)
	}
	return s.fileTransferDirectoryMode(), nil
}

func (s nonClosingAttachSession) fileTransferDirectoryMode() string {
	if s.directoryMode != "" {
		return s.directoryMode
	}
	if selected, ok := s.attachSession.(interface{ fileTransferDirectoryMode() string }); ok {
		return selected.fileTransferDirectoryMode()
	}
	return "tar"
}

func (nonClosingAttachSession) Close() error { return nil }

func (s nonClosingAttachSession) WriteContext(ctx context.Context, request session.WriteRequest) (int, error) {
	if contextual, ok := s.attachSession.(interface {
		WriteContext(context.Context, session.WriteRequest) (int, error)
	}); ok {
		return contextual.WriteContext(ctx, request)
	}
	return s.attachSession.Write(request)
}

func (s nonClosingAttachSession) AcquireFileTransferLease(ctx context.Context) error {
	lease, ok := s.attachSession.(fileLeaseSession)
	if !ok {
		return errFileLeaseSupport
	}
	return lease.AcquireFileTransferLease(ctx)
}

// RenewFileTransferLease preserves the Host heartbeat through the shortcut's
// non-owning wrapper so active transfers do not expire after the lease TTL.
func (s nonClosingAttachSession) RenewFileTransferLease(ctx context.Context) error {
	renewer, ok := s.attachSession.(fileLeaseSession)
	if !ok {
		return errFileLeaseSupport
	}
	return renewer.RenewFileTransferLease(ctx)
}

func (s nonClosingAttachSession) ReleaseFileTransferLease(ctx context.Context) error {
	lease, ok := s.attachSession.(fileLeaseSession)
	if !ok {
		return errFileLeaseSupport
	}
	return lease.ReleaseFileTransferLease(ctx)
}

// AbortFileTransferRecovery retains the explicit Session-close escape hatch
// after unconfirmed recovery. Ordinary Close still leaves the attachment open.
func (s nonClosingAttachSession) AbortFileTransferRecovery(ctx context.Context) error {
	aborter, ok := s.attachSession.(interface {
		AbortFileTransferRecovery(context.Context) error
	})
	if !ok {
		return errors.New("attached Session does not support file-transfer recovery abort")
	}
	return aborter.AbortFileTransferRecovery(ctx)
}

func (s nonClosingAttachSession) ReportFileTransferEvent(ctx context.Context, typ session.EventType, metadata map[string]any) error {
	if s.cancellation != nil {
		s.cancellation.ObserveProgress(metadata)
	}
	reporter, ok := s.attachSession.(fileTransferEventReporter)
	if !ok {
		return errFileLeaseSupport
	}
	return reporter.ReportFileTransferEvent(ctx, typ, metadata)
}

// FileTransferCancelRequested lets Core stop before starting a new regular
// file chunk after the local transfer worker has completed the current one.
func (s nonClosingAttachSession) FileTransferCancelRequested() bool {
	if s.cancellation != nil && s.cancellation.Requested() {
		return true
	}
	requester, ok := s.attachSession.(interface{ FileTransferCancelRequested() bool })
	return ok && requester.FileTransferCancelRequested()
}

// FileTransferCancellationCheckpoint combines the local shortcut prompt with
// Host control requests made by other attachments without losing MCP errors.
func (s nonClosingAttachSession) FileTransferCancellationCheckpoint(ctx context.Context) error {
	if s.cancellation != nil && s.cancellation.Requested() {
		return context.Canceled
	}
	if checkpoint, ok := s.attachSession.(interface {
		FileTransferCancellationCheckpoint(context.Context) error
	}); ok {
		return checkpoint.FileTransferCancellationCheckpoint(ctx)
	}
	if requester, ok := s.attachSession.(interface{ FileTransferCancelRequested() bool }); ok && requester.FileTransferCancelRequested() {
		return context.Canceled
	}
	return nil
}

var fileTransferMenuText = []byte("\r\nFile transfer:\r\n  f  Send PC -> Board (shared directory preference)\r\n  g  Receive Board -> PC (shared directory preference)\r\n  s  Send PC -> Board (directories: TAR)\r\n  r  Receive Board -> PC (directories: TAR)\r\n  u  Send PC -> Board (directories: per-file verification)\r\n  d  Receive Board -> PC (directories: per-file verification)\r\n  k  Toggle checkpoint retention for next serial transfer (default OFF; directories use TAR)\r\n  j  List retained serial checkpoints and resume explicitly\r\n  Esc  Cancel\r\nSelect: ")
var fileTransferInputIgnoredText = []byte("\r\n[ChannelTerm] Input ignored during file transfer. Ctrl+C to cancel.\r\n")

var terminalCommandInputIgnoredText = []byte("\r\n[ChannelTerm] Input ignored while an AI command is running. Cancel it from the MCP client.\r\n")
var fileTransferCancelConfirmationText = []byte("\r\n[ChannelTerm] Cancel file transfer? [y/N]: ")
var fileTransferResumedText = []byte("\r\n[ChannelTerm] File transfer resumed\r\n")

func fileTransferStatusPrefix(now time.Time) string {
	return "[" + now.In(time.Local).Format("15:04:05") + "] [ChannelTerm] "
}

func fileTransferCancelledText(now time.Time) []byte {
	return []byte(fileTransferStatusPrefix(now) + "File transfer cancelled\r\n")
}

func fileTransferCancelledSummaryText(now time.Time, progress fileTransferCancellationSnapshot) []byte {
	return []byte(fmt.Sprintf("%sFile transfer cancelled\r\n  Transferred: %d/%d bytes (%.1f%%)\r\n  Reason     : cancelled by user\r\n", fileTransferStatusPrefix(now), progress.transferred, progress.total, progress.percent))
}

func fileTransferCompletedText(now time.Time) []byte {
	return []byte(fileTransferStatusPrefix(now) + "File transfer completed\r\n")
}

func fileTransferFailedText(now time.Time, err error) []byte {
	return []byte(fileTransferStatusPrefix(now) + "File transfer failed: " + err.Error() + "\r\n")
}

// fileTransferStartedText reports the local input-lock boundary before the
// worker begins protocol I/O. It is CLI presentation only and never enters the
// Session byte stream.
func fileTransferStartedText(now time.Time, direction, firstPath, secondPath string) []byte {
	localPath, remotePath := firstPath, secondPath
	if direction == "receive" {
		localPath, remotePath = secondPath, firstPath
	}
	return []byte(fileTransferStatusPrefix(now) + "File transfer started: " + localPath + " -> " + remotePath + "\r\n[ChannelTerm] Terminal input locked. Ctrl+C to cancel.\r\n")
}
