package command

import (
	"bufio"
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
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
	return RunWithInterrupts(ctx, args, input, stdout, stderr, nil)
}

// RunWithInterrupts routes one CLI invocation while treating process-level
// Console interruptions as local interactive input in shared serial, attach, and SSH windows.
// Other commands retain normal process-cancellation semantics for interrupts.
func RunWithInterrupts(ctx context.Context, args []string, input io.Reader, stdout, stderr io.Writer, interrupts <-chan os.Signal) error {
	if len(args) >= 2 && args[0] == "attach" && isNativeSerialTarget(args[1]) && stderr != nil {
		fmt.Fprintf(stderr, "channelterm attach %s is deprecated; use channelterm serial %s with the same options.\n", args[1], args[1])
	}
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

// cliSession adds connection establishment to the public Session operations
// used by the CLI. Core intentionally keeps Connect off the Session interface
// because a caller needs it only while constructing a new session.
type cliSession interface {
	session.Session
	Connect(context.Context) error
}

// serialSessionFactory keeps command parsing independent from physical serial
// opening so CLI behavior can be tested without a device.
type serialSessionFactory func(serialtransport.Config) (cliSession, error)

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
func runWithIO(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession serialSessionFactory) error {
	return runWithIOWithInterrupts(ctx, args, input, output, newSession, nil)
}

func runWithIOWithInterrupts(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession serialSessionFactory, interrupts <-chan os.Signal) error {
	return runWithDependenciesWithInterrupts(ctx, args, input, output, newSession, newMCPAttachSession, interrupts)
}

// runWithDependencies routes CLI commands with injectable connection factories.
//
// The separate attach factory keeps tests independent from a running MCP HTTP
// server while production attach clients still use the shared MCP host.
func runWithDependencies(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession serialSessionFactory, newAttach attachSessionFactory) error {
	return runWithDependenciesWithInterrupts(ctx, args, input, output, newSession, newAttach, nil)
}

func runWithDependenciesWithInterrupts(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession serialSessionFactory, newAttach attachSessionFactory, interrupts <-chan os.Signal) error {
	// The private cleanup command must run before normal CLI setup. A temporary
	// Windows helper invokes it after the installed parent executable exits.
	if len(args) > 0 && args[0] == "__uninstall-cleanup" {
		return runDeferredUninstallCleanup(args[1:])
	}
	if len(args) >= 2 && args[0] == "serial" && args[1] != "list" && !strings.HasPrefix(args[1], "-") {
		return runSerialTarget(ctx, args[1], args[2:], input, output, newSession, newAttach, interrupts)
	}
	if interrupts != nil && (len(args) == 0 || (args[0] != "attach" && args[0] != "ssh")) {
		var stop context.CancelFunc
		ctx, stop = cancelOnInterrupt(ctx, interrupts)
		defer stop()
	}
	if len(args) > 0 && args[0] == "setup" {
		return runSetupKey(ctx, args[1:], input, output)
	}
	if len(args) > 0 && args[0] == "rsp-client" {
		return runRSPClient(ctx, args[1:], input, output)
	}
	if len(args) > 0 && args[0] == "serial" {
		if len(args) == 1 {
			return runSerialOverview(ctx, output, listSerialPorts)
		}
		if args[1] == "list" {
			return runSerialPortList(ctx, args[2:], output, listSerialPorts)
		}
		return runSerial(ctx, args[1:], input, output, newSession)
	}
	if len(args) > 0 && args[0] == "ssh" {
		return runSSH(ctx, args[1:], input, output, interrupts)
	}
	if len(args) > 0 && (args[0] == "sftp" || args[0] == "scp") {
		return runSSHFiles(ctx, args[0], args[1:], input, output, app.RunSSHFiles)
	}
	if len(args) > 0 && args[0] == "connect" {
		return runApplicationConnect(ctx, args[1:], input, output, newSession)
	}
	if len(args) > 0 && args[0] == "attach" {
		return runAttachWithInterrupts(ctx, args[1:], input, output, newAttach, interrupts)
	}
	if len(args) > 0 && args[0] == "file" {
		return runFile(ctx, args[1:], output, newAttach)
	}
	if len(args) > 0 && (args[0] == "keep" || args[0] == "unkeep") {
		return runSessionCommand(ctx, args[0], args[1:], input, output)
	}
	if len(args) > 0 && args[0] == "close" {
		return runClose(ctx, args[1:], input, output)
	}
	if len(args) > 0 && args[0] == "events" {
		return runEvents(ctx, args[1:], output)
	}
	if len(args) > 0 && args[0] == "diagnostics" {
		return runDiagnostics(ctx, args[1:], output)
	}
	if len(args) > 0 && args[0] == "list" {
		return runListWithInput(ctx, args[1:], input, output)
	}
	if len(args) > 0 && args[0] == "gdb-list" {
		return runGDBList(ctx, args[1:], output, listMCPBridges)
	}
	if len(args) > 0 && args[0] == "mcp" {
		return runMCPWithInput(ctx, args[1:], input, output)
	}
	if len(args) > 0 && args[0] == "init" {
		return runInit(args[1:], input, output)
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
		fmt.Fprintln(output, "A shared terminal-session core for human and AI access.")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Commands:")
		fmt.Fprintln(output, "  diagnostics Export a Session diagnostic ZIP to this machine")
		fmt.Fprintln(output, "  attach  Attach to a Session hosted by local MCP HTTP")
		fmt.Fprintln(output, "  events  Stream structured events from a shared Session")
		fmt.Fprintln(output, "  file    Send or receive a file through a shared Session")
		fmt.Fprintln(output, "  keep / unkeep   Retain or release a detached shared Session")
		fmt.Fprintln(output, "  close    Close one shared Session on a local Host")
		fmt.Fprintln(output, "  gdb-list List external GDB bridge ports in an existing Host")
		fmt.Fprintln(output, "  help    Show this help message")
		fmt.Fprintln(output, "  init    Configure supported MCP clients")
		fmt.Fprintln(output, "  install Install ChannelTerm for the current user")
		fmt.Fprintln(output, "  list    List devices, profiles and sessions (-i manages shared Sessions)")
		fmt.Fprintln(output, "  mcp     Start the Session Host MCP server")
		fmt.Fprintln(output, "  rsp-client Connect external GDB to an authenticated RSP bridge")
		fmt.Fprintln(output, "  serial  List local ports and saved profiles, or open a shared or private serial port")
		fmt.Fprintln(output, "  setup   Prepare and display a ChannelTerm SSH login key")
		fmt.Fprintln(output, "  ssh     Open and share an SSH interactive shell, or list known targets")
		fmt.Fprintln(output, "  sftp    Transfer files and manage remote files over SFTP")
		fmt.Fprintln(output, "  scp     Transfer files using the legacy SCP protocol")
		fmt.Fprintln(output, "  uninstall Remove the current-user ChannelTerm installation")
		fmt.Fprintln(output, "  version Show the version")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Options:")
		flags.PrintDefaults()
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
func runInit(args []string, input io.Reader, output io.Writer) error {
	adapters, err := initmcp.NewAdapters(initmcp.Options{})
	if err != nil {
		return fmt.Errorf("initialize MCP client adapters: %w", err)
	}
	return runInitWithAdapters(args, input, output, adapters, loadHTTPAuthToken)
}

// runInitWithAdapters keeps init command tests independent from real user
// configuration while production uses the standard adapter locations.
func runInitWithAdapters(args []string, input io.Reader, output io.Writer, adapters []initmcp.Adapter, loadToken func() (string, error)) error {
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	flags.SetOutput(output)
	name := flags.String("name", "", "local registration suffix, e.g. imx6ull for channelterm_imx6ull")
	address := hostEndpointFlag(flags, "loopback HTTP Host to register")
	install := flags.Bool("mcp", false, "detect supported MCP clients and install the selected configuration")
	transportHelp := flags.Bool("mcp-help", false, "show MCP transport help and exit")
	show := flags.Bool("mcp-show", false, "print configuration examples for the selected transport")
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm init --mcp | --mcp-show [codex|claude|opencode|zoo] | --mcp-help [--name NAME] [--endpoint ADDRESS]")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Install or display ChannelTerm MCP client configurations.")
		fmt.Fprintln(output)
		flags.PrintDefaults()
		fmt.Fprintln(output)
		fmt.Fprintln(output, "Transport choices:")
		fmt.Fprintln(output, "  HTTP (default)  Connect clients to the shared ChannelTerm Host; multiple clients can share Sessions.")
		fmt.Fprintln(output, "                  Uses Streamable HTTP at http://127.0.0.1:37099/mcp by default and requires a Bearer token.")
		fmt.Fprintln(output, "  stdio           Each MCP client launches a local channelterm mcp child process over stdin/stdout.")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "  shared          stdio proxy to one local HTTP Host. Only host_start can request startup with user approval.")
		fmt.Fprintln(output, "MCP transport specification:")
		fmt.Fprintf(output, "  %s\n", mcpTransportDocsURL)
	}
	if len(args) >= 2 && args[0] == "--mcp-show" && !strings.HasPrefix(args[1], "-") {
		args = append(append([]string{"--mcp-show"}, args[2:]...), args[1])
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
	selected := adapters
	if *show {
		selectedAdapters, selectErr := selectMCPAdapters(adapters, flags.Arg(0))
		if selectErr != nil {
			return selectErr
		}
		selected = selectedAdapters
	}
	var registration string
	if flagWasProvided(flags, "name") {
		var err error
		registration, err = initmcp.RegistrationName(*name)
		if err != nil {
			return err
		}
	}
	local, err := localSSHHostEndpoint(*address)
	if err != nil {
		return errors.New("init --endpoint requires a loopback HTTP Host with a port and path")
	}
	transport, err := promptMCPTransport(input, output)
	if err != nil {
		return err
	}
	if transport == initmcp.TransportStdio && flagWasProvided(flags, "endpoint") {
		return errors.New("--endpoint cannot be used with stdio")
	}
	endpoint := initmcp.DefaultEndpoint()
	if transport == "shared" {
		endpoint.Args = append(endpoint.Args, "--transport", "stdio", "--shared")
		if flagWasProvided(flags, "endpoint") {
			endpoint.Args = append(endpoint.Args, "--endpoint", local.String())
		}
	}
	if transport == initmcp.TransportStreamableHTTP {
		token, err := loadToken()
		if err != nil {
			return fmt.Errorf("load shared HTTP authentication token: %w", err)
		}
		endpoint = initmcp.Endpoint{
			Transport: initmcp.TransportStreamableHTTP,
			URL:       local.String(),
			Headers:   map[string]string{"Authorization": "Bearer " + token},
		}
	}
	endpoint.Name = registration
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
		if transport == initmcp.TransportStreamableHTTP {
			fmt.Fprintln(output, "Shared HTTP configurations")
			fmt.Fprintln(output, "Warning: these configurations contain a local authentication credential.")
			fmt.Fprintln(output, "Do not share or commit this output.")
		} else {
			fmt.Fprintln(output, "Local stdio configurations")
		}
		for _, example := range rendered {
			fmt.Fprintf(output, "\n=== %s ===\n%s", example.name, example.config)
		}
		return nil
	}

	if registration != "" {
		fmt.Fprintf(output, "MCP registration: %s\n", registration)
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
		result, err := adapter.Install(endpoint)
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
	fmt.Fprintln(output, "  3) shared - stdio proxy to a shared local HTTP Host (host_start requires user approval)")
	fmt.Fprint(output, "Choice [1]: ")

	line, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read MCP transport selection: %w", err)
	}
	choice := strings.ToLower(strings.TrimSpace(line))
	switch choice {
	case "", "1", "http":
		return initmcp.TransportStreamableHTTP, nil
	case "3", "shared":
		return "shared", nil
	case "2", "stdio":
		return initmcp.TransportStdio, nil
	default:
		return "", fmt.Errorf("invalid MCP transport %q; choose 1/http, 2/stdio or 3/shared", choice)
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
	return nil, fmt.Errorf("unsupported MCP client %q; use codex, claude, opencode, or zoo", identifier)
}

// runMCP starts an MCP Server using the normal terminal Tool Registry.
//
// The command owns its Manager for process lifetime, while MCP adapters do not
// own Sessions. Stdio writes no status text because standard MCP clients reserve
// stdout for newline-delimited JSON-RPC; HTTP startup status is sent to stderr.
func runMCP(ctx context.Context, args []string, output io.Writer) (err error) {
	return runMCPWithInput(ctx, args, nil, output)
}

func runMCPWithInput(ctx context.Context, args []string, input io.Reader, output io.Writer) (err error) {

	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return runHostCommand(ctx, args, input, output)
	}
	return serveMCPCommand(ctx, args, input, output, os.Getenv(hostSourceEnv))
}

func serveMCPCommand(ctx context.Context, args []string, input io.Reader, output io.Writer, source string) (err error) {
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	flags.SetOutput(output)
	transport := flags.String("transport", "stdio", "MCP transport: stdio or http")
	shared := flags.Bool("shared", false, "forward stdio tools to a verified local HTTP Host. Only host_start can request startup with user approval")
	stop := flags.Bool("stop", false, "stop one verified local Host and all of its Sessions")
	endpoint := hostEndpointFlag(flags, "local Host for --stop or --shared")
	listen := flags.String("listen", defaultMCPListen, "HTTP listen address when --transport=http")
	path := flags.String("path", defaultMCPPath, "HTTP endpoint path when --transport=http")
	connectionPolicy := flags.String("connection-policy", "", "Discovery policy: ask, auto, or deny")
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm mcp [--transport stdio|http] [--listen ADDRESS] [--path PATH] [--connection-policy ask|auto|deny]")
		fmt.Fprintln(output)
		fmt.Fprintln(output, "       channelterm mcp --transport stdio --shared [--endpoint ADDRESS]")
		fmt.Fprintln(output, "       channelterm mcp --stop [--endpoint ADDRESS]")
		fmt.Fprintln(output, "       channelterm mcp start|stop|restart|status|doctor [--endpoint ADDRESS]")
		fmt.Fprintln(output, "       channelterm mcp status --watch")
		fmt.Fprintln(output, "       channelterm mcp list   (list, status and doctor accept --json)")
		fmt.Fprintln(output, "       channelterm mcp config show [--json] | config set idle-timeout|agent-idle-timeout|keep-detached|listen|path VALUE")
		fmt.Fprintln(output, "       channelterm mcp autostart enable|disable|status [--boot] [--json]")
		fmt.Fprintln(output, "Start a local background Host, restart an empty Host, or inspect verified local Hosts.")
		fmt.Fprintln(output, "On-demand Hosts disconnect on last window exit by default (idle-timeout 0), even during work.")
		fmt.Fprintln(output, "Removing Keep after the last window exits follows the same policy. Use a literal path such as /mcp for --path.")
		fmt.Fprintln(output, "On any on-demand Host, Agent-opened Sessions use agent-idle-timeout (default 300 seconds) until a terminal joins.")
		fmt.Fprintln(output, "Use Ctrl+] k before detaching to keep one Session. Ctrl+] q warns about active work. Config changes apply to the next Host.")
		fmt.Fprintln(output, "Start a Model Context Protocol server over standard I/O or Streamable HTTP.")
		fmt.Fprintln(output, "HTTP defaults to 127.0.0.1:37099/mcp and should only be exposed on a trusted network.")
		fmt.Fprintln(output, "HTTP 401 Unauthorized: check the selected Host and its Bearer token in the MCP client.")
		fmt.Fprintln(output)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flagWasProvided(flags, "stop") {
		specified := flagWasProvided(flags, "endpoint")
		if !*stop || flags.NArg() != 0 || flags.NFlag() > 2 || (!specified && flags.NFlag() != 1) {
			return errors.New("use mcp --stop alone or with --endpoint ADDRESS")
		}
		return manageLocalHost(ctx, "", *endpoint, specified, input, output)
	}
	if *shared {
		if flags.NArg() != 0 || !strings.EqualFold(strings.TrimSpace(*transport), "stdio") || flagWasProvided(flags, "listen") || flagWasProvided(flags, "path") || flagWasProvided(flags, "connection-policy") {
			return errors.New("--shared requires stdio and accepts only --endpoint")
		}
		local, err := localSSHHostEndpoint(*endpoint)
		if err != nil {
			return errors.New("--shared requires a loopback HTTP endpoint")
		}
		return runSharedProxy(ctx, local.String(), &protocol.StdioTransport{})
	}
	if flagWasProvided(flags, "endpoint") {
		return errors.New("mcp --endpoint requires --stop or --shared")
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected mcp argument %q", flags.Arg(0))
	}
	selectedTransport := strings.ToLower(strings.TrimSpace(*transport))
	if selectedTransport != "stdio" && selectedTransport != "http" {
		return fmt.Errorf("unsupported MCP transport %q; use stdio or http", *transport)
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
	configPath, err := config.DefaultPath()
	if err != nil {
		return fmt.Errorf("resolve MCP configuration path: %w", err)
	}
	file, err := config.LoadOrCreate(configPath)
	if err != nil {
		return fmt.Errorf("load MCP configuration: %w", err)
	}
	if !flagWasProvided(flags, "listen") && file.Host.Listen != "" {
		*listen = file.Host.Listen
	}
	if !flagWasProvided(flags, "path") && file.Host.Path != "" {
		endpointPath = file.Host.Path
	}
	resolvedPolicy, err := resolveMCPConnectionPolicy(file, *connectionPolicy, connectionPolicySet)
	if err != nil {
		return err
	}

	manager := session.NewManager()
	defer func() {
		if closeErr := manager.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("close MCP terminal sessions: %w", closeErr)
		}
	}()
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
	defer devices.Close()
	if err := devices.Start(ctx); err != nil {
		return fmt.Errorf("initialize device registry: %w", err)
	}
	application, err := newHostApplication(manager, devices, resolvedPolicy)
	if err != nil {
		return err
	}
	registry, err := registryForApplication(application)
	if err != nil {
		return err
	}
	if selectedTransport == "stdio" {
		return mcp.Run(ctx, registry, version, &protocol.StdioTransport{})
	}
	token, err := loadHTTPAuthToken()
	if err != nil {
		return err
	}
	temporaryHost := os.Getenv(internalTemporaryHostEnvVar) == "1"
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		return fmt.Errorf("listen for MCP Streamable HTTP on %q: %w", *listen, err)
	}
	var operator http.Handler
	if isLoopbackListen(listener.Addr().String()) {

		tlsConfig, err := localSSHTLS()
		if err != nil {
			listener.Close()
			return err
		}
		if err := registerLocalTools(registry, application, httpEndpoint(listener.Addr().String(), endpointPath)); err != nil {
			listener.Close()
			return err
		}
		var stopHost context.CancelFunc
		ctx, stopHost = context.WithCancel(ctx)
		defer stopHost()
		record := hostRecord{}
		if !temporaryHost {
			record = newHostRecord(listener.Addr().String(), endpointPath)
		}
		lifetime := newHostLifetime(application, file.Host, source)
		if !temporaryHost {
			registry, err = lifetime.track(registry)
			if err != nil {
				listener.Close()
				return err
			}
			if lifetime.automatic() {
				go lifetime.watch(ctx, stopHost)
			}
		}
		operator = &hostOperator{Handler: localOperatorHandler(ctx, application, tlsConfig, token, endpointPath, stopHost, record, lifetime), record: record}
	}
	return serveMCPHTTP(ctx, registry, listener, endpointPath, token, temporaryHost, os.Stderr, false, operator)
}

// loadHTTPAuthToken resolves one credential for both Host and built-in client
// use. The environment override supports remote Hosts without copying their
// token into the caller's default local credential file.
func loadHTTPAuthToken() (string, error) {
	return resolveHTTPAuthToken(config.LoadOrCreateHTTPAuthToken)
}

func resolveHTTPAuthToken(load func(string) (string, error)) (string, error) {
	if token := strings.TrimSpace(os.Getenv(httpAuthTokenEnvVar)); token != "" {
		if strings.ContainsAny(token, "\r\n \t") {
			return "", fmt.Errorf("%s must not contain whitespace", httpAuthTokenEnvVar)
		}
		return token, nil
	}
	path, err := config.DefaultHTTPAuthTokenPath()
	if err != nil {
		return "", err
	}
	return load(path)
}

// normalizeMCPPath validates the endpoint mounted for the HTTP MCP handler.
// A fixed leading slash avoids surprising relative routes in the standard HTTP
// mux and makes the printed endpoint directly usable by MCP clients.
func normalizeMCPPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" || !strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("MCP HTTP path must start with '/': %q", path)
	}
	// ServeMux interprets braces as patterns and panics on malformed ones.
	// Only mount literal paths. Check escaped segments before comparing
	// against the reserved operator route.
	if strings.ContainsAny(path, "{}?# \t\r\n") || strings.Contains(path, "//") || sameMCPPath(path, sshControlPath) {
		return "", fmt.Errorf("invalid or reserved MCP HTTP path: %q", path)
	}
	for _, segment := range strings.Split(path, "/") {
		decoded, err := url.PathUnescape(segment)
		if err != nil || decoded == "." || decoded == ".." || strings.ContainsAny(decoded, "\x00\r\n") {
			return "", fmt.Errorf("invalid MCP HTTP path segment: %q", segment)
		}
	}
	return path, nil
}

type hostOperator struct {
	http.Handler
	record hostRecord
}

// runMCPHTTP listens for Streamable HTTP MCP requests until ctx is cancelled.
//
// The HTTP server is stopped with a bounded graceful shutdown. The handler owns
// only temporary MCP request state; manager-owned terminal Sessions are closed
// by runMCP after this function returns.
func runMCPHTTP(ctx context.Context, registry *tool.Registry, listen, path, token string, temporaryHost bool, stderr io.Writer) error {
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("listen for MCP Streamable HTTP on %q: %w", listen, err)
	}
	return serveMCPHTTP(ctx, registry, listener, path, token, temporaryHost, stderr, false)
}

// closeUnusedConnections releases speculative client dials at Host shutdown.
// Shutdown can otherwise wait its entire grace period for a first HTTP header.
// Once a request starts, leave response delivery to normal graceful shutdown.
func closeUnusedConnections(ctx context.Context) func(net.Conn, http.ConnState) {
	var pending sync.Map
	return func(conn net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
			pending.Store(conn, stop)
		case http.StateActive, http.StateClosed:
			if stop, ok := pending.LoadAndDelete(conn); ok {
				stop.(func() bool)()
			}
		}
	}
}

// serveMCPHTTP takes ownership of a bound listener. SSH reserves its local
// sharing endpoint before opening a remote shell, then reuses this Host path.
// closeOnCancel is used by a foreground SSH owner after closing its Sessions:
// remaining client connections have no live Session to finish and are closed
// immediately. Standalone MCP Hosts retain their graceful shutdown behavior.
func serveMCPHTTP(ctx context.Context, registry *tool.Registry, listener net.Listener, path, token string, temporaryHost bool, stderr io.Writer, closeOnCancel bool, operator ...http.Handler) error {
	handler, err := mcp.NewStreamableHTTPHandler(registry, version)
	if err != nil {
		closeErr := listener.Close()
		if closeErr != nil {
			return errors.Join(fmt.Errorf("create MCP Streamable HTTP handler: %w", err), fmt.Errorf("close MCP listener: %w", closeErr))
		}
		return fmt.Errorf("create MCP Streamable HTTP handler: %w", err)
	}
	mux := http.NewServeMux()
	if len(operator) > 0 && operator[0] != nil {
		if path == sshControlPath {
			listener.Close()
			return errors.New("MCP path conflicts with local SSH setup path")
		}
		mux.Handle(sshControlPath, operator[0])
	}
	if len(operator) > 0 {
		if local, ok := operator[0].(*hostOperator); ok && local.record.Instance != "" {
			handler = pinHostInstance(local.record.Instance, handler)
		}
	}
	mux.Handle(path, requireBearerToken(token, advertiseHostLifetime(temporaryHost, handler)))
	if len(operator) > 0 {
		if local, ok := operator[0].(*hostOperator); ok && local.record.Instance != "" {
			cleanup, err := publishHost(local.record)
			if err != nil {
				listener.Close()
				return fmt.Errorf("register local Host: %w", err)
			}
			defer cleanup()
		}
	}
	server := &http.Server{Handler: mux}
	if len(operator) > 0 {
		if local, ok := operator[0].(*hostOperator); ok && local.record.Instance != "" {
			server.ConnState = closeUnusedConnections(ctx)
		}
	}
	endpoint := httpEndpoint(listener.Addr().String(), path)
	if !isLoopbackListen(listener.Addr().String()) {
		fmt.Fprintln(stderr, "Warning: MCP server is exposed to the network.")
		fmt.Fprintln(stderr, "Remote clients may control terminal sessions.")
		fmt.Fprintln(stderr, "Use only on a trusted network.")
	}
	fmt.Fprintf(stderr, "MCP Streamable HTTP listening on %s\n", endpoint)
	fmt.Fprintln(stderr, "HTTP authentication: Bearer token required.")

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
		return fmt.Errorf("shutdown MCP Streamable HTTP: %w", shutdownErr)
	}
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) || errors.Is(ctx.Err(), context.Canceled) {
		return nil
	}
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

// requireBearerToken rejects requests before the MCP handler allocates any
// protocol state. Constant-time comparison avoids leaking a valid token prefix.
func requireBearerToken(token string, next http.Handler) http.Handler {
	want := "Bearer " + token
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		got := request.Header.Get("Authorization")
		if len(got) != len(want) || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			response.Header().Set("WWW-Authenticate", "Bearer")
			// Keep the initial challenge minimal. Never echo a rejected credential.
			message := "unauthorized"
			if value, ok := strings.CutPrefix(got, "Bearer "); ok && strings.TrimSpace(value) != "" {
				message = "ChannelTerm: MCP authentication failed. Check the Bearer token for this endpoint and reload the client after updating it."
			}
			http.Error(response, message, http.StatusUnauthorized)
			return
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

// newMCPRegistry registers the existing terminal Tools once for an MCP process.
// It shares the supplied Manager; protocol-specific opening remains in Application.
func newMCPRegistry(manager *session.Manager, devices *device.Registry) (*tool.Registry, error) {
	return newMCPRegistryWithPolicy(manager, devices, connectionpolicy.Default)
}

// newMCPRegistryWithPolicy registers the terminal and discovery-decision tools
// for a single MCP process. It wires an already resolved policy into the
// read-only decision tool without allowing device discovery to create Sessions.
func newMCPRegistryWithPolicy(manager *session.Manager, devices *device.Registry, policy connectionpolicy.Policy) (*tool.Registry, error) {
	application, err := newHostApplication(manager, devices, policy)
	if err != nil {
		return nil, err
	}
	return registryForApplication(application)
}

func newHostApplication(manager *session.Manager, devices *device.Registry, policy connectionpolicy.Policy) (*app.Application, error) {
	return app.New(app.Dependencies{Manager: manager, Devices: devices, Policy: policy, Build: app.BuildProvenance{Version: version, Commit: buildCommit, Time: buildTime}})
}

func registryForApplication(application *app.Application) (*tool.Registry, error) {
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

// cancelOnInterrupt maps a console interrupt to process cancellation for direct
// connections. Shared terminals instead forward interrupts to the remote Session.
func cancelOnInterrupt(parent context.Context, interrupts <-chan os.Signal) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	go func() {
		select {
		case <-ctx.Done():
		case <-interrupts:
			cancel()
		}
	}()
	return ctx, cancel
}

// runSerial resolves a serial profile, establishes its Session, and bridges
// terminal input and output. It owns local console setup and cleanup but leaves
// byte transport and receive buffering to Session and Serial Transport.
func runSerial(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession serialSessionFactory) (err error) {
	return runSerialWithTarget(ctx, args, input, output, newSession, "")
}

// runSerialWithTarget performs a direct serial connection and optionally
// prints the selected target after connecting. connect supplies that target,
// while the serial command intentionally retains its established output.
func runSerialWithTarget(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession serialSessionFactory, target string) (err error) {
	flags := flag.NewFlagSet("serial", flag.ContinueOnError)
	flags.SetOutput(output)
	port := flags.String("port", "", "serial port name, for example COM3")
	baudRate := flags.Int("baud", 115200, "serial baud rate")
	dataBits := flags.Int("data-bits", 8, "serial data bits: 5, 6, 7, or 8")
	parity := flags.String("parity", string(serialtransport.ParityNone), "serial parity: none, odd, even, mark, or space")
	stopBits := flags.String("stop-bits", string(serialtransport.StopBitsOne), "serial stop bits: 1, 1.5, or 2")
	flowControl := flags.String("flow-control", string(serialtransport.FlowControlNone), "serial flow control: none, software, or hardware")
	wake := flags.Bool("wake", false, "send one carriage return after connecting to an already-open shell with no prompt")
	highlightEnabled := flags.Bool("highlight", true, "apply semantic colors to plain terminal text")
	label := flags.String("label", "", "display name for the connection")
	profileName := flags.String("profile", "", "named serial profile to use")
	configPath := flags.String("config", "", "path to a TOML configuration file")
	saveName := flags.String("save", "", "save resolved serial settings under this profile name")
	help := flags.Bool("help", false, "show help and exit")
	shortHelp := flags.Bool("h", false, "show help and exit")
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm serial")
		fmt.Fprintln(output, "       channelterm serial PORT|NAME [--private] [options]")
		fmt.Fprintln(output, "       channelterm serial list")
		fmt.Fprintln(output, "       channelterm serial [--profile NAME] [--port PORT] [options]")
		fmt.Fprintln(output, "serial COM8 or serial imx6ull (saved profile) opens or reuses a shared Session. Add --private for a local connection.")
		fmt.Fprintln(output, "serial lists detected ports and saved profiles without connecting. serial list shows the same table in a terminal.")
		fmt.Fprintln(output, "Both check the existing local Host for shared Sessions. Piping serial list keeps port names only.")
		fmt.Fprintln(output, "Ctrl+] n renames the live Session. Ctrl+] s asks for an alias if needed, then reviews and saves the profile.")
		fmt.Fprintln(output, "Ctrl+] b selects a serial baud rate. Use c for a custom rate or type b=921600 in the main menu.")
		fmt.Fprintln(output, "Press y to apply a shared baud change or overwrite a profile. Esc cancels.")
		fmt.Fprintln(output, "With the terminal menu, Ctrl+] e selects this window's text encoding (default UTF-8).")
		fmt.Fprintln(output, "The flag-first --port and --profile forms keep their private behavior.")
		fmt.Fprintln(output, "Private serial connections close when standard input ends.")
		fmt.Fprintln(output, "Use serial PORT --help for target options, including --endpoint and --label.")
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
	if flagWasProvided(flags, "save") {
		if strings.TrimSpace(*saveName) == "" {
			return errors.New("serial profile name for --save must not be empty")
		}
	}
	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	application, err := newCLISerialApplication(newSession)
	if err != nil {
		return err
	}
	opened, err := application.OpenSerial(sessionCtx, app.OpenSerialRequest{
		Label:      *label,
		Profile:    *profileName,
		ConfigPath: *configPath,
		Overrides:  serialOverrides(flags, port, baudRate, dataBits, parity, stopBits, flowControl, wake),
		Save:       strings.TrimSpace(*saveName),
	})
	if err != nil {
		return formatCLISerialOpenError(err, *configPath)
	}
	terminal := applicationSession{application: application, identifier: opened.Info.ID}
	rawInput, stopInputEcho, err := terminalinput.MakeRaw(input)
	if err != nil {
		_, _ = application.CloseSession(opened.Info.ID)
		return fmt.Errorf("configure console input: %w", err)
	}
	input = rawInput
	var inputDone <-chan struct{}
	var stopDisplay func() error
	defer func() {
		// Stop new input dispatch first, then close the Session so an active
		// transport Write is interrupted. Waiting for the dispatcher before
		// restoring the console guarantees no command-owned goroutine can write
		// terminal output after runSerialWithTarget returns.
		cancel()
		_, closeErr := application.CloseSession(opened.Info.ID)
		if inputDone != nil {
			<-inputDone
		}
		if stopDisplay != nil {
			if displayErr := stopDisplay(); displayErr != nil {
				err = errors.Join(err, displayErr)
			}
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
	output, stopDisplay, err = startConnectionDisplay(sessionCtx, output, func() connectionInfo {
		info := connectionInfo{reference: opened.Info.Metadata.Reference, target: opened.Profile.Port, name: opened.Info.Metadata.Label, baud: opened.Profile.BaudRate, serial: &opened.Profile, configPath: *configPath, private: true}
		info.setBaud = func(ctx context.Context, expected, rate int) (config.SerialProfile, error) {
			return application.SetSerialBaudRate(ctx, opened.Info.ID, opened.Info.Metadata.Reference, expected, rate)
		}
		return info.withEncoding(strings.TrimSpace(*profileName))
	})
	if err != nil {
		return fmt.Errorf("show connection: %w", err)
	}
	renderer := resolveHighlightRenderer(*highlightEnabled, output)
	var outputMu sync.Mutex
	promptTimestamps := newPromptTimestampRenderer(terminalOutputWriter(output, renderer), terminalOutputFlusher(renderer), time.Now)
	menu := newTerminalMenu(output, &outputMu, promptTimestamps)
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
		return menu.writeTerminal(promptTimestamps, data, false)
	}
	flushTerminalOutput := func() error {
		outputMu.Lock()
		defer outputMu.Unlock()
		return menu.writeTerminal(promptTimestamps, nil, true)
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
		// End the private output wait once the final input batch has been
		// dispatched, including when a pipe closes without a quit key.
		defer cancel()
		if menu != nil {
			pump := newAttachInputPumpContext(sessionCtx, input)
			d := newAttachInputDispatcherWithPump(sessionCtx, &pump, nil, writeLocalOutput, togglePromptTimestamps, cancel, nil)
			d.menu = menu
			d.writeRemote = func(data []byte) error { return writeSession(terminal, session.ActorUser, data) }
			d.run()
			return
		}
		forwardInputWithPromptTimestampContext(sessionCtx, input, terminal, writeLocalOutput, togglePromptTimestamps, cancel)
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
func runConnect(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession serialSessionFactory, listPorts func() ([]serialtransport.Port, error)) error {
	return runConnectWithResolver(ctx, args, input, output, newSession, func(_ context.Context, target string) (string, error) {
		return resolveSerialTarget(target, listPorts)
	})
}

// runApplicationConnect resolves a target through Application before applying
// CLI-only serial flags and rendering the local interactive session.
func runApplicationConnect(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession serialSessionFactory) error {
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
func runConnectWithResolver(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession serialSessionFactory, resolve func(context.Context, string) (string, error)) error {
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

// newCLISerialApplication adapts the CLI's injectable Session factory to the
// shared serial application use case. Each direct CLI connection has a private
// Manager, while MCP supplies its long-lived Manager to the same use case.
func newCLISerialApplication(factory serialSessionFactory) (*app.Application, error) {
	if factory == nil {
		return app.New(app.Dependencies{Manager: session.NewManager()})
	}
	return app.New(app.Dependencies{
		Manager: session.NewManager(),
		Serial: app.SerialDependencies{NewSession: func(_ string, configuration serialtransport.Config) (app.ConnectedSession, error) {
			return factory(configuration)
		}},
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
}

// ReadOutput waits for output through Application while preserving the CLI's
// private cursor ownership.
func (s applicationSession) ReadOutput(ctx context.Context, next session.OutputCursor, maxBytes int) (session.OutputChunk, error) {
	return s.application.ReadSession(ctx, s.identifier, &next, maxBytes)
}

// Write forwards local input through Application as an atomic Session write.
func (s applicationSession) Write(request session.WriteRequest) (int, error) {
	return s.application.WriteSession(context.Background(), s.identifier, request)
}

// formatCLISerialOpenError preserves the direct CLI guidance for a missing
// port while all profile resolution and Session creation stay in internal/core/app.
func formatCLISerialOpenError(err error, configuredPath string) error {
	if errors.Is(err, config.ErrProfileNotFound) {
		return fmt.Errorf("resolve serial configuration %q: %w; check channelterm list --kind profile", cliSerialConfigPath(configuredPath), err)
	}
	if errors.Is(err, config.ErrSerialPortRequired) {
		return fmt.Errorf("%w; use --profile NAME with a port in %q, pass --port, or run channelterm list", err, cliSerialConfigPath(configuredPath))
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
	forwardInputWithPromptTimestampContext(context.Background(), input, terminal, writeLocal, nil, cancel)
}

// forwardInputWithPromptTimestamp adds local prompt-timestamp control to the
// normal input bridge. togglePromptTimestamp changes only the caller-owned
// presentation state and is never sent through Session.Write.
func forwardInputWithPromptTimestamp(input io.Reader, terminal interface {
	Write(session.WriteRequest) (int, error)
}, writeLocal func([]byte) error, togglePromptTimestamp func() error, cancel context.CancelFunc) {
	forwardInputWithPromptTimestampContext(context.Background(), input, terminal, writeLocal, togglePromptTimestamp, cancel)
}

// forwardInputWithPromptTimestampContext stops dispatching as soon as ctx is
// cancelled. The input pump isolates a potentially non-cancellable Read so the
// dispatcher can finish before its command returns and releases Session/output
// ownership.
func forwardInputWithPromptTimestampContext(ctx context.Context, input io.Reader, terminal interface {
	Write(session.WriteRequest) (int, error)
}, writeLocal func([]byte) error, togglePromptTimestamp func() error, cancel context.CancelFunc) {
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
				if writeLocal == nil || writeLocal(escapeHelpText) != nil {
					cancel()
					return
				}
			case interactive.ActionTogglePromptTimestamp:
				if togglePromptTimestamp == nil || togglePromptTimestamp() != nil {
					cancel()
					return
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
var escapePendingText = []byte("\r\n[ChannelTerm] Escape: q quit | ? help | ] send Ctrl+] | f file transfer | t prompt time | Esc cancel\r\n")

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
var escapeHelpText = []byte("\r\nChannelTerm escape commands:\r\n\r\n  q    Quit session\r\n  ?    Show this help\r\n  ]    Send Ctrl+] to remote\r\n  f    Open file transfer (attach)\r\n  t    Toggle prompt timestamps\r\n  Esc  Cancel escape mode\r\n")

var fileTransferUnavailableText = []byte("\r\n[ChannelTerm] File transfer is available from shared attach only.\r\n")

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
