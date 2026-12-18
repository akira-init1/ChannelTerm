package command

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	"github.com/akira-init1/ChannelTerm/internal/mcp"
)

type idleTestSession struct{ session.Session }

func (idleTestSession) PublishEvent(session.Event)  {}
func (idleTestSession) ID() string                  { return "test-open" }
func (idleTestSession) State() session.SessionState { return session.StateOpen }
func (idleTestSession) Close() error                { return nil }

func TestAutoHostExpiry(t *testing.T) {
	for _, source := range []string{"cli", "agent", "manual", "autostart"} {
		t.Run(source, func(t *testing.T) {
			manager := session.NewManager()
			defer manager.Close()
			a, err := app.New(app.Dependencies{Manager: manager})
			if err != nil {
				t.Fatal(err)
			}
			seconds := 300
			h := newHostLifetime(a, config.Host{KeepDetached: true, IdleTimeout: &seconds}, source)
			if h.expire(h.started.Add(299 * time.Second)) {
				t.Fatal("expired early")
			}
			if !h.enter() || h.expire(h.started.Add(time.Hour)) {
				t.Fatal("expired during call")
			}
			h.leave()
			if err := manager.Register(idleTestSession{}); err != nil {
				t.Fatal(err)
			}
			if h.expire(h.started.Add(time.Hour)) {
				t.Fatal("closed open Session")
			}
			manager.Remove("test-open")
			automatic := source == "cli" || source == "agent"
			if h.expire(h.started.Add(time.Hour+300*time.Second)) != automatic {
				t.Fatalf("unexpected expiry for %s", source)
			}
			if h.enter() == automatic {
				t.Fatal("incorrect admission after expiry")
			}
			if automatic && manager.Register(idleTestSession{}) == nil {
				t.Fatal("registration raced idle shutdown")
			}
		})
	}
}

func TestZeroDelayHostLifecycle(t *testing.T) {
	for _, source := range []string{"cli", "agent", "manual", "autostart"} {
		t.Run(source, func(t *testing.T) {
			m := session.NewManager()
			defer m.Close()
			a, err := app.New(app.Dependencies{Manager: m})
			if err != nil {
				t.Fatal(err)
			}
			settings := config.Host{}
			if source == "agent" {
				zero := 0
				settings.IdleTimeout = &zero
			}
			h := newHostLifetime(a, settings, source)
			if h.expire(h.started) || !h.enter() {
				t.Fatal("Host stopped before startup completed")
			}
			if err := m.Register(idleTestSession{}); err != nil {
				t.Fatal(err)
			}
			h.opened("test-open", terminalOpen, false)
			h.leave()
			if !h.automatic() && h.info().Usage["test-open"].Reason != "" {
				t.Fatal("persistent Host reported a terminal handoff timer")
			}
			if h.expire(time.Now()) {
				t.Fatal("expired before terminal handoff")
			}
			first, ok := h.terminal("test-open")
			if !ok {
				t.Fatal("initial attachment failed")
			}
			second, ok := h.terminal("test-open")
			if !ok {
				t.Fatal("second attachment failed")
			}
			first()
			if h.expire(time.Now()) || h.info().Usage["test-open"].Terminals != 1 {
				t.Fatal("closed another window")
			}
			second()
			if source == "manual" || source == "autostart" {
				if h.expire(time.Now().Add(time.Hour)) || len(a.ListSessions()) != 1 {
					t.Fatal("persistent Host lost a Session")
				}
				return
			}
			select {
			case <-h.wake:
			default:
				t.Fatal("no idle signal")
			}
			if !h.expire(time.Now()) || len(a.ListSessions()) != 0 {
				t.Fatal("default detach must release both Session and Host without grace")
			}
		})
	}
}

func TestZeroDelayHostStartupIsBounded(t *testing.T) {
	for _, phase := range []string{"discovery", "failed open", "unattached", "keep"} {
		t.Run(phase, func(t *testing.T) {
			m := session.NewManager()
			defer m.Close()
			a, err := app.New(app.Dependencies{Manager: m})
			if err != nil {
				t.Fatal(err)
			}
			h := newHostLifetime(a, config.Host{}, "cli")
			if phase != "discovery" {
				if !h.enter() {
					t.Fatal("open refused")
				}
				if phase != "failed open" {
					if err := m.Register(idleTestSession{}); err != nil {
						t.Fatal(err)
					}
					h.opened("test-open", terminalOpen, false)
				}
				h.leave()
			}
			now := time.Now()
			switch phase {
			case "discovery", "unattached":
				if h.expire(now) || h.info().Reason == "" {
					t.Fatal("missing startup protection")
				}
				now = now.Add(hostStartupTimeout)
			case "keep":
				if !h.setKeep("test-open", true) || h.expire(now.Add(time.Hour)) || !h.setKeep("test-open", false) {
					t.Fatal("Keep failed")
				}
				now = time.Now()
			}
			if !h.expire(now) || len(a.ListSessions()) != 0 {
				t.Fatal("unused Host leaked")
			}
		})
	}
}

type retainedTestSession struct{ idleTestSession }

func (retainedTestSession) State() session.SessionState { return session.StateClosed }

func TestRetainedOutputDoesNotHideIdleCountdown(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	a, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(retainedTestSession{}); err != nil {
		t.Fatal(err)
	}
	seconds := 300
	h := newHostLifetime(a, config.Host{IdleTimeout: &seconds}, "agent")
	if h.info().Remaining == nil || !h.expire(h.started.Add(300*time.Second)) {
		t.Fatal("retained output should allow idle countdown and expiry")
	}
}

type idleSession struct {
	idleTestSession
	id string
}

func (s idleSession) ID() string { return s.id }

func TestIndependentIdleExpiry(t *testing.T) {
	for _, source := range []string{"cli", "agent"} {
		t.Run(source, func(t *testing.T) {
			m := session.NewManager()
			defer m.Close()
			a, err := app.New(app.Dependencies{Manager: m})
			if err != nil {
				t.Fatal(err)
			}
			seconds := 300
			h := newHostLifetime(a, config.Host{IdleTimeout: &seconds}, source)
			for _, id := range []string{"one", "two", "three"} {
				if err := m.Register(idleSession{id: id}); err != nil {
					t.Fatal(err)
				}
				h.opened(id, terminalOpen, false)
			}
			leave1, ok := h.terminal("one")
			if !ok {
				t.Fatal("terminal refused")
			}
			leave2, ok := h.terminal("one")
			if !ok || h.info().Usage["one"].Terminals != 2 {
				t.Fatal("second terminal missing")
			}
			leave1()
			if !h.setKeep("two", true) || h.setKeep("missing", true) {
				t.Fatal("Keep validation")
			}
			if h.expire(time.Now().Add(time.Hour)) {
				t.Fatal("stopped active Host")
			}
			if _, ok := m.Get("three"); ok {
				t.Fatal("unrelated detached Session retained")
			}
			if _, ok := m.Get("two"); !ok {
				t.Fatal("lost kept Session")
			}
			if h.info().Usage["one"].Terminals != 1 {
				t.Fatal("lost second terminal")
			}
			leave2()
			if !h.setKeep("two", false) {
				t.Fatal("release failed")
			}
			if h.expire(time.Now().Add(299 * time.Second)) {
				t.Fatal("no grace period")
			}
			if !h.expire(time.Now().Add(301*time.Second)) || len(a.ListSessions()) != 0 {
				t.Fatal("idle Sessions or Host retained")
			}
			if _, ok := h.terminal("one"); ok {
				t.Fatal("admitted during shutdown")
			}
		})
	}
}

type waitingTool struct {
	tool.Tool
	started chan struct{}
}

func (waitingTool) Name() string { return "terminal_wait" }
func (t waitingTool) Call(ctx context.Context, _ json.RawMessage) (tool.Result, error) {
	close(t.started)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestToolCallProtectsOnlyItsSession(t *testing.T) {
	m := session.NewManager()
	defer m.Close()
	a, err := app.New(app.Dependencies{Manager: m})
	if err != nil {
		t.Fatal(err)
	}
	h := newHostLifetime(a, config.Host{}, "agent")
	for _, id := range []string{"board", "other"} {
		if err := m.RegisterWithMetadata(idleSession{id: id}, session.SessionMetadata{Transport: "serial", Endpoint: id}); err != nil {
			t.Fatal(err)
		}
		h.opened(id, agentOpen, false)
	}

	started := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := (trackedTool{Tool: waitingTool{started: started}, lifetime: h}).Call(ctx, json.RawMessage("{\"session_id\":\"SER-1\"}"))
		done <- err
	}()
	<-started
	if h.expire(time.Now().Add(time.Hour)) || h.info().Usage["board"].Reason != "tool running" || len(a.ListSessions()) != 1 {
		t.Fatal("wrong Session expired")
	}
	cancel()
	if <-done != context.Canceled || h.info().ActiveCalls != 0 {
		t.Fatal("wait did not release timer")
	}
	last := h.sessions["board"].lastBusy
	if h.expire(last.Add(299*time.Second)) || !h.expire(last.Add(300*time.Second)) {
		t.Fatal("idle limit must restart when the call ends")
	}
}

func testLocalHost(t *testing.T, settings config.Host, ids ...string) (context.Context, context.CancelFunc, *hostLifetime, hostRecord, <-chan struct{}) {
	t.Helper()
	return testHostWithRegistration(t, settings, true, ids...)
}

func testHostWithRegistration(t *testing.T, settings config.Host, registration bool, ids ...string) (context.Context, context.CancelFunc, *hostLifetime, hostRecord, <-chan struct{}) {
	t.Helper()
	isolateOverview(t)
	const token = "test-pty-keep"
	t.Setenv(httpAuthTokenEnvVar, token)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	record := newHostRecord(listener.Addr().String(), "/sessions")
	m := session.NewManager()
	t.Cleanup(func() { _ = m.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	t.Cleanup(cancel)
	for _, id := range ids {
		s, err := session.New(id, newAttachTestTransport())
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		if err = m.RegisterWithMetadata(s, session.SessionMetadata{Transport: "serial", Endpoint: "fake-" + id}); err != nil {
			t.Fatal(err)
		}
	}
	a, err := app.New(app.Dependencies{Manager: m})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := registryForApplication(a)
	if err != nil {
		t.Fatal(err)
	}
	h := newHostLifetime(a, settings, "cli")
	registry, err = h.track(registry)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := localSSHTLS()
	if err != nil {
		t.Fatal(err)
	}
	lifetime := h
	if !registration {
		// Older Hosts expose host-info without runtime or host-terminal.
		lifetime = nil
	}
	op := &hostOperator{Handler: localOperatorHandler(ctx, a, cert, token, record.Path, cancel, record, lifetime), record: record}
	done := make(chan struct{})
	var serverErr error
	go func() {
		defer close(done)
		serverErr = serveMCPHTTP(ctx, registry, listener, record.Path, token, false, io.Discard, false, op)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		if serverErr != nil {
			t.Error(serverErr)
		}
	})
	for _, id := range ids {
		if !h.enter() {
			t.Fatal("setup refused")
		}
		h.opened(id, terminalOpen, false)
		h.leave()
	}
	return ctx, cancel, h, record, done
}

func TestManagedAttachInputEOF(t *testing.T) {
	for _, mode := range []string{"last", "another window", "kept"} {
		t.Run(mode, func(t *testing.T) {
			ctx, stop, h, record, done := testLocalHost(t, config.Host{}, "alpha")
			if mode == "another window" {
				release, ok := h.terminal("alpha")
				if !ok {
					t.Fatal("first terminal refused")
				}
				defer release()
			}
			if mode == "kept" && !h.setKeep("alpha", true) {
				t.Fatal("keep failed")
			}
			go h.watch(ctx, stop)
			client, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			var out strings.Builder
			err := runAttachSession(client, []string{"SER-1", "--endpoint", record.endpoint()}, strings.NewReader(""), &out, newMCPAttachSession)
			if err != nil || client.Err() != nil || !strings.Contains(out.String(), "Detached.") {
				t.Fatalf("input EOF did not detach cleanly: %v, context %v, output %q", err, client.Err(), out.String())
			}
			if mode == "last" {
				select {
				case <-done:
					if len(h.app.ListSessions()) != 0 {
						t.Fatal("last terminal left a Session behind")
					}
				case <-client.Done():
					t.Fatal("last terminal left the Host running")
				}
				return
			}
			want := 0
			if mode == "another window" {
				want = 1
			}
			for {
				row, ok := h.info().Usage["alpha"]
				if !ok || ctx.Err() != nil {
					t.Fatal("protected Session closed")
				}
				if row.Terminals == want && row.Kept == (mode == "kept") {
					break
				}
				select {
				case <-client.Done():
					t.Fatalf("wrong registration after EOF: %+v", row)
				case <-time.After(5 * time.Millisecond):
				}
			}
		})
	}
}

func TestManagedAttachRejectsUnregisteredWindow(t *testing.T) {
	ctx, _, h, record, _ := testLocalHost(t, config.Host{}, "alpha")
	release, ok := h.terminal("alpha")
	if !ok {
		t.Fatal("first terminal refused")
	}
	defer release()
	factory := func(ctx context.Context, endpoint, id string) (attachSession, error) {
		client, err := newMCPAttachSession(ctx, endpoint, id)
		if err != nil {
			return nil, err
		}
		// The initialized HTTP client still works, but the separate operator
		// connection must authenticate again before this window can send input.
		t.Setenv(httpAuthTokenEnvVar, "rejected-registration")
		return client, nil
	}
	input := strings.NewReader("\x1dq")
	err := runAttachSession(ctx, []string{"alpha", "--endpoint", record.endpoint()}, input, io.Discard, factory)
	if err == nil || !strings.Contains(err.Error(), "register terminal") || strings.Contains(err.Error(), "rejected-registration") {
		t.Fatalf("registration error = %v", err)
	}
	if input.Len() != 2 || h.info().Usage["alpha"].Terminals != 1 {
		t.Fatal("rejected window consumed input or affected the first window")
	}
}

func TestLocalhostManagedAttach(t *testing.T) {
	ctx, stop, h, record, done := testLocalHost(t, config.Host{}, "alpha")
	go h.watch(ctx, stop)
	endpoint := strings.Replace(record.endpoint(), "127.0.0.1", "localhost", 1)
	if _, err := inspectHost(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	if err := runAttachSession(ctx, []string{"SER-1", "--endpoint", endpoint}, strings.NewReader("\x1dq"), io.Discard, newMCPAttachSession); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		if len(h.app.ListSessions()) != 0 {
			t.Fatal("localhost window left an open Session")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("localhost window did not register and release")
	}
}

func TestManagedAttachRejectsChangedHost(t *testing.T) {
	ctx, _, h, record, _ := testLocalHost(t, config.Host{}, "alpha")
	// Model a client initialized before another Host took over the address.
	client := mcpAttachSession{host: mcpHostInfo{instance: "previous-instance"}, listed: mcpListedSession{ID: "alpha"}}
	conn, err := client.registerTerminal(ctx, record.endpoint())
	if conn != nil {
		_ = conn.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "Host instance changed") {
		t.Fatalf("stale registration error = %v", err)
	}
	if h.info().Usage["alpha"].Reason != "waiting for first terminal" {
		t.Fatal("stale client changed the new Host's idle policy")
	}
}

func TestAttachLegacyHostWithoutRegistration(t *testing.T) {
	ctx, _, _, record, _ := testHostWithRegistration(t, config.Host{}, false, "alpha")
	err := runAttachSession(ctx, []string{"alpha", "--endpoint", record.endpoint()}, strings.NewReader("\x1dq"), io.Discard, newMCPAttachSession)
	if err != nil {
		t.Fatal(err)
	}
}

func TestLegacyTerminalRegistration(t *testing.T) {
	client := mcpAttachSession{host: mcpHostInfo{instance: "same"}, listed: mcpListedSession{ID: "alpha"}}
	view := hostView{Record: hostRecord{Instance: "same"}, Sessions: []hostSession{{ID: "alpha"}},
		Runtime: &hostRuntimeInfo{Source: "manual"}}
	if !client.legacyTerminalHost(view) {
		t.Fatal("rejected older Host with timers but no terminal usage")
	}
	view.Runtime.Usage = map[string]sessionRuntime{}
	if client.legacyTerminalHost(view) {
		t.Fatal("accepted an empty usage map as a legacy Host")
	}
	view.Runtime = nil
	view.Record.Instance = "replacement"
	if client.legacyTerminalHost(view) {
		t.Fatal("accepted replacement Host")
	}
	view.Record.Instance = "same"
	view.Sessions = nil
	if client.legacyTerminalHost(view) {
		t.Fatal("accepted missing Session")
	}
}

func TestFailedSSHReplyBeforeIdleExit(t *testing.T) {
	ctx, stop, h, record, done := testLocalHost(t, config.Host{})
	go h.watch(ctx, stop)
	client, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	_, err := localHostRequest(client, record.Address, sshSetupMessage{Kind: "open", MCPPath: record.Path, Host: "127.0.0.1", Port: 1, User: "test", Identities: []string{filepath.Join(dir, "missing-key")}, TrustPath: filepath.Join(dir, "known_hosts")})
	if err == nil || !strings.Contains(err.Error(), "missing-key") {
		t.Fatalf("missing setup error: %v", err)
	}
	select {
	case <-done:
	case <-client.Done():
		t.Fatal("failed SSH setup kept Host alive")
	}
}

type runningCommand struct{ waitingTool }

func (runningCommand) Name() string { return "terminal_exec" }

func TestLastTerminalCancelsOnlyItsSession(t *testing.T) {
	ctx, _, h, _, _ := testLocalHost(t, config.Host{}, "alpha", "beta")
	first, _ := h.terminal("alpha")
	second, _ := h.terminal("alpha")
	other, _ := h.terminal("beta")
	run := func(id string) <-chan error {
		started := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			_, err := (trackedTool{Tool: runningCommand{waitingTool: waitingTool{started: started}}, lifetime: h}).Call(ctx, json.RawMessage("{\"session_id\":\""+id+"\"}"))
			done <- err
		}()
		<-started
		return done
	}
	a, b := run("SER-1"), run("beta")
	first()
	if !h.info().Usage["alpha"].Busy {
		t.Fatal("active command not visible")
	}
	select {
	case <-a:
		t.Fatal("second window lost command")
	default:
	}
	second()
	if _, ok := h.terminal("alpha"); ok {
		t.Fatal("reattached during close")
	}
	select {
	case err := <-a:
		if err != context.Canceled {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("command not canceled")
	}
	if h.expire(time.Now()) || len(h.app.ListSessions()) != 1 {
		t.Fatal("other Session affected")
	}
	select {
	case <-b:
		t.Fatal("unrelated command interrupted")
	default:
	}
	other()
	select {
	case <-b:
	case <-time.After(time.Second):
		t.Fatal("second command not canceled")
	}
	if !h.expire(time.Now()) {
		t.Fatal("Host still running")
	}
}

func TestBusyCommandMenuStaysLocal(t *testing.T) {
	ctx, _, h, record, _ := testLocalHost(t, config.Host{}, "alpha")
	leave, ok := h.terminal("alpha")
	if !ok {
		t.Fatal("no terminal")
	}
	defer leave()
	if _, err := h.app.AcquireLease("alpha", "command", app.LeaseTypeTerminal); err != nil {
		t.Fatal(err)
	}
	view, err := inspectHost(ctx, record.endpoint())
	if err != nil {
		t.Fatal(err)
	}
	d, out, remote := menuFixture(t)
	d.menu.info.private = false
	d.menu.info.management = &view
	d.menu.info.endpoint = record.endpoint()
	d.menu.info.id = "alpha"
	d.terminal = &activeTerminalCommandAttachSession{active: true}
	d.stopAttach = func() {}
	if !d.dispatch([]byte("discard\x1d]")) || !d.menu.active || remote.Len() != 0 {
		t.Fatal("sent input while busy")
	}
	if !d.dispatch([]byte("q")) || !strings.Contains(out.String(), "Active task") {
		t.Fatal("no warning")
	}
	if !d.handleMenuInput([]byte("q"), false) || !d.handleMenuInput([]byte("k"), false) || h.info().Usage["alpha"].Kept {
		t.Fatal("queued input approved a decision")
	}
	if d.dispatch([]byte("k")) || !h.info().Usage["alpha"].Kept || remote.Len() != 0 {
		t.Fatal("keep failed")
	}
}

func TestAgentIdleLimit(t *testing.T) {
	custom, human := 12, 15
	for _, test := range []struct {
		name     string
		settings config.Host
		seconds  int
	}{
		{"default", config.Host{}, 300},
		{"custom", config.Host{AgentIdleTimeout: &custom}, 12},
		{"independent", config.Host{IdleTimeout: &human}, 300},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := session.NewManager()
			defer m.Close()
			a, err := app.New(app.Dependencies{Manager: m})
			if err != nil {
				t.Fatal(err)
			}
			h := newHostLifetime(a, test.settings, "agent")
			delay := time.Duration(test.seconds) * time.Second
			info := h.info()
			if info.Remaining == nil || *info.Remaining != int64(test.seconds) || info.AgentIdleTimeout != int64(test.seconds) {
				t.Fatalf("empty Host countdown: %+v", info)
			}
			if h.expire(h.started.Add(delay-time.Nanosecond)) || !h.expire(h.started.Add(delay)) {
				t.Fatal("wrong empty Host lifetime")
			}

			m = session.NewManager()
			defer m.Close()
			a, err = app.New(app.Dependencies{Manager: m})
			if err != nil {
				t.Fatal(err)
			}
			h = newHostLifetime(a, test.settings, "agent")
			if !h.enter() {
				t.Fatal("cannot open")
			}
			if err := m.Register(idleTestSession{}); err != nil {
				t.Fatal(err)
			}
			h.opened("test-open", agentOpen, false)
			h.leave()
			row := h.info().Usage["test-open"]
			if row.Remaining == nil || *row.Remaining != int64(test.seconds) {
				t.Fatalf("wrong countdown: %+v", row)
			}
			last := h.sessions["test-open"].lastBusy
			if h.expire(last.Add(delay-time.Nanosecond)) || len(a.ListSessions()) == 0 || !h.expire(last.Add(delay)) {
				t.Fatal("wrong Session lifetime")
			}
		})
	}
}

func TestAgentSessionIdlePolicy(t *testing.T) {
	human, agent := 15, 12
	for _, test := range []struct {
		name     string
		settings config.Host
		attach   bool
		keep     bool
		reuse    bool
		seconds  int64
	}{
		{name: "unkeep before first terminal", keep: true, seconds: 300},
		{name: "custom agent timeout", settings: config.Host{AgentIdleTimeout: &agent, IdleTimeout: &human}, keep: true, seconds: 12},
		{name: "reuse after detach", settings: config.Host{IdleTimeout: &human}, attach: true, reuse: true, seconds: 15},
		{name: "unkeep after detach", attach: true, keep: true, seconds: 0},
		{name: "reuse while kept before first terminal", keep: true, reuse: true, seconds: 300},
		{name: "reuse while kept after detach", settings: config.Host{IdleTimeout: &human}, attach: true, keep: true, reuse: true, seconds: 15},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := session.NewManager()
			defer m.Close()
			a, err := app.New(app.Dependencies{Manager: m})
			if err != nil {
				t.Fatal(err)
			}
			h := newHostLifetime(a, test.settings, "agent")
			const id = "test-open"
			if err := m.Register(idleTestSession{}); err != nil {
				t.Fatal(err)
			}
			h.opened(id, agentOpen, false)
			if test.keep && !h.setKeep(id, true) {
				t.Fatal("keep failed")
			}
			if test.attach {
				release, ok := h.terminal(id)
				if !ok {
					t.Fatal("terminal refused")
				}
				release()
			}
			if test.reuse {
				if !h.enter() {
					t.Fatal("reuse refused")
				}
				h.opened(id, agentOpen, true)
				h.leave()
			}
			if test.keep {
				if h.expire(time.Now().Add(time.Hour)) || !h.setKeep(id, false) {
					t.Fatal("lost kept Session")
				}
			}

			info := h.info()
			if test.seconds == 0 {
				if info.Reason != "closing" || info.Usage[id].Reason != "closing" || info.Remaining != nil || info.Usage[id].Remaining != nil {
					t.Fatalf("immediate unkeep must reserve closure without a countdown: %+v", info)
				}
			} else {
				for name, remaining := range map[string]*int64{"Host": info.Remaining, "Session": info.Usage[id].Remaining} {
					if remaining == nil {
						t.Fatalf("missing %s countdown", name)
					}
					if *remaining != test.seconds {
						t.Errorf("%s countdown = %ds, want %ds", name, *remaining, test.seconds)
					}
				}
			}
			deadline := h.sessions[id].lastBusy.Add(time.Duration(test.seconds) * time.Second)
			if test.seconds > 0 && (h.expire(deadline.Add(-time.Nanosecond)) || len(a.ListSessions()) != 1) {
				t.Fatal("Session expired early")
			}
			if !h.expire(deadline) || len(a.ListSessions()) != 0 {
				t.Fatal("Session or Host survived its deadline")
			}
		})
	}
}

// Use real control sockets on all platforms. The SSH fixture accepts only
// an ephemeral identity on loopback and never contacts a configured device.
func TestLocalTerminalRelease(t *testing.T) {
	for _, transport := range []string{"serial", "ssh"} {
		t.Run(transport, func(t *testing.T) {
			var ids []string
			if transport == "serial" {
				ids = []string{"alpha"}
			}
			ctx, stop, h, record, done := testLocalHost(t, config.Host{}, ids...)
			go h.watch(ctx, stop)
			var start time.Time
			if transport == "serial" {
				_, conn, err := openHostRequest(ctx, record.Address, sshSetupMessage{Kind: "host-terminal", SessionID: "alpha", MCPPath: record.Path})
				if err != nil {
					t.Fatal(err)
				}
				start = time.Now()
				if err := conn.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				args, closed := sshCommandServer(t)
				args = append(args[:7], "--endpoint", record.endpoint())
				reader, writer := io.Pipe()
				defer writer.Close()
				defer reader.Close()
				client, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				result := make(chan error, 1)
				go func() { result <- runSSH(client, args, reader, io.Discard, nil) }()
				for {
					attached := false
					for _, u := range h.info().Usage {
						if u.Terminals > 0 {
							attached = true
						}
					}
					if attached {
						break
					}
					select {
					case err := <-result:
						t.Fatalf("SSH ended before attach: %v", err)
					case <-client.Done():
						t.Fatal("SSH never attached")
					case <-time.After(5 * time.Millisecond):
					}
				}
				start = time.Now()
				if _, err := io.WriteString(writer, "\x1dq"); err != nil {
					t.Fatal(err)
				}
				select {
				case <-closed:
				case <-client.Done():
					t.Fatal("SSH peer still open")
				}
				select {
				case err := <-result:
					if err != nil {
						t.Fatal(err)
					}
				case <-client.Done():
					t.Fatal("SSH client still running")
				}
			}
			select {
			case <-done:
				t.Logf("exit %s %d us", transport, time.Since(start).Microseconds())
				if ctx.Err() != context.Canceled || len(h.app.ListSessions()) != 0 {
					t.Fatal("connection still live")
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("Host still active: %+v", h.info())
			}
		})
	}
}

func TestUnusedHTTPConnectionDoesNotDelayExit(t *testing.T) {
	ctx, cancel, h, record, done := testLocalHost(t, config.Host{}, "alpha")
	go h.watch(ctx, cancel)
	_, terminal, err := openHostRequest(ctx, record.Address, sshSetupMessage{Kind: "host-terminal", SessionID: "alpha", MCPPath: record.Path})
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	spare, err := net.DialTimeout("tcp", record.Address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer spare.Close()
	// A successful later connection ensures the spare has been accepted.
	if _, err := inspectHost(ctx, record.endpoint()); err != nil {
		t.Fatal(err)
	}
	_ = terminal.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("unused connection delayed automatic shutdown")
	}
}

// Replace only physical opens, keeping the HTTP adapter and lifetime tracking.
type fakeLifetimeOpen struct {
	tool.Tool
	manager *session.Manager
}

func (o fakeLifetimeOpen) Call(_ context.Context, input json.RawMessage) (tool.Result, error) {
	var args struct {
		Profile string `json:"profile"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return nil, err
	}
	id := args.Profile
	if id == "" {
		id = o.Name()
	}
	_, reused := o.manager.Get(id)
	if !reused {
		if err := o.manager.Register(idleSession{id: id}); err != nil {
			return nil, err
		}
	}
	return tool.Result{"session_id": id, "reused": reused}, nil
}

func TestMixedSessionOpenTimers(t *testing.T) {
	custom := 42
	for _, tc := range []struct {
		source   string
		settings config.Host
		seconds  int64
	}{
		{"cli", config.Host{}, 300},
		{"agent", config.Host{AgentIdleTimeout: &custom}, 42},
	} {
		t.Run(tc.source, func(t *testing.T) {
			t.Setenv(httpAuthTokenEnvVar, "test-mixed-session-idle")
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			manager := session.NewManager()
			defer manager.Close()
			a, err := app.New(app.Dependencies{Manager: manager})
			if err != nil {
				t.Fatal(err)
			}
			registry, err := registryForApplication(a)
			if err != nil {
				t.Fatal(err)
			}
			if err := registerLocalTools(registry, a, defaultMCPEndpoint); err != nil {
				t.Fatal(err)
			}
			h := newHostLifetime(a, tc.settings, tc.source)
			tracked := tool.NewRegistry()
			for _, entry := range registry.List() {
				if entry.Name() == "terminal_open_serial" || entry.Name() == "terminal_open_ssh" {
					entry = fakeLifetimeOpen{Tool: entry, manager: manager}
				}
				if err := tracked.Register(trackedTool{Tool: entry, lifetime: h}); err != nil {
					t.Fatal(err)
				}
			}
			handler, err := mcp.NewStreamableHTTPHandler(tracked, version)
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(handler)
			defer server.Close()
			endpoint := server.URL + "/mcp"
			opened, _, err := openSharedSerialTarget(ctx, endpoint, "human", []string{"--profile", "human"})
			if err != nil {
				t.Fatal(err)
			}
			if row := h.info().Usage[opened.ID]; row.Reason != "waiting for first terminal" {
				t.Fatalf("missing CLI handoff: %+v", row)
			}
			leave, ok := h.terminal(opened.ID)
			if !ok {
				t.Fatal("terminal registration failed")
			}
			client, _, err := connectMCPClient(ctx, endpoint)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			for _, name := range []string{"terminal_open_serial", "terminal_open_ssh"} {
				if err := callMCPTool(ctx, client, name, map[string]any{}, nil); err != nil {
					t.Fatal(err)
				}
				info := h.info()
				row := info.Usage[name]
				if info.AgentIdleTimeout != tc.seconds || row.Remaining == nil || *row.Remaining != tc.seconds {
					t.Fatalf("%s countdown: %+v", name, info)
				}
			}
			leave()
			if h.expire(time.Now()) || len(a.ListSessions()) != 2 {
				t.Fatal("leaving the first board should release only that board")
			}
			leaveSSH, ok := h.terminal("terminal_open_ssh")
			if !ok {
				t.Fatal("Agent SSH Session unavailable")
			}
			leaveSSH()
			if h.expire(time.Now()) || len(a.ListSessions()) != 1 {
				t.Fatal("the first SSH terminal must switch to zero-delay detach")
			}
			// A reuse attempt without registration cannot shorten the Agent timer.
			const serial = "terminal_open_serial"
			h.opened(serial, terminalOpen, true)
			if !h.setKeep(serial, true) || !h.setKeep(serial, false) {
				t.Fatal("cannot toggle Keep")
			}
			deadline := h.sessions[serial].lastBusy.Add(time.Duration(tc.seconds) * time.Second)
			if h.expire(deadline.Add(-time.Nanosecond)) {
				t.Fatal("Host exited before the Agent deadline")
			}
			if _, ok := manager.Get(serial); !ok || !h.expire(deadline) {
				t.Fatal("wrong Agent deadline after reuse and unkeep")
			}
		})
	}
}

func TestAgentSessionWithHumanOnAnotherBoard(t *testing.T) {
	m := session.NewManager()
	defer m.Close()
	a, err := app.New(app.Dependencies{Manager: m})
	if err != nil {
		t.Fatal(err)
	}
	h := newHostLifetime(a, config.Host{}, "agent")
	for _, id := range []string{"human", "agent"} {
		if !h.enter() {
			t.Fatal("setup refused")
		}
		if err := m.Register(idleSession{id: id}); err != nil {
			t.Fatal(err)
		}
		h.opened(id, agentOpen, false)
		h.leave()
	}
	leave, ok := h.terminal("human")
	if !ok {
		t.Fatal("attach refused")
	}
	leave()
	if h.expire(time.Now()) {
		t.Fatal("stopped the Agent's Host")
	}
	if _, ok := m.Get("human"); ok {
		t.Fatal("human Session inherited the Agent delay")
	}
	if _, ok := m.Get("agent"); !ok {
		t.Fatal("unrelated Agent Session closed")
	}
	if !h.expire(h.sessions["agent"].lastBusy.Add(300 * time.Second)) {
		t.Fatal("Agent Session leaked")
	}
}

func TestGlobalKeepProtectsBusyDetach(t *testing.T) {
	ctx, _, h, _, _ := testLocalHost(t, config.Host{KeepDetached: true}, "alpha")
	leave, ok := h.terminal("alpha")
	if !ok {
		t.Fatal("attach refused")
	}
	started := make(chan struct{})
	done := make(chan error, 1)
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		_, err := (trackedTool{Tool: runningCommand{waitingTool{started: started}}, lifetime: h}).Call(callCtx, json.RawMessage("{\"session_id\":\"alpha\"}"))
		done <- err
	}()
	<-started
	leave()
	if h.expire(time.Now().Add(time.Hour)) || h.info().Usage["alpha"].Reason != "tool running" {
		t.Fatal("global Keep lost work")
	}
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatal(err)
	}
	if h.expire(time.Now().Add(time.Hour)) || len(h.app.ListSessions()) != 1 {
		t.Fatal("global Keep lost Session after work")
	}
}

// Simulate a completed control reply for tests that only need the Keep state.
func (h *hostLifetime) setKeep(id string, keep bool) bool {
	finish, ok := h.beginKeepChange(id, keep)
	if ok {
		finish()
	}
	return ok
}

func TestUnkeepReplyBeforeIdleExit(t *testing.T) {
	_, _, h, _, _ := testLocalHost(t, config.Host{}, "alpha")
	release, ok := h.terminal("alpha")
	if !ok || !h.setKeep("alpha", true) {
		t.Fatal("could not keep attached Session")
	}
	release()
	finish, ok := h.beginKeepChange("alpha", false)
	if !ok {
		t.Fatal("could not remove Keep")
	}
	if h.expire(time.Now()) || len(h.app.ListSessions()) != 0 {
		t.Fatal("only the Host must remain alive until the reply is sent")
	}
	finish()
	if !h.expire(time.Now()) {
		t.Fatal("empty Host survived its final reply")
	}
}

func TestUnkeepDuringWork(t *testing.T) {
	delay := 15
	for _, tc := range []struct {
		name     string
		settings config.Host
		close    bool
	}{
		{"command", config.Host{}, true},
		{"transfer", config.Host{}, true},
		{"another window", config.Host{}, false},
		{"global keep", config.Host{KeepDetached: true}, false},
		{"positive timeout", config.Host{IdleTimeout: &delay}, false},
		{"already off", config.Host{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _, h, record, _ := testLocalHost(t, tc.settings, "alpha", "beta")
			if tc.name != "already off" {
				release, ok := h.terminal("alpha")
				if !ok || !h.setKeep("alpha", true) {
					t.Fatal("setup failed")
				}
				if tc.name == "another window" {
					defer release()
				} else {
					release()
				}
			}
			if tc.name == "transfer" {
				if _, err := h.app.AcquireLease("alpha", "owner", app.LeaseTypeFileTransfer); err != nil {
					t.Fatal(err)
				}
			}
			call, cancel := context.WithCancel(ctx)
			defer cancel()
			started := make(chan struct{})
			finished := make(chan error, 1)
			go func() {
				_, err := (trackedTool{Tool: runningCommand{waitingTool{started: started}}, lifetime: h}).Call(call, json.RawMessage("{\"session_id\":\"alpha\"}"))
				finished <- err
			}()
			<-started
			view, err := inspectHost(ctx, record.endpoint())
			if err != nil {
				t.Fatal(err)
			}
			if err := changeSession(ctx, view, "alpha", "unkeep"); err != nil {
				t.Fatal(err)
			}
			if !tc.close {
				if row := h.info().Usage["alpha"]; row.Kept || !row.Busy || row.Reason == "closing" {
					t.Fatalf("unexpected cancellation: %+v", row)
				}
				cancel()
				<-finished
				return
			}
			select {
			case err := <-finished:
				if err != context.Canceled {
					t.Fatalf("task error: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("active command survived unkeep")
			}
			if _, ok := h.terminal("alpha"); ok {
				t.Fatal("readmitted closing Session")
			}
			if h.expire(time.Now()) || h.app.HasSessionWork("alpha") {
				t.Fatal("incorrect Host or lease lifetime")
			}
			if live := h.app.ListSessions(); len(live) != 1 || live[0].ID != "beta" {
				t.Fatalf("wrong remaining Sessions: %+v", live)
			}
		})
	}
}
