package command

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	initmcp "github.com/akira-init1/ChannelTerm/internal/init/mcp"
	"github.com/gofrs/flock"
	"golang.org/x/term"
)

type setupMenu struct {
	stdio      initmcp.Endpoint
	adapters   []initmcp.Adapter
	out        io.Writer
	scan       *bufio.Scanner
	terminal   *os.File
	width      int
	target, id string
}

func runSetupMenu(ctx context.Context, input io.Reader, out io.Writer, target, id string, products []initmcp.Product, adapters []initmcp.Adapter) error {
	if _, err := agentManagementEndpoint(agentEndpoint(target)); err != nil {
		return err
	}
	if id != "" && !desktopAgentID.MatchString(id) {
		return errors.New("invalid Agent identity")
	}
	m := setupMenu{adapters: adapters, out: out, scan: bufio.NewScanner(input), target: target, id: id}
	// A portable CLI can run before channelterm has been installed on PATH.
	m.stdio = initmcp.DefaultEndpoint()
	if _, err := exec.LookPath(m.stdio.Command); err != nil {
		binary, err := os.Executable()
		if err != nil {
			return err
		}
		m.stdio.Command = binary
	}
	if f, ok := input.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		m.terminal = f
	}
	if f, ok := out.(*os.File); ok {
		if size, err := terminalinput.ReadSize(f); err == nil {
			m.width = int(size.Columns)
		}
	}
	fmt.Fprintln(out, "Scanning PATH for supported agents...")
	var found, others []initmcp.Discovery
	for _, p := range products {
		if err := ctx.Err(); err != nil {
			return err
		}
		d := p.Discover(ctx, adapters)
		if d.Binary != "" {
			found = append(found, d)
		} else {
			others = append(others, d)
		}
	}
	// Keeping the detected rows first preserves their cell keys on both pages.
	rows := append(found, others...)
	err := m.browse(ctx, rows, len(found))
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func (m setupMenu) ask(ctx context.Context, prompt string, fresh bool) (string, error) {
	line, err := m.readLine(ctx, prompt, fresh)
	if errors.Is(err, terminalinput.ErrPromptEscape) {
		return "b", nil
	}
	return strings.ToLower(line), err
}

func (m setupMenu) readLine(ctx context.Context, prompt string, fresh bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var line string
	if m.terminal != nil {
		var err error
		if fresh {
			line, err = terminalinput.ReadFreshMatrixLine(ctx, m.terminal, m.out, prompt)
		} else {
			var b []byte
			b, err = terminalinput.ReadMatrixLine(ctx, m.terminal, m.out, prompt)
			line = string(b)
		}
		if err != nil {
			return "", err
		}
	} else {
		if _, err := fmt.Fprint(m.out, prompt); err != nil {
			return "", err
		}
		if !m.scan.Scan() {
			if err := m.scan.Err(); err != nil {
				return "", err
			}
			return "", io.EOF
		}
		line = m.scan.Text()
	}
	return strings.TrimSpace(line), ctx.Err()
}

type setupCell struct {
	row       initmcp.Discovery
	transport initmcp.Transport
	mode      initmcp.SetupMode
}

func (m setupMenu) table(rows []initmcp.Discovery, all bool) map[string]setupCell {
	page := interactive.Page{Title: "Agents found in PATH", EmptyMessage: "No supported agents found in PATH."}
	if all {
		page.Title = "All supported agents"
	}
	for _, label := range []string{"Agent", "Status", "HTTP", "stdio"} {
		page.Fields = append(page.Fields, interactive.Field{Label: label})
	}
	choices := make(map[string]setupCell)
	for i, row := range rows {
		cells := []string{row.Product.Name, row.Status}
		add := func(key string, t initmcp.Transport, mode initmcp.SetupMode) {
			value := string(mode)
			if mode == initmcp.Auto || mode == initmcp.Manual {
				choices[key] = setupCell{row, t, mode}
				value = "[" + key + "] " + value
			}
			cells = append(cells, value)
		}
		add(fmt.Sprintf("%da", i+1), initmcp.TransportStreamableHTTP, row.HTTP)
		if m.target != "" || m.id != "" {
			cells = append(cells, "HTTP options set")
		} else {
			add(fmt.Sprintf("%db", i+1), initmcp.TransportStdio, row.Stdio)
		}
		page.Rows = append(page.Rows, interactive.Row{ID: row.Product.ID, Cells: cells})
	}
	fmt.Fprint(m.out, page.Render(m.width, false))
	if all {
		fmt.Fprintln(m.out, "[B] Back")
	} else {
		fmt.Fprintln(m.out, "[L] List all supported agents")
	}
	fmt.Fprintln(m.out, "[M] Manual configuration\n[A] Add custom agent\n[Q] Quit")
	return choices
}

func (m setupMenu) browse(ctx context.Context, rows []initmcp.Discovery, nFound int) error {
	all := false
	for {
		view := rows
		if !all {
			view = rows[:nFound]
		}
		choices := m.table(view, all)
		line, err := m.ask(ctx, "Select: ", false)
		if err != nil {
			return err
		}
		switch line {
		case "a":
			if err := m.addCustom(ctx); err != nil {
				if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
					return err
				}
				if !errors.Is(err, terminalinput.ErrPromptEscape) {
					fmt.Fprintln(m.out, err)
				}
			}
		case "q":
			return nil
		case "l":
			all = true
		case "b":
			if !all {
				return nil
			}
			all = false
		case "m":
			if err := m.manualMenu(ctx); err != nil {
				return err
			}
		default:
			cell, ok := choices[line]
			if !ok {
				fmt.Fprintln(m.out, "Choose a displayed cell or menu key.")
				continue
			}
			if cell.mode == initmcp.Manual {
				if err := m.guide(cell); err != nil {
					return err
				}
				continue
			}
			done, err := m.confirmSetup(ctx, cell)
			if done || err != nil {
				return err
			}
		}
	}
}

func (m setupMenu) addCustom(ctx context.Context) error {
	fmt.Fprintln(m.out, "Add custom agent")
	id, err := m.readLine(ctx, "Agent ID: ", false)
	if err != nil {
		return err
	}
	name, err := m.readLine(ctx, "Display name: ", false)
	if err != nil {
		return err
	}
	exe, err := m.readLine(ctx, "Executable: ", false)
	if err != nil {
		return err
	}
	dir, err := initmcp.RegistryPath()
	if err != nil {
		return err
	}
	path, err := initmcp.AddDefinition(dir, id, name, exe)
	if err != nil {
		return err
	}
	printDraft(m.out, id, path)
	return nil
}

func (m setupMenu) confirmSetup(ctx context.Context, cell setupCell) (bool, error) {
	row := cell.row
	fmt.Fprintf(m.out, "Agent:     %s\n", row.Product.Name)
	if cell.transport == initmcp.TransportStdio {
		fmt.Fprintf(m.out, "Transport: stdio\nCommand:   %s\nArguments: %q\n", m.stdio.Command, m.stdio.Args)
	} else {
		fmt.Fprintf(m.out, "Transport: HTTP\nEndpoint:  %s\n", agentEndpoint(m.target))
		if m.id != "" {
			fmt.Fprintln(m.out, "Identity: ", m.id)
		}
	}
	for {
		answer, err := m.ask(ctx, "Initialize? [Y/n]: ", true)
		if err != nil {
			return false, err
		}
		switch answer {
		case "q":
			return true, nil
		case "n", "no", "b":
			return false, nil
		case "", "y", "yes":
		default:
			fmt.Fprintln(m.out, "Enter Y to initialize or N to cancel.")
			continue
		}
		break
	}
	err := m.apply(ctx, cell)
	if err != nil {
		fmt.Fprintln(m.out, "Automatic setup did not complete. Manual configuration follows.")
		return false, errors.Join(err, m.guide(cell))
	}
	fmt.Fprintln(m.out, "MCP configuration completed. Live MCP connection has not been tested.")
	return true, nil
}

func (m setupMenu) manualMenu(ctx context.Context) error {
	for {
		fmt.Fprintln(m.out, "Manual MCP configuration\n[1] HTTP\n[2] stdio\n[B] Back\n[Q] Quit")
		line, err := m.ask(ctx, "Select: ", false)
		if err != nil {
			return err
		}
		var transport initmcp.Transport
		switch line {
		case "q":
			return io.EOF
		case "b":
			return nil
		case "1", "http":
			transport = initmcp.TransportStreamableHTTP
		case "2", "stdio":
			transport = initmcp.TransportStdio
		default:
			fmt.Fprintln(m.out, "Choose 1, 2, B or Q.")
			continue
		}
		if err := m.guide(setupCell{transport: transport}); err != nil {
			return err
		}
	}
}

func (m setupMenu) guide(cell setupCell) error {
	row := cell.row
	p := row.Product
	fmt.Fprintln(m.out, "Manual MCP configuration. Adapt the fields to your client's configuration format.")
	if p.Name != "" {
		fmt.Fprintln(m.out, "Agent:", p.Name)
	}
	versionKnown := true
	if p.Guide != nil {
		major, _, _ := strings.Cut(row.Version, ".")
		guide, ok := p.Guide.Versions[major]
		versionKnown = ok
		link := p.Guide.Docs
		if ok {
			link = guide.Docs
		}
		fmt.Fprintln(m.out, "Client guide:", link)
	} else if p.Website != "" {
		fmt.Fprintln(m.out, "Client website:", p.Website)
	}
	if cell.transport == initmcp.TransportStdio {
		fmt.Fprintf(m.out, "Transport: stdio\nCommand: %s\nArguments: %q\nThe client starts a local read-only child. Use its absolute executable path if the client has a different PATH. No HTTP credential or token environment variable is required.\n", m.stdio.Command, m.stdio.Args)
		if row.Adapter != nil && versionKnown {
			example, err := row.Adapter.Example(m.stdio)
			if err != nil {
				return err
			}
			fmt.Fprintln(m.out, example)
		}
		return nil
	}
	url := agentEndpoint(m.target)
	fmt.Fprintf(m.out, "Transport: Streamable HTTP\nURL: %s\nHeader: Authorization: Bearer <AGENT_CREDENTIAL>\n", url)
	opts := ""
	if m.target == "" {
		fmt.Fprintln(m.out, "Start the local Host with channelterm mcp --transport http.")
	} else {
		fmt.Fprintln(m.out, "Use the URL above for MCP_URL. For remote administration, set CHANNELTERM_HTTP_AUTH_TOKEN in the operator process to its management credential.")
		opts = " --endpoint MCP_URL"
	}
	product := p.ID
	if product == "" {
		product = "private"
	}
	cfg := initmcp.AgentConfiguration{Name: "channelterm-<agent-id>", URL: url, Variable: "CHANNELTERM_AGENT_EXAMPLE"}
	if m.id == "" {
		fmt.Fprintf(m.out, "For a new identity: channelterm agent add%s --type %s --name NAME --credential-file NEW_FILE\n", opts, product)
		fmt.Fprintf(m.out, "For the identity-specific service and variable: channelterm init --mcp-show%s --agent-id ID %s (choose HTTP).\n", opts, product)
	} else {
		cfg = initmcp.ConfigurationFor(url, m.id)
	}
	fmt.Fprintf(m.out, "Set %s in the Agent process environment to the contents of the identity's private credential file. Use the client's bearer-variable or secret setting. Reload the client to test the connection.\n", cfg.Variable)
	if p.ID != "" && versionKnown && (p.Status.Config != nil || p.Repair != nil) {
		example, err := p.Template(cfg, row.Version)
		if err != nil {
			return err
		}
		fmt.Fprintln(m.out, example)
	}
	return nil
}

// Serialize confirmed local setup across competing CLI processes. The second
// caller must inspect the first registration before deciding to issue an identity.
func (m setupMenu) apply(ctx context.Context, cell setupCell) error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, "channelterm")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(dir, "mcp-init.lock"))
	locked, err := lock.TryLockContext(ctx, 30*time.Millisecond)
	if err != nil {
		return err
	}
	if !locked {
		return errors.New("another MCP setup is active")
	}
	defer lock.Close()
	if err := cell.row.Product.CheckDefinition(); err != nil {
		return err
	}
	row := cell.row.Product.Discover(ctx, m.adapters)
	mode := row.HTTP
	if cell.transport == initmcp.TransportStdio {
		mode = row.Stdio
	}
	if mode != initmcp.Auto || row.Binary != cell.row.Binary || row.Version != cell.row.Version {
		return errors.New("Agent executable, version or configuration location changed; scan again")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if cell.transport == initmcp.TransportStdio {
		var result initmcp.InstallResult
		result, err = row.Adapter.InstallStdio(m.stdio.Command)
		if err == nil {
			verb := "Saved and verified"
			if result.AlreadyPresent {
				verb = "Verified existing"
			}
			fmt.Fprintf(m.out, "%s local stdio registration (%s).\n", verb, result.Path)
		}
		return err
	}
	return setupSelectedHTTP(ctx, m.out, m.target, m.id, row)
}
