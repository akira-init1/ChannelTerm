package command

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func TestHostSettingsAndEndpointPrecedence(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
	path, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runHostConfig([]string{"show"}, &out); err != nil || !strings.Contains(out.String(), "\nidle_timeout = 0\n") || !strings.Contains(out.String(), "agent_idle_timeout = 300") {
		t.Fatal(err, out.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("show created settings")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const original = "# preserve me\n[extra]\ncustom = 42\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	set := func(k, v string) error {
		return runMCP(context.Background(), []string{"config", "set", k, v}, io.Discard)
	}
	for _, pair := range [][2]string{{"listen", "127.0.0.1:37998"}, {"path", "/lab"}, {"agent-idle-timeout", "45"}, {"idle-timeout", "3"}, {"idle-timeout", "0"}, {"keep-detached", "false"}, {"keep-detached", "true"}} {
		if err := set(pair[0], pair[1]); err != nil {
			t.Fatal(err)
		}
	}
	out.Reset()
	var report struct {
		Listen, Path string
		AgentIdle    int  `json:"agent_idle_timeout"`
		Keep         bool `json:"keep_detached"`
		Idle         int  `json:"idle_timeout"`
	}
	if err := runHostConfig([]string{"show", "--json"}, &out); err != nil || json.Unmarshal(out.Bytes(), &report) != nil || report.Listen != "127.0.0.1:37998" || report.Path != "/lab" || report.AgentIdle != 45 || report.Idle != 0 || !report.Keep {
		t.Fatal(err, out.String())
	}
	if configuredHostEndpoint() != "http://127.0.0.1:37998/lab" {
		t.Fatal(configuredHostEndpoint())
	}
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	endpoint := hostEndpointFlag(flags, "test endpoint")
	if *endpoint != "http://127.0.0.1:37998/lab" {
		t.Fatal(*endpoint)
	}
	if err := flags.Parse([]string{"--endpoint", "37999"}); err != nil || *endpoint != "http://127.0.0.1:37999/mcp" {
		t.Fatal(err, *endpoint)
	}
	before, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(before, []byte(original)) {
		t.Fatal(err, string(before))
	}
	for _, pair := range [][2]string{{"listen", "0.0.0.0:80"}, {"listen", "127.0.0.1:0"}, {"path", "/a/../b"}, {"path", sshControlPath}, {"agent-idle-timeout", "0"}, {"agent-idle-timeout", "2147483648"}, {"agent-idle-timeout", "15s"}, {"agent-idle-timeout", "-1"}, {"idle-timeout", "-1"}, {"idle-timeout", "1s"}, {"path", "/{x}"}, {"thing", "a"}, {"keep-detached", "1"}} {
		if err := set(pair[0], pair[1]); err == nil {
			t.Fatal("accepted", pair)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("invalid edit modified settings")
	}
}

func TestAutostartArgumentErrors(t *testing.T) {
	for _, args := range [][]string{{}, {"delete"}, {"enable", "extra"}, {"run", "--boot"}, {"disable", "--unknown"}} {
		if err := runAutostart(context.Background(), args, io.Discard); err == nil {
			t.Fatal(args)
		}
	}
}
