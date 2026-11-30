package command

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func TestLifecycleSegmentsStayBoundedAndExcludeUntrustedReferences(t *testing.T) {
	dir := t.TempDir()
	var fallback bytes.Buffer
	l := hostLifecycle{directory: dir, fallback: &fallback}
	name := filepath.Join(dir, "host-lifecycle.jsonl")
	for range 3 {
		if err := os.WriteFile(name, bytes.Repeat([]byte(" "), lifecycleSegmentBytes), 0600); err != nil {
			t.Fatal(err)
		}
		l.observe(app.LifecycleEvent{Type: "session_closed", Reference: "credential-must-never-appear", Reason: "client_close"})
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var record lifecycleRecord
	if err = json.Unmarshal(data, &record); err != nil || record.PID != os.Getpid() || record.Time.IsZero() || record.Event != "session_closed" || bytes.Contains(data, []byte("credential")) || fallback.Len() != 0 {
		t.Fatalf("record %q fallback %q error %v", data, &fallback, err)
	}
	prev, err := os.Stat(name + ".1")
	if err != nil || prev.Size() != lifecycleSegmentBytes {
		t.Fatalf("previous segment: %v %v", prev, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 3 {
		t.Fatalf("log directory: %v %v", files, err)
	}
}

func TestHTTPHostLifecycleRecordsSignalAfterCleanup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv(config.HostConfigDirectoryEnv, dir)
	t.Setenv(internalTemporaryHostEnvVar, "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	signals := make(chan os.Signal, 1)
	done := make(chan error, 1)
	go func() {
		done <- runWithIOWithInterrupts(ctx, []string{"mcp", "--transport", "http", "--listen", "127.0.0.1:0"}, strings.NewReader(""), io.Discard, nil, signals)
	}()
	name := filepath.Join(dir, "diagnostics", "host-lifecycle.jsonl")
	for {
		data, _ := os.ReadFile(name)
		if bytes.Contains(data, []byte("host_started")) {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("early exit %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	signals <- os.Interrupt
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"event":"host_signal","reason":"interrupt"`, `"event":"host_exit","reason":"signal"`} {
		if !bytes.Contains(data, []byte(want)) {
			t.Fatalf("missing %s: %s", want, data)
		}
	}
	if bytes.Contains(data, []byte("idle_timeout")) {
		t.Fatalf("signal misclassified: %s", data)
	}
}
