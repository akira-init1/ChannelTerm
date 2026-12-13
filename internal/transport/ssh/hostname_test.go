package ssh

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

func (s *testServer) serveHostnameRequests(channels <-chan gossh.NewChannel, behavior string) {
	for request := range channels {
		s.seen <- "probe"
		if behavior == "hostname-stall" {
			continue
		}
		if behavior == "hostname-reject" {
			_ = request.Reject(gossh.Prohibited, "no second channel")
			continue
		}
		ch, requests, err := request.Accept()
		if err != nil {
			return
		}
		req, ok := <-requests
		if !ok {
			_ = ch.Close()
			return
		}
		s.requests <- req
		_ = req.Reply(true, nil)
		output := "test-board\r\n"
		status := uint32(0)
		switch behavior {
		case "hostname-bad":
			output = "banner\ntest-board\n"
		case "hostname-large":
			output = strings.Repeat("a", 8192)
		case "hostname-failed":
			status = 1
		}
		_, _ = io.WriteString(ch.Stderr(), "diagnostic\n")
		_, _ = io.WriteString(ch, output)
		_, _ = ch.SendRequest("exit-status", false, gossh.Marshal(struct{ Status uint32 }{status}))
		_ = ch.Close()
	}
}

func TestShellHostnameIsolatedAndCached(t *testing.T) {
	for _, mode := range []string{"success", "reject", "failed", "bad", "large", "stall"} {
		t.Run(mode, func(t *testing.T) {
			server := startTestServer(t, "hostname-"+mode)
			shell := connectTestChannel(t, server.config).(*shellChannel)
			readExactly(t, shell, "ready> ")
			for _, want := range []string{"open", "pty-req", "shell"} {
				if got := <-server.seen; got != want {
					t.Fatalf("got %q want %q", got, want)
				}
			}
			cancelled, cancel := context.WithCancel(context.Background())
			cancel()
			if got := shell.Hostname(cancelled); got != "" || len(server.seen) != 0 {
				t.Fatal("cancelled wait started a query")
			}
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			results := make(chan string, 3)
			for range 3 {
				go func() { results <- shell.Hostname(ctx) }()
			}
			select {
			case <-ctx.Done():
				t.Fatal("lookup did not start")
			case <-server.seen:
			}
			// The shell must still work while the other channel is stalled.
			if _, err := io.WriteString(shell, "pwd\n"); err != nil {
				t.Fatal(err)
			}
			readExactly(t, shell, "echo: pwd\n")
			want := ""
			if mode == "success" {
				want = "test-board"
			}
			for range 3 {
				if got := <-results; got != want || ctx.Err() != nil {
					t.Fatalf("name=%q want=%q err=%v", got, want, ctx.Err())
				}
			}
			if got := shell.Hostname(ctx); got != want || len(server.seen) != 0 {
				t.Fatalf("repeated lookup: %q, extra channels=%d", got, len(server.seen))
			}
			if mode == "success" {
				<-server.requests
				<-server.requests
				req := <-server.requests
				var payload struct{ Command string }
				if req.Type != "exec" || gossh.Unmarshal(req.Payload, &payload) != nil || payload.Command != "hostname" {
					t.Fatalf("unexpected request %q %q", req.Type, req.Payload)
				}
			}
			if err := shell.Close(); err != nil {
				t.Fatal(err)
			}
			if err := shell.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHostnameWaitersCancelAndClose(t *testing.T) {
	server := startTestServer(t, "hostname-stall")
	shell := connectTestChannel(t, server.config).(*shellChannel)
	readExactly(t, shell, "ready> ")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan string, 1)
	go func() { result <- shell.Hostname(ctx) }()
	deadline := time.After(5 * time.Second)
	for waiting := true; waiting; {
		select {
		case event := <-server.seen:
			waiting = event != "probe"
		case <-deadline:
			t.Fatal("hostname channel did not open")
		}
	}
	cancel()
	select {
	case got := <-result:
		if got != "" {
			t.Fatalf("cancelled lookup returned %q", got)
		}
	case <-deadline:
		t.Fatal("cancelled viewer remained blocked")
	}
	go func() { result <- shell.Hostname(context.Background()) }()
	closed := make(chan error, 1)
	go func() { closed <- shell.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-deadline:
		t.Fatal("close blocked on hostname lookup")
	}
	select {
	case got := <-result:
		if got != "" {
			t.Fatalf("closed shell returned %q", got)
		}
	case <-deadline:
		t.Fatal("viewer remained blocked after close")
	}
}

func TestParseHostname(t *testing.T) {
	for _, bad := range []string{"", "\n", "error message", "board\nmore\n", "board\x1b[2J", "one|two", "x..y", strings.Repeat("x", 64), "-option", "board\x00"} {
		if got := parseHostname(bad); got != "" {
			t.Errorf("accepted %q", bad)
		}
	}
	if got := parseHostname("board_1.lab.example\n"); got != "board_1.lab.example" {
		t.Fatalf("name = %q", got)
	}
}
