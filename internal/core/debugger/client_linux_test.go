package debugger

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func fakeMI(t *testing.T, script string) *Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-gdb")
	if e := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0700); e != nil {
		t.Fatal(e)
	}
	c, e := Start(path, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(c.Close)
	return c
}
func TestMIProcessRunsWithNoNewPrivileges(t *testing.T) {
	c := fakeMI(t, `while IFS= read -r line;do printf '%s^done\n' "${line%%-*}";done`)
	if _, err := c.Command(t.Context(), "-fixture"); err != nil {
		t.Fatal(err)
	}
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", c.PID()))
	if err != nil || !strings.Contains(string(status), "NoNewPrivs:\t1\n") {
		t.Fatal("MI process did not inherit no_new_privs", err)
	}
}

func TestMIClientCorrelatesConcurrentCommands(t *testing.T) {
	c := fakeMI(t, `while IFS= read -r line;do token=${line%%-*};printf '%s^done,value="7"\n' "$token";done`)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			r, e := c.Command(ctx, "-test")
			if e != nil || r.Results["value"] != "7" || r.Token == "" {
				t.Errorf("correlation: %v %v", r, e)
			}
		}()
	}
	wg.Wait()
}
func TestMIClientTimeoutKillsAndReaps(t *testing.T) {
	c := fakeMI(t, `while IFS= read -r line;do :;done`)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, e := c.Command(ctx, "-never-answers"); e == nil {
		t.Fatal("uncertain command returned success")
	}
	select {
	case <-c.Done():
	case <-time.After(time.Second):
		t.Fatal("GDB not stopped after timeout")
	}
	c.Close()
	c.Close()
}

func TestMIClientSynchronizesRunningResponseBeforeReturning(t *testing.T) {
	for _, tc := range []struct {
		reply string
		fail  bool
	}{{"done", false}, {"error", true}} {
		t.Run(tc.reply, func(t *testing.T) {
			c := fakeMI(t, `IFS= read -r line || exit 1
printf '%s^running\n' "${line%%-*}"
IFS= read -r line || exit 1
case "$line" in
  *-gdb-show\ mi-async) printf '%s^`+tc.reply+`\n' "${line%%-*}" ;;
  *) exit 2 ;;
esac
while IFS= read -r line; do printf '%s^done,value="next"\n' "${line%%-*}"; done`)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			result, err := c.Command(ctx, "-exec-continue")
			if result.Class != "running" || result.Token != "1" || (err != nil) != tc.fail || IsCommandError(err) {
				t.Fatalf("accepted resume and dispatch result: %+v, %v", result, err)
			}
			if !tc.fail {
				next, err := c.Command(ctx, "-test")
				if err != nil || next.Results["value"] != "next" {
					t.Fatalf("next command consumed the dispatch response: %+v, %v", next, err)
				}
			}
		})
	}
}
func TestMIClientRejectsMalformedResponse(t *testing.T) {
	c := fakeMI(t, `printf 'invalid\n'`)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, e := c.Command(ctx, "-test"); e == nil {
		t.Fatal("malformed response accepted")
	}
}
