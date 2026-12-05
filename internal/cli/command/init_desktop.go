package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	initmcp "github.com/akira-init1/ChannelTerm/internal/init/mcp"
)

type desktopInitRequest struct {
	Version      string               `json:"version,omitempty"`
	AgentID      string               `json:"agent_id,omitempty"`
	Product      string               `json:"agent_type,omitempty"`
	Executable   string               `json:"executable,omitempty"`
	Action       string               `json:"action"`
	Target       initmcp.RepairTarget `json:"target"`
	Endpoint     string               `json:"endpoint,omitempty"`
	Fingerprint  string               `json:"fingerprint,omitempty"`
	Replace      bool                 `json:"replace,omitempty"`
	FileFallback bool                 `json:"file_fallback,omitempty"`
}

type desktopInitReply struct {
	OK    bool   `json:"ok"`
	Code  string `json:"code,omitempty"`
	Value any    `json:"value,omitempty"`
}

// runDesktopInit is a fixed local JSON bridge, not an HTTP administration route.
// It reads one bounded request and emits one secret-free result. Exact paths and
// sanitized entry previews are intended for Main's native confirmation only.
func runDesktopInit(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	if len(args) != 0 {
		return errors.New("init --mcp-desktop accepts one JSON request on stdin and no other arguments")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	write := func(value any, code string) error {
		return json.NewEncoder(output).Encode(desktopInitReply{OK: code == "", Code: code, Value: value})
	}
	data, err := io.ReadAll(io.LimitReader(input, 16385))
	if err != nil || len(data) > 16384 {
		return write(nil, "invalid_request")
	}
	var request desktopInitRequest
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || !json.Valid(data) {
		return write(nil, "invalid_request")
	}
	if !initmcp.SafeRepairEndpoint(request.Endpoint) {
		return write(nil, "invalid_endpoint")
	}
	products, err := initmcp.Products()
	if err != nil {
		return write(nil, "invalid_registry")
	}
	for _, product := range products {
		if product.ID == request.Product {
			return desktopProductRequest(ctx, request, product, write)
		}
	}
	return write(nil, "invalid_request")
}

var desktopAgentID = regexp.MustCompile(`^CL-[a-f0-9]{32}$`)

func desktopProductRequest(ctx context.Context, q desktopInitRequest, p initmcp.Product, write func(any, string) error) error {
	if q.AgentID != "" && !desktopAgentID.MatchString(q.AgentID) {
		return write(nil, "invalid_request")
	}
	binary, err := p.ResolveCLI(q.Executable)
	if err != nil {
		return write(nil, "invalid_request")
	}
	cfg := initmcp.ConfigurationFor(q.Endpoint, q.AgentID)
	switch q.Action {
	case "launcher":
		launch, err := p.Launcher(binary)
		if err != nil {
			return write(nil, "invalid_request")
		}
		return write(launch, "")
	case "detect":
		if binary == "" {
			return write(map[string]any{"installed": false}, "")
		}
		version, compatible, _ := p.CheckCLI(ctx, binary)
		return write(map[string]any{"installed": true, "executable": binary, "version": version, "compatible": compatible}, "")
	case "template":
		if q.AgentID == "" {
			cfg.Name = "channelterm-<agent-id>"
			cfg.Variable = "CHANNELTERM_AGENT_EXAMPLE"
		}
		example, err := p.Template(cfg, q.Version)
		if err != nil {
			return write(nil, "configuration_unavailable")
		}
		return write(example, "")
	case "register-cli", "remove-cli", "replace-cli", "inspect-cli":
		if p.Status.NameField == "" || (binary == "" && (q.Action != "inspect-cli" || p.Status.Config == nil)) {
			return write(nil, "invalid_request")
		}
		if q.Action == "inspect-cli" {
			var state initmcp.RegistrationStatus
			if q.AgentID == "" {
				state, _ = p.InspectLegacy(ctx, binary)
			} else {
				state, _ = p.Registration(ctx, binary, cfg)
			}
			return write(state, "")
		}
		if q.AgentID == "" {
			return write(nil, "invalid_request")
		}
		if err := p.ChangeRegistration(ctx, binary, cfg, q.Action, q.Fingerprint); err != nil {
			return write(nil, "registration_failed")
		}
		return write(nil, "")
	}
	if p.Repair == nil || !slices.Contains(p.Repair.Scopes, q.Target.Scope) || q.Target.Client != "" || q.Target.OpenCodeV1 {
		return write(nil, "invalid_request")
	}
	if q.Action != "preview" && q.Action != "apply" && q.Action != "recover" {
		return write(nil, "invalid_request")
	}
	if q.Action != "preview" && (q.AgentID == "" || !q.FileFallback) {
		return write(nil, "invalid_request")
	}
	locations, err := desktopRepairLocations()
	if err != nil {
		return write(nil, "configuration_scope")
	}
	q.Target.Client = p.Repair.Adapter
	if q.Target.Client == "claude" && os.Getenv("CLAUDE_CONFIG_DIR") != "" {
		return write(nil, "configuration_scope")
	}
	if q.Target.Client == "opencode" {
		for _, key := range []string{"OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "OPENCODE_CONFIG_CONTENT"} {
			if os.Getenv(key) != "" {
				return write(nil, "configuration_scope")
			}
		}
		v, _, err := p.CheckCLI(ctx, binary)
		if err != nil || !(strings.HasPrefix(v, "1.") || strings.HasPrefix(v, "2.")) {
			return write(nil, "unsupported_client_version")
		}
		q.Target.OpenCodeV1 = strings.HasPrefix(v, "1.")
	}
	plan, err := initmcp.PreviewRepair(locations, q.Target, q.Endpoint, q.AgentID)
	if err != nil {
		return write(nil, "configuration_unavailable")
	}
	journal, err := desktopRepairJournalPath()
	if err != nil {
		return write(nil, "configuration_scope")
	}
	if q.Action == "preview" {
		_, statErr := os.Lstat(journal)
		return write(map[string]any{"plan": plan, "pending": !errors.Is(statErr, os.ErrNotExist)}, "")
	}
	if plan.Fingerprint != q.Fingerprint {
		return write(nil, "configuration_changed")
	}
	c := desktopRepairCoordinator{journal: journal}
	var result desktopRepairResult
	if q.Action == "recover" {
		result, err = c.recover(ctx, plan.Path, q.Endpoint, q.AgentID)
	} else {
		result, err = c.apply(ctx, plan, q.Endpoint, q.AgentID, q.Fingerprint, q.Replace)
	}
	if err != nil {
		if result.State == "recovery_required" {
			return write(result, "recovery_required")
		}
		return write(nil, "apply_failed")
	}
	return write(result, "")
}

func desktopRepairJournalPath() (string, error) {
	path, err := config.DefaultHTTPHostPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), "mcp-repair.json"), nil
}

func desktopRepairLocations() (initmcp.RepairLocations, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return initmcp.RepairLocations{}, err
	}
	xdg := os.Getenv("XDG_CONFIG_HOME")
	if xdg == "" {
		xdg = filepath.Join(home, ".config")
	}
	locations := initmcp.RepairLocations{Options: initmcp.Options{Home: home}, OpenCodeDirectory: filepath.Join(xdg, "opencode"), CodexDirectory: os.Getenv("CODEX_HOME")}
	for _, path := range []string{locations.OpenCodeDirectory, locations.CodexDirectory} {
		if path != "" && !filepath.IsAbs(path) {
			return locations, errors.New("client configuration override must be absolute")
		}
	}
	return locations, nil
}
