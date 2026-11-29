package mcp

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

//go:embed registry/*/agent.json
var manifests embed.FS

// Product is the executable and registration subset of a reviewed product manifest.
type Product struct {
	ID                 string
	Name               string
	Executable         string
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
		data, err := manifests.ReadFile("registry/" + entry.Name() + "/agent.json")
		if err != nil {
			return nil, err
		}
		var p Product
		if json.Unmarshal(data, &p) != nil || p.ID != entry.Name() {
			return nil, errors.New("invalid agent manifest")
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

func (p Product) run(ctx context.Context, binary, operation string, c AgentConfiguration) ([]byte, error) {
	args := p.Commands[operation]
	if len(args) == 0 {
		return nil, errors.New("agent operation unavailable")
	}
	expanded := make([]string, len(args))
	for i, arg := range args {
		expanded[i] = c.expand(arg)
	}
	if strings.EqualFold(filepath.Ext(binary), ".cmd") {
		file, err := os.Open(binary)
		if err != nil {
			return nil, err
		}
		shim, err := io.ReadAll(io.LimitReader(file, 8193))
		_ = file.Close()
		match := npmEntry.FindSubmatch(shim)
		if err != nil || len(shim) > 8192 || match == nil {
			return nil, errors.New("unsupported Windows launcher; use manual setup")
		}
		script := filepath.Join(filepath.Dir(binary), "node_modules", string(match[1]))
		if !filepath.IsLocal(string(match[1])) || strings.Contains(string(match[1]), "..") {
			return nil, errors.New("invalid Windows launcher entry")
		}
		if strings.EqualFold(filepath.Ext(script), ".exe") {
			if !strings.EqualFold(filepath.Base(script), p.Executable+".exe") {
				return nil, errors.New("unexpected launcher executable")
			}
			binary = script
		} else {
			binary, err = exec.LookPath("node.exe")
			if err != nil {
				return nil, errors.New("Node.js is required for the installed Agent launcher")
			}
			expanded = append([]string{script}, expanded...)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, expanded...)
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
	binary, err := exec.LookPath(p.Executable)
	if errors.Is(err, exec.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if strings.EqualFold(filepath.Ext(binary), ".bat") {
		return "", fmt.Errorf("%s requires a native executable or manual configuration", p.Name)
	}
	if _, err := p.run(ctx, binary, "version", AgentConfiguration{}); err != nil {
		return "", err
	}
	help, err := p.run(ctx, binary, "capability", AgentConfiguration{})
	if err != nil {
		return "", err
	}
	for _, flag := range p.CapabilityIncludes {
		if !strings.Contains(string(help), flag) {
			return "", fmt.Errorf("%s CLI lacks required capabilities", p.Name)
		}
	}
	return binary, nil
}

// npmEntry recognizes a package entry point in a standard generated npm shim.
// Only this relative path is consumed; the batch program is never evaluated.
var npmEntry = regexp.MustCompile(`(?i)"%dp0%[\\/]node_modules[\\/]((?:@[a-z0-9_-]+[\\/])?[a-z0-9._-]+(?:[\\/][a-z0-9._-]+)*\.(?:exe|c?js|mjs))"\s+%\*`)

// InspectRegistration reads only the official CLI's declared configuration scope.
// An unknown or malformed result must never be treated as a free service name.
func (p Product) InspectRegistration(ctx context.Context, binary string, c AgentConfiguration) (present, matching bool, err error) {
	var row map[string]any
	if cfg := p.Status.Config; cfg != nil {
		home, err := os.UserHomeDir()
		if err != nil {
			return false, false, err
		}
		path := filepath.Join(append([]string{home}, cfg.Home...)...)
		if dir := os.Getenv(cfg.DirectoryEnv); dir != "" {
			if !filepath.IsAbs(dir) {
				return false, false, errors.New("agent config directory must be absolute")
			}
			path = filepath.Join(dir, cfg.File)
		}
		f, err := os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			return false, false, nil
		}
		if err != nil {
			return false, false, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 4*1024*1024+1))
		var root map[string]json.RawMessage
		if err != nil || len(data) > 4*1024*1024 || json.Unmarshal(data, &root) != nil || root == nil {
			return false, false, errors.New("invalid agent configuration")
		}
		if servers, ok := root[cfg.Key]; ok {
			var entries map[string]json.RawMessage
			if json.Unmarshal(servers, &entries) != nil || entries == nil {
				return false, false, errors.New("invalid server collection")
			}
			if entry, ok := entries[c.Name]; ok {
				if json.Unmarshal(entry, &row) != nil || row == nil {
					return true, false, errors.New("invalid existing registration")
				}
			}
		}
	} else {
		data, err := p.run(ctx, binary, "status", c)
		if err != nil {
			return false, false, err
		}
		var rows []map[string]any
		if json.Unmarshal(data, &rows) != nil || rows == nil {
			return false, false, errors.New("invalid CLI registration list")
		}
		for _, r := range rows {
			name, ok := r[p.Status.NameField].(string)
			if !ok {
				return false, false, errors.New("invalid CLI registration name")
			}
			if name == c.Name {
				if row != nil {
					return true, false, errors.New("ambiguous service name")
				}
				row = r
			}
		}
	}
	if row == nil {
		return false, false, nil
	}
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
			return true, false, nil
		}
	}
	return true, true, nil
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
