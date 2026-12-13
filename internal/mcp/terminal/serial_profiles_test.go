package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestHostSerialProfiles(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(key, dir)
	}
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	manager := session.NewManager()
	defer manager.Close()
	a, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	tool := SerialProfilesTool{Application: a}
	ctx := context.Background()
	result, err := tool.Call(ctx, []byte("{}"))
	data, _ := json.Marshal(result)
	if err != nil || string(data) != `{"profiles":[]}` {
		t.Fatalf("missing config: %s %v", data, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created configuration")
	}
	if _, err := tool.Call(ctx, []byte(`{"config_path":"bad"}`)); err == nil {
		t.Fatal("accepted path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(body string) {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`private="hidden"
[serial.profiles.z]
port="COM9"
baud=9600
[serial.profiles.a]
port="COM8"
`)
	result, err = tool.Call(ctx, nil)
	data, _ = json.Marshal(result)
	if err != nil || string(data) != `{"profiles":[{"baud":115200,"name":"a","port":"COM8"},{"baud":9600,"name":"z","port":"COM9"}]}` {
		t.Fatalf("inventory: %s %v", data, err)
	}
	for _, body := range []string{"[hidden", "[serial.profiles.hidden]", "[serial.profiles.hidden]\nport='COM1'\nbaud=-1"} {
		write(body)
		res, err := tool.Call(ctx, nil)
		if err == nil || res != nil || strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "hidden") {
			t.Fatalf("unsafe diagnostics: %v", err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := tool.Call(cancelled, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(a.ListSessions()) != 0 {
		t.Fatal("opened a session")
	}
}
