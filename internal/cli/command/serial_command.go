package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// runSerial resolves the invoking user's TOML and passes one concrete wire
// configuration to the selected owner. Host defaults cannot change the port
// or framing between presentation and opening.
func runSerial(ctx context.Context, args []string, input io.Reader, output io.Writer, newSession app.SerialSessionOpener, attach attachSessionFactory, interrupts <-chan os.Signal) error {
	flags := flag.NewFlagSet("serial", flag.ContinueOnError)
	flags.SetOutput(output)
	prefs := defineTerminalFlags(flags)
	highlight := flags.Bool("highlight", true, "apply semantic colors to plain terminal text")
	private := flags.Bool("private", false, "open a private connection in this process")
	shared := flags.Bool("shared", false, "require an existing local Host")
	endpoint := flags.String("endpoint", defaultMCPEndpoint, "existing local Host endpoint (implies --shared)")
	path := flags.String("config", "", "ordinary configuration path")
	selector := flags.String("profile", "", "saved serial profile name or CP-ID")
	save := flags.String("save", "", "save these settings as a named profile before opening")
	label := flags.String("label", "", "display label for a newly created shared Session")
	baud := flags.Int("baud", 115200, "serial baud rate")
	bits := flags.Int("data-bits", 8, "serial data bits")
	parity := flags.String("parity", "none", "serial parity")
	stop := flags.String("stop-bits", "1", "serial stop bits")
	flow := flags.String("flow-control", "none", "serial flow control")
	flags.IntVar(baud, "b", *baud, "alias for --baud")
	flags.IntVar(bits, "d", *bits, "alias for --data-bits")
	flags.StringVar(parity, "p", *parity, "alias for --parity")
	flags.StringVar(stop, "s", *stop, "alias for --stop-bits")
	flags.StringVar(flow, "f", *flow, "alias for --flow-control")
	wake := flags.Bool("wake", false, "send one carriage return only when opening a new connection")
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm serial [PORT] [--profile NAME] [options]")
		fmt.Fprintln(output, "       channelterm serial list [--config PATH] [--plain | --json]")
		fmt.Fprintln(output, "By default, connecting does not send any characters to the serial device.")
		fmt.Fprintln(output, "Use --wake when an already-open shell has no output prompt.")
		fmt.Fprintln(output, "The default reuses a local Host or starts a temporary Host. --shared and --endpoint require an existing Host.")
		flags.PrintDefaults()
	}
	ordered, err := interspersedFlagArgs(flags, args)
	if err != nil {
		return err
	}
	if err = flags.Parse(ordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() > 1 {
		return fmt.Errorf("unexpected serial argument %q", flags.Arg(1))
	}
	explicitHost := *shared || flagWasProvided(flags, "endpoint")
	if *private && (explicitHost || flagWasProvided(flags, "label")) {
		return errors.New("--private cannot be combined with --shared, --endpoint or --label")
	}
	if !*private && !isLocalMCPEndpoint(*endpoint) {
		return errors.New("opening a serial target requires a local Session Host endpoint")
	}
	overrides := config.SerialOverrides{
		BaudRate: provided(flags, baud, "baud", "b"), DataBits: provided(flags, bits, "data-bits", "d"),
		Parity: provided(flags, parity, "parity", "p"), StopBits: provided(flags, stop, "stop-bits", "s"),
		FlowControl: provided(flags, flow, "flow-control", "f"), Wake: provided(flags, wake, "wake"),
	}
	if flags.NArg() == 1 {
		overrides.Port = new(flags.Arg(0))
	}
	if *path == "" {
		*path, err = config.DefaultPath()
		if err != nil {
			return err
		}
	}
	snapshot, err := config.ReadSerialSnapshot(*path)
	if err != nil {
		return err
	}
	p, _, err := snapshot.ResolveConnection(*selector, overrides)
	if err != nil {
		return formatCLISerialOpenError(err, *path)
	}
	if p.Port == "" {
		return formatCLISerialOpenError(config.ErrSerialPortRequired, *path)
	}
	display, err := prefs.display(flags, p.Display, highlight)
	display.configPath, display.protocol, display.profileID, display.origin = *path, "serial", p.ID, p.Origin()
	if err != nil {
		return err
	}
	if flagWasProvided(flags, "save") {
		if strings.TrimSpace(*save) == "" {
			return errors.New("serial profile name for --save must not be empty")
		}
		profile, err := snapshot.Resolve(*selector, overrides)
		if err != nil {
			return err
		}
		if err := config.SaveSerialSelection(ctx, *path, snapshot.Profiles, *save, profile, true); err != nil {
			return err
		}
	}
	if *private {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() {
			select {
			case <-ctx.Done():
			case <-interrupts:
				cancel()
			}
		}()
		request := app.OpenSerialRequest{Origin: display.origin, ConfigPath: *path, Overrides: config.SerialOverrides{
			Port: &p.Port, BaudRate: p.BaudRate, DataBits: p.DataBits, Parity: p.Parity, StopBits: p.StopBits, FlowControl: p.FlowControl, Wake: p.Wake,
		}}
		return runPrivateSerial(ctx, input, output, newSession, request, display)
	}
	return runSharedSerial(ctx, *endpoint, explicitHost, p, *label, display, input, output, attach, interrupts)
}

func runSharedSerial(ctx context.Context, endpoint string, existing bool, p config.SerialConnection, label string, display attachmentDisplay, input io.Reader, output io.Writer, attach attachSessionFactory, interrupts <-chan os.Signal) error {
	openCtx, finish := connectionSetupContext(ctx, interrupts)
	defer finish()
	var client *instanceMCPClient
	var owner *autoStartedMCPHost
	var err error
	setup, cancel := context.WithTimeout(openCtx, 5*time.Second)
	if existing {
		client, _, err = connectMCPClient(setup, endpoint)
	} else {
		client, owner, err = ensureMCPHost(setup, endpoint)
	}
	cancel()
	if err != nil {
		return err
	}
	defer owner.stop()
	if owner != nil {
		display.ownerQuitImpact = "Stop the temporary Host and close its Sessions?"
	}
	defer client.Close()
	args := map[string]any{
		"port": p.Port, "baud": *p.BaudRate, "data_bits": *p.DataBits, "parity": *p.Parity, "stop_bits": *p.StopBits,
		"flow_control": *p.FlowControl, "wake": *p.Wake, "label": label,
	}
	if display.origin != "" {
		args["profile_origin"] = display.origin
	}
	var opened struct {
		ID     string `json:"session_id"`
		Ref    string `json:"session_ref"`
		Reused bool   `json:"reused"`
	}
	if err := callMCPTool(openCtx, client, "terminal_open_serial", args, &opened); err != nil {
		return err
	}
	finish()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if opened.ID == "" || opened.Ref == "" {
		return errors.New("Host returned an incomplete serial registration; inspect session list before retrying")
	}
	action := "created"
	if opened.Reused {
		action = "reused"
	}
	if _, err := fmt.Fprintf(output, "Shared Session %s: %s (%s) @ %d\r\n", action, opened.Ref, p.Port, *p.BaudRate); err != nil {
		return err
	}
	return runAttachedSession(ctx, endpoint, opened.Ref, display, input, output, attach, interrupts, nil)
}

// connectionSetupContext gives setup exclusive ownership of process signals.
// Joining the reader before attachment lets the attached terminal interpret Ctrl+C.
func connectionSetupContext(ctx context.Context, interrupts <-chan os.Signal) (context.Context, func()) {
	setup, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-interrupts:
			cancel()
		case <-setup.Done():
		}
	}()
	return setup, func() { cancel(); <-done }
}
