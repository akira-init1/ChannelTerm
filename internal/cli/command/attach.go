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
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/gofrs/flock"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
	"github.com/akira-init1/ChannelTerm/internal/mcp"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

const defaultMCPEndpoint = "http://" + defaultMCPListen + defaultMCPPath

var (
	// ErrAttachSessionIDRequired is returned when attach receives no Session ID.
	ErrAttachSessionIDRequired = errors.New("session ID is required")
	// ErrAttachedSessionNotFound is returned when the MCP host does not manage
	// the requested Session.
	ErrAttachedSessionNotFound = errors.New("attached session not found")
)

// attachSession is the CLI-facing view of a shared or privately owned Session.
// Close releases the attachment. The owning Manager closes the Session.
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
	id         string
	listed     mcpListedSession
	sshPeerIP  string
	client     *protocol.ClientSession
	leaseOwner string
	transferID string
	attached   bool
	host       mcpHostInfo
	management *hostView
	// fileTransferPresentationMu protects the transfer goroutine's local-owner
	// state from the concurrent structured-event observer.
	fileTransferPresentationMu    sync.RWMutex
	localFileTransferPresentation bool
	presentation                  *fileTransferPresentation
}

func (s *mcpAttachSession) usesTemporaryHost() bool { return s.host.temporary }

// newMCPAttachSession connects to an MCP HTTP host and verifies that id is
// currently registered there. endpoint must be the complete Streamable HTTP
// MCP endpoint, such as http://127.0.0.1:37099/mcp.
func newMCPAttachSession(ctx context.Context, endpoint, id string) (attachSession, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrAttachSessionIDRequired
	}
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return nil, errors.New("MCP endpoint is required")
	}
	remote, host, err := connectMCPClient(ctx, endpoint)
	if err != nil {
		return nil, fmt.Errorf("connect MCP endpoint %q: %w", endpoint, err)
	}
	attached := &mcpAttachSession{client: remote, host: host}
	return attached.attach(ctx, id)
}

// attach takes ownership of an initialized MCP client, closing it on failure.
// Shared SSH initializes the client before requesting a remote login.
func (s *mcpAttachSession) attach(ctx context.Context, id string) (_ attachSession, err error) {
	defer func() {
		if err != nil {
			_ = s.client.Close()
		}
	}()
	s.id = id
	if err := s.verify(ctx); err != nil {
		return nil, err
	}
	if err := s.call(ctx, "terminal_session_attach", map[string]any{"session_id": id, "actor": "user"}, nil); err != nil {
		return nil, err
	}
	s.attached = true
	return s, nil
}

// registerTerminal binds the interactive window to the Host that answered MCP.
// Temporary and unmanaged servers don't advertise a local Host instance.
func (s *mcpAttachSession) registerTerminal(ctx context.Context, endpoint string) (net.Conn, error) {
	if s.host.instance == "" {
		return nil, nil
	}
	host, err := localSSHHostEndpoint(endpoint)
	if err != nil {
		return nil, errors.New("use the managed Host's loopback HTTP address and MCP path")
	}
	req := sshSetupMessage{
		Kind: "host-terminal", MCPPath: host.EscapedPath(),
		SessionID: s.listed.ID, ExpectedInstance: s.host.instance,
	}
	reply, conn, err := openHostRequest(ctx, host.Host, req)
	if err != nil {
		// Older managed Hosts support host-info but not host-terminal. Only
		// a verified snapshot of the same instance can establish that case.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		view, checkErr := inspectHost(ctx, endpoint)
		if checkErr == nil && s.legacyTerminalHost(view) {
			return nil, nil
		}
		return nil, err
	}
	if reply.View == nil || reply.View.Record.Instance != s.host.instance || reply.View.Runtime == nil ||
		reply.View.Runtime.Usage[s.listed.ID].Terminals < 1 {
		_ = conn.Close()
		return nil, errors.New("Host changed or did not confirm the terminal")
	}
	s.management = reply.View
	return conn, nil
}

// Hosts predating terminal registration may still report Host-level timers.
// Tracking Hosts always include usage, even when the map is empty.
func (s *mcpAttachSession) legacyTerminalHost(view hostView) bool {
	if view.Record.Instance != s.host.instance || (view.Runtime != nil && view.Runtime.Usage != nil) {
		return false
	}
	item, ok := view.match(s.listed.ID)
	return ok && item.ID == s.listed.ID
}

// runAttach is the unified user terminal entry point. A Session ID or short
// Session reference attaches to an existing host session, while a native
// serial target such as COM8 creates or reuses one shared host session first.
func runAttach(ctx context.Context, args []string, input io.Reader, output io.Writer, newAttach attachSessionFactory) error {
	return runAttachWithInterrupts(ctx, args, input, output, newAttach, nil)
}

// runAttachWithInterrupts uses optional process-level Console interruptions as
// another input source for the one attach input dispatcher.
func runAttachWithInterrupts(ctx context.Context, args []string, input io.Reader, output io.Writer, newAttach attachSessionFactory, interrupts <-chan os.Signal) error {
	if len(args) > 0 && classifyAttachDestination(args[0]) == attachSerialDestination {
		return runSerialTarget(ctx, args[0], args[1:], input, output, nil, newAttach, interrupts)
	}
	return runAttachSessionWithInterrupts(ctx, args, input, output, newAttach, interrupts)
}

// runAttachSession creates a client-specific cursor and bridges local terminal
// I/O to an already-open Session. Cancellation detaches only this CLI client;
// it does not call terminal_close or otherwise change the Manager-owned lifecycle.
func runAttachSession(ctx context.Context, args []string, input io.Reader, output io.Writer, newAttach attachSessionFactory) (err error) {
	return runAttachSessionWithInterrupts(ctx, args, input, output, newAttach, nil)
}

func runAttachSessionWithInterrupts(ctx context.Context, args []string, input io.Reader, output io.Writer, newAttach attachSessionFactory, interrupts <-chan os.Signal) error {
	return runAttachSessionWithInputEnd(ctx, args, input, output, newAttach, interrupts, nil, "", "")
}

// runAttachSessionWithInputEnd lets a foreground Host owner close its lifetime
// when local input ends. Ordinary attachments pass nil and retain their existing
// behavior. Owner shutdown cancels the remote write worker; input EOF does not
// drain queued input before the Host and its Sessions are closed.
func runAttachSessionWithInputEnd(ctx context.Context, args []string, input io.Reader, output io.Writer, newAttach attachSessionFactory, interrupts <-chan os.Signal, onInputEnd func(), profilePath, profileName string) (err error) {
	flags := flag.NewFlagSet("attach", flag.ContinueOnError)
	flags.SetOutput(output)
	endpoint := hostEndpointFlag(flags, "MCP Streamable HTTP endpoint")
	highlightEnabled := flags.Bool("highlight", true, "apply semantic colors to plain terminal text")
	help := flags.Bool("help", false, "show help and exit")
	shortHelp := flags.Bool("h", false, "show help and exit")
	flags.Usage = func() {
		writeAttachTargetUsage(output)
		fmt.Fprintln(output, "Ctrl+] opens the local menu. Use e for text encoding, n to rename, s to review and save, and Esc to return.")
		fmt.Fprintln(output, "For serial connections, use b to choose a preset or custom baud rate. On a managed Host, k toggles Keep and x reviews a shared close.")
		fmt.Fprintln(output, "Press y to apply a shared baud change or overwrite a profile. Esc cancels.")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "For compatibility, flags may also precede an existing SESSION reference.")
		flags.PrintDefaults()
	}
	// Keep flag-first scripts and the documented SESSION-first form equivalent.
	var sessionID string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sessionID, args = args[0], args[1:]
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
	remaining := flags.Args()
	if sessionID == "" && len(remaining) > 0 {
		sessionID, remaining = remaining[0], remaining[1:]
	}
	if sessionID == "" {
		return ErrAttachSessionIDRequired
	}
	if len(remaining) > 0 {
		return fmt.Errorf("unexpected attach argument %q", remaining[0])
	}
	if newAttach == nil {
		return errors.New("attach session factory must not be nil")
	}

	attached, err := newAttach(ctx, *endpoint, sessionID)
	if err != nil {
		return err
	}
	// Keep the registration until the final detach event and any confirmed
	// close have completed. EOF may immediately reclaim the Session.
	var terminalConn net.Conn
	defer func() {
		if terminalConn != nil {
			_ = terminalConn.Close()
		}
	}()
	var menu *terminalMenu
	terminalOutput := output
	defer func() {
		if closeErr := attached.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("detach session %q: %w", sessionID, closeErr)
		}
		// Cancel the local read loops before closing the shared channel.
		if menu != nil && menu.closeRequested.Load() {
			opCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer stop()
			if closeErr := changeSession(opCtx, *menu.info.management, menu.info.id, "close"); closeErr != nil {
				err = errors.Join(err, closeErr)
			} else {
				fmt.Fprintln(terminalOutput, "Closed "+menu.info.reference)
			}
		}
	}()
	// Only interactive attachments hold a terminal registration. File clients
	// use the same MCP client type, but their work is protected by leases.
	if client, ok := attached.(*mcpAttachSession); ok {
		terminalConn, err = client.registerTerminal(ctx, *endpoint)
		if err != nil {
			return fmt.Errorf("register terminal for session %q: %w; check mcp status and retry", sessionID, err)
		}
	}
	if err := writeTemporaryHostNotice(output, attached); err != nil {
		return err
	}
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

	output, stopDisplay, err := startConnectionDisplay(ctx, output, func() connectionInfo {
		if source, ok := attached.(interface {
			connectionInfo(context.Context, string) connectionInfo
		}); ok {
			info := source.connectionInfo(ctx, *endpoint)
			info.configPath = profilePath
			return info.withEncoding(profileName)
		}
		return connectionInfo{}
	})
	if err != nil {
		return fmt.Errorf("show connection: %w", err)
	}
	defer func() {
		if displayErr := stopDisplay(); displayErr != nil {
			err = errors.Join(err, displayErr)
		}
	}()
	renderer := resolveHighlightRenderer(*highlightEnabled, output)
	attachCtx, cancel := context.WithCancel(ctx)
	var activityWait sync.WaitGroup
	var eventWait sync.WaitGroup
	var ownerInputDone chan struct{}
	stopObservers := func() {
		cancel()
		if ownerInputDone != nil {
			<-ownerInputDone
		}
		activityWait.Wait()
		eventWait.Wait()
	}
	defer stopObservers()
	var outputMu sync.Mutex
	lineState := newPresentationLineState()
	stream := newTerminalOutput(output, renderer, lineState, time.Now)
	menu = newTerminalMenu(output, &outputMu, stream)
	writeLocalOutput := func(data []byte) error {
		outputMu.Lock()
		defer outputMu.Unlock()
		if err := stream.Flush(); err != nil {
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
		if err := stream.Flush(); err != nil {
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
		return stream.Write(data)
	}
	flushTerminalOutput := func() error {
		outputMu.Lock()
		defer outputMu.Unlock()
		return stream.Finish()
	}
	togglePromptTimestamps := func() error {
		outputMu.Lock()
		defer outputMu.Unlock()
		enabled, err := stream.Toggle()
		if err != nil {
			return err
		}
		return writeAll(output, promptTimestampStatusText(enabled))
	}
	presentation := newFileTransferPresentation()
	stopFlush := startPresentationFlush(attachCtx, &outputMu, stream, cancel)
	defer func() {
		if flushErr := stopFlush(); err == nil && flushErr != nil {
			err = flushErr
		}
	}()
	if owner, ok := attached.(localFileTransferPresentation); ok {
		owner.setFileTransferPresentation(presentation)
	}
	ownerInputDone = make(chan struct{})
	go func() {
		defer close(ownerInputDone)
		if onInputEnd != nil {
			forwardSSHOwnerInput(attachCtx, input, attached, writeLocalOutput, writeLocalStatus, togglePromptTimestamps, cancel, interrupts, onInputEnd, menu)
			return
		}
		// EOF has no quit key to cancel the output waits. Let the dispatcher
		// finish any transfer cancellation before releasing the attachment.
		defer cancel()
		forwardAttachInputWithPresentation(attachCtx, input, attached, writeLocalOutput, writeLocalStatus, togglePromptTimestamps, cancel, interrupts, menu)
	}()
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

	// A private shell has no Agent activity or prior attachment. Read from
	// cursor zero even if it already exited while the display was starting.
	_, privateSSH := attached.(privateSSHAttachment)
	var chunk session.OutputChunk
	if !privateSSH {
		activity, err := attached.ReadRecentActivity(attachCtx, 1)
		if err != nil && !errors.Is(err, context.Canceled) {
			return fmt.Errorf("read attached session activity: %w", err)
		}
		activityWait.Add(1)
		go func() {
			defer activityWait.Done()
			forwardAgentActivity(attachCtx, attached, activity.Next, writeLocalOutput)
		}()

		chunk, err = attached.ReadRecent(attachCtx, session.DefaultAIReadLimit)
		if err != nil && !errors.Is(err, context.Canceled) {
			return fmt.Errorf("read attached session output: %w", err)
		}
	}
	cursor := chunk.Next
	lastOutputEndedLine := true
	if len(chunk.Data) > 0 {
		refreshFileTransferPresentation(events, presentation)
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
			detached := errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
			if privateSSH {
				// A transport timeout is not a local detach. The shell pipe
				// reports plain EOF only after a successful remote wait.
				detached = detached && attachCtx.Err() != nil
			} else if !detached {
				return fmt.Errorf("read attached session output: %w", err)
			}
			var readErr error
			if !detached && err != io.EOF {
				readErr = fmt.Errorf("read attached session output: %w", err)
			}
			// No local writer may race the final decoder/highlighter drain.
			// Preserve remote failures even if displaying the tail also fails.
			stopObservers()
			if flushErr := stopFlush(); flushErr != nil {
				return errors.Join(readErr, flushErr)
			}
			if flushErr := flushTerminalOutput(); flushErr != nil {
				return errors.Join(readErr, fmt.Errorf("flush attached session output: %w", flushErr))
			}
			if detached {
				if err := writeDetachStatus(output, lastOutputEndedLine); err != nil {
					return fmt.Errorf("write detach status: %w", err)
				}
			}
			return readErr
		}
		cursor = chunk.Next
		if len(chunk.Data) == 0 {
			continue
		}
		refreshFileTransferPresentation(events, presentation)
		rendered, err := writeAttachedTerminalOutputAt(presentation, writeTerminalOutput, chunk.Next, chunk.Data)
		if err != nil {
			return fmt.Errorf("write attached session output: %w", err)
		}
		if rendered {
			lastOutputEndedLine = chunk.Data[len(chunk.Data)-1] == '\n'
		}
	}
}

// runSerialTarget is shared by serial PORT|NAME and the legacy attach PORT spelling.
// Only the private path owns the device in this CLI process.
func runSerialTarget(ctx context.Context, target string, args []string, input io.Reader, output io.Writer, newSession serialSessionFactory, newAttach attachSessionFactory, interrupts <-chan os.Signal) error {
	flags := flag.NewFlagSet("serial", flag.ContinueOnError)
	flags.SetOutput(output)
	endpoint := hostEndpointFlag(flags, "Session Host endpoint")
	private := flags.Bool("private", false, "open a private local connection without Session Host or MCP")
	flags.BoolVar(private, "no-mcp", false, "alias for --private")
	highlightEnabled := flags.Bool("highlight", true, "apply semantic colors to plain terminal text")
	help := flags.Bool("help", false, "show help and exit")
	shortHelp := flags.Bool("h", false, "show help and exit")
	defineAttachSerialFlags(flags)
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm serial PORT|NAME [--private] [options]")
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
		return fmt.Errorf("unexpected serial argument %q", flags.Arg(0))
	}
	var serialArgs []string
	native := isNativeSerialTarget(target)
	if !native {
		target = strings.TrimSpace(target)
		if target == "" {
			return errors.New("serial requires a port or profile name")
		}
		prefix, num, _ := strings.Cut(strings.ToUpper(target), "-")
		if _, err := strconv.ParseUint(num, 10, 64); err == nil && (prefix == "SER" || prefix == "SSH") {
			return fmt.Errorf("use channelterm attach %s to join an existing Session", target)
		}
		if flagWasProvided(flags, "profile") {
			return errors.New("a named serial target cannot be combined with --profile")
		}
		serialArgs = append(serialArgs, "--profile="+target)
	}
	if flagWasProvided(flags, "save") && strings.TrimSpace(flags.Lookup("save").Value.String()) == "" {
		return errors.New("serial profile name for --save must not be empty")
	}
	flags.Visit(func(option *flag.Flag) {
		switch option.Name {
		case "private", "no-mcp", "endpoint", "highlight", "help", "h":
		default:
			serialArgs = append(serialArgs, "--"+option.Name+"="+option.Value.String())
		}
	})
	if *private {
		if interrupts != nil {
			var cancel context.CancelFunc
			ctx, cancel = cancelOnInterrupt(ctx, interrupts)
			defer cancel()
		}
		serialArgs = append(serialArgs, fmt.Sprintf("--highlight=%t", *highlightEnabled))
		if !native {
			return runSerial(ctx, serialArgs, input, output, newSession)
		}
		return runApplicationConnect(ctx, append([]string{target}, serialArgs...), input, output, newSession)
	}
	opened, reused, err := openSharedSerialTarget(ctx, strings.TrimSpace(*endpoint), target, serialArgs)
	if err != nil {
		return err
	}
	state := "created"
	if reused {
		state = "reused"
	}
	if _, err := fmt.Fprintf(output, "Shared Session %s: %s (%s)\r\n", state, opened.Reference, opened.ID); err != nil {
		return err
	}
	profile := flags.Lookup("profile").Value.String()
	if !native {
		profile = target
	}
	return runAttachSessionWithInputEnd(ctx, []string{"--endpoint", *endpoint, fmt.Sprintf("--highlight=%t", *highlightEnabled), opened.ID}, input, output, newAttach, interrupts, nil, flags.Lookup("config").Value.String(), profile)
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
	flags.String("flow-control", string(serialtransport.FlowControlNone), "serial flow control: none, software, or hardware")
	flags.Bool("wake", false, "send one carriage return after creating a session")
	flags.String("label", "", "display label for a new connection")
	flags.String("save", "", "save resolved settings as a named serial profile")
}

// writeAttachTargetUsage describes the target-first form without exposing the
// internal MCP protocol as a separate action users must learn.
func writeAttachTargetUsage(output io.Writer) {
	fmt.Fprintln(output, "Usage: channelterm attach SESSION [options]")
	fmt.Fprintln(output, "Join an existing shared serial or SSH Session by reference (SER-1, SSH-1) or full session_id.")
	fmt.Fprintln(output, "Use channelterm list --kind session to see available Sessions, or channelterm serial PORT to open a port.")
	fmt.Fprintln(output, "Ctrl+C is sent to the remote session. Use Ctrl+] q to leave this CLI window; Ctrl+] f opens file transfer; Ctrl+] t toggles local prompt timestamps.")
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
func openSharedSerialTarget(ctx context.Context, endpoint, target string, serialArgs []string) (opened mcpListedSession, reused bool, err error) {
	if !isLocalMCPEndpoint(endpoint) {
		return mcpListedSession{}, false, errors.New("opening a serial target requires a local Session Host endpoint")
	}
	if local, err := localSSHHostEndpoint(endpoint); err == nil {
		endpoint = local.String()
	}
	// A named target belongs to the Host's configuration. Never override
	// its port with the local machine's mapping.
	var port string
	if isNativeSerialTarget(target) {
		application, err := app.New(app.Dependencies{Manager: session.NewManager()})
		if err != nil {
			return mcpListedSession{}, false, err
		}
		port, err = application.ResolveSerialTarget(ctx, target)
		if err != nil {
			return mcpListedSession{}, false, err
		}
	}
	if err := ensurePersistentHost(ctx, endpoint); err != nil {
		return mcpListedSession{}, false, err
	}
	if endpoint == configuredHostEndpoint() {
		u, err := localSSHHostEndpoint(endpoint)
		if err != nil {
			return mcpListedSession{}, false, err
		}
		if _, err := localHostRequest(ctx, u.Host, sshSetupMessage{Kind: "probe"}); err != nil {
			return mcpListedSession{}, false, err
		}
	}
	client, _, err := connectMCPClient(ctx, endpoint)
	if err != nil {
		return mcpListedSession{}, false, fmt.Errorf("connect Session Host %q: %w", endpoint, err)
	}
	defer func() { _ = client.Close() }()
	var listed struct {
		Sessions []mcpListedSession `json:"sessions"`
	}
	if err := callMCPTool(ctx, client, "terminal_list_sessions", map[string]any{}, &listed); err != nil {
		return mcpListedSession{}, false, err
	}
	if port != "" && !attachOptionIsProvided(serialArgs, "save") {
		for _, candidate := range listed.Sessions {
			if candidate.Transport == "serial" && serialtransport.SamePortName(candidate.Endpoint, port) && candidate.State == "open" {
				return candidate, true, nil
			}
		}
	}
	arguments, err := attachSerialOpenArguments(serialArgs, port)
	if err != nil {
		return mcpListedSession{}, false, err
	}
	var openedResponse struct {
		ID        string `json:"session_id"`
		Reference string `json:"session_ref"`
		Reused    bool   `json:"reused"`
	}
	params := &protocol.CallToolParams{
		Name: "terminal_open_serial", Arguments: arguments,
		Meta: protocol.Meta{mcp.TerminalHandoffMeta: true},
	}
	if err := callMCPToolWithParams(ctx, client, params, &openedResponse); err != nil {
		if port == "" {
			return mcpListedSession{}, false, fmt.Errorf("check the selected Host's serial profile with channelterm list --kind profile: %w", err)
		}
		return mcpListedSession{}, false, err
	}
	return mcpListedSession{ID: openedResponse.ID, Reference: openedResponse.Reference, Transport: "serial", Endpoint: port, State: "open"}, openedResponse.Reused, nil
}

// attachSerialOpenArguments translates explicitly supplied attach options to
// the MCP terminal_open_serial schema. Named targets leave port resolution to the Host.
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
	arguments := map[string]any{}
	if port != "" {
		arguments["port"] = port
	}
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

// ensurePersistentHost serializes default Host startup across CLI processes.
// Custom endpoints must already be running. A busy port never selects another.
func ensurePersistentHost(ctx context.Context, endpoint string) error {
	if endpoint != configuredHostEndpoint() {
		return nil
	}
	return startLocalHost(ctx, endpoint, "cli")
}

// startLocalHost serializes launches across processes. An occupied address
// never causes a fallback to a different port or another process.
func startLocalHost(ctx context.Context, endpoint, source string) error {
	u, err := localSSHHostEndpoint(endpoint)
	if err != nil {
		return err
	}
	cfgPath, err := config.DefaultPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(filepath.Dir(cfgPath), "host-start.lock"))
	wait, cancel := context.WithTimeout(ctx, hostStartupTimeout)
	defer cancel()
	ok, err := lock.TryLockContext(wait, 50*time.Millisecond)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("timed out waiting for Host startup")
	}
	defer lock.Close()
	listening := func() bool {
		conn, err := net.DialTimeout("tcp", u.Host, 150*time.Millisecond)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	}
	if listening() {
		return nil
	}
	if err := wait.Err(); err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	command := exec.Command(executable, "mcp", "--transport", "http", "--listen", u.Host, "--path", u.EscapedPath())
	command.Env = append(os.Environ(), internalTemporaryHostEnvVar+"=0", hostSourceEnv+"="+source)
	detachHostProcess(command)
	if err := command.Start(); err != nil {
		return fmt.Errorf("start shared Host: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-wait.Done():
			return fmt.Errorf("shared Host readiness: %w", wait.Err())
		case err := <-exited:
			if listening() {
				return nil
			}
			return fmt.Errorf("shared Host exited before listening: %v", err)
		case <-ticker.C:
			if listening() {
				return nil
			}
		}
	}
}

// verify rejects a misspelled or already-closed Session before changing local
// console mode. The lookup runs in the MCP host, where the Manager owns the
// authoritative Session map.
func (s *mcpAttachSession) verify(ctx context.Context) error {
	var listed struct {
		Sessions []mcpListedSession `json:"sessions"`
	}
	if err := s.call(ctx, "terminal_list_sessions", map[string]any{}, &listed); err != nil {
		return err
	}
	for _, candidate := range listed.Sessions {
		if candidate.ID == s.id || candidate.Reference == s.id {
			s.listed = candidate
			return nil
		}
	}
	return fmt.Errorf("%w: %q", ErrAttachedSessionNotFound, s.id)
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
	var result struct {
		BytesWritten int `json:"bytes_written"`
	}
	toolName := "terminal_write"
	arguments := map[string]any{
		"session_id": s.id,
		"data":       base64.StdEncoding.EncodeToString(request.Data),
		"encoding":   "base64",
		"actor":      request.Actor,
	}
	if s.leaseOwner != "" {
		toolName = "terminal_write_leased"
		arguments["owner"] = s.leaseOwner
	}
	if err := s.call(ctx, toolName, arguments, &result); err != nil {
		return 0, err
	}
	return result.BytesWritten, nil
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
		TransferID string `json:"transfer_id"`
	}
	if err := s.call(ctx, "terminal_acquire_lease", map[string]any{
		"session_id": s.id,
		"owner":      owner,
		"type":       "file-transfer",
	}, &result); err != nil {
		return err
	}
	if strings.TrimSpace(result.TransferID) == "" {
		_ = s.call(ctx, "terminal_release_lease", map[string]any{"session_id": s.id, "owner": owner}, nil)
		return errors.New("file transfer lease did not return transfer_id")
	}
	s.leaseOwner = owner
	s.transferID = strings.TrimSpace(result.TransferID)
	return nil
}

// RenewFileTransferLease extends this attachment's Host-side lease before its
// TTL elapses. A missing local owner means no transfer is active to renew.
func (s *mcpAttachSession) RenewFileTransferLease(ctx context.Context) error {
	if s.leaseOwner == "" {
		return errors.New("file transfer lease is not acquired")
	}
	return s.call(ctx, "terminal_renew_lease", map[string]any{
		"session_id": s.id,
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
		"session_id": s.id,
		"owner":      s.leaseOwner,
	}, nil); err != nil {
		return err
	}
	s.leaseOwner = ""
	s.transferID = ""
	return nil
}

// AbortFileTransferRecovery closes the Host-owned Session when bounded cleanup
// cannot restore a usable protocol state. Ordinary attachment Close still only
// detaches and never invokes terminal_close.
func (s *mcpAttachSession) AbortFileTransferRecovery(ctx context.Context) error {
	var result struct {
		Closed bool `json:"closed"`
	}
	if err := s.call(ctx, "terminal_close", map[string]any{"session_id": s.id}, &result); err != nil {
		return err
	}
	if !result.Closed {
		return errors.New("file-transfer recovery abort did not close the Session")
	}
	s.attached = false
	return nil
}

// BeginFileTransferCancel asks the Host whether another client currently owns
// a file-transfer lease and, if so, opens one cancellation confirmation.
func (s *mcpAttachSession) BeginFileTransferCancel(ctx context.Context) (string, bool, error) {
	var result struct {
		Active    bool   `json:"active"`
		RequestID string `json:"request_id"`
	}
	if err := s.call(ctx, "terminal_begin_file_transfer_cancel", map[string]any{"session_id": s.id}, &result); err != nil {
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
		"session_id": s.id,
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
		"session_id": s.id,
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
		presentation := s.presentation
		s.fileTransferPresentationMu.Unlock()
		if presentation != nil {
			presentation.handle(session.Event{Type: typ}, true, nil)
		}
	}
	err := s.call(ctx, "terminal_report_file_transfer", map[string]any{
		"session_id":  s.id,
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
// connection. The Host applies its own idle policy when the local
// terminal registration ends.
func (s *mcpAttachSession) Close() error {
	var detachErr error
	if s.attached {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		detachErr = s.call(ctx, "terminal_session_detach", map[string]any{"session_id": s.id, "actor": "user"}, nil)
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
	arguments := map[string]any{"session_id": s.id, "max_bytes": maxBytes, "encoding": "base64"}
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
	arguments := map[string]any{"session_id": s.id, "max_events": maxEvents}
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
	arguments := map[string]any{"session_id": s.id, "max_events": maxEvents}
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

// mcpHostInfo records the lifetime and local instance advertised during MCP setup.
type mcpHostInfo struct {
	temporary bool
	instance  string
}

// connectMCPClient opens a short-lived or attached MCP HTTP client. endpoint
// must identify a Streamable HTTP handler; this function does not open a
// terminal Session or send terminal bytes.
func connectMCPClient(ctx context.Context, endpoint string) (*protocol.ClientSession, mcpHostInfo, error) {
	token, err := loadHTTPAuthToken()
	if err != nil {
		return nil, mcpHostInfo{}, err
	}
	return connectMCPClientWithToken(ctx, endpoint, token)
}

func connectMCPClientWithToken(ctx context.Context, endpoint, token string) (*protocol.ClientSession, mcpHostInfo, error) {
	return connectPinnedMCP(ctx, endpoint, token, "")
}

func connectPinnedMCP(ctx context.Context, endpoint, token, instance string) (*protocol.ClientSession, mcpHostInfo, error) {
	transport, err := newBearerTokenTransport(endpoint, token)
	if err != nil {
		return nil, mcpHostInfo{}, err
	}
	transport.instance = instance
	client := protocol.NewClient(&protocol.Implementation{Name: "channelterm-cli", Version: version}, nil)
	remote, err := client.Connect(ctx, &protocol.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           &http.Client{Transport: transport},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, mcpHostInfo{}, fmt.Errorf("connect MCP endpoint %q: %w", mcpEndpointForError(endpoint), transport.connectError(err))
	}
	host := mcpHostInfo{temporary: transport.temporaryHost.Load()}
	if observed := transport.observedInstance.Load(); observed != nil {
		host.instance = *observed
	}
	return remote, host, nil
}

// Query parameters in a user-supplied MCP URL can contain credentials.
func mcpEndpointForError(endpoint string) string {
	address, _, _ := strings.Cut(endpoint, "?")
	return address
}

type bearerTokenTransport struct {
	instance         string
	observedInstance atomic.Pointer[string]
	token            string
	base             http.RoundTripper
	origin           *url.URL
	temporaryHost    atomic.Bool
	unauthorized     atomic.Bool
}

// connectError is used only when this client's initial connection fails.
// The SDK can discard HTTP status codes and plain-text error bodies. Use the
// observed 401 status and a local hint rather than quoting a peer's response.
func (t *bearerTokenTransport) connectError(err error) error {
	if t.unauthorized.Load() && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return errors.New("HTTP 401 Unauthorized: check the MCP endpoint and Bearer token (CHANNELTERM_HTTP_AUTH_TOKEN or http-auth-token)")
	}
	return err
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
	return &bearerTokenTransport{token: token, base: http.DefaultTransport, origin: origin}, nil
}

// RoundTrip adds authentication only after enforcing the origin boundary and
// records the Host lifetime signal and HTTP 401 responses to MCP requests.
func (t *bearerTokenTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if !sameHTTPOrigin(t.origin, request.URL) {
		return nil, fmt.Errorf("refuse to send ChannelTerm bearer token from %s to redirected origin %s", httpOrigin(t.origin), httpOrigin(request.URL))
	}
	request = request.Clone(request.Context())
	pinLocalhost(request.URL)
	request.Header.Set("Authorization", "Bearer "+t.token)
	if t.instance != "" {
		request.Header.Set(instanceHeader, t.instance)
	}
	response, err := t.base.RoundTrip(request)
	if err == nil && t.instance != "" && response.StatusCode != http.StatusUnauthorized && response.Header.Get(instanceHeader) != t.instance {
		response.Body.Close()
		// A successful reply without a pin is the legacy Host behavior.
		// Never interpret a replacement, a wrong route or a 401 as an upgrade.
		if response.Header.Get(instanceHeader) == "" && response.StatusCode >= 200 && response.StatusCode < 300 {
			return nil, incompatibleHostError{}
		}
		return nil, errors.New("Host changed or could not be verified. Check mcp status and the endpoint")
	}
	if err == nil && request.Method == http.MethodPost && response.StatusCode == http.StatusUnauthorized {
		t.unauthorized.Store(true)
	}
	if err == nil && response.Header.Get(httpHostLifetimeHeader) == httpHostLifetimeAttachment {
		t.temporaryHost.Store(true)
	}
	if err == nil && t.observedInstance.Load() == nil {
		if id := response.Header.Get(instanceHeader); id != "" {
			t.observedInstance.CompareAndSwap(nil, &id)
		}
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
func callMCPTool(ctx context.Context, client *protocol.ClientSession, name string, arguments map[string]any, destination any) error {
	return callMCPToolWithParams(ctx, client, &protocol.CallToolParams{Name: name, Arguments: arguments}, destination)
}

func callMCPToolWithParams(ctx context.Context, client *protocol.ClientSession, params *protocol.CallToolParams, destination any) error {
	name := params.Name
	result, err := client.CallTool(ctx, params)
	if err != nil {
		return fmt.Errorf("call MCP tool %q: %w", name, err)
	}
	if result.IsError {
		return fmt.Errorf("MCP tool %q: %s", name, resultMessage(result))
	}
	if destination == nil {
		return nil
	}
	encoded, err := json.Marshal(result.StructuredContent)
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
