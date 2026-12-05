package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
	"golang.org/x/term"
)

func runSSH(ctx context.Context, args []string, input io.Reader, output io.Writer, interrupts <-chan os.Signal) (err error) {
	return runSSHAt(ctx, args, input, output, interrupts, defaultMCPListen)
}

// runSSHAt prefers an existing Host. The foreground owner reserves its
// listener before opening SSH, and only that owner closes the Manager.
func runSSHAt(ctx context.Context, args []string, input io.Reader, output io.Writer, interrupts <-chan os.Signal, defaultListen string) (err error) {
	return runSSHShell(ctx, args, input, output, interrupts, defaultListen, nil)
}

// reviewedSSH holds effective settings from the selected Matrix snapshot.
type reviewedSSH struct {
	profile config.SSHConnection
	display config.DisplaySettings
}

func runSSHShell(ctx context.Context, args []string, input io.Reader, output io.Writer, interrupts <-chan os.Signal, defaultListen string, reviewed *reviewedSSH) (err error) {
	flags := flag.NewFlagSet("ssh", flag.ContinueOnError)
	flags.SetOutput(output)
	profileName := flags.String("profile", "", "SSH profile name or CP-ID")
	ordinaryPath := flags.String("config", "", "ordinary configuration path (profiles are in sibling connections directory)")
	port := flags.Int("port", 22, "SSH server port")
	flags.IntVar(port, "p", 22, "alias for --port")
	var identities identityFlags
	flags.Var(&identities, "identity", "private key; repeat to try in order (default ~/.ssh/id_ed25519, then id_rsa)")
	flags.Var(&identities, "i", "alias for --identity; repeatable")
	hosts := flags.String("known-hosts", "", "trusted host keys (default ~/.ssh/known_hosts)")
	terminalType := flags.String("term", "xterm-256color", "remote PTY terminal type")
	columns := flags.Int("cols", 0, "initial PTY columns (default local terminal size, or 80)")
	rows := flags.Int("rows", 0, "initial PTY rows (default local terminal size, or 24)")
	timeout := flags.Duration("timeout", 10*time.Second, "network setup timeout, excluding time spent answering prompts")
	keepAlive := flags.Duration("keepalive-interval", 0, "SSH liveness probe interval after setup (0 disables)")
	keepAliveCount := flags.Int("keepalive-count", 3, "maximum response wait in keepalive intervals")
	writeTimeout := flags.Duration("write-timeout", 0, "maximum shell write/resize duration before closing SSH (0 disables)")
	listen := flags.String("listen", defaultListen, "own a foreground Host at this loopback IP and port")
	shared := flags.Bool("shared", false, "open the SSH Session on an existing local HTTP Host; exit detaches")
	endpointFlag := flags.String("endpoint", httpEndpoint(defaultListen, defaultMCPPath), "existing local MCP endpoint (implies --shared)")
	askPassword := flags.Bool("ask-password", false, "prompt for a password when opening on a shared Host")
	askPassphrase := flags.Bool("ask-passphrase", false, "prompt for an identity passphrase when opening on a shared Host")
	label := flags.String("label", "", "display-only Session label")
	highlight := flags.Bool("highlight", true, "apply semantic colors to plain terminal text")
	statusBar := flags.Bool("status-bar", true, "local interactive status bar; disables on complex VT/Unicode, long lines or resize")
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm ssh [USER@HOST] [--profile NAME] [options]")
		fmt.Fprintln(output, "Open a key- or password-authenticated PTY shell. Use channelterm list to see its reference.")
		fmt.Fprintln(output, "To join the first SSH Session from another terminal: channelterm attach SSH-1")
		fmt.Fprintln(output, "The default connects to the running local Host, or starts a foreground Host if its port refuses the connection.")
		fmt.Fprintln(output, "Use --shared or --endpoint to require an existing Host. Exiting detaches there or closes a Host owned by this command.")
		fmt.Fprintln(output, "Unknown host keys require confirmation before saving to known_hosts; changed keys are rejected.")
		fmt.Fprintln(output, "Interactive terminals can enter passwords and private-key passphrases (not saved). ssh-agent,")
		fmt.Fprintln(output, "ssh_config, keyboard-interactive authentication, and arbitrary SSH exec are not supported.")
		fmt.Fprintln(output, "Use the sftp or scp command for dedicated SSH file operations.")
		fmt.Fprintln(output, "The creator initially controls PTY sizing; Electron can explicitly take control. Secondary CLI attachments fit locally.")
		flags.PrintDefaults()
	}
	ordered, err := interspersedFlagArgs(flags, args)
	if err != nil {
		return err
	}
	if err := flags.Parse(ordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() > 1 {
		return errors.New("ssh accepts exactly one USER@HOST destination")
	}
	path := *ordinaryPath
	if path == "" {
		var err error
		path, err = config.DefaultPath()
		if err != nil {
			return err
		}
	}
	var user, remoteHost string
	if flags.NArg() == 1 {
		var found bool
		user, remoteHost, found = strings.Cut(flags.Arg(0), "@")
		if !found || user == "" || remoteHost == "" {
			return errors.New("SSH destination must be USER@HOST")
		}
		if strings.HasPrefix(remoteHost, "[") && strings.HasSuffix(remoteHost, "]") {
			remoteHost = remoteHost[1 : len(remoteHost)-1]
		}
	}
	request := config.SSHSettings{
		Port: provided(flags, port, "port", "p"), Term: provided(flags, terminalType, "term"), KnownHosts: provided(flags, hosts, "known-hosts"),
		ConnectTimeout: provided(flags, new(timeout.String()), "timeout"), WriteTimeout: provided(flags, new(writeTimeout.String()), "write-timeout"),
		KeepaliveCount: provided(flags, keepAliveCount, "keepalive-count"), KeepaliveInterval: provided(flags, new(keepAlive.String()), "keepalive-interval"),
	}
	if identities != nil {
		values := []string(identities)
		request.IdentityFiles = &values
	}
	var profile config.SSHConnection
	var displaySettings config.DisplaySettings
	if reviewed != nil {
		profile, displaySettings = reviewed.profile, reviewed.display
	} else {
		profile, displaySettings, _, err = config.ResolveSSHConnection(path, *profileName, user, remoteHost, request)
		if err != nil {
			return err
		}
	}
	user, remoteHost = profile.User, profile.Host
	*port, *terminalType, *keepAliveCount = *profile.Port, *profile.Term, *profile.KeepaliveCount
	// Resolution validates all duration strings, including combinations across layers.
	*timeout, _ = time.ParseDuration(*profile.ConnectTimeout)
	*writeTimeout, _ = time.ParseDuration(*profile.WriteTimeout)
	*keepAlive, _ = time.ParseDuration(*profile.KeepaliveInterval)
	if profile.KnownHosts != nil {
		*hosts = *profile.KnownHosts
	}
	if profile.IdentityFiles != nil {
		identities = identityFlags(*profile.IdentityFiles)
	}
	for i, path := range identities {
		identities[i], err = expandSSHPath(path)
		if err != nil {
			return err
		}
	}
	*hosts, err = expandSSHPath(*hosts)
	if err != nil {
		return err
	}
	if !flagWasProvided(flags, "highlight") {
		*highlight = *displaySettings.Highlight
	}
	if !flagWasProvided(flags, "status-bar") {
		*statusBar = *displaySettings.StatusBar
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
		*rows = int(initialSize.Rows)
	}
	configuration := sshtransport.Config{
		User: user, Host: remoteHost, Port: *port, KnownHostsPath: *hosts,
		Term: *terminalType, Columns: *columns, Rows: *rows, Timeout: *timeout,
		KeepAliveInterval: *keepAlive, KeepAliveCountMax: *keepAliveCount, WriteTimeout: *writeTimeout,
	}
	identities.configure(&configuration)
	if identities != nil && len(identities) == 0 {
		configuration.PrivateKeyPaths = []string{}
	}
	useHost := *shared || flagWasProvided(flags, "endpoint")
	if useHost && flagWasProvided(flags, "listen") {
		return errors.New("--listen creates a Host and cannot be combined with --shared or --endpoint")
	}
	if err := configureSSHAuthentication(&configuration, input, output); err != nil {
		return err
	}
	if !useHost && !flagWasProvided(flags, "listen") {
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := probeHostListener(probe, *listen)
		cancel()
		switch {
		case err == nil:
			useHost = true
		case ctx.Err() != nil:
			return ctx.Err()
		case !hostListenerRefused(err):
			return fmt.Errorf("probe Session Host %s: %w", *listen, err)
		}
	}
	if !useHost && (*askPassword || *askPassphrase) {
		return errors.New("--ask-password and --ask-passphrase require an existing shared Host")
	}
	if useHost {
		return runSharedSSH(ctx, *endpointFlag, configuration, *label, *askPassword, *askPassphrase, attachmentDisplay{configPath: path, highlight: *highlight, statusBar: *statusBar, timestamps: *displaySettings.Timestamps}, input, output, interrupts)
	}
	if _, err := sshtransport.New(configuration); err != nil {
		return err
	}
	store, err := config.DefaultClientStore()
	if err != nil {
		return err
	}
	// Reserve the sharing address before dialing SSH. Never replace an existing
	// Host or create an unshareable remote shell when the local port is occupied.
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		return fmt.Errorf("reserve SSH sharing address %s (use --endpoint %s to join a running Host, or --listen with a free address): %w", *listen, httpEndpoint(*listen, defaultMCPPath), err)
	}
	defer listener.Close()
	configPath, err := config.HostPolicyPath()
	if err != nil {
		return err
	}
	file, err := config.LoadHostOrCreate(configPath)
	if err != nil {
		return err
	}
	host, err := startTerminalHost(ctx, app.Dependencies{ConfigPath: configPath, ManualOnly: file.ManualOnly}, nil)
	if err != nil {
		return err
	}
	// Earlier teardown hooks interrupt blocked Session I/O. Report the shared
	// result once, after the HTTP and resize workers have joined.
	defer func() { err = errors.Join(err, host.Close()) }()
	application := host.application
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
	opened, err := application.OpenSSH(app.WithLocalOperator(hostCtx), app.OpenSSHRequest{Config: configuration, Label: *label})
	close(setupDone)
	if err != nil {
		return err
	}
	// Only the foreground owner installs a watcher. Ordinary attachments have
	// no resize path, preventing competing windows from changing the shared PTY.
	resizeCtx, stopResize := context.WithCancel(app.WithLocalOperator(hostCtx))
	resizeDone := make(chan error, 1)
	if terminal == nil {
		resizeDone <- nil
	} else {
		go func() {
			resizeErr := terminalinput.WatchSize(resizeCtx, terminal, initialSize, func(cols, rows uint16) error {
				err := application.ResizeSession(resizeCtx, opened.Info.Metadata.Reference, opened.ResizeOwner, cols, rows)
				if errors.Is(err, app.ErrResizeNotOwned) {
					stopResize() // Explicit GUI takeover ends only this watcher, not the Host.
					return nil
				}
				if errors.Is(err, app.ErrSessionBusy) {
					return nil
				}
				return err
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
		_ = host.Close()
		err = errors.Join(err, <-resizeDone)
	}()
	endpoint := httpEndpoint(listener.Addr().String(), defaultMCPPath)
	if _, err := fmt.Fprintf(output, "SSH Session %s (%s)\nShared Host: %s (Bearer authentication required)\nAttach: channelterm attach %s --endpoint %s\nCtrl+] q closes this Host and its Sessions.\n", opened.Info.Metadata.Reference, opened.Info.Metadata.Endpoint, endpoint, opened.Info.Metadata.Reference, endpoint); err != nil {
		return err
	}
	// Keep HTTP available while the owner detaches, even if the process
	// context is cancelled. The deferred cleanup below then stops the Host.
	serverCtx, stopServer := context.WithCancel(context.WithoutCancel(hostCtx))
	defer stopServer()
	serverDone := make(chan error, 1)
	go func() {
		serverDone <- serveMCPHTTP(serverCtx, host.tools, listener, defaultMCPPath, store, false, io.Discard, true, guiapi.NewSSHHostHandler(application), application)
		stopHost()
	}()
	defer func() {
		// Release Session readers/writers before closing the Host's remaining
		// client connections. No shared resource outlives this foreground owner.
		stopResize()
		_ = host.Close()
		stopServer()
		err = errors.Join(err, <-serverDone)
	}()
	ownerToken, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		return err
	}
	ownerCtx := context.WithValue(hostCtx, localHTTPTokenKey{}, ownerToken)
	display := attachmentDisplay{onSwitch: stopResize, configPath: path, highlight: *highlight, statusBar: *statusBar, timestamps: *displaySettings.Timestamps}
	return runAttachedSession(ownerCtx, endpoint, opened.Info.Metadata.Reference, display, input, output, newSSHOwnerAttachment, attachInterrupts, func() { stopHost(); _ = host.Close() })
}

// sshOwnerAttachment releases the local MCP client after its owning Manager
// closes all Sessions. A detach RPC at that point would address a removed Session.
// Embedding the concrete adapter preserves its optional event/transfer interfaces.
type sshOwnerAttachment struct{ *mcpAttachSession }

// Close releases only the client; the foreground command owns Session shutdown.
func (s *sshOwnerAttachment) Close() error { return s.client.Close() }
func newSSHOwnerAttachment(ctx context.Context, endpoint, id string) (attachSession, error) {
	attached, err := newMCPAttachSession(ctx, endpoint, id)
	if err != nil {
		return nil, err
	}
	return &sshOwnerAttachment{attached.(*mcpAttachSession)}, nil
}

// provided retains explicit zero and false flag values, including aliases.
func provided[T any](flags *flag.FlagSet, value *T, names ...string) *T {
	for _, name := range names {
		if flagWasProvided(flags, name) {
			return value
		}
	}
	return nil
}
