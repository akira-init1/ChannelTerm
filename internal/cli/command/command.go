package command

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/highlight"
	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/connectionpolicy"
	"github.com/akira-init1/ChannelTerm/internal/core/device"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
	initmcp "github.com/akira-init1/ChannelTerm/internal/init/mcp"
	"github.com/akira-init1/ChannelTerm/internal/mcp"
	"github.com/akira-init1/ChannelTerm/internal/mcp/terminal"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Run routes one CLI invocation using caller-owned process I/O.
//
// ctx carries process cancellation from the Composition Root. stdin, stdout,
// and stderr remain adapter concerns; Core packages never receive them.
func Run(ctx context.Context, args []string, input io.Reader, stdout, stderr io.Writer) error {
	_ = stderr
	return runWithIOWithInterrupts(ctx, args, input, stdout, nil, nil)
}

// RunWithInterrupts routes one CLI invocation while treating process-level
// Console interruptions as local interactive input when attach or ssh is active.
// Other commands retain normal process-cancellation semantics for interrupts.
func RunWithInterrupts(ctx context.Context, args []string, input io.Reader, stdout, stderr io.Writer, interrupts <-chan os.Signal) error {
	_ = stderr
	return runWithIOWithInterrupts(ctx, args, input, stdout, nil, interrupts)
}

// run parses a CLI invocation and writes usage text to output.
//
// args excludes the executable name. output receives help text to keep command
// behavior testable without changing process-wide standard streams. run returns
// an error only for invalid flags or an unsupported command.
func run(args []string, output io.Writer) error {
	return runWithIO(context.Background(), args, os.Stdin, output, nil)
}

var (
	// version identifies this CLI build in CLI and MCP metadata. Release builds
	// replace the development value through the Go linker's -X flag.
	version = "devel"
	// buildCommit and buildTime record binary provenance when a repository build
	// script supplies them. Direct Go builds retain explicit unknown values.
	buildCommit = "unknown"
	buildTime   = "unknown"
)

const (
	defaultMCPListen            = "127.0.0.1:37099"
	defaultMCPPath              = "/mcp"
	mcpTransportDocsURL         = "https://modelcontextprotocol.io/specification/latest/basic/transports"
	httpAuthTokenEnvVar         = "CHANNELTERM_HTTP_AUTH_TOKEN"
	httpHostLifetimeHeader      = "X-ChannelTerm-Host-Lifetime"
	httpHostLifetimeAttachment  = "attachment"
	internalTemporaryHostEnvVar = "CHANNELTERM_INTERNAL_TEMPORARY_HOST"
)

// runWithIO routes CLI commands while accepting I/O and session construction as
// dependencies. This keeps parsing testable without changing process-wide
// standard streams or opening a physical serial device.
func runWithIO(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession app.SerialSessionOpener) error {
	return runWithIOWithInterrupts(ctx, args, input, output, newSession, nil)
}

func runWithIOWithInterrupts(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession app.SerialSessionOpener, interrupts <-chan os.Signal) error {
	return runWithDependenciesWithInterrupts(ctx, args, input, output, newSession, newMCPAttachSession, interrupts)
}

// runWithDependencies routes CLI commands with injectable connection factories.
//
// The separate attach factory keeps tests independent from a running MCP HTTP
// server while production attach clients still use the shared MCP host.
func runWithDependencies(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession app.SerialSessionOpener, newAttach attachSessionFactory) error {
	return runWithDependenciesWithInterrupts(ctx, args, input, output, newSession, newAttach, nil)
}

func runWithDependenciesWithInterrupts(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession app.SerialSessionOpener, newAttach attachSessionFactory, interrupts <-chan os.Signal) error {
	instances := &cliInstances{clients: make(map[string]*instanceMCPClient)}
	ctx = context.WithValue(ctx, cliInstancesKey{}, instances)
	defer instances.close()

	// The private cleanup command must run before normal CLI setup. A temporary
	// Windows helper invokes it after the installed parent executable exits.
	if len(args) > 0 && args[0] == "__uninstall-cleanup" {
		return runDeferredUninstallCleanup(args[1:])
	}
	if interrupts != nil && (len(args) == 0 || (args[0] != "attach" && args[0] != "ssh")) {
		var stop context.CancelCauseFunc
		ctx, stop = context.WithCancelCause(ctx)
		defer stop(nil)
		go func() {
			select {
			case <-ctx.Done():
			case sig := <-interrupts:
				if len(args) == 0 || args[0] != "mcp" {
					stop(nil)
					return
				}
				name := "termination"
				if sig == os.Interrupt {
					name = "interrupt"
				}
				stop(hostSignal{name})
			}
		}()
	}
	if len(args) > 0 && args[0] == "rsp-client" {
		return runRSPClient(ctx, args[1:], input, output)
	}
	if len(args) > 0 && args[0] == "config" {
		return runConfiguration(ctx, args[1:], input, output)
	}
	if len(args) >= 2 && args[1] == "list" && (args[0] == "serial" || args[0] == "ssh") {
		return runProfileList(ctx, args[0], args[2:], input, output)
	}
	if len(args) > 0 && args[0] == "serial" {
		return runSerial(ctx, args[1:], input, output, newSession)
	}
	if len(args) > 0 && args[0] == "ssh" {
		return runSSH(ctx, args[1:], input, output, interrupts)
	}
	if len(args) > 0 && (args[0] == "sftp" || args[0] == "scp") {
		if len(args) > 1 && args[1] == "--via-local-host" {
			return forwardLocalSSHFiles(ctx, args[0], args[2:], input, output)
		}
		return runSSHFiles(ctx, args[0], args[1:], input, output, app.RunSSHFiles)
	}
	if len(args) > 0 && args[0] == "connect" {
		return runApplicationConnect(ctx, args[1:], input, output, newSession)
	}
	if len(args) > 0 && args[0] == "attach" {
		return runAttachWithInterrupts(ctx, args[1:], input, output, newAttach, interrupts)
	}
	if len(args) > 0 && args[0] == "task" {
		return runTask(ctx, args[1:], output)
	}
	if len(args) > 0 && args[0] == "file" {
		return runFile(ctx, args[1:], output, newAttach)
	}
	if len(args) > 0 && args[0] == "events" {
		return runEvents(ctx, args[1:], output)
	}
	if len(args) > 0 && args[0] == "diagnostics" {
		return runDiagnostics(ctx, args[1:], output)
	}
	if len(args) > 0 && args[0] == "release" {
		return runRelease(ctx, args[1:], input, output)
	}
	if len(args) > 0 && args[0] == "list" {
		return runList(ctx, args[1:], output)
	}
	if len(args) > 0 && args[0] == "gdb-list" {
		return runGDBList(ctx, args[1:], output, listMCPBridges)
	}
	if len(args) > 0 && args[0] == "mcp" {
		return runMCP(ctx, args[1:], output)
	}
	if len(args) > 0 && args[0] == "clients" {
		return runClients(args[1:], output)
	}
	if len(args) > 0 && args[0] == "grants" {
		return runGrants(ctx, args[1:], output)
	}
	if len(args) > 0 && args[0] == "valve" {
		return runValve(ctx, args[1:], output)
	}
	if len(args) > 0 && args[0] == "collab" {
		return runCollab(ctx, args[1:], output)
	}
	if len(args) > 0 && args[0] == "control" {
		return runControl(ctx, args[1:], output)
	}
	if len(args) > 0 && args[0] == "channel" {
		return runChannel(ctx, args[1:], output)
	}
	if len(args) > 0 && args[0] == "agent" {
		return runAgent(ctx, args[1:], input, output)
	}
	if len(args) > 0 && args[0] == "init" {
		if len(args) > 1 && args[1] == "--mcp-desktop" {
			return runDesktopInit(ctx, args[2:], input, output)
		}
		return runInit(ctx, args[1:], input, output)
	}
	if len(args) > 0 && args[0] == "install" {
		return runInstall(args[1:], output)
	}
	if len(args) > 0 && args[0] == "uninstall" {
		return runUninstall(args[1:], input, output)
	}

	flags := flag.NewFlagSet("channelterm", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm [options] [command]")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "A serial and SSH terminal for everyday use, device debugging and authorized Agent access.")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Commands:")
		fmt.Fprintln(output, "  grants  Manage Agent business permissions on the executing Host")
		fmt.Fprintln(output, "  valve   Inspect, open or close AI device access on the executing Host")
		fmt.Fprintln(output, "  collab  Manage time- and resource-scoped Agent approvals on this Host")
		fmt.Fprintln(output, "  control Inspect the original takeover and cleanup receipt")
		fmt.Fprintln(output, "  channel Manage saved Channels and request authorized SSH login")
		fmt.Fprintln(output, "  clients Manage independent local Host client credentials")
		fmt.Fprintln(output, "  agent   Manage Agent identities and access, and monitor MCP tool calls")
		fmt.Fprintln(output, "  diagnostics Export a Session diagnostic ZIP to this machine")
		fmt.Fprintln(output, "  attach  Attach to a Session hosted by local MCP HTTP")
		fmt.Fprintln(output, "  events  Stream structured events from a shared Session")
		fmt.Fprintln(output, "  task    Inspect and acknowledge interrupted Host tasks")
		fmt.Fprintln(output, "  file    Send or receive a file through a shared Session")
		fmt.Fprintln(output, "  gdb-list List GDB bridge ports or unified registered debug state")
		fmt.Fprintln(output, "  help    Show this help message")
		fmt.Fprintln(output, "  init    Configure supported MCP clients")
		fmt.Fprintln(output, "  install Install ChannelTerm for the current user")
		fmt.Fprintln(output, "  list    List local devices, saved profiles, and MCP sessions")
		fmt.Fprintln(output, "  release Release a serial port, SSH Session, or all connections on one Host")
		fmt.Fprintln(output, "  mcp     Start the Session Host MCP server")
		fmt.Fprintln(output, "  rsp-client Connect external GDB to an authenticated RSP bridge")
		fmt.Fprintln(output, "  config  Read and edit local defaults and connection profiles as JSON")
		fmt.Fprintln(output, "  serial  Connect to a serial port")
		fmt.Fprintln(output, "  ssh     Open and share an SSH interactive shell")
		fmt.Fprintln(output, "  sftp    Transfer files and manage remote files over SFTP")
		fmt.Fprintln(output, "  scp     Transfer files using the legacy SCP protocol")
		fmt.Fprintln(output, "  uninstall Remove the current-user ChannelTerm installation")
		fmt.Fprintln(output, "  version Show the version")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Options:")
		flags.PrintDefaults()
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Project homepage: https://github.com/akira-init1/ChannelTerm")
	}
	help := flags.Bool("help", false, "show help and exit")
	shortHelp := flags.Bool("h", false, "show help and exit")
	showVersion := flags.Bool("version", false, "print version and exit")
	shortVersion := flags.Bool("v", false, "print version and exit")

	if len(args) == 1 && args[0] == "help" {
		flags.Usage()
		return nil
	}
	if len(args) == 1 && args[0] == "version" {
		printVersion(output)
		return nil
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unknown command %q", flags.Arg(0))
	}
	if *showVersion || *shortVersion {
		printVersion(output)
		return nil
	}
	if *help || *shortHelp {
		flags.Usage()
		return nil
	}
	flags.Usage()
	return nil
}

// runInit discovers supported MCP clients and installs or displays a selected
// ChannelTerm transport configuration.
func runInit(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	adapters, err := initmcp.NewAdapters(initmcp.Options{})
	if err != nil {
		return fmt.Errorf("initialize MCP client adapters: %w", err)
	}
	return runInitWithAdapters(ctx, args, input, output, adapters)
}

// runInitWithAdapters keeps init command tests independent from real user
// configuration while production uses the standard adapter locations.
func runInitWithAdapters(ctx context.Context, args []string, input io.Reader, output io.Writer, adapters []initmcp.Adapter) error {
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	flags.SetOutput(output)
	install := flags.Bool("mcp", false, "detect supported MCP clients and install the selected configuration")
	transportHelp := flags.Bool("mcp-help", false, "show MCP transport help and exit")
	show := flags.Bool("mcp-show", false, "print configuration examples for the selected transport")
	id := flags.String("agent-id", "", "existing Agent identity for HTTP configuration")
	target := flags.String("endpoint", "", "explicit target Host MCP URL")
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm init --mcp | --mcp-show [CLIENT] | --mcp-help")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Install or display ChannelTerm MCP client configurations.")
		fmt.Fprintln(output, "  --mcp-desktop    Local desktop JSON bridge for product operations and identity-bound file repair; reads one request on stdin.")
		fmt.Fprintln(output)
		flags.PrintDefaults()
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Transport choices:")
		fmt.Fprintln(output, "  HTTP (default)  Connect clients to the shared ChannelTerm Host; multiple clients can share Sessions.")
		fmt.Fprintln(output, "                  Each identity has a distinct Bearer credential. Default URL: http://127.0.0.1:37099/mcp.")
		fmt.Fprintln(output, "  stdio           Each MCP client launches a local channelterm mcp child process over stdin/stdout.")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Automatic HTTP: init --mcp [--agent-id ID]. Uses detected official Agent CLIs.")
		fmt.Fprintln(output, "Manual/private/remote: agent add --type private --name NAME --credential-file NEW_FILE, then init --mcp-show --agent-id ID.")
		fmt.Fprintln(output, "The Agent MCP URL requires an Agent credential. CLI and Electron select the human operator route automatically.")
		fmt.Fprintln(output, "Only issuance delivers a secret. Use agent rotate --credential-file NEW_FILE ID to reissue, agent revoke ID to disable access.")
		fmt.Fprintln(output, "Use --endpoint URL to select another Host through HTTPS or a local tunnel. Registration commands run on this machine.")
		fmt.Fprintln(output, "MCP transport specification:")
		fmt.Fprintf(output, "  %s\n", mcpTransportDocsURL)
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *transportHelp {
		flags.Usage()
		return nil
	}
	if *install == *show {
		return errors.New("choose exactly one of --mcp or --mcp-show")
	}
	if flags.NArg() > 1 {
		return fmt.Errorf("unexpected init argument %q", flags.Arg(1))
	}
	if *install && flags.NArg() != 0 {
		return fmt.Errorf("unexpected init argument %q", flags.Arg(0))
	}
	transport, err := promptMCPTransport(input, output)
	if err != nil {
		return err
	}
	selected := adapters
	format := strings.ToLower(strings.TrimSpace(flags.Arg(0)))
	if *show && format != "" {
		client := format
		adapterRequired := true
		if transport == initmcp.TransportStreamableHTTP {
			products, err := initmcp.Products()
			if err != nil {
				return err
			}
			adapterRequired = format != "private"
			for _, p := range products {
				if format == p.ID {
					if p.Repair != nil {
						client = p.Repair.Adapter
					} else {
						adapterRequired = false
					}
					break
				}
			}
		}
		if adapterRequired {
			selected, err = selectMCPAdapters(adapters, client)
			if err != nil {
				return err
			}
		} else {
			selected = nil
		}
	}
	endpoint := initmcp.DefaultEndpoint()
	if transport == initmcp.TransportStreamableHTTP {
		if *show {
			return showAgentTemplates(ctx, output, *target, *id, format, selected)
		}
		return installHTTPAgents(ctx, output, *target, *id)
	}
	if *id != "" || *target != "" {
		return errors.New("selected Agent options require HTTP")
	}

	if *show {
		type renderedExample struct {
			name   string
			config string
		}
		rendered := make([]renderedExample, 0, len(selected))
		for _, adapter := range selected {
			configuration, err := adapter.Example(endpoint)
			if err != nil {
				return fmt.Errorf("generate %s %s MCP configuration: %w", adapter.Name(), transport, err)
			}
			rendered = append(rendered, renderedExample{name: adapter.Name(), config: configuration})
		}
		fmt.Fprintln(output, "Local stdio configurations")
		for _, example := range rendered {
			fmt.Fprintf(output, "\n=== %s ===\n%s", example.name, example.config)
		}
		return nil
	}

	detected := 0
	for _, adapter := range adapters {
		available, err := adapter.Detect()
		if err != nil {
			return fmt.Errorf("detect %s: %w", adapter.Name(), err)
		}
		if !available {
			continue
		}
		detected++
		result, err := adapter.InstallStdio()
		if err != nil {
			return fmt.Errorf("install %s MCP configuration: %w", adapter.Name(), err)
		}
		if result.AlreadyPresent {
			fmt.Fprintf(output, "%s: ChannelTerm MCP configuration already exists (%s).\n", adapter.Name(), result.Path)
			continue
		}
		fmt.Fprintf(output, "%s: installed ChannelTerm MCP configuration (%s).\n", adapter.Name(), result.Path)
	}
	if detected == 0 {
		return errors.New("no supported MCP clients were detected")
	}
	return nil
}

// promptMCPTransport reads one explicit transport choice. Empty input and a
// closed, empty non-interactive input select HTTP so the documented default is
// consistent for interactive and piped invocations.
func promptMCPTransport(input io.Reader, output io.Writer) (initmcp.Transport, error) {
	fmt.Fprintln(output, "Select MCP transport:")
	fmt.Fprintln(output, "  1) HTTP (default) - shared Host for multiple clients")
	fmt.Fprintln(output, "  2) stdio - local child process for each MCP client")
	fmt.Fprint(output, "Choice [1]: ")

	line, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read MCP transport selection: %w", err)
	}
	choice := strings.ToLower(strings.TrimSpace(line))
	switch choice {
	case "", "1", "http":
		return initmcp.TransportStreamableHTTP, nil
	case "2", "stdio":
		return initmcp.TransportStdio, nil
	default:
		return "", fmt.Errorf("invalid MCP transport %q; choose 1/http or 2/stdio", choice)
	}
}

// selectMCPAdapters treats an omitted identifier as a request for every
// supported format, while a non-empty identifier must resolve exactly once so
// --mcp-show cannot silently print an unexpected client configuration.
func selectMCPAdapters(adapters []initmcp.Adapter, identifier string) ([]initmcp.Adapter, error) {
	identifier = strings.ToLower(strings.TrimSpace(identifier))
	if identifier == "" {
		return adapters, nil
	}
	for _, adapter := range adapters {
		if adapter.ID() == identifier {
			return []initmcp.Adapter{adapter}, nil
		}
	}
	return nil, fmt.Errorf("unsupported MCP client %q", identifier)
}

// runMCP starts an MCP Server using the normal terminal Tool Registry.
//
// The command owns its Manager for process lifetime, while MCP adapters do not
// own Sessions. Stdio writes no status text because standard MCP clients reserve
// stdout for newline-delimited JSON-RPC; HTTP startup status is sent to stderr.
func runMCP(ctx context.Context, args []string, output io.Writer) (err error) {
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	flags.SetOutput(output)
	transport := flags.String("transport", "stdio", "MCP transport: stdio or http")
	executorID := flags.String("executor-id", "", "Reserve this existing HTTP Host ID as the designated local executor; requires a separate Channel catalog")
	listen := flags.String("listen", defaultMCPListen, "HTTP listen address when --transport=http")
	path := flags.String("path", defaultMCPPath, "HTTP endpoint path when --transport=http")
	connectionPolicy := flags.String("connection-policy", "", "Discovery policy: ask, auto, or deny")
	idleSession := flags.Duration("idle-session-timeout", 0, "Set HTTP Session retention after detach (0 disables reclamation; 1s..24h). Default: release on final human detach; 1s grace for unattended Sessions.")
	idleExit := flags.Duration("idle-exit-timeout", 0, "Exit a fully idle HTTP Host (default 30s manual, 3s desktop; 0 disables; requires Session reclamation)")
	hostOrigin := flags.String("host-origin", "manual", "Launch source: manual or desktop")
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm mcp [--transport stdio|http] [--listen ADDRESS] [--path PATH] [--connection-policy ask|auto|deny]")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Start a Model Context Protocol server over standard I/O or Streamable HTTP.")
		fmt.Fprintln(output, "HTTP defaults to 127.0.0.1:37099/mcp and should only be exposed on a trusted network.")
		fmt.Fprintln(output)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected mcp argument %q", flags.Arg(0))
	}
	selectedTransport := strings.ToLower(strings.TrimSpace(*transport))
	if selectedTransport != "stdio" && selectedTransport != "http" {
		return fmt.Errorf("unsupported MCP transport %q; use stdio or http", *transport)
	}
	if *executorID != "" && (selectedTransport != "http" || os.Getenv(internalTemporaryHostEnvVar) == "1") {
		return errors.New("--executor-id requires a separately launched HTTP Host")
	}
	var lifecycle *hostLifecycle
	parent := ctx
	stage := "startup"
	if selectedTransport == "http" {
		lifecycle = newHostLifecycle(os.Stderr)
		ctx = context.WithValue(ctx, hostLifecycleKey{}, lifecycle)
		lifecycle.record(lifecycleRecord{Event: "host_starting"})
		defer lifecycle.finish(parent, &ctx, &stage, &err)()
	}
	connectionPolicySet := false
	flags.Visit(func(flag *flag.Flag) {
		if flag.Name == "connection-policy" {
			connectionPolicySet = true
		}
	})
	if connectionPolicySet {
		if _, err := connectionpolicy.Parse(*connectionPolicy); err != nil {
			return err
		}
	}
	endpointPath, err := normalizeMCPPath(*path)
	if err != nil {
		return err
	}
	configPath, err := config.HostPolicyPath()
	if err != nil {
		return fmt.Errorf("resolve MCP configuration path: %w", err)
	}
	file, err := config.LoadHostOrCreate(configPath)
	if err != nil {
		return fmt.Errorf("load MCP configuration: %w", err)
	}
	resolvedPolicy, err := resolveMCPConnectionPolicy(file, *connectionPolicy, connectionPolicySet)
	if err != nil {
		return err
	}
	idlePolicy, err := resolveHostIdlePolicy(flags, file.Host, *idleSession, *idleExit, *hostOrigin, selectedTransport, os.Getenv(internalTemporaryHostEnvVar) == "1")
	if err != nil {
		return err
	}

	if lifecycle != nil {
		origin := idlePolicy.Origin
		if os.Getenv(internalTemporaryHostEnvVar) == "1" {
			origin = "attachment"
		}
		sessionMS, exitMS := idlePolicy.SessionTimeout.Milliseconds(), idlePolicy.ExitTimeout.Milliseconds()
		lifecycle.record(lifecycleRecord{Event: "host_policy", Origin: origin, SessionMS: &sessionMS, ExitMS: &exitMS, ReleaseOnDetach: &idlePolicy.ReleaseOnDetach})
	}
	statePath, err := config.DefaultStatePath()
	if err != nil {
		return fmt.Errorf("resolve device state path: %w", err)
	}
	store, err := device.LoadStateStore(statePath)
	if err != nil {
		return fmt.Errorf("load device state %q: %w", statePath, err)
	}
	devices, err := newSerialDeviceRegistryWithStateStore(serialtransport.ListPorts, store)
	if err != nil {
		return err
	}
	catalog, err := config.DefaultChannelCatalog()
	if err != nil {
		return err
	}
	var clientStore config.ClientStore
	if selectedTransport == "http" {
		clientStore, err = config.DefaultClientStore()
		if err != nil {
			return err
		}
	}
	if *executorID != "" {
		release, claimErr := clientStore.ClaimExecutor(*executorID, catalog, configPath)
		if claimErr != nil {
			return claimErr
		}
		// Registered before Host.Close so all device cleanup precedes release.
		defer func() {
			if releaseErr := release(); releaseErr != nil {
				err = errors.Join(err, releaseErr)
			}
		}()
	}
	host, err := startTerminalHost(ctx, app.Dependencies{
		Catalog: catalog, LoginClients: clientStore, ExecutorID: *executorID,
		Devices: devices, Policy: resolvedPolicy, ConfigPath: configPath, ManualOnly: file.ManualOnly,
		FileTransfer: file.FileTransfer, Idle: idlePolicy,
		Build: app.BuildProvenance{Version: version, Commit: buildCommit, Time: buildTime},
	}, lifecycle)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := host.Close(); closeErr != nil {
			if err == nil {
				stage = "cleanup"
			}
			err = errors.Join(err, closeErr)
		}
	}()
	ctx, stopIdle := runHostIdlePolicy(ctx, host.application, idlePolicy, os.Stderr)
	defer stopIdle()
	if selectedTransport == "stdio" {
		return mcp.Run(ctx, host.tools, version, &protocol.StdioTransport{})
	}
	temporaryHost := os.Getenv(internalTemporaryHostEnvVar) == "1"
	stage = "http_service"
	return runMCPHTTP(ctx, host.tools, *listen, endpointPath, clientStore, temporaryHost, os.Stderr, guiapi.NewHandler(host.application), host.application)
}

// normalizeMCPPath validates the endpoint mounted for the HTTP MCP handler.
// A fixed leading slash avoids surprising relative routes in the standard HTTP
// mux and makes the printed endpoint directly usable by MCP clients.
func normalizeMCPPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" || !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("MCP HTTP path must start with '/': %q", path)
	}
	return path, nil
}

// runMCPHTTP listens for Streamable HTTP MCP requests until ctx is cancelled.
//
// The HTTP server is stopped with a bounded graceful shutdown. The handler owns
// only temporary MCP request state; manager-owned terminal Sessions are closed
// by runMCP after this function returns.
func runMCPHTTP(ctx context.Context, registry *tool.Registry, listen, path string, store config.ClientStore, temporaryHost bool, stderr io.Writer, gui http.Handler, application *app.Application) error {
	if _, err := store.LoadOrCreateLocalClientToken(); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		log, _ := ctx.Value(hostLifecycleKey{}).(*hostLifecycle)
		// Detached desktop companions have no inherited stderr. Preserve the
		// native bind error in their existing journal without logging addresses.
		var errno syscall.Errno
		errors.As(err, &errno)
		log.record(lifecycleRecord{Event: "host_service_error", Reason: "listen_failed", Errno: errno})
		return fmt.Errorf("listen for MCP Streamable HTTP on %q: %w", listen, err)
	}
	// A private acknowledgement to the spawning attachment proves which child
	// acquired the listener. Authentication still takes place over MCP.
	if temporaryHost {
		if _, err := os.Stdout.Write([]byte{attachmentHostBound}); err != nil {
			_ = listener.Close()
			return fmt.Errorf("acknowledge temporary Host listener: %w", err)
		}
	}
	return serveMCPHTTP(ctx, registry, listener, path, store, temporaryHost, stderr, false, gui, application)
}

// serveMCPHTTP takes ownership of a bound listener. SSH reserves its local
// sharing endpoint before opening a remote shell, then reuses this Host path.
// closeOnCancel is used by a foreground SSH owner after closing its Sessions:
// remaining client connections have no live Session to finish and are closed
// immediately. Standalone MCP Hosts retain their graceful shutdown behavior.
func serveMCPHTTP(ctx context.Context, registry *tool.Registry, listener net.Listener, path string, store config.ClientStore, temporaryHost bool, stderr io.Writer, closeOnCancel bool, gui http.Handler, application *app.Application) error {
	handler, err := mcp.NewStreamableHTTPHandler(registry, version)
	if err != nil {
		closeErr := listener.Close()
		if closeErr != nil {
			return errors.Join(fmt.Errorf("create MCP Streamable HTTP handler: %w", err), fmt.Errorf("close MCP listener: %w", closeErr))
		}
		return fmt.Errorf("create MCP Streamable HTTP handler: %w", err)
	}
	if _, err := store.LoadOrCreateLocalClientToken(); err != nil {
		_ = listener.Close()
		return err
	}
	credentials := application.HostCredentials(store)
	authenticate := func(next http.Handler) http.Handler { return requireClientToken(credentials, next) }
	mux := http.NewServeMux()
	tracker := app.NewAgentActivityTracker()
	observed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if application != nil {
			ctx = application.CaptureMasterValve(ctx)
		}
		handler.ServeHTTP(w, r.WithContext(app.WithAgentActivityTracker(ctx, tracker)))
	})
	terminal := advertiseHostLifetime(temporaryHost, observed)
	mux.Handle(path, requireHTTPIdentity(credentials, "Bearer", "agent", terminal))
	mux.Handle(operatorPath(path), requireHTTPIdentity(credentials, operatorScheme, "user", terminal))
	if path != guiapi.AgentsPath {
		mux.Handle(guiapi.AgentsPath, authenticate(guiapi.AgentHandler(credentials)))
	}
	if application != nil && path != guiapi.SessionAccessPath {
		mux.Handle(guiapi.SessionAccessPath, authenticate(guiapi.SessionAccessHandler(application, store)))
	}
	if application != nil && path != guiapi.ValvePath {
		mux.Handle(guiapi.ValvePath, authenticate(guiapi.ValveHandler(application)))
	}
	if application != nil && path != guiapi.CollaborationPath {
		mux.Handle(guiapi.CollaborationPath, authenticate(guiapi.CollaborationHandler(application, store)))
	}
	if path != guiapi.AgentActivityPath {
		var listTransfers func(context.Context) ([]app.TransferSummary, error)
		if application != nil {
			listTransfers = application.ListFileTransfers
		}
		mux.Handle(guiapi.AgentActivityPath, authenticate(guiapi.AgentActivityHandler(store, tracker, listTransfers)))
	}
	// Preserve every existing custom MCP path, including a collision with this
	// optional management endpoint. Each Host supplies its supported routes.
	if gui != nil {
		if application != nil && path != LocalSSHFilePath {
			mux.Handle(LocalSSHFilePath, authenticate(requireDesktopManagement(NewLocalSSHFileHandler(application))))
		}
		for _, route := range []string{guiapi.SSHPath, guiapi.SSHConfirmPath, guiapi.SerialProfilesPath, guiapi.ResizePath, guiapi.BackgroundPath, guiapi.ReleasePath, guiapi.FileTransferReloadPath, guiapi.FileGrantImportPath, guiapi.ChannelBindingPath, guiapi.ChannelTerminalAccessPath, guiapi.ChannelLoginPolicyPath, guiapi.ChannelBusinessPolicyPath, guiapi.BusinessGrantsPath} {
			if path != route {
				mux.Handle(route, authenticate(requireDesktopManagement(gui)))
			}
		}
	}
	server := &http.Server{Handler: mux}
	endpoint := httpEndpoint(listener.Addr().String(), path)
	if !isLoopbackListen(listener.Addr().String()) {
		fmt.Fprintln(stderr, "Warning: MCP server is exposed to the network.")
		fmt.Fprintln(stderr, "Remote clients may control terminal sessions.")
		fmt.Fprintln(stderr, "Use only on a trusted network.")
	}
	log, _ := ctx.Value(hostLifecycleKey{}).(*hostLifecycle)
	log.record(lifecycleRecord{Event: "host_started", Reason: "listening"})
	fmt.Fprintf(stderr, "MCP Streamable HTTP listening on %s\n", endpoint)
	fmt.Fprintln(stderr, "Agent MCP requires an Agent Bearer credential. CLI and desktop operator access use a separate authenticated route.")

	stopShutdown := make(chan struct{})
	shutdownDone := make(chan error, 1)
	go func() {
		select {
		case <-ctx.Done():
			if closeOnCancel {
				shutdownDone <- server.Close()
				return
			}
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			shutdownErr := server.Shutdown(shutdownCtx)
			cancel()
			if shutdownErr != nil {
				shutdownErr = errors.Join(shutdownErr, server.Close())
			}
			shutdownDone <- shutdownErr
		case <-stopShutdown:
			shutdownDone <- nil
		}
	}()
	err = server.Serve(listener)
	close(stopShutdown)
	shutdownErr := <-shutdownDone
	if shutdownErr != nil {
		log.record(lifecycleRecord{Event: "host_cleanup_error", Reason: "http_shutdown"})
		return fmt.Errorf("shutdown MCP Streamable HTTP: %w", shutdownErr)
	}
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) || errors.Is(ctx.Err(), context.Canceled) {
		return nil
	}
	log.record(lifecycleRecord{Event: "host_service_error", Reason: "serve_failed"})
	return fmt.Errorf("serve MCP Streamable HTTP: %w", err)
}

// advertiseHostLifetime lets every authenticated client distinguish an
// attachment-owned Host from a separately started persistent Host. The header
// is emitted on every MCP response because clients may connect after the owner.
func advertiseHostLifetime(temporary bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if temporary {
			response.Header().Set(httpHostLifetimeHeader, httpHostLifetimeAttachment)
		}
		next.ServeHTTP(response, request)
	})
}

// httpEndpoint formats a listener address and path as a client-ready HTTP URL.
func httpEndpoint(listen, path string) string {
	return "http://" + listen + path
}

// isLoopbackListen reports whether a bound listener accepts only local clients.
// The listener address, rather than the original flag value, is used so aliases
// such as localhost are judged after the operating system resolves them.
func isLoopbackListen(listen string) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// newMCPRegistryForApplication shares one authority across Host adapters.
func newMCPRegistryForApplication(application *app.Application) (*tool.Registry, error) {
	registry := tool.NewRegistry()
	tools, err := terminal.NewTools(application)
	if err != nil {
		return nil, fmt.Errorf("create terminal tools: %w", err)
	}
	for _, registered := range tools {
		if err := registry.Register(registered); err != nil {
			return nil, fmt.Errorf("register terminal tool %q: %w", registered.Name(), err)
		}
	}
	return registry, nil
}

// resolveMCPConnectionPolicy applies the documented MCP precedence: an
// explicitly supplied CLI policy overrides the configured policy, and an
// omitted configuration field resolves to the safe ask default.
func resolveMCPConnectionPolicy(file config.File, override string, overrideSet bool) (connectionpolicy.Policy, error) {
	if overrideSet {
		return connectionpolicy.Parse(override)
	}
	return file.ConnectionPolicy()
}

// newSerialDeviceRegistry adapts the existing port lister to generic discovery
// without introducing a dependency from Device Registry to serial Transport.
// Enumerating devices never opens a serial port or creates a terminal Session.
func newSerialDeviceRegistry(listPorts func() ([]serialtransport.Port, error)) (*device.Registry, error) {
	return newSerialDeviceRegistryWithStore(listPorts, nil)
}

// newSerialDeviceRegistryWithStateStore gives MCP discovery persistent device
// identities while retaining the transport-neutral Registry boundary.
func newSerialDeviceRegistryWithStateStore(listPorts func() ([]serialtransport.Port, error), store *device.StateStore) (*device.Registry, error) {
	return newSerialDeviceRegistryWithStore(listPorts, store)
}

// newSerialDeviceRegistryWithStore adapts the existing port lister to generic
// discovery. A nil store is used only by unit tests that exercise discovery
// independently from persistence.
func newSerialDeviceRegistryWithStore(listPorts func() ([]serialtransport.Port, error), store *device.StateStore) (*device.Registry, error) {
	if listPorts == nil {
		return nil, errors.New("serial port lister must not be nil")
	}
	scanner := device.ScannerFunc(func(ctx context.Context) ([]device.Endpoint, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ports, err := listPorts()
		if err != nil {
			return nil, fmt.Errorf("list serial ports: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		endpoints := make([]device.Endpoint, 0, len(ports))
		for _, port := range ports {
			endpoints = append(endpoints, device.Endpoint{
				Transport: "serial",
				Endpoint:  port.Name,
				Metadata: device.SerialMetadata{
					VID:          port.VID,
					PID:          port.PID,
					USBSerial:    port.USBSerial,
					Manufacturer: port.Manufacturer,
					Product:      port.Product,
					USBPath:      port.USBPath,
				},
			})
		}
		return endpoints, nil
	})
	if store == nil {
		return device.NewRegistry(scanner)
	}
	return device.NewRegistryWithStateStore(scanner, store)
}

// runSerial resolves a serial profile, establishes its Session, and bridges
// terminal input and output. It owns local console setup and cleanup but leaves
// byte transport and receive buffering to Session and Serial Transport.
func runSerial(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession app.SerialSessionOpener) (err error) {
	return runSerialWithTarget(ctx, args, input, output, newSession, "")
}

// runSerialWithTarget performs a direct serial connection and optionally
// prints the selected target after connecting. connect supplies that target,
// while the serial command intentionally retains its established output.
func runSerialWithTarget(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession app.SerialSessionOpener, target string) (err error) {
	flags := flag.NewFlagSet("serial", flag.ContinueOnError)
	presentationOptions := defineTerminalFlags(flags)
	flags.SetOutput(output)
	port := flags.String("port", "", "serial port name, for example COM3")
	baudRate := flags.Int("baud", 115200, "serial baud rate")
	dataBits := flags.Int("data-bits", 8, "serial data bits: 5, 6, 7, or 8")
	parity := flags.String("parity", string(serialtransport.ParityNone), "serial parity: none, odd, even, mark, or space")
	stopBits := flags.String("stop-bits", string(serialtransport.StopBitsOne), "serial stop bits: 1, 1.5, or 2")
	flowControl := flags.String("flow-control", string(serialtransport.FlowControlNone), "serial flow control: none, software (XON/XOFF), or hardware (RTS/CTS)")
	wake := flags.Bool("wake", false, "send one carriage return after connecting to an already-open shell with no prompt")
	highlightEnabled := flags.Bool("highlight", true, "apply semantic colors to plain terminal text")
	profileName := flags.String("profile", "", "named serial profile to use")
	configPath := flags.String("config", "", "path to a TOML configuration file")
	saveName := flags.String("save", "", "save the resolved settings as a named serial profile")
	help := flags.Bool("help", false, "show help and exit")
	shortHelp := flags.Bool("h", false, "show help and exit")
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm serial [--profile NAME] [--port PORT] [options]")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "By default, connecting does not send any characters to the serial device.")
		fmt.Fprintln(output, "Use --wake when an already-open shell has no output prompt.")
		fmt.Fprintln(output, "During a connection, Ctrl+] t toggles local shell-prompt timestamps.")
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
	timestamps, err := presentationOptions.resolve(flags, *configPath, *profileName, !flagWasProvided(flags, "port") && target == "", highlightEnabled)
	if err != nil {
		return err
	}
	codec, err := presentationOptions.codec()
	if err != nil {
		return err
	}
	bar := newConsoleStatusBar(input, output, presentationOptions.statusBar)
	originalOutput := output
	if bar != nil {
		output = bar
	}
	defer func() {
		if closeErr := bar.Close(); err == nil {
			err = closeErr
		}
	}()
	renderer := resolveHighlightRenderer(*highlightEnabled && !codec.hex, originalOutput, output)
	var outputMu sync.Mutex
	promptTimestamps := newPromptTimestampRenderer(terminalOutputWriter(output, renderer), terminalOutputFlusher(renderer), time.Now)
	promptTimestamps.enabled = timestamps
	writeLocalOutput := func(data []byte) error {
		outputMu.Lock()
		defer outputMu.Unlock()
		if err := promptTimestamps.Flush(); err != nil {
			return err
		}
		return writeAll(output, data)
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
	if flagWasProvided(flags, "save") {
		if strings.TrimSpace(*saveName) == "" {
			return errors.New("serial profile name for --save must not be empty")
		}
	}
	sessionCtx, cancel := context.WithCancel(app.WithLocalOperator(ctx))
	defer cancel()

	application, err := newCLISerialApplication(newSession)
	if err != nil {
		return err
	}
	opened, err := application.OpenSerial(sessionCtx, app.OpenSerialRequest{
		Profile:    *profileName,
		ConfigPath: *configPath,
		Overrides:  serialOverrides(flags, port, baudRate, dataBits, parity, stopBits, flowControl, wake),
		Save:       strings.TrimSpace(*saveName),
	})
	if err != nil {
		return formatCLISerialOpenError(err, *configPath)
	}
	terminal := applicationSession{application: application, identifier: opened.Info.ID, ctx: sessionCtx}
	rawInput, stopInputEcho, err := terminalinput.MakeRaw(input)
	if err != nil {
		_, _ = application.CloseSession(context.WithoutCancel(sessionCtx), opened.Info.Metadata.Reference)
		return fmt.Errorf("configure console input: %w", err)
	}
	input = rawInput
	var inputDone <-chan struct{}
	defer func() {
		// Stop new input dispatch first, then close the Session so an active
		// transport Write is interrupted. Waiting for the dispatcher before
		// restoring the console guarantees no command-owned goroutine can write
		// terminal output after runSerialWithTarget returns.
		cancel()
		_, closeErr := application.CloseSession(context.WithoutCancel(sessionCtx), opened.Info.Metadata.Reference)
		if inputDone != nil {
			<-inputDone
		}
		restoreErr := stopInputEcho()
		if restoreErr != nil && err == nil {
			err = fmt.Errorf("restore console input: %w", restoreErr)
		} else if closeErr != nil && err == nil {
			err = fmt.Errorf("close serial port %q: %w", opened.Profile.Port, closeErr)
		}
	}()
	if err := writeConnectionStatus(output, opened.Profile.Port, opened.Profile.BaudRate); err != nil {
		return fmt.Errorf("write connection status: %w", err)
	}
	if target != "" {
		if err := writeTargetStatus(output, target); err != nil {
			return fmt.Errorf("write target status: %w", err)
		}
	}
	if presentationOptions.description != "" {
		if err := writeLocalOutput([]byte("Description: " + presentationOptions.description + "\r\n")); err != nil {
			return err
		}
	}
	stopStatus := runStatusBar(sessionCtx, bar, func(context.Context) (string, error) {
		mode := "private serial; shared control unavailable"
		if codec.hex {
			mode = "HEX read-only; " + mode
		}
		return opened.Profile.Port + " | " + mode + " | Ctrl+] q: exit", nil
	}, cancel)
	defer stopStatus()
	// Input has an independent goroutine because a blocked serial Write must not
	// delay output forwarding. Session's dedicated reader and bounded buffer keep
	// an independently slow stdout consumer from blocking serial Read. Raw mode
	// leaves control bytes available to the shared interactive controller, which
	// forwards Ctrl+C to the remote Session and reserves only the escape prefix
	// for ChannelTerm-local commands.
	inputFinished := make(chan struct{})
	inputDone = inputFinished
	go func() {
		defer close(inputFinished)
		forwardInputWithPromptTimestampContext(sessionCtx, input, encodedTerminalWriter{target: terminal, codec: codec}, originalOutput, writeLocalOutput, togglePromptTimestamps, cancel)
	}()

	cursor := session.OutputCursor(0)
	lastOutputEndedLine := true
	stopFlush := startPresentationFlush(sessionCtx, &outputMu, promptTimestamps, renderer, cancel)
	defer func() {
		if flushErr := stopFlush(); err == nil && flushErr != nil {
			err = flushErr
		}
	}()
	for {
		chunk, err := terminal.ReadOutput(sessionCtx, cursor, 32*1024)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				if flushErr := stopFlush(); flushErr != nil {
					return flushErr
				}
				if flushErr := flushTerminalOutput(); flushErr != nil {
					return fmt.Errorf("flush serial output: %w", flushErr)
				}
				if err := writeDisconnectStatusWriter(writeLocalOutput, lastOutputEndedLine); err != nil {
					return fmt.Errorf("write disconnect status: %w", err)
				}
				return nil
			}
			return fmt.Errorf("read serial output: %w", err)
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
		if err := writeTerminalOutput(chunk.Data); err != nil {
			return fmt.Errorf("write serial output: %w", err)
		}
		lastOutputEndedLine = chunk.Data[len(chunk.Data)-1] == '\n'
	}
}

// terminalOutputWriter returns a local-output writer that optionally applies
// ANSI highlighting. The raw bytes remain owned by Session and are never
// altered before MCP or other consumers read them.
func terminalOutputWriter(output io.Writer, renderer *highlight.Renderer) func([]byte) error {
	if renderer == nil {
		return func(data []byte) error { return writeAll(output, data) }
	}
	return func(data []byte) error {
		_, err := renderer.Write(data)
		return err
	}
}

// terminalOutputFlusher returns orderly-disconnect cleanup for a renderer that
// may retain one incomplete safe line while waiting for a terminal delimiter.
func terminalOutputFlusher(renderer *highlight.Renderer) func() error {
	if renderer == nil {
		return func() error { return nil }
	}
	return renderer.Flush
}

// runConnect resolves a target emitted by list and opens that local endpoint
// in this CLI process. It does not attach to an MCP Session; attach remains the
// command for a Session owned by a running MCP host.
func runConnect(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession app.SerialSessionOpener, listPorts func() ([]serialtransport.Port, error)) error {
	return runConnectWithResolver(ctx, args, input, output, newSession, func(_ context.Context, target string) (string, error) {
		return resolveSerialTarget(target, listPorts)
	})
}

// runApplicationConnect resolves a target through Application before applying
// CLI-only serial flags and rendering the local interactive session.
func runApplicationConnect(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession app.SerialSessionOpener) error {
	return runConnectWithResolver(ctx, args, input, output, newSession, func(ctx context.Context, target string) (string, error) {
		application, err := app.New(app.Dependencies{Manager: session.NewManager()})
		if err != nil {
			return "", err
		}
		return application.ResolveSerialTarget(ctx, target)
	})
}

// runConnectWithResolver keeps target discovery a Core use case while leaving
// CLI syntax validation and command rendering in the adapter.
func runConnectWithResolver(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession app.SerialSessionOpener, resolve func(context.Context, string) (string, error)) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		writeConnectUsage(output)
		return nil
	}
	if len(args) == 0 {
		writeConnectUsage(output)
		return errors.New("connect requires a serial target; run channelterm list --transport serial")
	}
	if strings.HasPrefix(args[0], "-") {
		writeConnectUsage(output)
		return fmt.Errorf("connect target must be first, got %q", args[0])
	}
	if err := rejectConnectPortOverride(args[1:]); err != nil {
		return err
	}
	port, err := resolve(ctx, args[0])
	if err != nil {
		return err
	}
	serialArgs := make([]string, 0, len(args)+1)
	serialArgs = append(serialArgs, "--port", port)
	serialArgs = append(serialArgs, args[1:]...)
	return runSerialWithTarget(ctx, serialArgs, input, output, newSession, port)
}

// writeConnectUsage documents the distinct lifetimes of direct targets and
// MCP Sessions so a short reference cannot imply that a local process can
// attach to a Session owned by another process.
func writeConnectUsage(output io.Writer) {
	fmt.Fprintln(output, "Usage: channelterm connect TARGET [serial options]")
	fmt.Fprintln(output)
	fmt.Fprintln(output, "Connect directly to a serial target listed by channelterm list, for example COM8 or /dev/ttyUSB0.")
	fmt.Fprintln(output, "Use channelterm attach SER-1 only for an existing MCP-managed Session.")
	fmt.Fprintln(output, "The target must be first; --port is selected by TARGET and cannot be overridden.")
}

// rejectConnectPortOverride prevents a displayed target and a later --port
// value from disagreeing about which hardware this invocation opens.
func rejectConnectPortOverride(args []string) error {
	for _, arg := range args {
		if arg == "--port" || strings.HasPrefix(arg, "--port=") {
			return errors.New("connect selects the serial port from TARGET; remove --port")
		}
	}
	return nil
}

// resolveSerialTarget scans only for the requested operating-system endpoint
// before connecting, ensuring the displayed device is still present.
func resolveSerialTarget(target string, listPorts func() ([]serialtransport.Port, error)) (string, error) {
	if listPorts == nil {
		return "", errors.New("serial target lister must not be nil")
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return "", errors.New("serial target must not be empty")
	}
	ports, err := listPorts()
	if err != nil {
		return "", fmt.Errorf("list serial targets: %w", err)
	}
	for _, port := range ports {
		if serialtransport.SamePortName(port.Name, target) {
			return port.Name, nil
		}
	}
	return "", fmt.Errorf("serial target %q is not present; run channelterm list --transport serial", target)
}

// serialOverrides retains only flags the user actually supplied. This avoids a
// CLI default value silently overriding a value inherited from a saved profile.
func serialOverrides(flags *flag.FlagSet, port *string, baudRate, dataBits *int, parity, stopBits, flowControl *string, wake *bool) config.SerialOverrides {
	overrides := config.SerialOverrides{}
	if flagWasProvided(flags, "port") {
		overrides.Port = port
	}
	if flagWasProvided(flags, "baud") {
		overrides.BaudRate = baudRate
	}
	if flagWasProvided(flags, "data-bits") {
		overrides.DataBits = dataBits
	}
	if flagWasProvided(flags, "parity") {
		overrides.Parity = parity
	}
	if flagWasProvided(flags, "stop-bits") {
		overrides.StopBits = stopBits
	}
	if flagWasProvided(flags, "flow-control") {
		overrides.FlowControl = flowControl
	}
	if flagWasProvided(flags, "wake") {
		overrides.Wake = wake
	}
	return overrides
}

// flagWasProvided distinguishes an omitted flag from a flag set to its default
// value, which flag.FlagSet otherwise represents identically to callers.
func flagWasProvided(flags *flag.FlagSet, name string) bool {
	provided := false
	flags.Visit(func(flag *flag.Flag) {
		if flag.Name == name {
			provided = true
		}
	})
	return provided
}

// interspersedFlagArgs moves options and their values before positionals so
// flag.FlagSet can parse either order. -- ends option recognition.
func interspersedFlagArgs(flags *flag.FlagSet, args []string) ([]string, error) {
	var options, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positional = append(positional, arg)
			continue
		}
		options = append(options, arg)
		name, _, inline := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if name == "help" || name == "h" {
			continue
		}
		option := flags.Lookup(name)
		if option == nil {
			return nil, fmt.Errorf("unknown option %q", arg)
		}
		boolean, isBoolean := option.Value.(interface{ IsBoolFlag() bool })
		if !inline && !(isBoolean && boolean.IsBoolFlag()) {
			i++
			if i == len(args) {
				return nil, fmt.Errorf("option %s requires a value", arg)
			}
			options = append(options, args[i])
		}
	}
	return append(append(options, "--"), positional...), nil
}

// writeConnectionStatus writes local status with explicit CRLF delimiters so
// terminal raw mode cannot leave subsequent messages at a stale column.
func writeConnectionStatus(output io.Writer, port string, baudRate int) error {
	// Raw mode disables the local terminal's automatic LF-to-CRLF conversion.
	// This status is local CLI output, unlike serial RX data, so it must include
	// explicit CRLF delimiters to keep subsequent local lines at column zero.
	return writeAll(output, []byte(fmt.Sprintf("Connected: %s @ %d\r\nNo wake character sent by default; use --wake for an idle shell without a prompt.\r\nEscape: Ctrl+]  |  Help: Ctrl+] ?  |  Prompt time: Ctrl+] t\r\n", port, baudRate)))
}

// writeTargetStatus prints the operating-system endpoint selected for this
// direct connection without exposing an internal Session ID.
func writeTargetStatus(output io.Writer, target string) error {
	return writeAll(output, []byte(fmt.Sprintf("Target: %s\r\n", target)))
}

// writeDisconnectStatus keeps local status separate from unmodified remote
// bytes by adding a line break only after unterminated remote output.
func writeDisconnectStatus(output io.Writer, lastOutputEndedLine bool) error {
	return writeDisconnectStatusWriter(func(data []byte) error { return writeAll(output, data) }, lastOutputEndedLine)
}

// writeDisconnectStatusWriter keeps disconnect output ordered with concurrent
// local escape help and remote terminal writes through one caller-owned writer.
func writeDisconnectStatusWriter(writeLocal func([]byte) error, lastOutputEndedLine bool) error {
	// Serial output is forwarded unchanged, so the CLI remembers whether its
	// final byte already ended a line. The optional prefix keeps a local shell
	// prompt from joining an unterminated remote line without adding a blank
	// line after normally terminated output.
	if !lastOutputEndedLine {
		if err := writeLocal([]byte("\r\n")); err != nil {
			return err
		}
	}
	return writeLocal([]byte("Disconnected.\r\n"))
}

// printVersion emits version and build provenance in a stable line-oriented
// format used by scripts and users.
func printVersion(output io.Writer) {
	fmt.Fprintf(output, "channelterm %s\n", version)
	fmt.Fprintf(output, "commit:   %s\n", buildCommit)
	fmt.Fprintf(output, "built:    %s\n", buildTime)
	fmt.Fprintf(output, "go:       %s\n", runtime.Version())
	fmt.Fprintf(output, "platform: %s/%s\n", runtime.GOOS, runtime.GOARCH)
}

// newCLISerialApplication composes the direct CLI's private Manager and serial opener.
func newCLISerialApplication(open app.SerialSessionOpener) (*app.Application, error) {
	return app.New(app.Dependencies{
		Manager: session.NewManager(),
		Serial:  app.SerialDependencies{OpenSession: open},
	})
}

// listSerialPorts creates a short-lived Application for read-only local
// discovery. The Manager is never populated; port enumeration remains a Core
// use case rather than a CLI call to the Serial implementation.
func listSerialPorts(ctx context.Context) ([]serialtransport.Port, error) {
	application, err := app.New(app.Dependencies{Manager: session.NewManager()})
	if err != nil {
		return nil, err
	}
	return application.ListSerialPorts(ctx)
}

// applicationSession adapts one Application-managed Session to the local CLI
// I/O loop. It never exposes or owns the underlying Session; each operation
// crosses the Application boundary so CLI cannot bypass Core use cases.
type applicationSession struct {
	application *app.Application
	identifier  string
	ctx         context.Context
}

// ReadOutput waits for output through Application while preserving the CLI's
// private cursor ownership.
func (s applicationSession) ReadOutput(ctx context.Context, next session.OutputCursor, maxBytes int) (session.OutputChunk, error) {
	return s.application.ReadSession(ctx, s.identifier, &next, maxBytes)
}

// Write forwards local input through Application as an atomic Session write.
func (s applicationSession) Write(request session.WriteRequest) (int, error) {
	return s.application.WriteSession(s.ctx, s.identifier, request)
}

// formatCLISerialOpenError preserves the direct CLI guidance for a missing
// port while all profile resolution and Session creation stay in internal/core/app.
func formatCLISerialOpenError(err error, configuredPath string) error {
	if errors.Is(err, config.ErrProfileNotFound) {
		return fmt.Errorf("resolve serial configuration %q: %w", cliSerialConfigPath(configuredPath), rootCause(err))
	}
	if errors.Is(err, config.ErrSerialPortRequired) {
		return fmt.Errorf("%w; select a saved serial profile beside %q or pass --port", err, cliSerialConfigPath(configuredPath))
	}
	return err
}

// cliSerialConfigPath resolves the user-visible path only for CLI error
// guidance. Application owns loading and does not depend on this presentation detail.
func cliSerialConfigPath(configuredPath string) string {
	if configuredPath != "" {
		return configuredPath
	}
	path, err := config.DefaultPath()
	if err != nil {
		return configuredPath
	}
	return path
}

// rootCause removes application context when preserving a pre-existing CLI
// error format that names the configuration file at its own adapter boundary.
func rootCause(err error) error {
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return err
		}
		err = next
	}
}

// forwardInput runs independently of output forwarding so a blocked Session
// write cannot stop receive display. It applies the protocol-neutral escape
// controller before writing remote bytes, keeping local CLI commands out of
// every Transport implementation.
func forwardInput(input io.Reader, terminal interface {
	Write(session.WriteRequest) (int, error)
}, writeLocal func([]byte) error, cancel context.CancelFunc) {
	forwardInputWithPromptTimestampContext(context.Background(), input, terminal, nil, writeLocal, nil, cancel)
}

// forwardInputWithPromptTimestamp adds local prompt-timestamp control to the
// normal input bridge. togglePromptTimestamp changes only the caller-owned
// presentation state and is never sent through Session.Write.
func forwardInputWithPromptTimestamp(input io.Reader, terminal interface {
	Write(session.WriteRequest) (int, error)
}, writeLocal func([]byte) error, togglePromptTimestamp func() error, cancel context.CancelFunc) {
	forwardInputWithPromptTimestampContext(context.Background(), input, terminal, nil, writeLocal, togglePromptTimestamp, cancel)
}

// forwardInputWithPromptTimestampContext stops dispatching as soon as ctx is
// cancelled. The input pump isolates a potentially non-cancellable Read so the
// dispatcher can finish before its command returns and releases Session/output
// ownership.
func forwardInputWithPromptTimestampContext(ctx context.Context, input io.Reader, terminal interface {
	Write(session.WriteRequest) (int, error)
}, console io.Writer, writeLocal func([]byte) error, togglePromptTimestamp func() error, cancel context.CancelFunc) {
	controller := interactive.NewController(interactive.DefaultEscapeByte)
	pump := newAttachInputPumpContext(ctx, input)
	for {
		result, ok := pump.next(ctx)
		if !ok || result.err != nil || len(result.data) == 0 {
			return
		}
		if err := ctx.Err(); err != nil {
			return
		}
		for _, action := range controller.Process(result.data) {
			if err := ctx.Err(); err != nil {
				return
			}
			switch action.Kind {
			case interactive.ActionRemote:
				if writeErr := writeSession(terminal, session.ActorUser, action.Data); writeErr != nil {
					if ctx.Err() != nil {
						return
					}
					if writeLocal == nil || writeLocal(writeFailureText(writeErr)) != nil {
						cancel()
						return
					}
					continue
				}
			case interactive.ActionEscapePending:
				if writeLocal == nil || writeLocal(escapePendingText) != nil {
					cancel()
					return
				}
			case interactive.ActionCancelEscape:
				if writeLocal == nil || writeLocal(escapeCancelledText) != nil {
					cancel()
					return
				}
			case interactive.ActionQuit:
				cancel()
				return
			case interactive.ActionHelp:
				if writeLocal == nil || writeLocal(localEscapeHelp(console)) != nil {
					cancel()
					return
				}
			case interactive.ActionTogglePromptTimestamp:
				if togglePromptTimestamp == nil || togglePromptTimestamp() != nil {
					cancel()
					return
				}
			case interactive.ActionTakeControl, interactive.ActionAllowAI, interactive.ActionControlResult:
				if writeLocal != nil {
					_ = writeLocal([]byte("\r\n[ChannelTerm] Control actions require the shared attach input dispatcher.\r\n"))
				}
			case interactive.ActionFileTransfer:
				if writeLocal == nil || writeLocal(fileTransferUnavailableText) != nil {
					cancel()
					return
				}
			case interactive.ActionUnknownEscape:
				if writeLocal == nil || writeLocal(unknownEscapeText(action.Command)) != nil {
					cancel()
					return
				}
			}
		}
	}
}

// escapePendingText confirms locally that Ctrl+] entered escape mode. Its
// leading and trailing line breaks keep it readable beside unstructured remote
// terminal output; it is never sent to the remote Session.
var escapePendingText = []byte("\r\n[ChannelTerm] Escape: q quit | ? help | ] send Ctrl+] | f file transfer | i take control | a allow AI | r control result | t prompt time | Esc cancel\r\n")

// writeFailureText renders a remote-write failure locally. In particular, a
// file-transfer lease remains visible to an attached human without detaching
// the reader, so input can resume when the owner releases its lease.
func writeFailureText(err error) []byte {
	return []byte("\r\n[ChannelTerm] write failed: " + err.Error() + "\r\n")
}

// escapeCancelledText confirms that Esc returned this CLI to normal input
// mode. It is local presentation and never enters Session data.
var escapeCancelledText = []byte("\r\n[ChannelTerm] Escape cancelled\r\n")

// escapeHelpText is local CLI output and is never sent to the remote Session.
var escapeHelpText = []byte("\r\nChannelTerm escape commands:\r\n\r\n  q    Quit session\r\n  ?    Show this help\r\n  ]    Send Ctrl+] to remote\r\n  f    Open file transfer (attach)\r\n  i    Confirm takeover / cancel local transfer (attach)\r\n  a    Confirm allowing new AI operations (attach)\r\n  r    Query original takeover result (attach)\r\n  t    Toggle prompt timestamps\r\n  Esc  Cancel escape mode\r\n")

var fileTransferUnavailableText = []byte("\r\n[ChannelTerm] File transfer is available from shared attach only.\r\n")

// localEscapeHelp measures the displayed console on demand, including after a resize.
// A pipe or unavailable measurement keeps the ordinary help with no guessed geometry.
func localEscapeHelp(output io.Writer) []byte {
	console, ok := output.(*os.File)
	if !ok || console == nil {
		return escapeHelpText
	}
	size, _ := terminalinput.ReadSize(console)
	return escapeHelpForSize(size)
}

func escapeHelpForSize(size terminalinput.Size) []byte {
	if size.Columns == 0 || size.Rows == 0 {
		return escapeHelpText
	}
	return fmt.Appendf(append([]byte(nil), escapeHelpText...), "\r\nAt a Linux serial shell prompt, match this window with: stty cols %d rows %d\r\n", size.Columns, size.Rows)
}

// promptTimestampStatusText reports a CLI-local presentation setting. It is
// written only to the current terminal output and never enters Session data.
func promptTimestampStatusText(enabled bool) []byte {
	state := "OFF"
	if enabled {
		state = "ON"
	}
	return []byte(fmt.Sprintf("\r\n[ChannelTerm] Prompt timestamps: %s\r\n", state))
}

// unknownEscapeText explains a discarded local command without sending its
// byte to the remote endpoint, then leaves the controller in normal mode.
func unknownEscapeText(command byte) []byte {
	return []byte(fmt.Sprintf("\r\nUnknown escape command %q. Use Ctrl+] ? for help.\r\n", command))
}

// writeSession retries short successful writes so serial input is forwarded as
// a complete byte sequence instead of silently truncating it.
func writeSession(terminal interface {
	Write(session.WriteRequest) (int, error)
}, actor session.Actor, data []byte) error {
	for len(data) > 0 {
		n, err := terminal.Write(session.WriteRequest{Actor: actor, Data: data})
		if n > 0 {
			data = data[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

// writeAll applies the same complete-write guarantee to local output, where a
// short writer must not split status or received terminal data.
func writeAll(output io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := output.Write(data)
		if n > 0 {
			data = data[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}
