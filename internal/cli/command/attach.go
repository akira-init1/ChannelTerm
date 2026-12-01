package command

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/term"
)

const defaultMCPEndpoint = "http://" + defaultMCPListen + defaultMCPPath

var (
	// ErrAttachSessionIDRequired is returned when attach receives no Session ID.
	ErrAttachSessionIDRequired = errors.New("session ID is required")
	// ErrAttachedSessionNotFound is returned when the MCP host does not manage
	// the requested Session.
	ErrAttachedSessionNotFound = errors.New("attached session not found")
)

// attachSession is the CLI-facing view of a Session managed by another process.
//
// Close only releases the MCP client connection. It never closes the remote
// Session, whose lifecycle remains owned by the MCP host's Manager.
type attachSession interface {
	ReadRecent(context.Context, int) (session.OutputChunk, error)
	ReadOutput(context.Context, session.OutputCursor, int) (session.OutputChunk, error)
	ReadRecentActivity(context.Context, int) (session.ActivityChunk, error)
	ReadActivity(context.Context, session.ActivityCursor, int) (session.ActivityChunk, error)
	Write(session.WriteRequest) (int, error)
	Close() error
}

// attachEventSession is the optional structured Session-event view used by a
// shared attachment to gate local presentation during file transfers. It does
// not alter the attachment's independent raw-output cursor.
type attachEventSession interface {
	ReadRecentEvents(int) (session.EventChunk, error)
	ReadEvents(context.Context, session.EventCursor, int) (session.EventChunk, error)
}

// localFileTransferPresentation identifies the attachment that reported a
// transfer. That attachment already renders its detailed local formatter, so
// it suppresses duplicate summaries from the shared event observer.
type localFileTransferPresentation interface {
	fileTransferPresentationIsLocal() bool
	fileTransferPresentationEnded()
	setFileTransferPresentation(*fileTransferPresentation)
}

// attachSessionFactory creates a detached client view for an existing Session.
type attachSessionFactory func(context.Context, string, string) (attachSession, error)

// mcpAttachSession translates the CLI's byte-oriented Session operations to
// existing MCP terminal tools. The remote Manager continues to own the actual
// Session and its single Transport reader.
type mcpAttachSession struct {
	endpoint         string
	id               string
	client           mcpToolClient
	leaseOwner       string
	transferID       string
	transferClient   session.ClientIdentity
	checkpointTarget app.CheckpointTarget
	// Every operation from this view addresses the registration verified at attach.
	// A caller-supplied Session ID can be registered again after disconnect.
	reference       string
	recoveryAborted bool
	attached        bool
	temporaryHost   bool
	// fileTransferPresentationMu protects the transfer goroutine's local-owner
	// state from the concurrent structured-event observer.
	fileTransferPresentationMu    sync.RWMutex
	localFileTransferPresentation bool
	presentation                  *fileTransferPresentation
}

func (s *mcpAttachSession) usesTemporaryHost() bool { return s.temporaryHost }

// newMCPAttachSession connects to an MCP HTTP host and verifies that id is
// currently registered there. endpoint must be the complete Streamable HTTP
// MCP endpoint, such as http://127.0.0.1:37099/mcp.
func newMCPAttachSession(ctx context.Context, endpoint, id string) (attachSession, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrAttachSessionIDRequired
	}
	return attachMCPTarget(ctx, endpoint, "session_id", id)
}

// attachMCPTarget resolves a selector once at the executing Host. Later calls use
// the live reference from its attachment receipt, including after a rename.
func attachMCPTarget(ctx context.Context, endpoint, field, value string) (_ attachSession, err error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return nil, errors.New("MCP endpoint is required")
	}
	remote, temporaryHost, err := connectMCPClient(ctx, endpoint)
	if err != nil {
		return nil, fmt.Errorf("connect MCP endpoint %q: %w", endpoint, err)
	}
	defer func() {
		if err != nil {
			_ = remote.Close()
		}
	}()

	const name = "terminal_session_attach"
	result, err := requestMCPTool(ctx, remote, name, map[string]any{field: value})
	if err != nil {
		if result != nil && result.IsError {
			var failure struct {
				Error struct{ Code string }
			}
			if decodeMCPContent(name, result.StructuredContent, &failure) == nil && failure.Error.Code == "session_not_found" {
				return nil, fmt.Errorf("%w: %q", ErrAttachedSessionNotFound, value)
			}
		}
		return nil, err
	}
	receipt, err := decodeAttachmentReceipt(name, result.StructuredContent)
	if err != nil {
		return nil, err
	}
	return &mcpAttachSession{endpoint: endpoint, client: remote, temporaryHost: temporaryHost, id: receipt.ID, reference: receipt.Reference, attached: true}, nil
}

type attachmentReceipt struct {
	ID        string `json:"session_id"`
	Reference string `json:"session_ref"`
	Attached  bool   `json:"attached"`
	Detached  bool   `json:"detached"`
}

// The registration reference identifies the target of both the monitor and
// subsequent terminal calls. Never substitute the caller's mutable selector.
func decodeAttachmentReceipt(name string, content any) (attachmentReceipt, error) {
	var receipt attachmentReceipt
	if err := decodeMCPContent(name, content, &receipt); err != nil {
		return attachmentReceipt{}, err
	}
	attach := name == "terminal_session_attach"
	if receipt.ID == "" || receipt.Reference == "" || receipt.Reference == receipt.ID ||
		receipt.Attached != attach || receipt.Detached == attach {
		return attachmentReceipt{}, errors.New("Host returned an incomplete attachment receipt")
	}
	return receipt, nil
}

// runAttach is the unified user terminal entry point. A Session ID or short
// Session reference attaches to an existing host session, while a native
// serial target such as COM8 creates or reuses one shared host session first.
func runAttach(ctx context.Context, args []string, input io.Reader, output io.Writer, newAttach attachSessionFactory) error {
	return runAttachWithInterrupts(ctx, args, input, output, newAttach, nil)
}

// attachmentDisplay holds validated settings for one view. The zero codec
// preserves the default UTF-8 byte stream, including for SSH attachments.
type attachmentDisplay struct {
	codec                terminalCodec
	highlight, statusBar bool
	description          string
}

// runAttachedSession opens a view of the exact Session chosen by its caller.
// A foreground Host owner may shut down on input EOF; ordinary detach releases
// only this client and leaves the shared Session running.
func runAttachedSession(ctx context.Context, endpoint, id string, display attachmentDisplay, input io.Reader, output io.Writer, newAttach attachSessionFactory, interrupts <-chan os.Signal, onInputEnd func()) (err error) {
	codec := &display.codec
	if newAttach == nil {
		return errors.New("attach session factory must not be nil")
	}

	attached, err := newAttach(ctx, endpoint, id)
	if err != nil {
		return err
	}
	defer func() {
		closeErr := attached.Close()
		if closeErr != nil && err == nil {
			err = fmt.Errorf("detach session %q: %w", id, closeErr)
		}
		remote, shared := attached.(*mcpAttachSession)
		console, interactive := output.(*os.File)
		if shared && !remote.temporaryHost && closeErr == nil && interactive && term.IsTerminal(int(console.Fd())) {
			fmt.Fprintf(output, "\r\nDetached from %q. The Host manages device release; check channelterm list or use channelterm release for explicit closure.\r\n", remote.id)
		}
	}()
	if err := writeTemporaryHostNotice(output, attached); err != nil {
		return err
	}
	bar := newConsoleStatusBar(input, output, display.statusBar)
	rawInput, stopInputEcho, err := terminalinput.MakeRaw(input)
	if err != nil {
		return fmt.Errorf("configure console input: %w", err)
	}
	input = rawInput
	defer func() {
		if restoreErr := stopInputEcho(); restoreErr != nil && err == nil {
			err = fmt.Errorf("restore console input: %w", restoreErr)
		}
	}()

	attachCtx, cancel := context.WithCancel(ctx)
	var activityWait sync.WaitGroup
	var eventWait sync.WaitGroup
	var ownerInputDone chan struct{}
	originalOutput := output
	if bar != nil {
		output = bar
	}
	renderer := resolveHighlightRenderer(display.highlight && !codec.hex, originalOutput, output)
	readStatus := func(context.Context) (string, error) { return "Control unknown | Ctrl+] i: take control", nil }
	if source, ok := attached.(interface {
		statusBarText(context.Context) (string, error)
	}); ok {
		readStatus = source.statusBarText
	}
	if codec.hex {
		source := readStatus
		readStatus = func(ctx context.Context) (string, error) {
			text, err := source(ctx)
			return "HEX read-only | " + text, err
		}
	}
	stopStatus := runStatusBar(attachCtx, bar, readStatus, cancel)
	defer func() {
		cancel()
		stopStatus()
		if ownerInputDone != nil {
			<-ownerInputDone
		}
		activityWait.Wait()
		eventWait.Wait()
		if closeErr := bar.Close(); err == nil {
			err = closeErr
		}
	}()
	var outputMu sync.Mutex
	lineState := newPresentationLineState()
	renderTerminal := terminalOutputWriter(output, renderer)
	writeRenderedTerminal := func(data []byte) error {
		if err := renderTerminal(data); err != nil {
			return err
		}
		lineState.observe(data)
		return nil
	}
	promptTimestamps := newPromptTimestampRenderer(writeRenderedTerminal, terminalOutputFlusher(renderer), time.Now)
	writeLocalOutput := func(data []byte) error {
		outputMu.Lock()
		defer outputMu.Unlock()
		if err := promptTimestamps.Flush(); err != nil {
			return err
		}
		if err := writeAll(output, data); err != nil {
			return err
		}
		lineState.observe(data)
		return nil
	}
	writeLocalStatus := func(data []byte) error {
		outputMu.Lock()
		defer outputMu.Unlock()
		if err := promptTimestamps.Flush(); err != nil {
			return err
		}
		if prefix := lineState.lineStartPrefix(); len(prefix) > 0 {
			if err := writeAll(output, prefix); err != nil {
				return err
			}
			lineState.observe(prefix)
		}
		if err := writeAll(output, data); err != nil {
			return err
		}
		lineState.observe(data)
		if !lineState.atLineStart {
			if err := writeAll(output, []byte("\r\n")); err != nil {
				return err
			}
			lineState.observe([]byte("\r\n"))
		}
		return nil
	}
	writeTerminalOutput := func(data []byte) error {
		outputMu.Lock()
		defer outputMu.Unlock()
		decoded, err := codec.output(data, false)
		if err != nil {
			return err
		}
		return promptTimestamps.Write(decoded)
	}
	flushTerminalOutput := func() error {
		outputMu.Lock()
		defer outputMu.Unlock()
		tail, err := codec.output(nil, true)
		if err != nil {
			return err
		}
		if err = promptTimestamps.Write(tail); err != nil {
			return err
		}
		return promptTimestamps.Flush()
	}
	togglePromptTimestamps := func() error {
		outputMu.Lock()
		defer outputMu.Unlock()
		enabled, err := promptTimestamps.Toggle()
		if err != nil {
			return err
		}
		return writeAll(output, promptTimestampStatusText(enabled))
	}
	presentation := newFileTransferPresentation()
	stopFlush := startPresentationFlush(attachCtx, &outputMu, promptTimestamps, renderer, cancel)
	defer func() {
		if flushErr := stopFlush(); err == nil && flushErr != nil {
			err = flushErr
		}
	}()
	if owner, ok := attached.(localFileTransferPresentation); ok {
		owner.setFileTransferPresentation(presentation)
	}
	if display.description != "" {
		if err := writeLocalStatus([]byte("Description: " + display.description)); err != nil {
			return err
		}
	}
	if onInputEnd != nil {
		ownerInputDone = make(chan struct{})
		go func() {
			defer close(ownerInputDone)
			forwardSSHOwnerInput(attachCtx, input, attached, writeLocalOutput, writeLocalStatus, togglePromptTimestamps, cancel, interrupts, onInputEnd)
		}()
	} else {
		writer := encodedTerminalWriter{target: attached, codec: codec}
		go forwardAttachInputWithPresentation(attachCtx, input, attached, originalOutput, writeLocalOutput, writeLocalStatus, togglePromptTimestamps, cancel, interrupts, func(data []byte) error {
			return writeSession(writer, session.ActorUser, data)
		})
	}
	events, hasEvents := attached.(attachEventSession)
	if hasEvents {
		eventChunk, eventErr := events.ReadRecentEvents(session.DefaultEventBufferCapacity)
		if eventErr != nil && !errors.Is(eventErr, context.Canceled) {
			return fmt.Errorf("read attached session events: %w", eventErr)
		}
		for _, event := range eventChunk.Events {
			// Retained events establish the presentation state before the initial
			// raw-output snapshot. They are historical context, not new local
			// notifications for an attachment that has just joined.
			_ = presentation.handle(event, true, nil)
		}
		if err := writeDebugReportHistory(eventChunk.Events, writeLocalStatus); err != nil {
			return fmt.Errorf("write retained debug reports: %w", err)
		}
		eventCursor := eventChunk.Next
		eventWait.Add(1)
		go func() {
			defer eventWait.Done()
			forwardFileTransferEvents(attachCtx, events, eventCursor, attached, presentation, writeLocalStatus)
		}()
	}

	activity, err := attached.ReadRecentActivity(attachCtx, 1)
	if err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("read attached session activity: %w", err)
	}
	activityCursor := activity.Next
	activityWait.Add(1)
	go func() {
		defer activityWait.Done()
		forwardAgentActivity(attachCtx, attached, activityCursor, writeLocalOutput)
	}()

	chunk, err := attached.ReadRecent(attachCtx, session.DefaultAIReadLimit)
	if err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("read attached session output: %w", err)
	}
	cursor := chunk.Next
	lastOutputEndedLine := true
	if len(chunk.Data) > 0 {
		if err := refreshFileTransferPresentation(events, presentation, writeLocalStatus); err != nil {
			return err
		}
		rendered, err := writeAttachedTerminalOutputAt(presentation, writeTerminalOutput, chunk.Next, chunk.Data)
		if err != nil {
			return fmt.Errorf("write attached session output: %w", err)
		}
		if rendered {
			lastOutputEndedLine = chunk.Data[len(chunk.Data)-1] == '\n'
		}
	}
	for {
		chunk, err := attached.ReadOutput(attachCtx, cursor, 32*1024)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				if flushErr := stopFlush(); flushErr != nil {
					return flushErr
				}
				// The Activity observer shares the local Writer. Wait for its context
				// cancellation before emitting the detach status so local-only blocks
				// cannot interleave with this final terminal status line.
				activityWait.Wait()
				eventWait.Wait()
				if flushErr := flushTerminalOutput(); flushErr != nil {
					return fmt.Errorf("flush attached session output: %w", flushErr)
				}
				if err := writeDetachStatus(output, lastOutputEndedLine); err != nil {
					return fmt.Errorf("write detach status: %w", err)
				}
				return nil
			}
			return fmt.Errorf("read attached session output: %w", err)
		}
		cursor = chunk.Next
		if chunk.Dropped {
			outputMu.Lock()
			codec.resetOutput()
			outputMu.Unlock()
		}
		if len(chunk.Data) == 0 {
			continue
		}
		if err := refreshFileTransferPresentation(events, presentation, writeLocalStatus); err != nil {
			return err
		}
		rendered, err := writeAttachedTerminalOutputAt(presentation, writeTerminalOutput, chunk.Next, chunk.Data)
		if err != nil {
			return fmt.Errorf("write attached session output: %w", err)
		}
		if rendered {
			lastOutputEndedLine = chunk.Data[len(chunk.Data)-1] == '\n'
		}
	}
}

// runAttachWithInterrupts parses a single target-first grammar for serial
// endpoints and existing Session references before opening either resource.
func runAttachWithInterrupts(ctx context.Context, args []string, input io.Reader, output io.Writer, newAttach attachSessionFactory, interrupts <-chan os.Signal) error {
	if len(args) == 0 || args[0] == "" {
		return ErrAttachSessionIDRequired
	}
	target := args[0]
	var selector string
	if target == "--channel" || target == "--channel-id" {
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return fmt.Errorf("%s requires a saved Channel target", target)
		}
		selector = "channel"
		if target == "--channel-id" {
			selector = "channel_id"
			if !config.ValidChannelID(args[1]) {
				return errors.New("--channel-id requires a valid saved Channel ID")
			}
		}
		target, args = args[1], args[2:]
	} else if strings.HasPrefix(target, "-") {
		if len(args) != 1 || (target != "--help" && target != "-h") {
			return errors.New("attach requires the target or Session before options; see channelterm attach --help")
		}
	} else {
		args = args[1:]
	}
	flags := flag.NewFlagSet("attach", flag.ContinueOnError)
	presentationOptions := defineTerminalFlags(flags)
	flags.SetOutput(output)
	endpoint := flags.String("endpoint", defaultMCPEndpoint, "Session Host endpoint")
	private := flags.Bool("private", false, "open a private local connection without Session Host or MCP")
	flags.BoolVar(private, "no-mcp", false, "alias for --private")
	highlightEnabled := flags.Bool("highlight", true, "apply semantic colors to plain terminal text")
	help := flags.Bool("help", false, "show help and exit")
	shortHelp := flags.Bool("h", false, "show help and exit")
	defineAttachSerialFlags(flags)
	flags.Usage = func() {
		writeAttachTargetUsage(output)
		fmt.Fprintln(output)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *help || *shortHelp {
		flags.Usage()
		return nil
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected attach argument %q", flags.Arg(0))
	}
	codec, err := presentationOptions.codec()
	if err != nil {
		return err
	}
	display := attachmentDisplay{codec: *codec, highlight: *highlightEnabled, statusBar: presentationOptions.statusBar, description: presentationOptions.description}
	if selector == "" && classifyAttachDestination(target) == attachSerialDestination {
		serialArgs := stripAttachControlFlags(args)
		if *private {
			serialArgs = append(serialArgs, fmt.Sprintf("--highlight=%t", *highlightEnabled))
			serialArgs = append(serialArgs, presentationOptions.args()...)
			return runApplicationConnect(ctx, append([]string{target}, serialArgs...), input, output, nil)
		}
		opened, reused, startedHost, err := openSharedSerialTarget(ctx, strings.TrimSpace(*endpoint), target, serialArgs)
		if err != nil {
			return err
		}
		if startedHost != nil {
			defer startedHost.stop()
		}
		state := "created"
		if reused {
			state = "reused"
		}
		if _, err := fmt.Fprintf(output, "Shared Session %s: %s (%s)\r\n", state, opened.Reference, opened.ID); err != nil {
			return err
		}
		return runAttachedSession(ctx, *endpoint, opened.Reference, display, input, output, newAttach, interrupts, nil)
	}
	if *private {
		return errors.New("--private requires a serial target such as COM8 or /dev/ttyUSB0")
	}
	if hasAttachSerialOption(flags) {
		return errors.New("serial options require a serial target such as COM8 or /dev/ttyUSB0")
	}
	if selector != "" {
		newAttach = func(ctx context.Context, endpoint, value string) (attachSession, error) {
			return attachMCPTarget(ctx, endpoint, selector, value)
		}
	}
	return runAttachedSession(ctx, *endpoint, target, display, input, output, newAttach, interrupts, nil)
}

// writeAutoStartedHostNotice explains the attachment-owned Host lifecycle.
func writeAutoStartedHostNotice(output io.Writer) error {
	_, err := fmt.Fprintln(output, "[ChannelTerm] Temporary Session Host started; it and all shared Sessions stop when this attachment exits. Run 'channelterm mcp --transport http' separately for a persistent Host.")
	return err
}

type temporaryHostSession interface {
	usesTemporaryHost() bool
}

// writeTemporaryHostNotice warns every bundled attachment, including clients
// that join an attachment-owned Host after the creating process.
func writeTemporaryHostNotice(output io.Writer, attached attachSession) error {
	host, ok := attached.(temporaryHostSession)
	if !ok || !host.usesTemporaryHost() {
		return nil
	}
	return writeAutoStartedHostNotice(output)
}

// defineAttachSerialFlags accepts the same connection settings as serial and
// connect. The shared host receives only options the caller explicitly set.
func defineAttachSerialFlags(flags *flag.FlagSet) {
	flags.String("profile", "", "named serial profile to use")
	flags.String("config", "", "path to a TOML configuration file")
	flags.Int("baud", 115200, "serial baud rate")
	flags.Int("data-bits", 8, "serial data bits: 5, 6, 7, or 8")
	flags.String("parity", string(serialtransport.ParityNone), "serial parity: none, odd, even, mark, or space")
	flags.String("stop-bits", string(serialtransport.StopBitsOne), "serial stop bits: 1, 1.5, or 2")
	flags.String("flow-control", string(serialtransport.FlowControlNone), "serial flow control: none, software (XON/XOFF), or hardware (RTS/CTS)")
	flags.Bool("wake", false, "send one carriage return after creating a session")
	flags.String("label", "", "display label for a newly created shared session")
	flags.String("save", "", "save resolved settings as a named serial profile")
}

// writeAttachTargetUsage describes the target-first form without exposing the
// internal MCP protocol as a separate action users must learn.
func writeAttachTargetUsage(output io.Writer) {
	fmt.Fprintln(output, "Usage: channelterm attach TARGET_OR_SESSION [options]")
	fmt.Fprintln(output, "       channelterm attach (--channel NAME | --channel-id ID) [options]")
	fmt.Fprintln(output)
	fmt.Fprintln(output, "Saved Channel selectors join an authorized, already bound Session on the selected Host.")
	fmt.Fprintln(output, "attach COM8 or attach /dev/ttyUSB0 creates or joins a shared local Session Host connection.")
	fmt.Fprintln(output, "attach SER-1 or a full session_id joins an existing shared Session.")
	fmt.Fprintln(output, "--private (or --no-mcp) opens a local connection that MCP and other users cannot join.")
	fmt.Fprintln(output, "Ctrl+C is sent to the remote session. Use Ctrl+] q to leave this CLI window; Ctrl+] f opens file transfer; Ctrl+] t toggles local prompt timestamps.")
	fmt.Fprintln(output, "In the file menu, k toggles checkpoint retention (off initially); j lists retained jobs for explicit resume on this shared serial Session.")
}

// hasAttachSerialOption detects settings that cannot apply when target names a
// Session rather than a physical serial endpoint.
func hasAttachSerialOption(flags *flag.FlagSet) bool {
	for _, name := range []string{"profile", "config", "baud", "data-bits", "parity", "stop-bits", "flow-control", "wake", "label", "save"} {
		if flagWasProvided(flags, name) {
			return true
		}
	}
	return false
}

// stripAttachControlFlags leaves only serial options for connect or the MCP
// open tool. endpoint and privacy select the attachment mode, not the serial
// transport configuration.
func stripAttachControlFlags(args []string) []string {
	serialArgs := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		arg := args[index]
		switch arg {
		case "--private", "--no-mcp":
			continue
		case "--endpoint", "--encoding", "--view", "--description":
			index++
			continue
		case "--highlight":
			continue
		}
		if strings.HasPrefix(arg, "--endpoint=") || strings.HasPrefix(arg, "--highlight=") || strings.HasPrefix(arg, "--encoding=") || strings.HasPrefix(arg, "--view=") || strings.HasPrefix(arg, "--description=") {
			continue
		}
		serialArgs = append(serialArgs, arg)
	}
	return serialArgs
}

type attachDestinationKind uint8

const (
	attachSessionDestination attachDestinationKind = iota
	attachSerialDestination
)

// classifyAttachDestination is the extension boundary for transport-specific
// target syntax. Only native serial targets exist today; future SSH, Telnet, or
// other adapters add their own destination kind here without changing Session
// reference semantics. See "Identifiers and References"
// (docs/reference/identifiers.md).
func classifyAttachDestination(value string) attachDestinationKind {
	if isNativeSerialTarget(value) {
		return attachSerialDestination
	}
	return attachSessionDestination
}

// isNativeSerialTarget recognizes operating-system serial endpoint forms on
// the supported desktop platforms.
func isNativeSerialTarget(value string) bool {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "/dev/") {
		return len(value) > len("/dev/")
	}
	upper := strings.ToUpper(value)
	if !strings.HasPrefix(upper, "COM") || len(upper) == len("COM") {
		return false
	}
	_, err := strconv.ParseUint(upper[len("COM"):], 10, 32)
	return err == nil
}

// openSharedSerialTarget ensures the local Session Host exists, then uses its
// normal MCP tools to atomically create or reuse a serial Session. The Host is
// the sole physical-port owner; this CLI only attaches afterwards.
func openSharedSerialTarget(ctx context.Context, endpoint, target string, serialArgs []string) (opened mcpListedSession, reused bool, startedHost *autoStartedMCPHost, err error) {
	if !isLocalMCPEndpoint(endpoint) {
		return mcpListedSession{}, false, nil, errors.New("opening a serial target requires a local Session Host endpoint")
	}
	application, err := app.New(app.Dependencies{Manager: session.NewManager()})
	if err != nil {
		return mcpListedSession{}, false, nil, err
	}
	port, err := application.ResolveSerialTarget(ctx, target)
	if err != nil {
		return mcpListedSession{}, false, nil, err
	}
	startedHost, err = ensureMCPHost(ctx, endpoint)
	if err != nil {
		return mcpListedSession{}, false, nil, err
	}
	// Do not leave an automatically started Host behind if opening the target
	// fails before ownership is returned to the attach command.
	defer func() {
		if err != nil && startedHost != nil {
			startedHost.stop()
		}
	}()
	client, _, err := connectMCPClient(ctx, endpoint)
	if err != nil {
		return mcpListedSession{}, false, nil, fmt.Errorf("connect Session Host %q: %w", endpoint, err)
	}
	defer func() { _ = client.Close() }()
	var listed struct {
		Sessions []mcpListedSession `json:"sessions"`
	}
	if err := callMCPTool(ctx, client, "terminal_list_sessions", map[string]any{}, &listed); err != nil {
		return mcpListedSession{}, false, nil, err
	}
	if !attachOptionIsProvided(serialArgs, "save") {
		for _, candidate := range listed.Sessions {
			if candidate.Transport == "serial" && serialtransport.SamePortName(candidate.Endpoint, port) && candidate.State == "open" {
				return candidate, true, startedHost, nil
			}
		}
	}
	arguments, err := attachSerialOpenArguments(serialArgs, port)
	if err != nil {
		return mcpListedSession{}, false, nil, err
	}
	var openedResponse struct {
		ID        string `json:"session_id"`
		Reference string `json:"session_ref"`
		Reused    bool   `json:"reused"`
	}
	if err := callMCPTool(ctx, client, "terminal_open_serial", arguments, &openedResponse); err != nil {
		return mcpListedSession{}, false, nil, err
	}
	return mcpListedSession{ID: openedResponse.ID, Reference: openedResponse.Reference, Transport: "serial", Endpoint: port, State: "open"}, openedResponse.Reused, startedHost, nil
}

// attachSerialOpenArguments translates explicitly supplied attach options to
// the MCP terminal_open_serial schema. Target selection always supplies port.
func attachSerialOpenArguments(args []string, port string) (map[string]any, error) {
	flags := flag.NewFlagSet("attach serial options", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	profile := flags.String("profile", "", "")
	configPath := flags.String("config", "", "")
	baud := flags.Int("baud", 115200, "")
	dataBits := flags.Int("data-bits", 8, "")
	parity := flags.String("parity", string(serialtransport.ParityNone), "")
	stopBits := flags.String("stop-bits", string(serialtransport.StopBitsOne), "")
	flowControl := flags.String("flow-control", string(serialtransport.FlowControlNone), "")
	wake := flags.Bool("wake", false, "")
	label := flags.String("label", "", "")
	save := flags.String("save", "", "")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	if flags.NArg() != 0 {
		return nil, fmt.Errorf("unexpected serial option %q", flags.Arg(0))
	}
	arguments := map[string]any{"port": port}
	if flagWasProvided(flags, "profile") {
		arguments["profile"] = *profile
	}
	if flagWasProvided(flags, "config") {
		arguments["config_path"] = *configPath
	}
	if flagWasProvided(flags, "baud") {
		arguments["baud"] = *baud
	}
	if flagWasProvided(flags, "data-bits") {
		arguments["data_bits"] = *dataBits
	}
	if flagWasProvided(flags, "parity") {
		arguments["parity"] = *parity
	}
	if flagWasProvided(flags, "stop-bits") {
		arguments["stop_bits"] = *stopBits
	}
	if flagWasProvided(flags, "flow-control") {
		arguments["flow_control"] = *flowControl
	}
	if flagWasProvided(flags, "wake") {
		arguments["wake"] = *wake
	}
	if flagWasProvided(flags, "label") {
		arguments["label"] = *label
	}
	if flagWasProvided(flags, "save") {
		arguments["save"] = *save
	}
	return arguments, nil
}

// attachOptionIsProvided checks one serial option without connecting. It is
// used for --save because saving configuration must still run when the target
// already has a shared Session.
func attachOptionIsProvided(args []string, option string) bool {
	for _, arg := range args {
		if arg == "--"+option || strings.HasPrefix(arg, "--"+option+"=") {
			return true
		}
	}
	return false
}

// autoStartedMCPHost is a default Host process started by one attach command.
// It is deliberately distinct from a pre-existing or manually started Host:
// only the command that created it stops it when that attachment ends.
type autoStartedMCPHost struct {
	done     <-chan struct{}
	signal   func() error
	kill     func() error
	stopOnce sync.Once
}

// stop requests graceful process shutdown before forcibly ending a Host that
// did not respond. It is safe to call more than once.
func (h *autoStartedMCPHost) stop() {
	if h == nil {
		return
	}
	h.stopOnce.Do(func() {
		select {
		case <-h.done:
			return
		default:
		}
		if h.signal() != nil {
			_ = h.kill()
		}
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-h.done:
		case <-timer.C:
			_ = h.kill()
			// Do not keep the attaching process alive forever if the operating
			// system rejects a final kill request. The normal path above still
			// waits for the child so it can be reaped.
			select {
			case <-h.done:
			case <-time.After(time.Second):
			}
		}
	})
}

// newAutoStartedMCPHost starts command's waiter immediately so the child is
// reaped even when the parent exits after a failed readiness check.
func newAutoStartedMCPHost(command *exec.Cmd) *autoStartedMCPHost {
	done := make(chan struct{})
	go func() {
		_ = command.Wait()
		close(done)
	}()
	return &autoStartedMCPHost{
		done:   done,
		signal: func() error { return command.Process.Signal(os.Interrupt) },
		kill:   func() error { return command.Process.Kill() },
	}
}

// ensureMCPHost starts the default loopback Host when it is absent. A returned
// Host is owned by the caller and must be stopped when that attach command
// exits; an already-running Host returns nil and is never stopped here.
func ensureMCPHost(ctx context.Context, endpoint string) (*autoStartedMCPHost, error) {
	if _, err := listMCPSessions(ctx, endpoint); err == nil {
		return nil, nil
	}
	if endpoint != defaultMCPEndpoint {
		return nil, fmt.Errorf("Session Host %q is offline; start it explicitly before attach", endpoint)
	}
	command := exec.Command(os.Args[0], "mcp", "--transport", "http")
	command.Env = append(os.Environ(), internalTemporaryHostEnvVar+"=1")
	command.Stdin = nil
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("start Session Host: %w", err)
	}
	host := newAutoStartedMCPHost(command)
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			host.stop()
			return nil, ctx.Err()
		case <-deadline.C:
			host.stop()
			return nil, errors.New("Session Host did not become ready within 5 seconds")
		case <-tick.C:
			if _, err := listMCPSessions(ctx, endpoint); err == nil {
				return host, nil
			}
		}
	}
}

// ReadRecent snapshots the latest retained output and yields the cursor for
// later waits. This avoids replaying an entire potentially 16 MiB Ring Buffer
// when a user attaches to a long-running Session.
func (s *mcpAttachSession) ReadRecent(ctx context.Context, maxBytes int) (session.OutputChunk, error) {
	return s.read(ctx, "terminal_read", nil, maxBytes)
}

// ReadOutput waits at next through terminal_wait, leaving cursor ownership with
// this CLI process rather than any MCP Agent using the same remote Session.
func (s *mcpAttachSession) ReadOutput(ctx context.Context, next session.OutputCursor, maxBytes int) (session.OutputChunk, error) {
	return s.read(ctx, "terminal_wait", &next, maxBytes)
}

// ReadRecentActivity snapshots activity only to establish the attach client's
// private cursor. Existing events are intentionally not replayed as local AI
// blocks when a user attaches to a long-running shared Session.
func (s *mcpAttachSession) ReadRecentActivity(ctx context.Context, maxEvents int) (session.ActivityChunk, error) {
	return s.readActivity(ctx, "terminal_read_activity", nil, maxEvents)
}

// ReadActivity waits through terminal_wait_activity without consuming an Agent
// cursor held by any other MCP or CLI client.
func (s *mcpAttachSession) ReadActivity(ctx context.Context, next session.ActivityCursor, maxEvents int) (session.ActivityChunk, error) {
	return s.readActivity(ctx, "terminal_wait_activity", &next, maxEvents)
}

// ReadRecentEvents establishes this attachment's private structured-event
// cursor without replaying the Session's complete event history.
func (s *mcpAttachSession) ReadRecentEvents(maxEvents int) (session.EventChunk, error) {
	return s.readEvents(context.Background(), nil, maxEvents)
}

// ReadEvents waits for structured Session events without changing an output,
// activity, or any other client's event cursor.
func (s *mcpAttachSession) ReadEvents(ctx context.Context, next session.EventCursor, maxEvents int) (session.EventChunk, error) {
	return s.readEvents(ctx, &next, maxEvents)
}

// Write forwards the complete caller payload in Base64 so raw local terminal
// bytes remain lossless. The Host retains Session write serialization and
// applies any active Application lease before the write reaches Session.
func (s *mcpAttachSession) Write(request session.WriteRequest) (int, error) {
	return s.WriteContext(context.Background(), request)
}

// WriteContext forwards one complete caller payload while allowing non-
// interactive CLI use cases such as file transfer to cancel an in-flight MCP
// request. The host-owned Session still provides the actual write serialization.
func (s *mcpAttachSession) WriteContext(ctx context.Context, request session.WriteRequest) (int, error) {
	if !request.Actor.Valid() {
		return 0, fmt.Errorf("%w: %q", session.ErrInvalidActor, request.Actor)
	}
	toolName := "terminal_write"
	arguments := map[string]any{
		"session_id": s.reference,
		"data":       base64.StdEncoding.EncodeToString(request.Data),
		"encoding":   "base64",
		"actor":      request.Actor,
	}
	if s.leaseOwner != "" {
		toolName = "terminal_write_leased"
		arguments["owner"] = s.leaseOwner
	}
	reply, callErr := requestMCPTool(ctx, s.client, toolName, arguments)
	if reply == nil {
		return 0, callErr
	}
	content := reply.StructuredContent
	if callErr != nil {
		failure, _ := content.(map[string]any)
		content = failure["result"]
		if content == nil {
			return 0, callErr
		}
	}
	var receipt struct {
		BytesWritten *int `json:"bytes_written"`
	}
	if err := decodeMCPContent(toolName, content, &receipt); err != nil {
		return 0, errors.Join(callErr, err)
	}
	if receipt.BytesWritten == nil && callErr != nil {
		return 0, callErr // e.g. a human-takeover notice without a write receipt
	}
	if receipt.BytesWritten == nil || *receipt.BytesWritten < 0 || *receipt.BytesWritten > len(request.Data) {
		return 0, errors.Join(callErr, errors.New("invalid Host write receipt"))
	}
	n := *receipt.BytesWritten
	if callErr == nil && n < len(request.Data) {
		return n, io.ErrShortWrite
	}
	return n, callErr
}

// AcquireFileTransferLease reserves the remote Session for this attachment's
// file-transfer operation. The generated owner is an opaque capability used
// only by terminal_write_leased and terminal_release_lease.
func (s *mcpAttachSession) AcquireFileTransferLease(ctx context.Context) error {
	if s.leaseOwner != "" {
		return errors.New("file transfer lease is already acquired")
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return fmt.Errorf("generate file transfer lease owner: %w", err)
	}
	owner := "file-transfer-" + hex.EncodeToString(token[:])
	var result struct {
		CheckpointTarget app.CheckpointTarget   `json:"checkpoint_target"`
		TransferID       string                 `json:"transfer_id"`
		Client           session.ClientIdentity `json:"client"`
	}
	if err := s.call(ctx, "terminal_acquire_lease", map[string]any{
		"session_id": s.reference,
		"owner":      owner,
		"type":       "file-transfer",
	}, &result); err != nil {
		return err
	}
	if strings.TrimSpace(result.TransferID) == "" {
		_ = s.call(ctx, "terminal_release_lease", map[string]any{"session_id": s.reference, "owner": owner}, nil)
		return errors.New("file transfer lease did not return transfer_id")
	}
	s.leaseOwner = owner
	s.transferID = strings.TrimSpace(result.TransferID)
	s.transferClient = result.Client
	s.checkpointTarget = result.CheckpointTarget
	return nil
}

func (s *mcpAttachSession) fileCheckpointTarget() app.CheckpointTarget { return s.checkpointTarget }

// RenewFileTransferLease extends this attachment's Host-side lease before its
// TTL elapses. A missing local owner means no transfer is active to renew.
func (s *mcpAttachSession) RenewFileTransferLease(ctx context.Context) error {
	if s.leaseOwner == "" {
		return errors.New("file transfer lease is not acquired")
	}
	return s.call(ctx, "terminal_renew_lease", map[string]any{
		"session_id": s.reference,
		"owner":      s.leaseOwner,
	}, nil)
}

// ReleaseFileTransferLease releases this attachment's file-transfer lease.
// A failed release retains the owner locally so callers do not accidentally
// resume ordinary writes while the Host still reports the Session as locked.
func (s *mcpAttachSession) ReleaseFileTransferLease(ctx context.Context) error {
	if s.leaseOwner == "" {
		return nil
	}
	if err := s.call(ctx, "terminal_release_lease", map[string]any{
		"session_id": s.reference,
		"owner":      s.leaseOwner,
	}, nil); err != nil {
		return err
	}
	s.leaseOwner = ""
	s.transferID = ""
	s.transferClient = session.ClientIdentity{}
	s.checkpointTarget = app.CheckpointTarget{}
	return nil
}

// AbortFileTransferRecovery closes the Host-owned Session when bounded cleanup
// cannot restore a usable protocol state. Ordinary attachment Close still only
// detaches and never invokes terminal_close.
func (s *mcpAttachSession) AbortFileTransferRecovery(ctx context.Context) error {
	if s.recoveryAborted {
		return nil
	}
	var result struct {
		Closed bool `json:"closed"`
	}
	if err := s.call(ctx, "terminal_close", map[string]any{"session_id": s.reference}, &result); err != nil {
		return err
	}
	if !result.Closed {
		return errors.New("file-transfer recovery abort did not close the Session")
	}
	s.attached = false
	s.recoveryAborted = true
	return nil
}

// BeginFileTransferCancel asks the Host whether another client currently owns
// a file-transfer lease and, if so, opens one cancellation confirmation.
func (s *mcpAttachSession) BeginFileTransferCancel(ctx context.Context) (string, bool, error) {
	var result struct {
		Active    bool   `json:"active"`
		RequestID string `json:"request_id"`
	}
	if err := s.call(ctx, "terminal_begin_file_transfer_cancel", map[string]any{"session_id": s.reference}, &result); err != nil {
		return "", false, err
	}
	return result.RequestID, result.Active, nil
}

func (s *mcpAttachSession) fileTransferCancelPromptStarted() {
	s.fileTransferPresentationMu.RLock()
	presentation := s.presentation
	s.fileTransferPresentationMu.RUnlock()
	if presentation != nil {
		presentation.beginCancelConfirmation()
	}
}

func (s *mcpAttachSession) fileTransferCancelPromptFinished() {
	s.fileTransferPresentationMu.RLock()
	presentation := s.presentation
	s.fileTransferPresentationMu.RUnlock()
	if presentation != nil {
		presentation.finishCancelConfirmation()
	}
}

func (s *mcpAttachSession) terminalCommandActive() bool {
	s.fileTransferPresentationMu.RLock()
	presentation := s.presentation
	s.fileTransferPresentationMu.RUnlock()
	return presentation != nil && presentation.terminalCommandActive()
}

// ResolveFileTransferCancel forwards the local confirmation answer. A true
// answer returns only after the transfer owner has released its lease.
func (s *mcpAttachSession) ResolveFileTransferCancel(ctx context.Context, requestID string, cancelTransfer bool) (string, error) {
	var result struct {
		State string `json:"state"`
	}
	err := s.call(ctx, "terminal_resolve_file_transfer_cancel", map[string]any{
		"session_id": s.reference,
		"request_id": requestID,
		"cancel":     cancelTransfer,
	}, &result)
	return result.State, err
}

// FileTransferCancelRequested checks the Host at a safe protocol boundary.
// The call blocks while another attachment is showing the confirmation prompt.
func (s *mcpAttachSession) FileTransferCancelRequested() bool {
	return s.FileTransferCancellationCheckpoint(context.Background()) != nil
}

// FileTransferCancellationCheckpoint preserves Host or MCP errors separately
// from the context.Canceled result of an explicit user confirmation.
func (s *mcpAttachSession) FileTransferCancellationCheckpoint(ctx context.Context) error {
	if s.leaseOwner == "" {
		return nil
	}
	var result struct {
		Action string `json:"action"`
	}
	if err := s.call(ctx, "terminal_file_transfer_checkpoint", map[string]any{
		"session_id": s.reference,
		"owner":      s.leaseOwner,
	}, &result); err != nil {
		return err
	}
	if result.Action == "cancel" {
		return context.Canceled
	}
	return nil
}

// ReportFileTransferEvent forwards structured file-transfer state to the host
// Session event stream. It never writes terminal bytes.
func (s *mcpAttachSession) ReportFileTransferEvent(ctx context.Context, typ session.EventType, metadata map[string]any) error {
	if s.leaseOwner == "" || s.transferID == "" {
		return errors.New("file transfer event requires an active file-transfer lease")
	}
	if typ == session.EventFileTransferStarted {
		s.fileTransferPresentationMu.Lock()
		s.localFileTransferPresentation = true
		s.fileTransferPresentationMu.Unlock()
	}
	err := s.call(ctx, "terminal_report_file_transfer", map[string]any{
		"session_id":  s.reference,
		"owner":       s.leaseOwner,
		"transfer_id": s.transferID,
		"type":        string(typ),
		"actor":       "user",
		"metadata":    metadata,
	}, nil)
	if err != nil && typ == session.EventFileTransferStarted {
		s.fileTransferPresentationEnded()
	}
	return err
}

func (s *mcpAttachSession) setFileTransferPresentation(presentation *fileTransferPresentation) {
	s.fileTransferPresentationMu.Lock()
	s.presentation = presentation
	s.fileTransferPresentationMu.Unlock()
}

func (s *mcpAttachSession) fileTransferPresentationIsLocal() bool {
	s.fileTransferPresentationMu.RLock()
	defer s.fileTransferPresentationMu.RUnlock()
	return s.localFileTransferPresentation
}

func (s *mcpAttachSession) fileTransferPresentationEnded() {
	s.fileTransferPresentationMu.Lock()
	s.localFileTransferPresentation = false
	s.fileTransferPresentationMu.Unlock()
}

// Close records the client detachment, then releases only the MCP client
// connection. It deliberately omits terminal_close, preserving the shared
// Session after local detach.
func (s *mcpAttachSession) Close() error {
	var detachErr error
	if s.attached {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		detachErr = s.call(ctx, "terminal_session_detach", map[string]any{"session_id": s.reference}, nil)
		cancel()
		if detachErr == nil {
			s.attached = false
		}
	}
	return errors.Join(detachErr, s.client.Close())
}

// read decodes the lossless Base64 result emitted by the existing terminal
// tools into the core cursor representation used by the local output loop.
func (s *mcpAttachSession) read(ctx context.Context, toolName string, cursor *session.OutputCursor, maxBytes int) (session.OutputChunk, error) {
	arguments := map[string]any{"session_id": s.reference, "max_bytes": maxBytes, "encoding": "base64"}
	if cursor != nil {
		arguments["cursor"] = uint64(*cursor)
	}
	var result struct {
		Data    string `json:"data"`
		Next    uint64 `json:"next"`
		Dropped bool   `json:"dropped"`
	}
	if err := s.call(ctx, toolName, arguments, &result); err != nil {
		return session.OutputChunk{}, err
	}
	data, err := base64.StdEncoding.DecodeString(result.Data)
	if err != nil {
		return session.OutputChunk{}, fmt.Errorf("decode %s output: %w", toolName, err)
	}
	return session.OutputChunk{Data: data, Next: session.OutputCursor(result.Next), Dropped: result.Dropped}, nil
}

// readActivity decodes lossless Base64 event payloads returned by the dedicated
// Activity tools. It never calls terminal_read, preserving the separation
// between transport bytes and local Session metadata.
func (s *mcpAttachSession) readActivity(ctx context.Context, toolName string, cursor *session.ActivityCursor, maxEvents int) (session.ActivityChunk, error) {
	arguments := map[string]any{"session_id": s.reference, "max_events": maxEvents}
	if cursor != nil {
		arguments["cursor"] = uint64(*cursor)
	}
	var result struct {
		Events []struct {
			Timestamp string `json:"timestamp"`
			Actor     string `json:"actor"`
			Operation string `json:"operation"`
			Data      string `json:"data"`
			Encoding  string `json:"encoding"`
		} `json:"events"`
		Next    uint64 `json:"next"`
		Dropped bool   `json:"dropped"`
	}
	if err := s.call(ctx, toolName, arguments, &result); err != nil {
		return session.ActivityChunk{}, err
	}
	events := make([]session.SessionEvent, 0, len(result.Events))
	for _, encoded := range result.Events {
		if encoded.Encoding != "base64" {
			return session.ActivityChunk{}, fmt.Errorf("decode %s event: unsupported encoding %q", toolName, encoded.Encoding)
		}
		timestamp, err := time.Parse(time.RFC3339Nano, encoded.Timestamp)
		if err != nil {
			return session.ActivityChunk{}, fmt.Errorf("decode %s event timestamp: %w", toolName, err)
		}
		data, err := base64.StdEncoding.DecodeString(encoded.Data)
		if err != nil {
			return session.ActivityChunk{}, fmt.Errorf("decode %s event data: %w", toolName, err)
		}
		events = append(events, session.SessionEvent{Timestamp: timestamp, Actor: session.Actor(encoded.Actor), Operation: session.Operation(encoded.Operation), Data: data})
	}
	return session.ActivityChunk{Events: events, Next: session.ActivityCursor(result.Next), Dropped: result.Dropped}, nil
}

func (s *mcpAttachSession) readEvents(ctx context.Context, cursor *session.EventCursor, maxEvents int) (session.EventChunk, error) {
	arguments := map[string]any{"session_id": s.reference, "max_events": maxEvents}
	if cursor != nil {
		arguments["cursor"] = uint64(*cursor)
	}
	var result struct {
		Events  []session.Event `json:"events"`
		Next    uint64          `json:"next"`
		Dropped bool            `json:"dropped"`
	}
	if err := s.call(ctx, "terminal_session_events", arguments, &result); err != nil {
		return session.EventChunk{}, err
	}
	return session.EventChunk{Events: result.Events, Next: session.EventCursor(result.Next), Dropped: result.Dropped}, nil
}

// forwardAgentActivity waits independently from raw output and renders only
// Agent writes. Its context is cancelled during detach so an idle activity wait
// cannot retain the attach client after raw output forwarding has exited.
func forwardAgentActivity(ctx context.Context, attached attachSession, cursor session.ActivityCursor, writeOutput func([]byte) error) {
	for {
		chunk, err := attached.ReadActivity(ctx, cursor, 32)
		if err != nil {
			return
		}
		cursor = chunk.Next
		for _, event := range chunk.Events {
			block := renderAgentActivity(event)
			if len(block) == 0 {
				continue
			}
			if writeOutput(block) != nil {
				return
			}
		}
	}
}

// renderAgentActivity formats local-only AI activity without changing the
// original event. Large writes have a bounded, control-escaped preview; the
// activity stream retains the complete bytes. Pure line endings have no block.
func renderAgentActivity(event session.SessionEvent) []byte {
	if event.Actor != session.ActorAgent || event.Operation != session.OperationWrite || isLineEnding(event.Data) {
		return nil
	}
	payload := strings.TrimRight(string(event.Data), "\r\n")
	if payload == "" {
		return nil
	}
	payload, truncated := previewTerminalText(payload, 512, 4)
	if truncated {
		payload += fmt.Sprintf("\r\n[%d bytes; preview truncated; full data: terminal_read_activity]", len(event.Data))
	}
	return []byte(fmt.Sprintf("\r\n──────── AI ────────\r\n[%s] >> %s\r\n────────────────────\r\n", event.Timestamp.Format("15:04:05"), payload))
}

// isLineEnding reports whether data consists exclusively of CR and LF bytes.
func isLineEnding(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	for _, value := range data {
		if value != '\r' && value != '\n' {
			return false
		}
	}
	return true
}

// call invokes one existing MCP terminal tool and unmarshals its structured
// result. Tool errors stay distinct from MCP transport errors for clear CLI
// diagnostics when a Session disappears while attach is waiting.
func (s *mcpAttachSession) call(ctx context.Context, name string, arguments map[string]any, destination any) error {
	return callMCPTool(ctx, s.client, name, arguments, destination)
}

// connectMCPClient opens a short-lived or attached MCP HTTP client. endpoint
// must identify a Streamable HTTP handler; this function does not open a
// terminal Session or send terminal bytes.
func connectMCPClient(ctx context.Context, endpoint string) (*instanceMCPClient, bool, error) {
	token, err := loadHTTPClientToken()
	if owned, ok := ctx.Value(localHTTPTokenKey{}).(string); ok {
		token, err = owned, nil
	}
	if err != nil {
		return nil, false, err
	}
	scope, _ := ctx.Value(cliInstancesKey{}).(*cliInstances)
	if scope != nil {
		scope.mu.Lock()
		defer scope.mu.Unlock()
		if c := scope.clients[instanceConnectionKey(endpoint, token)]; c != nil {
			return c, c.temporary, nil
		}
	}
	transport, err := newTerminalHTTPTransport(endpoint, token)
	if err != nil {
		return nil, false, err
	}
	client := protocol.NewClient(&protocol.Implementation{Name: "channelterm-cli", Version: version}, nil)
	remote, err := client.Connect(ctx, &protocol.StreamableClientTransport{
		Endpoint:             transport.origin.String(),
		HTTPClient:           &http.Client{Transport: transport},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, false, fmt.Errorf("connect MCP endpoint %q: %w", endpoint, err)
	}
	wrapped, err := newInstanceMCPClient(ctx, remote, endpoint)
	if err != nil {
		_ = remote.Close()
		return nil, false, err
	}
	wrapped.temporary = transport.temporaryHost.Load()
	if scope != nil {
		wrapped.scoped = true
		scope.clients[instanceConnectionKey(endpoint, token)] = wrapped
	}
	return wrapped, wrapped.temporary, nil
}

// newTerminalHTTPTransport selects the credential audience for a trusted CLI
// invocation. Agent configuration and registration probes always use Bearer.
func newTerminalHTTPTransport(endpoint, token string) (*bearerTokenTransport, error) {
	transport, err := newBearerTokenTransport(endpoint, token)
	if err != nil {
		return nil, err
	}
	if config.IsManagementToken(token) {
		transport.scheme = operatorScheme
		escaped := transport.origin.EscapedPath()
		transport.origin.Path = operatorPath(transport.origin.Path)
		transport.origin.RawPath = operatorPath(escaped)
	}
	return transport, nil
}

type bearerTokenTransport struct {
	scheme        string
	token         string
	base          http.RoundTripper
	origin        *url.URL
	temporaryHost atomic.Bool
}

// newBearerTokenTransport binds one credential to the configured endpoint
// origin. Redirected requests cannot carry it across scheme, host, or port.
func newBearerTokenTransport(endpoint, token string) (*bearerTokenTransport, error) {
	origin, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("parse MCP endpoint %q: %w", endpoint, err)
	}
	if origin.Scheme == "" || origin.Host == "" {
		return nil, fmt.Errorf("MCP endpoint %q must include an HTTP scheme and host", endpoint)
	}
	if !strings.EqualFold(origin.Scheme, "http") && !strings.EqualFold(origin.Scheme, "https") {
		return nil, fmt.Errorf("MCP endpoint %q must use http or https", endpoint)
	}
	return &bearerTokenTransport{scheme: "Bearer", token: token, base: http.DefaultTransport, origin: origin}, nil
}

// RoundTrip adds authentication only after enforcing the origin boundary and
// records the Host lifetime signal from authenticated responses.
func (t *bearerTokenTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if !sameHTTPOrigin(t.origin, request.URL) {
		return nil, fmt.Errorf("refuse to send ChannelTerm bearer token from %s to redirected origin %s", httpOrigin(t.origin), httpOrigin(request.URL))
	}
	request = request.Clone(request.Context())
	if t.scheme == operatorScheme && (request.URL.EscapedPath() != t.origin.EscapedPath() || request.Response != nil) {
		return nil, errors.New("refuse to redirect management authentication")
	}
	request.Header.Set("Authorization", t.scheme+" "+t.token)
	response, err := t.base.RoundTrip(request)
	if err == nil && response.Header.Get(httpHostLifetimeHeader) == httpHostLifetimeAttachment {
		t.temporaryHost.Store(true)
	}
	return response, err
}

// sameHTTPOrigin compares normalized HTTP origins, treating omitted default
// ports as equivalent to their explicit forms.
func sameHTTPOrigin(first, second *url.URL) bool {
	return strings.EqualFold(first.Scheme, second.Scheme) &&
		strings.EqualFold(first.Hostname(), second.Hostname()) &&
		effectiveHTTPPort(first) == effectiveHTTPPort(second)
}

func effectiveHTTPPort(value *url.URL) string {
	if port := value.Port(); port != "" {
		return port
	}
	if strings.EqualFold(value.Scheme, "http") {
		return "80"
	}
	if strings.EqualFold(value.Scheme, "https") {
		return "443"
	}
	return ""
}

func httpOrigin(value *url.URL) string {
	return strings.ToLower(value.Scheme) + "://" + value.Host
}

// callMCPTool invokes one MCP tool and decodes its structured result. It keeps
// tool-level failures distinct from transport failures so both attach and list
// can report an unavailable host without hiding a server-side diagnostic.
func callMCPTool(ctx context.Context, client mcpToolClient, name string, arguments map[string]any, destination any) error {
	result, err := requestMCPTool(ctx, client, name, arguments)
	if err != nil || destination == nil {
		return err
	}
	return decodeMCPContent(name, result.StructuredContent, destination)
}

// A tool failure may contain a partial write receipt. A transport failure has
// no authenticated result and cannot confirm how many bytes reached the Host.
func requestMCPTool(ctx context.Context, client mcpToolClient, name string, arguments map[string]any) (*protocol.CallToolResult, error) {
	result, err := client.CallTool(ctx, &protocol.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		return nil, fmt.Errorf("call MCP tool %q: %w", name, err)
	}
	if result == nil {
		return nil, fmt.Errorf("MCP tool %q returned no response", name)
	}
	if result.IsError {
		return result, fmt.Errorf("MCP tool %q: %s", name, resultMessage(result))
	}
	return result, nil
}

func decodeMCPContent(name string, content, destination any) error {
	encoded, err := json.Marshal(content)
	if err != nil {
		return fmt.Errorf("encode MCP tool %q result: %w", name, err)
	}
	if err := json.Unmarshal(encoded, destination); err != nil {
		return fmt.Errorf("decode MCP tool %q result: %w", name, err)
	}
	return nil
}

// resultMessage extracts the server's concise tool diagnostic without exposing
// protocol implementation details in normal CLI failures.
func resultMessage(result *protocol.CallToolResult) string {
	for _, content := range result.Content {
		if text, ok := content.(*protocol.TextContent); ok {
			return text.Text
		}
	}
	return "remote tool failed"
}

// writeDetachStatus distinguishes a local client detach from a Session close.
func writeDetachStatus(output io.Writer, lastOutputEndedLine bool) error {
	if !lastOutputEndedLine {
		if err := writeAll(output, []byte("\r\n")); err != nil {
			return err
		}
	}
	return writeAll(output, []byte("Detached.\r\n"))
}

// FileTransferID returns the public correlation ID, never the owner capability.
func (s *mcpAttachSession) FileTransferID() string { return s.transferID }

// FileTransferClient returns public Host-bound initiator metadata, never the lease capability.
func (s *mcpAttachSession) FileTransferClient() session.ClientIdentity { return s.transferClient }
