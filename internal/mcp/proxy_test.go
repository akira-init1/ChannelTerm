package mcp

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

const testEndpoint = "http://127.0.0.1:37999/mcp"

type testProxyHost struct{ launches atomic.Int32 }

func (*testProxyHost) CheckStartup(context.Context) (string, bool, error) {
	return testEndpoint, false, nil
}
func (h *testProxyHost) StartApproved(_ context.Context, endpoint string) error {
	if endpoint != testEndpoint {
		return errors.New("wrong endpoint")
	}
	h.launches.Add(1)
	return nil
}

// Exercise the SDK round trip. Only the final process launch is simulated.
func TestHostStartNeedsInteractiveApproval(t *testing.T) {
	const endpoint = testEndpoint
	for _, tc := range []struct {
		name       string
		action     string
		answer     any
		wantLaunch bool
	}{
		{"unsupported", "", nil, false},
		{"decline", "decline", nil, false},
		{"cancel", "cancel", nil, false},
		{"missing answer", "accept", nil, false},
		{"unchecked", "accept", false, false},
		{"approved", "accept", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, registry, _ := newTestRegistry(t)
			defer manager.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var prompts atomic.Int32
			host := &testProxyHost{}
			opts := &protocol.ClientOptions{}
			if tc.action != "" {
				opts.ElicitationHandler = func(_ context.Context, req *protocol.ElicitRequest) (*protocol.ElicitResult, error) {
					prompts.Add(1)
					if !strings.Contains(req.Params.Message, endpoint) || req.Params.Mode != "form" {
						t.Errorf("unexpected prompt: %+v", req.Params)
					}
					res := &protocol.ElicitResult{Action: tc.action}
					if tc.answer != nil {
						res.Content = map[string]any{"start": tc.answer}
					}
					return res, nil
				}
			}
			left, right := protocol.NewInMemoryTransports()
			done := make(chan error, 1)
			go func() {
				done <- RunProxy(ctx, registry, "test", left, func(context.Context, *protocol.CallToolRequest) (*protocol.CallToolResult, error) {
					return nil, errors.New("unexpected upstream dispatch")
				}, host)
			}()
			client, err := protocol.NewClient(&protocol.Implementation{Name: "test", Version: "1"}, opts).Connect(ctx, right, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			for _, args := range []map[string]any{{"approved": true}, {"start": true}, {"endpoint": endpoint}} {
				res, err := client.CallTool(ctx, &protocol.CallToolParams{Name: "host_start", Arguments: args})
				if err != nil || !res.IsError || prompts.Load() != 0 || host.launches.Load() != 0 {
					t.Fatalf("accepted tool input %v: %+v %v", args, res, err)
				}
			}
			for i := int32(1); i <= 2; i++ {
				res, err := client.CallTool(ctx, &protocol.CallToolParams{Name: "host_start", Arguments: map[string]any{}})
				if err != nil || res.IsError == tc.wantLaunch || res.StructuredContent == nil {
					t.Fatalf("result %+v %v", res, err)
				}
				if tc.action != "" && prompts.Load() != i {
					t.Fatalf("prompt count %d", prompts.Load())
				}
				if (tc.wantLaunch && host.launches.Load() != i) || (!tc.wantLaunch && host.launches.Load() != 0) {
					t.Fatalf("launch count %d", host.launches.Load())
				}
			}
			client.Close()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}

func TestHostStartupConfirmationCannotBeReused(t *testing.T) {
	for _, mode := range []string{"unsolicited", "expired", "wrong-type", "canceled", "approved"} {
		t.Run(mode, func(t *testing.T) {
			host := &testProxyHost{}
			s := &hostStartup{host: host, endpoint: testEndpoint}
			reply := &protocol.ElicitResult{Action: "accept", Content: map[string]any{"start": true}}
			params := &protocol.CallToolParamsRaw{RequestState: "once", InputResponses: protocol.InputResponseMap{"confirm": reply}}
			req := &protocol.CallToolRequest{Params: params}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode != "unsolicited" {
				s.state = "once"
				s.expires = time.Now().Add(time.Minute)
			}
			switch mode {
			case "expired":
				s.expires = time.Now().Add(-time.Second)
			case "wrong-type":
				reply.Content["start"] = "true"
			case "canceled":
				cancel()
			case "approved":
				pending, err := s.call(ctx, &protocol.CallToolRequest{Params: &protocol.CallToolParamsRaw{}})
				if err != nil || !pending.IsError || s.state != "once" {
					t.Fatal("second request replaced pending confirmation")
				}
			}
			res, err := s.call(ctx, req)
			approved := mode == "approved"
			if err != nil || res.IsError == approved || (host.launches.Load() == 1) != approved {
				t.Fatalf("result %+v, error %v, launches %d", res, err, host.launches.Load())
			}
			before := host.launches.Load()
			reply.Content["start"] = true
			res, err = s.call(context.Background(), req)
			if err != nil || !res.IsError || host.launches.Load() != before {
				t.Fatal("consumed confirmation launched a Host")
			}
		})
	}
}
