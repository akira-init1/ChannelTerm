package command

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/presentation"
)

// Snapshots of the same BusyBox output used to lose different lines depending
// on when a 50 ms periodic tick fell between the two halves of each read.
func TestIfconfigTimingDoesNotChangeColors(t *testing.T) {
	lines := []string{
		"eth0      Link encap:Ethernet  HWaddr 02:0a:35:00:c0:13",
		"          inet addr:192.0.2.194  Bcast:192.0.2.255  Mask:255.255.255.0",
		"          UP BROADCAST RUNNING MULTICAST  MTU:1500  Metric:1",
		"          RX packets:9 errors:0 dropped:0 overruns:0 frame:0",
		"          TX packets:14 errors:0 dropped:0 overruns:0 carrier:0",
		"          collisions:0 txqueuelen:1000",
		"          RX bytes:1216 (1.1 KiB)  TX bytes:2017 (1.9 KiB)",
		"          Interrupt:30 Base address:0xb000",
	}
	var baseline bytes.Buffer
	if _, err := presentation.New(&baseline).Write([]byte(strings.Join(lines, "\r\n") + "\r\n")); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []int{5, 39, 0} {
		for _, stamps := range []bool{false, true} {
			t.Run(fmt.Sprintf("phase=%d/stamps=%t", phase, stamps), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					var out bytes.Buffer
					var mu sync.Mutex
					hi := presentation.New(&out)
					stamp := newTerminalOutput(&out, hi, nil, time.Now)
					if stamps {
						if _, err := stamp.Toggle(); err != nil {
							t.Fatal(err)
						}
					}
					stop := startPresentationFlush(ctx, &mu, stamp, cancel)
					synctest.Wait()
					write := func(s string) {
						mu.Lock()
						defer mu.Unlock()
						if err := stamp.Write([]byte(s)); err != nil {
							t.Fatal(err)
						}
					}
					time.Sleep(time.Duration(phase) * time.Millisecond)
					for _, s := range lines {
						write(s[:len(s)/2])
						time.Sleep(4 * time.Millisecond)
						write(s[len(s)/2:] + "\r\n")
						time.Sleep(4 * time.Millisecond)
					}
					if err := stop(); err != nil {
						t.Fatal(err)
					}
					if out.String() != baseline.String() {
						got := strings.Split(out.String(), "\r\n")
						for i, line := range strings.Split(baseline.String(), "\r\n") {
							if i >= len(got) || got[i] != line {
								t.Fatalf("output changed at line %d", i+1)
							}
						}
						t.Fatal("extra output")
					}
				})
			})
		}
	}
}
