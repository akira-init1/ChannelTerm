package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/connectionpolicy"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
	"golang.org/x/term"
)

// runSSH handles inventory and key management before parsing login options.
func runSSH(ctx context.Context, args []string, input io.Reader, output io.Writer, interrupts <-chan os.Signal) (err error) {
	if len(args) == 0 || args[0] == "list" {
		if len(args) > 1 {
			if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
				_, err := fmt.Fprintln(output, "Usage: channelterm ssh [list]\nShow shared SSH Sessions and saved key bindings without logging in.")
				return err
			}
			return fmt.Errorf("unexpected ssh list argument %q", args[1])
		}
		if interrupts != nil {
			var stop context.CancelFunc
			ctx, stop = cancelOnInterrupt(ctx, interrupts)
			defer stop()
		}
		return runSSHOverview(ctx, output, overviewSources())
	}
	if args[0] == "key" {
		return runSSHKeyBinding(args[1:], output)
	}
	flags := flag.NewFlagSet("ssh", flag.ContinueOnError)
	flags.SetOutput(output)
	port := flags.Int("port", 22, "SSH server port")
	flags.IntVar(port, "p", 22, "alias for --port")
	var identities identityFlags
	flags.Var(&identities, "identity", "private key; repeat to try in order (default: bound identity or ChannelTerm_ed25519)")
	flags.Var(&identities, "i", "alias for --identity; repeatable")
	hosts := flags.String("known-hosts", "", "trusted host keys (default ssh/known_hosts in the ChannelTerm configuration directory)")
	terminalType := flags.String("term", "xterm-256color", "remote PTY terminal type")
	columns := flags.Int("cols", 0, "initial PTY columns (default local terminal size, or 80)")
	rows := flags.Int("rows", 0, "initial PTY rows (default local content height, or 24)")
	timeout := flags.Duration("timeout", 10*time.Second, "network setup timeout, excluding time spent answering prompts")
	keepAlive := flags.Duration("keepalive-interval", 0, "SSH liveness probe interval after setup (0 disables)")
	keepAliveCount := flags.Int("keepalive-count", 3, "maximum response wait in keepalive intervals")
	writeTimeout := flags.Duration("write-timeout", 0, "maximum shell write/resize duration before closing SSH (0 disables)")
	listen := flags.String("listen", defaultMCPListen, "local sharing address; must use a loopback IP")
	hostEndpoint := hostEndpointFlag(flags, "shared local Host: bare uses the configured default; supply a port to join an existing Host")
	private := flags.Bool("private", false, "open SSH in this window only, without a Host or MCP")
	label := flags.String("label", "", "display-only Session label")
	highlight := flags.Bool("highlight", true, "apply semantic colors to plain terminal text")
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm ssh USER@HOST [options]")
		fmt.Fprintln(output, "       channelterm ssh ALIAS [options]  (save with Ctrl+] n then s)")
		fmt.Fprintln(output, "       channelterm ssh [list]")
		fmt.Fprintln(output, "ssh and ssh list show shared Sessions, saved bindings and next login keys without logging in.")
		fmt.Fprintln(output, "Open or reuse a shared SSH shell. New logins support key or password authentication.")
		fmt.Fprintln(output, "To join from another terminal, copy the attach command printed after connecting.")
		fmt.Fprintln(output, "By default SSH joins the persistent local Host. Ctrl+] q detaches this window.")
		fmt.Fprintln(output, "With the terminal menu, Ctrl+] e selects this window's text encoding (default UTF-8).")
		fmt.Fprintln(output, "--private closes its own SSH connection on exit. A separate --listen address starts a foreground Host.")
		fmt.Fprintln(output, "Private shells flush final output on exit. A zero remote exit status succeeds. Missing or nonzero status reports an error.")
		fmt.Fprintln(output, "Verify the fingerprint before confirming a new host key or replacing a changed host key.")
		fmt.Fprintln(output, "Interactive terminals can enter passwords and private-key passphrases (not saved). ssh-agent,")
		fmt.Fprintln(output, "ssh_config, keyboard-interactive authentication, and arbitrary SSH exec are not supported.")
		fmt.Fprintln(output, "Use the sftp or scp command for dedicated SSH file operations.")
		fmt.Fprintln(output, "The owning terminal controls PTY resizing; secondary attachments do not resize it.")
		fmt.Fprintln(output, "The connection bar shows the Session reference and address. Use --label to put a name first.")
		fmt.Fprintln(output, "Use channelterm setup key to prepare an identity, or ssh key bind NAME USER@HOST [-p PORT] to select one for a board.")
		flags.PrintDefaults()
	}
	// Match target-first attach syntax while retaining standard flag-first use.
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = append(append([]string{}, args[1:]...), args[0])
	}
	if err := flags.Parse(normalizeSSHEndpointArgs(flags, args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 1 {
		return errors.New("ssh requires exactly one USER@HOST destination")
	}
	if *private && flagWasProvided(flags, "listen") {
		return errors.New("--private and --listen cannot be combined")
	}
	if flagWasProvided(flags, "endpoint") && (*private || flagWasProvided(flags, "listen")) {
		return errors.New("--endpoint cannot be combined with --private or --listen")
	}
	selectedHost, err := localSSHHostEndpoint(*hostEndpoint)
	if err != nil {
		return err
	}
	user, host, err := resolveSSHArgument(flags.Arg(0), port, label, flagWasProvided(flags, "p") || flagWasProvided(flags, "port"))
	if err != nil {
		return err
	}
	profile := ""
	if !strings.Contains(flags.Arg(0), "@") {
		profile = flags.Arg(0)
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if *port < 1 || *port > 65535 || *timeout <= 0 {
		return errors.New("SSH port must be between 1 and 65535 and timeout must be positive")
	}
	if *keepAlive < 0 || *keepAliveCount < 1 || *writeTimeout < 0 {
		return errors.New("invalid SSH keepalive or write timeout")
	}
	bindHost, _, splitErr := net.SplitHostPort(*listen)
	if splitErr != nil || net.ParseIP(bindHost) == nil || !net.ParseIP(bindHost).IsLoopback() {
		return errors.New("SSH sharing --listen must be a loopback IP and port, for example 127.0.0.1:37099")
	}
	// Prefer the displayed terminal, then the input terminal when output is
	// redirected. Pipes and buffers retain explicit dimensions or defaults.
	var terminal *os.File
	var initialSize terminalinput.Size
	for _, candidate := range []any{output, input} {
		if file, ok := candidate.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
			terminal = file
			initialSize, _ = terminalinput.ReadSize(file)
			break
		}
	}
	if *columns == 0 {
		*columns = int(initialSize.Columns)
	}
	if *rows == 0 {
		*rows = int(sshContentRows(output, initialSize.Columns, initialSize.Rows))
	}
	configuration := sshtransport.Config{
		User: user, Host: host, Port: *port, KnownHostsPath: *hosts,
		Term: *terminalType, Columns: *columns, Rows: *rows, Timeout: *timeout,
		KeepAliveInterval: *keepAlive, KeepAliveCountMax: *keepAliveCount, WriteTimeout: *writeTimeout,
	}
	identities.configure(&configuration)
	// A shared Host can reuse a live Session without opening identity or trust files.
	useSharedHost := !flagWasProvided(flags, "listen") || *listen == selectedHost.Host
	if !*private && useSharedHost && len(identities) == 0 {
		if _, err := configuration.Endpoint(); err != nil {
			return err
		}
		if err := configureSSHPrompts(&configuration, input, output); err != nil {
			return err
		}
		return runManagedSSH(ctx, configuration, selectedHost, *label, profile, false, *highlight, terminal, initialSize, input, output, interrupts)
	}
	if err := configureSSHAuthentication(&configuration, input, output); err != nil {
		return err
	}
	if _, err := sshtransport.New(configuration); err != nil {
		return err
	}
	if *private || useSharedHost {
		return runManagedSSH(ctx, configuration, selectedHost, *label, profile, *private, *highlight, terminal, initialSize, input, output, interrupts)
	}
	token, err := loadHTTPAuthToken()
	if err != nil {
		return err
	}
	// Reserve the sharing address before dialing SSH. Never replace an existing
	// Host or create an unshareable remote shell when the local port is occupied.
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		return fmt.Errorf("reserve SSH sharing address %s (use --listen 127.0.0.1:37100 for another Host): %w", *listen, err)
	}
	defer listener.Close()
	manager := session.NewManager()
	defer func() { err = errors.Join(err, manager.Close()) }()
	// Operator controls and MCP tools must observe the same Session leases.
	application, err := newHostApplication(manager, nil, connectionpolicy.Default)
	if err != nil {
		return err
	}
	registry, err := registryForApplication(application)
	if err != nil {
		return err
	}
	hostCtx, stopHost := context.WithCancel(ctx)
	defer stopHost()
	// During setup any process signal cancels the connection. Once attached,
	// Ctrl+C is remote input, while termination signals still stop this Host.
	setupDone, signalDone := make(chan struct{}), make(chan struct{})
	attachInterrupts := make(chan os.Signal, 1)
	go func() {
		defer close(signalDone)
		for {
			select {
			case <-hostCtx.Done():
				return
			case signal, ok := <-interrupts:
				if !ok {
					return
				}
				select {
				case <-setupDone:
					if signal != os.Interrupt {
						stopHost()
						return
					}
					select {
					case attachInterrupts <- signal:
					case <-hostCtx.Done():
						return
					}
				default:
					stopHost()
					return
				}
			}
		}
	}()
	defer func() { stopHost(); <-signalDone }()
	opened, err := application.OpenSSH(hostCtx, app.OpenSSHRequest{Config: configuration, Label: *label})
	close(setupDone)
	if err != nil {
		return err
	}
	// Only the foreground owner installs a watcher. Ordinary attachments have
	// no resize path, preventing competing windows from changing the shared PTY.
	resizeCtx, stopResize := context.WithCancel(hostCtx)
	resizeDone := make(chan error, 1)
	if terminal == nil {
		resizeDone <- nil
	} else {
		go func() {
			resizeErr := terminalinput.WatchSize(resizeCtx, terminal, initialSize, func(cols, rows uint16) error {
				return application.ResizeSession(opened.Info.ID, cols, sshContentRows(output, cols, rows))
			})
			if resizeCtx.Err() != nil {
				resizeErr = nil
			}
			resizeDone <- resizeErr
			if resizeErr != nil {
				stopHost()
			}
		}()
	}
	defer func() {
		stopResize()
		// A request can block in a socket write. Close the owned Channel before
		// joining the watcher, including on failures before the HTTP Host starts.
		closeErr := manager.Close()
		err = errors.Join(err, closeErr, <-resizeDone)
	}()
	endpoint := httpEndpoint(listener.Addr().String(), defaultMCPPath)
	if err := printSharedSSH(output, opened.Info.Metadata, endpoint, true); err != nil {
		return err
	}
	// Keep HTTP available while the owner detaches, even if the process
	// context is cancelled. The deferred cleanup below then stops the Host.
	serverCtx, stopServer := context.WithCancel(context.WithoutCancel(hostCtx))
	defer stopServer()
	serverDone := make(chan error, 1)
	go func() {
		serverDone <- serveMCPHTTP(serverCtx, registry, listener, defaultMCPPath, token, false, io.Discard, true)
		stopHost()
	}()
	defer func() {
		// Release Session readers/writers before closing the Host's remaining
		// client connections. No shared resource outlives this foreground owner.
		stopResize()
		closeErr := manager.Close()
		stopServer()
		err = errors.Join(err, closeErr, <-serverDone)
	}()
	return runAttachSessionWithInputEnd(hostCtx, []string{
		"--endpoint", endpoint, "--highlight=" + strconv.FormatBool(*highlight), opened.Info.ID,
	}, input, output, newSSHOwnerAttachment(application), attachInterrupts, func() { stopHost(); _ = manager.Close() }, "", profile)
}

// printSharedSSH keeps the Host and its local reference together, including
// when another Host has assigned the same reference to a different board.
func printSharedSSH(output io.Writer, meta session.SessionMetadata, endpoint string, foreground bool) error {
	notice, action := "", "detaches this window"
	if foreground {
		notice, action = " (Bearer authentication required)", "closes this Host and its Sessions"
	}
	argument := endpointArgument(endpoint)
	_, err := fmt.Fprintf(output, "SSH Session %s (%s)\nShared Host: %s%s\nAttach: channelterm attach %s --endpoint %s\nCtrl+] q %s.\n",
		meta.Reference, meta.Endpoint, endpoint, notice, meta.Reference, argument, action)
	return err
}

// sshOwnerAttachment releases the local MCP client after its owning Manager
// closes all Sessions. A detach RPC at that point would address a removed Session.
// Embedding the concrete adapter preserves its optional event/transfer interfaces.
type sshOwnerAttachment struct {
	*mcpAttachSession
	info connectionInfo
}

func (s *sshOwnerAttachment) connectionInfo(context.Context, string) connectionInfo { return s.info }

// Close releases only the client; the foreground command owns Session shutdown.
func (s *sshOwnerAttachment) Close() error { return s.client.Close() }

func newSSHOwnerAttachment(application *app.Application) attachSessionFactory {
	return func(ctx context.Context, endpoint, id string) (attachSession, error) {
		attached, err := newMCPAttachSession(ctx, endpoint, id)
		if err != nil {
			return nil, err
		}
		owner := &sshOwnerAttachment{mcpAttachSession: attached.(*mcpAttachSession)}
		owner.info = connectionInfo{
			reference: owner.listed.Reference, target: owner.listed.Endpoint,
			name: owner.listed.Label, peerIP: application.SSHPeerIP(id), foreground: true,
			rename: func(name string) error { return application.SetSessionLabel(id, owner.listed.Reference, name) },
		}
		return owner, nil
	}
}
