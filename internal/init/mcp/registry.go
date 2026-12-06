package mcp

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

//go:embed registry/schema.json registry/*/agent.json
var manifests embed.FS

// Product is the executable and registration subset of a reviewed product manifest.
type Product struct {
	registryDir, definitionHash string
	ID                          string
	Name                        string
	Website                     string
	Executable                  string
	ReplaceInPlace              bool
	Auth, Operations            []string
	Stdio                       string
	Guide                       *struct {
		Docs, ConfigEnv, ConfigDirectory, File string
		Versions                               map[string]struct {
			Section []string
			Docs    string
		}
	}
	Repair *struct {
		Adapter string
		Scopes  []string
	}
	CapabilityIncludes []string
	Commands           map[string][]string
	Status             struct {
		NameField   string
		Match       map[string]any
		BearerMatch map[string]any
		Config      *struct {
			Home                    []string
			DirectoryEnv, File, Key string
		}
	}
}

// Products loads the same built-in manifests used by Electron discovery.
func Products() ([]Product, error) {
	entries, err := manifests.ReadDir("registry")
	if err != nil {
		return nil, err
	}
	var products []Product
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		data, err := manifests.ReadFile("registry/" + entry.Name() + "/agent.json")
		if err != nil {
			return nil, err
		}
		p, err := decodeDefinition(entry.Name(), data)
		if err != nil {
			return nil, fmt.Errorf("embedded registry/%s/agent.json: %w", entry.Name(), err)
		}
		products = append(products, p)
	}
	return products, nil
}

// AgentConfiguration names one identity's local service and environment credential.
type AgentConfiguration struct{ Name, URL, Variable string }

// ConfigurationFor derives matching names without using secrets or display names.
func ConfigurationFor(endpoint, id string) AgentConfiguration {
	hash := sha256.Sum256([]byte(endpoint + "\x00" + id))
	return AgentConfiguration{Name: "channelterm-" + strings.ToLower(id), URL: endpoint, Variable: fmt.Sprintf("CHANNELTERM_AGENT_%X", hash[:8])}
}

// Endpoint renders a credential reference for the selected client without reading a token.
func (c AgentConfiguration) Endpoint(adapter string) Endpoint {
	e := Endpoint{Transport: TransportStreamableHTTP, URL: c.URL, ExampleName: c.Name}
	switch adapter {
	case "codex":
		e.TokenVariable = c.Variable
	case "opencode":
		e.Headers = map[string]string{"Authorization": "Bearer {env:" + c.Variable + "}"}
	default:
		e.Headers = map[string]string{"Authorization": "Bearer ${" + c.Variable + "}"}
	}
	return e
}

func (c AgentConfiguration) expand(text string) string {
	return strings.NewReplacer("{{name}}", c.Name, "{{url}}", c.URL, "{{token_env}}", c.Variable, "{{token_env_ref}}", "${"+c.Variable+"}").Replace(text)
}

// outputLimit bounds a child's output even when it ignores its timeout.
type outputLimit struct{ data []byte }

func (b *outputLimit) Write(p []byte) (int, error) {
	if len(b.data)+len(p) > 256*1024 {
		return 0, errors.New("agent response too large")
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

// Launcher is a directly executable invocation prefix for a reviewed Agent CLI.
type Launcher struct {
	File   string   `json:"file"`
	Prefix []string `json:"prefix"`
}

// Launcher resolves supported npm shims without executing a command shell.
func (p Product) Launcher(binary string) (Launcher, error) {
	if !filepath.IsAbs(binary) {
		return Launcher{}, errors.New("absolute executable required")
	}
	prefix := []string{}
	if strings.EqualFold(filepath.Ext(binary), ".cmd") {
		file, err := os.Open(binary)
		if err != nil {
			return Launcher{}, err
		}
		shim, err := io.ReadAll(io.LimitReader(file, 8193))
		_ = file.Close()
		match := npmEntry.FindSubmatch(shim)
		if err != nil || len(shim) > 8192 || match == nil {
			return Launcher{}, errors.New("unsupported Windows launcher; use manual setup")
		}
		dir := filepath.Dir(binary)
		root := filepath.Join(dir, "node_modules")
		if string(match[1]) == ".." {
			if filepath.Base(dir) != ".bin" || filepath.Base(filepath.Dir(dir)) != "node_modules" {
				return Launcher{}, errors.New("invalid local package shim")
			}
			root = filepath.Dir(dir)
		}
		script := filepath.Join(root, string(match[2]))
		if !filepath.IsLocal(string(match[2])) || strings.Contains(string(match[2]), "..") {
			return Launcher{}, errors.New("invalid Windows launcher entry")
		}
		if info, err := os.Stat(script); err != nil || !info.Mode().IsRegular() {
			return Launcher{}, errors.New("Agent entry point unavailable")
		}
		if strings.EqualFold(filepath.Ext(script), ".exe") {
			if !strings.EqualFold(filepath.Base(script), p.Executable+".exe") {
				return Launcher{}, errors.New("unexpected launcher executable")
			}
			binary = script
		} else {
			binary = filepath.Join(dir, "node.exe")
			if info, e := os.Stat(binary); e != nil || !info.Mode().IsRegular() {
				binary, err = exec.LookPath("node.exe")
			}
			if err != nil {
				return Launcher{}, errors.New("Node.js is required for the installed Agent launcher")
			}
			prefix = []string{script}
		}
	}
	return Launcher{binary, prefix}, nil
}

func (p Product) run(ctx context.Context, binary, operation string, c AgentConfiguration) ([]byte, error) {
	args := p.Commands[operation]
	if len(args) == 0 {
		return nil, errors.New("agent operation unavailable")
	}
	expanded := make([]string, len(args))
	for i, arg := range args {
		expanded[i] = c.expand(arg)
	}
	launcher, err := p.Launcher(binary)
	if err != nil {
		return nil, err
	}
	expanded = append(launcher.Prefix, expanded...)
	binary = launcher.File
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, expanded...)
	hideDesktopHelper(cmd)
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	cmd.WaitDelay = time.Second
	cmd.Env = []string{}
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		key = strings.ToUpper(key)
		if key != "CHANNELTERM_HTTP_AUTH_TOKEN" && !strings.HasPrefix(key, "CHANNELTERM_AGENT_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	var output outputLimit
	cmd.Stdout = &output
	if operation == "capability" {
		cmd.Stderr = &output
	}
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s %s command failed", p.Name, operation)
	}
	return output.data, nil
}

// DetectCLI checks for a native executable with this manifest's required flags.
// Shell wrappers are never executed by the Go adapter.
func (p Product) DetectCLI(ctx context.Context) (string, error) {
	binary, err := p.ResolveCLI("")
	if err != nil || binary == "" {
		return binary, err
	}
	_, compatible, err := p.CheckCLI(ctx, binary)
	if err != nil {
		return "", err
	}
	if !compatible {
		return "", fmt.Errorf("%s CLI lacks required capabilities", p.Name)
	}
	return binary, nil
}

// ResolveCLI resolves a registry executable or validates a native picker selection.
func (p Product) ResolveCLI(selected string) (string, error) {
	path, err := p.locateCLI(selected)
	if err != nil {
		return "", err
	}
	return path, nil
}

// locateCLI retains an incompatible PATH hit so discovery can show the row.
// Only a nil error permits use of the returned executable.
func (p Product) locateCLI(selected string) (string, error) {
	if selected == "" {
		path, err := exec.LookPath(p.Executable)
		if errors.Is(err, exec.ErrNotFound) {
			return "", nil
		}
		if err != nil {
			return path, err
		}
		selected = path
	}
	base := filepath.Base(selected)
	valid := base == p.Executable
	if runtime.GOOS == "windows" {
		valid = strings.EqualFold(base, p.Executable+".cmd") || strings.EqualFold(base, p.Executable+".exe")
	}
	if !filepath.IsAbs(selected) || !valid {
		return selected, errors.New("invalid Agent executable")
	}
	info, err := os.Stat(selected)
	if err != nil || !info.Mode().IsRegular() {
		return selected, errors.New("Agent executable unavailable")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0 {
		return selected, errors.New("Agent binary is not executable")
	}
	return selected, nil
}

var agentVersion = regexp.MustCompile(`^(?:[A-Za-z0-9_. -]+ )?v?(\d+\.\d+\.\d+(?:[-+][\w.-]+)?)(?: \([A-Za-z0-9_. -]+\))?$`)

// CheckCLI returns the installed version and whether the declared capabilities are present.
func (p Product) CheckCLI(ctx context.Context, binary string) (string, bool, error) {
	data, err := p.run(ctx, binary, "version", AgentConfiguration{})
	if err != nil {
		return "", false, err
	}
	match := agentVersion.FindStringSubmatch(strings.TrimSpace(string(data)))
	if len(match) != 2 || len(match[1]) > 100 {
		return "", false, errors.New("unrecognized Agent version")
	}
	help, err := p.run(ctx, binary, "capability", AgentConfiguration{})
	if err != nil {
		return match[1], false, err
	}
	for _, flag := range p.CapabilityIncludes {
		if !strings.Contains(string(help), flag) {
			return match[1], false, nil
		}
	}
	return match[1], true, nil
}

// npmEntry recognizes a package entry point in a standard generated npm shim.
// Only this relative path is consumed; the batch program is never evaluated.
var npmEntry = regexp.MustCompile(`(?i)"%dp0%[\\/](node_modules|\.\.)[\\/]((?:@[a-z0-9_-]+[\\/])?[a-z0-9._-]+(?:[\\/][a-z0-9._-]+)*\.(?:exe|c?js|mjs))"\s+%\*`)

// InspectRegistration reads only the official CLI's declared configuration scope.
// An unknown or malformed result must never be treated as a free service name.
func (p Product) InspectRegistration(ctx context.Context, binary string, c AgentConfiguration) (present, matching bool, err error) {
	state, err := p.Registration(ctx, binary, c)
	return state.State != "available", state.State == "registered", err
}

// RegistrationStatus describes one identity's service without exposing third-party values.
type RegistrationStatus struct {
	State       string                   `json:"state"`
	Fingerprint string                   `json:"fingerprint,omitempty"`
	Differences []RegistrationDifference `json:"differences,omitempty"`
}

// RegistrationDifference compares one manifest field using safe, display-only values.
type RegistrationDifference struct {
	Field   string `json:"field"`
	Current any    `json:"current"`
	Target  any    `json:"target"`
}

func registrationValue(value any) any {
	if value == nil {
		return nil
	}
	if v, ok := value.(bool); ok {
		if v {
			return "enabled"
		}
		return "disabled"
	}
	return "configured"
}

func (p Product) readRegistration(ctx context.Context, binary string, c AgentConfiguration) (map[string]any, error) {
	var row map[string]any
	if cfg := p.Status.Config; cfg != nil {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		path := filepath.Join(append([]string{home}, cfg.Home...)...)
		if dir := os.Getenv(cfg.DirectoryEnv); dir != "" {
			if !filepath.IsAbs(dir) {
				return nil, errors.New("agent config directory must be absolute")
			}
			path = filepath.Join(dir, cfg.File)
		}
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() > 4*1024*1024 {
			return nil, errors.New("invalid agent configuration file")
		}
		f, err := os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 4*1024*1024+1))
		var root map[string]json.RawMessage
		if err != nil || int64(len(data)) != info.Size() || uniqueJSON(data) != nil || json.Unmarshal(data, &root) != nil || root == nil {
			return nil, errors.New("invalid agent configuration")
		}
		if servers, ok := root[cfg.Key]; ok {
			var entries map[string]json.RawMessage
			if json.Unmarshal(servers, &entries) != nil || entries == nil {
				return nil, errors.New("invalid server collection")
			}
			if entry, ok := entries[c.Name]; ok {
				if json.Unmarshal(entry, &row) != nil || row == nil {
					return nil, errors.New("invalid existing registration")
				}
			}
		}
	} else {
		data, err := p.run(ctx, binary, "status", c)
		if err != nil {
			return nil, err
		}
		var rows []map[string]any
		if uniqueJSON(data) != nil || json.Unmarshal(data, &rows) != nil || rows == nil {
			return nil, errors.New("invalid CLI registration list")
		}
		for _, r := range rows {
			name, ok := r[p.Status.NameField].(string)
			if !ok {
				return nil, errors.New("invalid CLI registration name")
			}
			if name == c.Name {
				if row != nil {
					return nil, errors.New("ambiguous service name")
				}
				row = r
			}
		}
	}
	return row, nil
}

// InspectLegacy reports only whether the old fixed service name is in use.
func (p Product) InspectLegacy(ctx context.Context, binary string) (RegistrationStatus, error) {
	row, err := p.readRegistration(ctx, binary, AgentConfiguration{Name: serverName})
	if err != nil {
		return RegistrationStatus{State: "unknown"}, err
	}
	if row != nil {
		return RegistrationStatus{State: "conflict"}, nil
	}
	return RegistrationStatus{State: "available"}, nil
}

// Registration compares the selected service to the registry's declared authenticated configuration.
func (p Product) Registration(ctx context.Context, binary string, c AgentConfiguration) (RegistrationStatus, error) {
	row, err := p.readRegistration(ctx, binary, c)
	if err != nil {
		return RegistrationStatus{State: "unknown"}, err
	}
	if row == nil {
		return RegistrationStatus{State: "available"}, nil
	}
	result := RegistrationStatus{State: "registered"}
	expected := make(map[string]any)
	for k, v := range p.Status.Match {
		expected[k] = v
	}
	for k, v := range p.Status.BearerMatch {
		expected[k] = v
	}
	for path, want := range expected {
		var actual any = row
		for _, part := range strings.Split(path, ".") {
			m, _ := actual.(map[string]any)
			actual = m[part]
		}
		a, _ := json.Marshal(actual)
		b, _ := json.Marshal(want)
		if string(a) != c.expand(string(b)) {
			result.State = "conflict"
			difference := RegistrationDifference{path, registrationValue(actual), registrationValue(want)}
			if path == "url" || strings.HasSuffix(path, ".url") {
				if raw, ok := actual.(string); ok {
					if u, e := url.Parse(raw); e == nil && (u.Scheme == "http" || u.Scheme == "https") && net.ParseIP(u.Hostname()) != nil {
						display := u.Scheme + "://" + u.Host
						switch u.Path {
						case "/mcp":
							display += "/mcp"
						case "", "/":
							display += "/"
						default:
							display += "/…"
						}
						difference.Current = display
					}
				}
			}
			if expected, ok := want.(string); ok {
				difference.Target = c.expand(expected)
			}
			result.Differences = append(result.Differences, difference)
		}
	}
	if result.State == "conflict" && !p.recognizedEntry(row) {
		return RegistrationStatus{State: "unknown"}, nil
	}
	if result.State == "conflict" {
		sort.Slice(result.Differences, func(i, j int) bool { return result.Differences[i].Field < result.Differences[j].Field })
		encoded, _ := json.Marshal(row)
		result.Fingerprint = fmt.Sprintf("%x", sha256.Sum256(encoded))
	}
	return result, nil
}

// RegisterCLI performs an official CLI mutation only for an unused service
// name and verifies the resulting entry by a separate passive inspection.
func (p Product) RegisterCLI(ctx context.Context, binary string, c AgentConfiguration) error {
	present, match, err := p.InspectRegistration(ctx, binary, c)
	if err != nil || match {
		return err
	}
	if present {
		return errors.New("existing MCP configuration conflicts with this identity")
	}
	if _, err := p.run(ctx, binary, "registerBearer", c); err != nil {
		return err
	}
	_, match, err = p.InspectRegistration(ctx, binary, c)
	if err != nil {
		return err
	}
	if !match {
		return errors.New("agent CLI registration could not be verified")
	}
	return nil
}

// ChangeRegistration rechecks the reviewed entry immediately before a registry-defined mutation.
func (p Product) ChangeRegistration(ctx context.Context, binary string, c AgentConfiguration, action, review string) error {
	if action == "register-cli" {
		return p.RegisterCLI(ctx, binary, c)
	}
	state, err := p.Registration(ctx, binary, c)
	if err != nil {
		return err
	}
	op := "remove"
	want := "available"
	switch action {
	case "remove-cli":
		if state.State != "registered" {
			return errors.New("registration changed")
		}
	case "replace-cli":
		if !p.ReplaceInPlace || state.State != "conflict" || review == "" || review != state.Fingerprint {
			return errors.New("registration changed")
		}
		op = "registerBearer"
		want = "registered"
	default:
		return errors.New("unsupported registration operation")
	}
	if _, err = p.run(ctx, binary, op, c); err != nil {
		return err
	}
	state, err = p.Registration(ctx, binary, c)
	if err != nil {
		return err
	}
	if state.State != want {
		return errors.New("registration could not be verified")
	}
	return nil
}

// Template renders an identity-specific, credential-free configuration example.
func (p Product) Template(c AgentConfiguration, version string) (string, error) {
	if p.Repair != nil {
		adapters, err := NewAdapters(Options{})
		if err != nil {
			return "", err
		}
		for _, a := range adapters {
			if a.ID() == p.Repair.Adapter {
				e := c.Endpoint(a.ID())
				if adapter, ok := a.(*openCodeAdapter); ok && p.Guide != nil {
					major, _, _ := strings.Cut(version, ".")
					adapter.section = p.Guide.Versions[major].Section
				}
				return a.Example(e)
			}
		}
	}
	if p.Status.Config != nil {
		e := c.Endpoint(p.ID)
		return jsonExample(map[string]any{p.Status.Config.Key: map[string]any{c.Name: map[string]any{"url": e.URL, "headers": e.Headers}}})
	}
	return "", errors.New("manual template unavailable")
}

// Only a recognizable MCP server is eligible for explicit conflict replacement.
func (p Product) recognizedEntry(row map[string]any) bool {
	source := row
	if _, nested := p.Status.Match["transport.type"]; nested {
		source, _ = row["transport"].(map[string]any)
	}
	if source == nil {
		return false
	}
	if value, exists := row["enabled"]; exists {
		if _, ok := value.(bool); !ok {
			return false
		}
	}
	kind, hasKind := source["type"]
	command, hasCommand := source["command"]
	url, hasURL := source["url"]
	if kind == "stdio" || (!hasKind && hasCommand) {
		name, ok := command.(string)
		return ok && name != "" && !hasURL
	}
	if hasCommand {
		return false
	}
	if _, ok := url.(string); !ok || url == "" {
		return false
	}
	if hasKind {
		switch kind {
		case "http", "streamable-http", "streamable_http", "sse", "ws", "websocket":
		default:
			return false
		}
	} else if _, required := p.Status.Match["type"].(string); required {
		return false
	}
	for _, key := range []string{"headers", "http_headers", "env_http_headers", "auth", "oauth"} {
		if v := source[key]; v != nil {
			if _, ok := v.(map[string]any); !ok {
				return false
			}
		}
	}
	return true
}
