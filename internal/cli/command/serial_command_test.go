package command

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

func TestSerialOpensResolvedSettingsOnExistingHost(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	path := filepath.Join(t.TempDir(), "config.toml")
	store := config.SerialStore(path)
	_, err := store.Create(t.Context(), "missing", config.SerialConnection{ProfileHeader: config.ProfileHeader{Name: "fixture"}, Port: "COM21", SerialSettings: config.SerialSettings{BaudRate: new(9600)}}, true)
	if err != nil {
		t.Fatal(err)
	}
	opened := make(chan serialtransport.Config, 1)
	host := newAttachTestHostWithSerial(t, false, func(ctx context.Context, id string, wire serialtransport.Config) (session.Session, error) {
		opened <- wire
		return session.New(id, newAttachTestTransport())
	})
	defer host.close()
	args := []string{"serial", "--profile", "fixture", "--config", path, "-b", "19200", "COM21", "-d", "7", "-p", "even", "-s", "2", "-f", "hardware", "--label", "lab", "--endpoint", host.server.URL}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	var out bytes.Buffer
	err = runWithDependencies(ctx, args, strings.NewReader(""), &out, nil, func(_ context.Context, endpoint, id string) (attachSession, error) {
		if endpoint != host.server.URL || !strings.HasPrefix(id, "SER-") {
			t.Fatalf("attachment %q at %q", id, endpoint)
		}
		return &fakeAttachSession{onReadOutput: cancel}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wire := <-opened
	want := serialtransport.Config{Port: "COM21", BaudRate: 19200, DataBits: 7, Parity: "even", StopBits: "2", FlowControl: "hardware"}
	if wire != want || !strings.Contains(out.String(), "Shared Session created") {
		t.Fatalf("wire=%+v output=%q", wire, &out)
	}
}

func TestSerialRejectsObsoleteOrConflictingCommands(t *testing.T) {
	for _, args := range [][]string{{"connect", "COM7"}, {"attach", "COM7"}, {"serial", "--port", "COM7"}, {"serial", "COM7", "--private", "--shared"}, {"serial", "COM7", "--private", "--endpoint", "http://127.0.0.1:1/mcp"}} {
		if err := runWithIO(t.Context(), args, strings.NewReader(""), io.Discard, nil); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}
