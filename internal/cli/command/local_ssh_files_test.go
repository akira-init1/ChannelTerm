package command

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestLocalFileCompanionVerifiesNonceBeforeSendingCredentials(t *testing.T) {
	cache, err := os.MkdirTemp("", "ctipc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(cache)
	t.Setenv("LOCALAPPDATA", cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	output, sink := io.Pipe()
	defer output.Close()
	done := make(chan error, 1)
	go func() {
		err := forwardLocalSSHFiles(ctx, "sftp", []string{"fixture", "stat"}, strings.NewReader(`{"password":"fixture-only"}`), sink)
		sink.CloseWithError(err)
		done <- err
	}()
	var invite localFileInvitation
	if err := json.NewDecoder(output).Decode(&invite); err != nil {
		t.Fatal(err)
	}
	path, err := localFileSocket(invite.ID)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.WriteString(conn, rand.Text()+"\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := bufio.NewReader(conn).ReadByte(); err == nil {
		t.Fatal("sent local invocation to unverified peer")
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("accepted incorrect nonce")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestLocalFileInvitationRequiresLocalOperator(t *testing.T) {
	q := localFileInvitation{ID: rand.Text(), Nonce: rand.Text(), Generation: rand.Text(), Session: "fixture"}
	body, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewLocalSSHFileHandler(&app.Application{})
	for _, test := range []struct {
		name, peer, origin, kind, body string
		write, manage                  bool
		want                           int
	}{
		{"remote", "192.0.2.1:1234", "", "user", string(body), true, true, 403},
		{"browser", "127.0.0.1:1234", "null", "user", string(body), true, true, 403},
		{"missing identity", "127.0.0.1:1234", "", "", string(body), true, true, 403},
		{"agent", "127.0.0.1:1234", "", "agent", string(body), true, true, 403},
		{"read only", "127.0.0.1:1234", "", "user", string(body), false, true, 403},
		{"no management", "127.0.0.1:1234", "", "user", string(body), true, false, 403},
		{"path selector", "127.0.0.1:1234", "", "user", strings.Replace(string(body), q.ID, "../fixture", 1), true, true, 400},
		{"generation", "127.0.0.1:1234", "", "user", strings.Replace(string(body), q.Generation, "SSH-1", 1), true, true, 400},
		{"no invitation", "127.0.0.1:1234", "", "user", string(body), true, true, 409},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, LocalSSHFilePath, strings.NewReader(test.body))
			r.RemoteAddr = test.peer
			if test.origin != "" {
				r.Header.Set("Origin", test.origin)
			}
			ctx := app.WithClientIdentity(r.Context(), session.ClientIdentity{ID: "fixture", Kind: test.kind})
			r = r.WithContext(app.WithClientAccess(ctx, app.ClientAccess{Write: test.write, Manage: test.manage}))
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != test.want || w.Body.Len() != 0 {
				t.Fatalf("status %d, body length %d", w.Code, w.Body.Len())
			}
		})
	}
}
