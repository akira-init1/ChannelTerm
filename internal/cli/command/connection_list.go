package command

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/muesli/termenv"
	"golang.org/x/term"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

// The optional snapshot must not provision credentials, start a Host or
// indefinitely delay local results when the default Host is unavailable.
func overviewSources() listSources {
	return listSources{
		configPath: config.DefaultPath,
		loadConfig: config.Load,
		listSessions: func(ctx context.Context, endpoint string) ([]mcpListedSession, error) {
			token, err := resolveHTTPAuthToken(config.ReadHTTPAuthToken)
			if err != nil {
				return nil, err
			}
			ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			defer cancel()
			return listMCPSessionsWithToken(ctx, endpoint, token)
		},
	}
}

func runSerialOverview(ctx context.Context, output io.Writer, discover func(context.Context) ([]serialtransport.Port, error)) error {
	ports, err := discover(ctx)
	if err != nil {
		return fmt.Errorf("list local serial ports: %w", err)
	}
	sources := overviewSources()
	file, err := sources.readConfig("")
	if err != nil {
		return err
	}
	sessions, hostErr := sources.listSessions(ctx, configuredHostEndpoint())
	if err := ctx.Err(); err != nil {
		return err
	}
	table, err := serialOverview(ports, file, sessions)
	if err != nil {
		return err
	}
	return table.write(output, hostErr != nil)
}

// Match by port, never by USB model. Several saved rates can legitimately
// refer to the same port. Keep each profile and its own baud together.
func serialOverview(ports []serialtransport.Port, file config.File, sessions []mcpListedSession) (overviewTable, error) {
	table := overviewTable{
		title: "Serial Ports", summary: fmt.Sprintf("%d detected", len(ports)),
		headers: []string{"PORT", "DEVICE", "VID:PID", "ALIAS", "BAUD", "SESSION"},
		connect: "cterm serial PORT",
	}
	type savedProfile struct{ port, alias, baud string }
	profiles := make(map[string][]savedProfile)
	var profileKeys []string
	for _, name := range slices.Sorted(maps.Keys(file.Serial.Profiles)) {
		profile, err := file.ResolveSerial(name)
		if err != nil {
			return overviewTable{}, err
		}
		key := serialtransport.PortNameKey(profile.Port)
		if len(profiles[key]) == 0 {
			profileKeys = append(profileKeys, key)
		}
		profiles[key] = append(profiles[key], savedProfile{profile.Port, name, strconv.Itoa(profile.BaudRate)})
	}
	live := make(map[string]mcpListedSession)
	for _, s := range sessions {
		if s.Transport == "serial" && s.State == session.StateOpen.String() {
			live[serialtransport.PortNameKey(s.Endpoint)] = s
		}
	}
	for _, port := range ports {
		key := serialtransport.PortNameKey(port.Name)
		s := live[key]
		device := port.Product
		if device == "" {
			device = port.Manufacturer
		}
		var usb string
		if port.VID != "" && port.PID != "" {
			usb = strings.ToUpper(port.VID + ":" + port.PID)
		}
		if len(profiles[key]) == 0 || (s.Label != "" && !slices.ContainsFunc(profiles[key], func(p savedProfile) bool { return p.alias == s.Label })) {
			table.rows = append(table.rows, []string{port.Name, device, usb, s.Label, "", s.Reference})
		}
		for _, p := range profiles[key] {
			table.rows = append(table.rows, []string{port.Name, device, usb, p.alias, p.baud, s.Reference})
		}
		delete(profiles, key)
		if s.Reference != "" {
			table.suggestAttach(s.Reference)
		} else if table.connect == "cterm serial PORT" && safeOverviewArgument.MatchString(port.Name) {
			table.connect = "cterm serial " + port.Name
		}
	}
	for _, key := range profileKeys {
		for _, p := range profiles[key] {
			table.rows = append(table.rows, []string{p.port, "Not detected", "", p.alias, p.baud, live[key].Reference})
			table.suggestAttach(live[key].Reference)
		}
	}
	if len(table.rows) == 0 {
		table.note = "No serial ports detected. No saved serial profiles."
	}
	if strings.TrimSpace(file.Serial.Default) != "" {
		table.note += "\nLegacy serial.default is ignored. For a private connection use channelterm serial --profile NAME."
	}
	return table, nil
}

func runSSHOverview(ctx context.Context, output io.Writer, sources listSources) error {
	report, err := collectList(ctx, configuredHostEndpoint(), "", false, map[string]bool{"ssh": true}, nil, sources)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	table := overviewTable{
		title: "SSH Targets", headers: []string{"SESSION", "ALIAS", "STATE", "TARGET", "KEY"},
		connect: "cterm ssh USER@HOST",
	}
	active := 0
	// Preserve inventory order within the two groups, with shared Sessions first.
	for _, kind := range []string{"session", "profile"} {
		for _, item := range report.Items {
			if item.Kind != kind {
				continue
			}
			state, key := "Saved", item.SSHKey
			if kind == "session" {
				state = "Open"
				active++
				table.suggestAttach(item.Reference)
			} else if table.connect == "cterm ssh USER@HOST" && item.Label != "" && safeOverviewArgument.MatchString(item.Label) {
				table.connect = "cterm ssh " + item.Label
			} else if table.connect == "cterm ssh USER@HOST" && safeOverviewArgument.MatchString(item.Target) {
				// Saved targets have already passed canonical user@host:port validation.
				i := strings.LastIndexByte(item.Target, ':')
				table.connect = "cterm ssh " + item.Target[:i]
				if port := item.Target[i+1:]; port != "22" {
					table.connect += " -p " + port
				}
			}
			if key == config.DefaultSSHIdentity && !item.sshKeyBound {
				key = "default"
			}
			table.rows = append(table.rows, []string{item.Reference, item.Label, state, item.Target, key})
		}
	}
	table.summary = fmt.Sprintf("%d known", len(table.rows))
	if report.MCP.State == "online" {
		table.summary = fmt.Sprintf("%d active / %s", active, table.summary)
	}
	if len(table.rows) == 0 {
		table.note = "No SSH targets to show."
	}
	if err := table.write(output, report.MCP.State != "online"); err != nil {
		return err
	}
	return report.bindingErr
}

// Suggestions are copyable shell commands. Skip unfamiliar characters
// instead of guessing how the user's shell quotes an argument.
var safeOverviewArgument = regexp.MustCompile("^[a-zA-Z0-9_/][a-zA-Z0-9_./:@\\[\\]-]*$")

type overviewTable struct {
	title, summary        string
	headers               []string
	rows                  [][]string
	connect, attach, note string
}

func (table *overviewTable) suggestAttach(ref string) {
	if table.attach == "" && safeOverviewArgument.MatchString(ref) {
		table.attach = "cterm attach " + ref
	}
}

func (table overviewTable) write(output io.Writer, offline bool) error {
	terminal := connectionTerminal(output)
	var columns int
	if terminal != nil {
		columns, _, _ = term.GetSize(int(terminal.Fd()))
	}
	color := terminal != nil && os.Getenv("NO_COLOR") == ""
	return writeAll(output, []byte(table.render(color, offline, columns)))
}

// Measure printable cells before adding ANSI escapes, including wide labels.
func (table overviewTable) render(color, offline bool, columns int) string {
	paint := func(code, value string) string {
		if !color || code == "" || value == "-" {
			return value
		}
		return "\x1b[" + code + "m" + value + "\x1b[0m"
	}
	// Keep the shell prompt alone at the left edge. Redirected output has
	// no terminal width and retains the original plain text layout.
	title, line, last, blank := "\n ", " ", " ", ""
	if columns >= 44 {
		const guide = "38;2;76;105;128"
		title = "  " + paint(guide, "╭─") + " "
		blank = "  " + paint(guide, "│")
		line = blank + "  "
		last = "  " + paint(guide, "╰─") + " "
		columns -= 4 // Additional cells before the content, excluding ANSI.
	}
	widths := make([]int, len(table.headers))
	for i, header := range table.headers {
		widths[i] = len(header)
	}
	rows := make([][]string, len(table.rows))
	for i, row := range table.rows {
		rows[i] = make([]string, len(row))
		for j, value := range row {
			cell := overviewValue(value)
			rows[i][j] = cell
			widths[j] = max(widths[j], termenv.String(cell).Width())
		}
	}
	width := 0
	for _, w := range widths {
		width += w
	}
	spacing := 3
	if columns > 0 {
		spacing = max(1, min(spacing, (columns-width-1)/(len(widths)-1)))
	}
	width += spacing * (len(widths) - 1)
	var out strings.Builder
	gap := max(3, width-len(table.title)-len(table.summary))
	fmt.Fprintf(&out, "%s%s%s%s\n%s\n", title, paint("1;38;2;132;196;222", table.title), strings.Repeat(" ", gap), paint("2", table.summary), blank)
	writeRow := func(values []string, heading bool) {
		out.WriteString(line)
		for i, value := range values {
			code := ""
			if heading {
				code = "38;2;159;174;189"
			} else {
				switch table.headers[i] {
				case "SESSION":
					code = "94"
				case "ALIAS":
					code = "93"
				case "STATE":
					code = "2"
					if value == "Open" {
						code = "92"
					}
				}
			}
			out.WriteString(paint(code, value))
			if i < len(values)-1 {
				out.WriteString(strings.Repeat(" ", widths[i]-termenv.String(value).Width()+spacing))
			}
		}
		out.WriteByte('\n')
	}
	if len(table.rows) > 0 {
		writeRow(table.headers, true)
		fmt.Fprintln(&out, line+paint("2", strings.Repeat("─", width)))
		for _, row := range rows {
			writeRow(row, false)
		}
	}
	if table.note != "" {
		for _, note := range strings.Split(strings.TrimSpace(table.note), "\n") {
			fmt.Fprintln(&out, line+note)
		}
	}
	if offline {
		fmt.Fprintln(&out, line+paint("2", "Shared sessions unavailable. Showing local results only."))
	}
	const hint = "38;2;161;181;198"
	fmt.Fprintln(&out, blank)
	connectPrefix := last
	if table.attach != "" {
		connectPrefix = line
	}
	fmt.Fprintf(&out, "%s%s    %s\n", connectPrefix, paint("2", "Connect"), paint(hint, table.connect))
	if table.attach != "" {
		fmt.Fprintf(&out, "%s%s     %s\n", last, paint("2", "Attach"), paint(hint, table.attach))
	}
	out.WriteByte('\n')
	return out.String()
}

// Escape control sequences from device metadata, saved names and Host labels.
func overviewValue(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	if strings.IndexFunc(value, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return strconv.Quote(value)
	}
	return value
}
