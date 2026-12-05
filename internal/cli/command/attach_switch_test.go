package command

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// switchTestConsole synchronizes each fresh input batch with the active reader.
type switchTestConsole chan []byte

func (c switchTestConsole) Read(p []byte) (int, error) { return c.ReadContext(context.Background(), p) }
func (c switchTestConsole) ReadContext(ctx context.Context, p []byte) (int, error) {
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case data, ok := <-c:
		if !ok {
			return 0, io.EOF
		}
		return copy(p, data), nil
	}
}
func (c switchTestConsole) DiscardQueued(context.Context) error { return nil }

func TestConnectionsMenuSwitchesOnlyAfterVerifiedAttachment(t *testing.T) {
	host := newAttachTestHost(t)
	defer host.close()
	secondDevice := newAttachTestTransport()
	second, err := session.New("second", secondDevice)
	if err != nil {
		t.Fatal(err)
	}
	if err := host.manager.Register(second); err != nil {
		t.Fatal(err)
	}
	scope := &cliInstances{clients: make(map[string]*instanceMCPClient)}
	defer scope.close()
	ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), cliInstancesKey{}, scope), 12*time.Second)
	defer cancel()
	current, err := newMCPAttachSession(ctx, host.server.URL, "board")
	if err != nil {
		t.Fatal(err)
	}
	first := current.(*mcpAttachSession)
	var listed struct{ Sessions []mcpListedSession }
	if err := first.call(ctx, "terminal_list_sessions", map[string]any{}, &listed); err != nil {
		t.Fatal(err)
	}
	var row mcpListedSession
	choice := ""
	for i, r := range listed.Sessions {
		if r.ID == "second" {
			row = r
			choice = strconv.Itoa(i + 2)
		}
	}
	if choice == "" {
		t.Fatal(listed)
	}
	stale := row
	stale.Generation = "obsolete"
	if _, err := first.prepareSwitch(ctx, stale); !errors.Is(err, errSessionListChanged) {
		t.Fatal(err)
	}
	if _, err := first.WriteContext(ctx, session.WriteRequest{Actor: session.ActorUser, Data: []byte("first-only")}); err != nil {
		t.Fatal(err)
	}
	if got := string(host.device.waitWritten(t)); got != "first-only" {
		t.Fatal(got)
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	_, err = config.SSHStore(path).Create(ctx, "missing", config.SSHConnection{ProfileHeader: config.ProfileHeader{Name: "local-profile"}, Host: "example.test", User: "fixture"}, false)
	if err != nil {
		t.Fatal(err)
	}
	var out lockedBuffer
	input := make(switchTestConsole)
	send := func(s string) {
		t.Helper()
		select {
		case input <- []byte(s):
		case <-ctx.Done():
			t.Fatal(ctx.Err(), out.String())
		}
	}
	done := make(chan error, 1)
	go func() {
		done <- runAttachedSession(ctx, host.server.URL, first.reference, attachmentDisplay{configPath: path}, input, &out, func(context.Context, string, string) (attachSession, error) { return first, nil }, nil, nil)
	}()
	send("\x1d1\r")
	waitSSHOutput(t, &out, "ChannelTerm:connections> ")
	send("1e\r")
	waitSSHOutput(t, &out, "ChannelTerm:ssh:edit> ")
	send("p=2222\r")
	waitSSHOutput(t, &out, "2222")
	send("a\r")
	waitSSHOutput(t, &out, "example.test:2222")
	snap, err := config.SSHStore(path).List()
	if err != nil || snap.Connections[0].Port == nil || *snap.Connections[0].Port != 2222 {
		t.Fatal("attached draft was not persisted", err)
	}
	send(choice + "\r")
	waitSSHOutput(t, &out, "[y/N] ")
	send("y\rdiscard-this")
	waitSSHOutput(t, &out, "Switched to "+row.Reference)
	send("second-only")
	if got := string(secondDevice.waitWritten(t)); got != "second-only" {
		t.Fatal(got)
	}
	send("\x1dq\r")
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if len(host.manager.ListInfo()) != 2 {
		t.Fatal("switch or detach closed a Session")
	}
}
