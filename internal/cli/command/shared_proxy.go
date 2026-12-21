package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	"github.com/akira-init1/ChannelTerm/internal/mcp"
	"github.com/akira-init1/ChannelTerm/internal/mcp/terminal"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

const instanceHeader = "X-ChannelTerm-Host-Instance"

// incompatibleHostError identifies a missing capability regardless of version.
type incompatibleHostError struct{}

// ErrorCode gives host_start and forwarded tools the same recovery signal.
func (incompatibleHostError) ErrorCode() string { return "host_incompatible" }

// Error tells the operator how to recover without dropping active work.
func (incompatibleHostError) Error() string {
	return "Incompatible Host: missing HTTP instance verification. Ask the user to check active Sessions, upgrade and restart the Host, then reload shared stdio with the same version."
}

// Authenticated proxy requests are pinned through the final tool call. A new
// process can reuse the same TCP address and short references after restart.
func pinHostInstance(instance string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(instanceHeader, instance)
		if expected := r.Header.Get(instanceHeader); expected != "" && expected != instance {
			http.Error(w, "Host instance changed", http.StatusConflict)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func registerLocalTools(r *tool.Registry, a *app.Application, endpoint string) error {
	if err := r.Register(&terminal.SerialProfilesTool{Application: a}); err != nil {
		return err
	}
	if err := r.Register(&terminal.SSHListTargetsTool{Application: a}); err != nil {
		return err
	}
	return r.Register(&terminal.SSHOpenTool{Application: a, HostEndpoint: endpoint, Configure: func(c *sshtransport.Config) error { return configureSSHAuthentication(c, nil, io.Discard) }})
}

func runSharedProxy(ctx context.Context, endpoint string, transport protocol.Transport) error {
	// Only schema methods run locally. No Manager, discovery or device is created.
	catalog := &app.Application{}
	registry, err := registryForApplication(catalog)
	if err != nil {
		return err
	}
	if err = registerLocalTools(registry, catalog, endpoint); err != nil {
		return err
	}
	proxy := &sharedProxy{endpoint: endpoint}
	return mcp.RunProxy(ctx, registry, version, transport, proxy.forward, proxy)
}

type sharedProxy struct {
	endpoint    string
	mu          sync.Mutex
	instance    string
	requireList bool
}

// Either host_start or a forwarded tool can be the first contact. After that,
// only successful Session discovery may replace the remembered instance.
func (p *sharedProxy) observeInstance(id string) (previous string, needsList bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.instance == "" {
		p.instance = id
	}
	return p.instance, p.requireList || p.instance != id
}

// CheckStartup allows reuse of verified local Hosts. Only a refused
// connection to the configured endpoint is eligible for a startup prompt.
func (p *sharedProxy) CheckStartup(ctx context.Context) (string, bool, error) {
	view, err := inspectHost(ctx, p.endpoint)
	if err == nil {
		if err := p.verifyRunning(ctx, view.Record.Instance); err != nil {
			return "", false, err
		}
		return p.endpoint, true, nil
	}
	if !hostConnectionRefused(err) {
		return "", false, fmt.Errorf("verify shared Host: %w", err)
	}
	p.mu.Lock()
	p.requireList = true
	p.mu.Unlock()
	if p.endpoint != configuredHostEndpoint() {
		return "", false, errors.New("selected Host is offline. Ask the user to start this custom endpoint locally")
	}
	return p.endpoint, false, nil
}

// StartApproved consumes the client's one-time decision for the exact endpoint
// shown in the confirmation. The launcher serializes races with other clients.
func (p *sharedProxy) StartApproved(ctx context.Context, endpoint string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if endpoint != p.endpoint || endpoint != configuredHostEndpoint() {
		return errors.New("Host settings changed during confirmation. Review the endpoint again")
	}
	if err := startLocalHost(ctx, endpoint, "agent"); err != nil {
		return err
	}
	view, err := inspectHost(ctx, endpoint)
	if err != nil {
		return fmt.Errorf("verify requested Host: %w", err)
	}
	return p.verifyRunning(ctx, view.Record.Instance)
}

// A successful control probe alone does not guarantee that MCP can pin
// requests to this instance. Verify the handshake without calling any tool.
func (p *sharedProxy) verifyRunning(ctx context.Context, instance string) error {
	client, err := p.connect(ctx, instance)
	if err != nil {
		return err
	}
	if err := client.Close(); err != nil {
		return err
	}
	p.observeInstance(instance)
	return nil
}

func (p *sharedProxy) connect(ctx context.Context, instance string) (*protocol.ClientSession, error) {
	token, err := loadHTTPAuthToken()
	if err != nil {
		return nil, err
	}
	connect, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client, _, err := connectPinnedMCP(connect, p.endpoint, token, instance)
	// Strip the nested HTTP and SDK wrappers for the actionable diagnostic
	// shared by host_start and ordinary calls.
	var incompatible incompatibleHostError
	if errors.As(err, &incompatible) {
		return nil, incompatible
	}
	return client, err
}

// Each tool gets an independent upstream connection. Even discovery and
// retries on a stale Session must leave an offline Host stopped.
func (p *sharedProxy) forward(ctx context.Context, req *protocol.CallToolRequest) (*protocol.CallToolResult, error) {
	view, err := inspectHost(ctx, p.endpoint)
	if hostConnectionRefused(err) {
		p.mu.Lock()
		p.requireList = true
		p.mu.Unlock()
		message := "Host is closed or offline. Stop and tell the user. Only request host_start if the user asks to start it."
		if p.endpoint != configuredHostEndpoint() {
			message = "Selected Host is offline. Ask the user to start it locally."
		}
		return mcp.ToolFailure(req.Params.Name, "host_offline", message), nil
	}
	if err != nil {
		return nil, fmt.Errorf("verify shared Host %s: %w", p.endpoint, err)
	}
	id := view.Record.Instance
	previous, needsList := p.observeInstance(id)
	if needsList && req.Params.Name != "terminal_list_sessions" {
		return mcp.ToolFailure(req.Params.Name, "host_changed", "Call terminal_list_sessions and verify the new full Session ID before continuing."), nil
	}
	client, err := p.connect(ctx, id)
	if err != nil {
		if incompatible, ok := err.(incompatibleHostError); ok {
			return mcp.ToolFailure(req.Params.Name, incompatible.ErrorCode(), incompatible.Error()), nil
		}
		return nil, err
	}
	defer client.Close()
	result, err := client.CallTool(ctx, &protocol.CallToolParams{Name: req.Params.Name, Arguments: req.Params.Arguments})
	if err != nil {
		return nil, fmt.Errorf("shared Host call failed; outcome uncertain, verify before retrying: %w", err)
	}
	if needsList && !result.IsError {
		p.mu.Lock()
		if p.instance == previous {
			p.instance = id
			p.requireList = false
		}
		p.mu.Unlock()
	}
	return result, nil
}
