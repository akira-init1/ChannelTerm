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
	return mcp.RunProxy(ctx, registry, version, transport, proxy.forward)
}

type sharedProxy struct {
	endpoint string
	mu       sync.Mutex
	instance string
}

// A new upstream session per tool keeps cancellation independent of other
// calls and reconnects after idle exit. Never retry an uncertain tool result.
func (p *sharedProxy) forward(ctx context.Context, req *protocol.CallToolRequest) (*protocol.CallToolResult, error) {
	if p.endpoint == configuredHostEndpoint() {
		if err := startLocalHost(ctx, p.endpoint, "agent"); err != nil {
			return nil, err
		}
	}
	view, err := inspectHost(ctx, p.endpoint)
	if err != nil {
		return nil, fmt.Errorf("verify shared Host %s: %w", p.endpoint, err)
	}
	id := view.Record.Instance
	p.mu.Lock()
	if p.instance == "" {
		p.instance = id
	}
	previous := p.instance
	p.mu.Unlock()
	if previous != id && req.Params.Name != "terminal_list_sessions" {
		return nil, errors.New("shared Host changed; call terminal_list_sessions and verify the new full Session ID before continuing")
	}
	token, err := loadHTTPAuthToken()
	if err != nil {
		return nil, err
	}
	connect, cancel := context.WithTimeout(ctx, 5*time.Second)
	client, _, err := connectPinnedMCP(connect, p.endpoint, token, id)
	cancel()
	if err != nil {
		return nil, err
	}
	defer client.Close()
	result, err := client.CallTool(ctx, &protocol.CallToolParams{Name: req.Params.Name, Arguments: req.Params.Arguments})
	if err != nil {
		return nil, fmt.Errorf("shared Host call failed; outcome uncertain, verify before retrying: %w", err)
	}
	if previous != id && !result.IsError {
		p.mu.Lock()
		if p.instance == previous {
			p.instance = id
		}
		p.mu.Unlock()
	}
	return result, nil
}
