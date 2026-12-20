package presentation

import (
	"bytes"
	"math/rand"
	"regexp"
	"strings"
	"testing"

	"github.com/muesli/termenv"
)

func styled(kind tokenKind, text string) string {
	return string(defaultTheme.style(kind)) + text + string(styleReset)
}

func TestNetworkHighlightsCompleteValues(t *testing.T) {
	cases := []struct {
		line   string
		kind   tokenKind
		tokens []string
	}{
		{"eth0      Link encap:Ethernet  HWaddr 02:0a:35:00:c0:13", tokenAddress, []string{"02:0a:35:00:c0:13"}},
		{"          inet addr:192.0.2.194  Bcast:192.0.2.255  Mask:255.255.255.0", tokenAddress, []string{"192.0.2.194", "192.0.2.255", "255.255.255.0"}},
		{"          inet6 addr: ::1/128 Scope:Host", tokenAddress, []string{"::1/128"}},
		{"          UP BROADCAST RUNNING MULTICAST  MTU:1500  Metric:1", tokenSuccess, []string{"UP", "RUNNING"}},
		{"          RX packets:9 errors:0 dropped:0 overruns:0 frame:0", tokenField, []string{"packets:", "errors:", "dropped:", "overruns:", "frame:"}},
		{"          RX bytes:1216 (1.1 KiB)  TX bytes:2017 (1.9 KiB)", tokenNumber, []string{"1216", "2017"}},
		{"2: enp0s3: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 state UP", tokenSuccess, []string{"UP", "LOWER_UP"}},
		{"2: wlan0: <NO-CARRIER,BROADCAST> mtu 1500 state DOWN", tokenWarning, []string{"NO-CARRIER", "DOWN"}},
		{"2: enp0s3: <BROADCAST,MULTICAST,UP> mtu 1500 state UP", tokenInterface, []string{"enp0s3"}},
		{"    inet 192.0.2.194/24 brd 192.0.2.255 scope global eth0", tokenAddress, []string{"192.0.2.194/24", "192.0.2.255"}},
		{"    inet6 fe80::a00:27ff:fe4e:66a1/64 scope link", tokenAddress, []string{"fe80::a00:27ff:fe4e:66a1/64"}},
		{"    link/ether 02:00:5E:10:00:01 brd ff:ff:ff:ff:ff:ff", tokenAddress, []string{"02:00:5E:10:00:01", "ff:ff:ff:ff:ff:ff"}},
		{"    link/loopback 00:00:00:00:00:00", tokenInterface, []string{"link/loopback"}},
		{"[    0.15] eth0: Link is Down", tokenWarning, []string{"Down"}},
		{"service not started", tokenError, []string{"not started"}},
		{"No errors found, no lease", tokenError, []string{"no"}},
	}
	for _, tc := range cases {
		t.Run(tc.line, func(t *testing.T) {
			input := tc.line + "\r\n"
			var out bytes.Buffer
			r := New(&out)
			for i := 0; i < len(input); i++ {
				if _, err := r.Write([]byte(input[i : i+1])); err != nil {
					t.Fatal(err)
				}
			}
			for _, want := range tc.tokens {
				if !strings.Contains(out.String(), styled(tc.kind, want)) {
					t.Errorf("missing whole %q in %q", want, out.String())
				}
			}
			if got := stripGeneratedStyles(out.String()); got != input {
				t.Errorf("changed original bytes %q", got)
			}
		})
	}
}

func stripGeneratedStyles(line string) string {
	return regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(line, "")
}

func TestNetworkAndNegativeFalsePositives(t *testing.T) {
	for _, s := range []string{"12:13:14", "00:zz:11:22:33:44", "2001:db8::1/129", "192.0.2.1/33", "/tmp/192.0.2.1/24", "1:2:3:4:5:6", "v1.2.3.4"} {
		if networkAddress([]byte(s)) {
			t.Errorf("treated %q as an address", s)
		}
	}
	var out bytes.Buffer
	input := "No errors found\nmove UP,DOWN in this list: /tmp/wlan1/flags\n09:45:30\n"
	if _, err := New(&out).Write([]byte(input)); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []tokenKind{tokenSuccess, tokenError, tokenInterface} {
		if strings.Contains(out.String(), string(defaultTheme.style(kind))) {
			t.Errorf("spurious log status in %q", out.String())
		}
	}
	if !strings.Contains(out.String(), styled(tokenTimestamp, "09:45:30")) {
		t.Errorf("lost time in %q", out.String())
	}
}

func TestBootStreamEverySplit(t *testing.T) {
	input := "ERROR: Boot → UART 🐧\nStarting Linux version 6.6\n\r[    0.51] Device ready\r\r\n    inet6 fe80::1/64 scope link\n"
	var whole bytes.Buffer
	if _, err := New(&whole).Write([]byte(input)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(whole.String(), styled(tokenSuccess, "ready")) || stripGeneratedStyles(whole.String()) != input {
		t.Fatal(whole.String())
	}
	for cut := 1; cut < len(input); cut++ {
		var out bytes.Buffer
		r := New(&out)
		for _, s := range []string{input[:cut], input[cut:]} {
			if _, err := r.Write([]byte(s)); err != nil {
				t.Fatal(err)
			}
		}
		if out.String() != whole.String() {
			t.Fatalf("cut %d changed styles: %q", cut, out.String())
		}
	}
}

func TestReleaseResumesOnlyAfterCompleteToken(t *testing.T) {
	for _, tc := range []struct{ prefix, suffix, want string }{
		{"  inet addr:192.0.", "2.194  Bcast:192.0.2.255  Mask:255.255.255.0\n", styled(tokenAddress, "192.0.2.255")},
		{"  RX bytes:12", "16 (1.1 KiB)  TX bytes:2017 (1.9 KiB)\n", styled(tokenNumber, "2017")},
		{"[    0.12] \xe2", "\x86\x92 Device ERROR\n", styled(tokenError, "ERROR")},
		{"[    0.12] " + strings.Repeat("A", maxPendingBytes), "ERROR ready\n", styled(tokenSuccess, "ready")},
		{"  link/ether 02:0a:35:", "00:c0:13 brd ff:ff:ff:ff:ff:ff\n", styled(tokenAddress, "ff:ff:ff:ff:ff:ff")},
	} {
		var out bytes.Buffer
		r := New(&out)
		if _, err := r.Write([]byte(tc.prefix)); err != nil {
			t.Fatal(err)
		}
		if err := r.ReleasePending(); err != nil {
			t.Fatal(err)
		}
		if r.Pending() || len(r.history) > maxHistoryBytes || stripGeneratedStyles(out.String()) != tc.prefix {
			t.Fatal("release lost or duplicated bytes")
		}
		if _, err := r.Write([]byte(tc.suffix)); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), tc.want) || stripGeneratedStyles(out.String()) != tc.prefix+tc.suffix || len(r.history) != 0 {
			t.Errorf("incorrect continuation %q", out.String())
		}
		if strings.Contains(out.String(), styled(tokenNumber, "16")) || strings.Contains(out.String(), styled(tokenNumber, "194")) || strings.Contains(out.String(), styled(tokenNumber, "13")) {
			t.Error("styled the tail of a split token")
		}
	}
}

func TestControlAndQuestionEchoStayRaw(t *testing.T) {
	for _, prefix := range []string{"Warning: continue? ", "press \b", "Choose action: ", "\x1b[31mERROR "} {
		var out bytes.Buffer
		r := New(&out)
		if _, err := r.Write([]byte(prefix)); err != nil {
			t.Fatal(err)
		}
		if err := r.ReleasePending(); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Write([]byte("ERROR")); err != nil {
			t.Fatal(err)
		}
		if out.String() != prefix+"ERROR" {
			t.Fatalf("buffered or restyled echo %q", out.String())
		}
	}
}

func TestRepeatedReleaseAtEverySplit(t *testing.T) {
	const prefix = "[    0.1234] "
	const text = "Boot → 🐧 UART fe80::a:2/64 02:12:ab:3a:ff:ff"
	const tail = " ready\r\n"
	for cut := 0; cut <= len(text); cut++ {
		var out bytes.Buffer
		r := New(&out)
		if _, err := r.Write([]byte(prefix + text[:cut])); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			if err := r.ReleasePending(); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := r.Write([]byte(text[cut:] + tail)); err != nil {
			t.Fatal(err)
		}
		if stripGeneratedStyles(out.String()) != prefix+text+tail || !strings.Contains(out.String(), styled(tokenSuccess, "ready")) {
			t.Fatalf("cut %d: %q", cut, out.String())
		}
	}
}

func TestFragmentedBootMatchesWholeAcrossProfiles(t *testing.T) {
	input := []byte("ERROR: Boot → UART 🐧\r\n    inet6 fe80::1/64 scope link\r\n    link/ether 02:00:5e:10:00:01\nnot started\nNo errors found\nudhcp: no lease\n")
	for _, profile := range []termenv.Profile{termenv.TrueColor, termenv.ANSI256, termenv.ANSI, termenv.Ascii} {
		var out bytes.Buffer
		r := New(&out, WithColorProfile(profile))
		if _, err := r.Write(input); err != nil {
			t.Fatal(err)
		}
		want := out.String()
		if stripGeneratedStyles(want) != string(input) {
			t.Error("changed original bytes")
		}
		if profile == termenv.Ascii && want != string(input) {
			t.Error("unexpected generated style")
		}
		if profile != termenv.Ascii {
			for _, token := range []string{"not started", "fe80::1/64", "02:00:5e:10:00:01", "no"} {
				if !strings.Contains(want, "m"+token+string(styleReset)) {
					t.Errorf("missing %q in %q", token, want)
				}
			}
		}
		rng := rand.New(rand.NewSource(21))
		for range 10 {
			out.Reset()
			for rest := input; len(rest) > 0; {
				n := min(len(rest), 1+rng.Intn(16))
				if _, err := r.Write(rest[:n]); err != nil {
					t.Fatal(err)
				}
				rest = rest[n:]
			}
			if out.String() != want {
				t.Fatalf("chunk-dependent rendering: %q", out.String())
			}
		}
	}
}

func TestRangePriority(t *testing.T) {
	var out bytes.Buffer
	r := New(&out)
	result := r.renderMatches([]byte("abcdefgh"), []match{
		{0, 8, tokenField, 10}, {1, 4, tokenError, 20}, {2, 3, tokenUnit, 10},
		{4, 6, tokenNumber, 20}, {4, 5, tokenError, 20}, {5, 7, tokenUnit, 15},
	})
	want := styled(tokenField, "a") + styled(tokenError, "bcd") + styled(tokenNumber, "ef") + styled(tokenUnit, "g") + styled(tokenField, "h")
	if string(result) != want {
		t.Fatalf("got %q want %q", result, want)
	}
	if _, err := r.Write([]byte("echo 'not started 02:00:5e:10:00:01'\n")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), styled(tokenString, "'not started 02:00:5e:10:00:01'")) {
		t.Errorf("restyled a quoted value %q", out.String())
	}
}

// U-Boot and init often print the field before they start the slow operation.
// Exercise both the initial release and a later independent result.
func TestDelayedBootOutput(t *testing.T) {
	for _, tc := range []struct{ prefix, suffix, result string }{
		{"DRAM:  ", "512 MiB\r\n", styled(tokenNumber, "512")},
		{"MMC:", " FSL_SDHC: 0, FSL_SDHC: 1\r\n", styled(tokenNumber, "1")},
		{"Net:   ", "eth0: Link is Up\n", styled(tokenSuccess, "Up")},
		{"Starting network service ... ", "OK\r\n", styled(tokenSuccess, "OK")},
		{"Starting sshd...", "done.\n", styled(tokenSuccess, "done")},
		{"Stopping services: ", "FAILED\n", styled(tokenError, "FAILED")},
		{"Rebooting... ", "[  123.456] usb 1-1: device disconnected\r\n", styled(tokenInterface, "usb")},
		{"Rebooting... ", "Console: switching to colour dummy device 80x30\r\n", styled(tokenNumber, "80")},
		{"Loading kernel image ... ", "OK\n", styled(tokenSuccess, "OK")},
		{"   Uncompressing Linux... ", "done, booting the kernel.\n", styled(tokenSuccess, "done")},
		{"Waiting for root device ... ", "timeout\n", styled(tokenWarning, "timeout")},
		{"eth0: waiting for link... ", "192.0.2.1/24\n", styled(tokenAddress, "192.0.2.1/24")},
		{"\r", "[    0.12] Starting kernel ERROR\n", styled(tokenError, "ERROR")},
		{"\r\rDRAM:  ", "256 MiB\r\r\n", styled(tokenNumber, "256")},
	} {
		t.Run(tc.prefix, func(t *testing.T) {
			var out, whole bytes.Buffer
			r := New(&out)
			if _, err := New(&whole).Write([]byte(tc.prefix + tc.suffix)); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Write([]byte(tc.prefix)); err != nil {
				t.Fatal(err)
			}
			if err := r.ReleasePending(); err != nil {
				t.Fatal(err)
			}
			if r.Pending() || stripGeneratedStyles(out.String()) != tc.prefix {
				t.Fatalf("prefix: %q", out.String())
			}
			for i := 0; i < len(tc.suffix); i++ {
				if _, err := r.Write([]byte(tc.suffix[i : i+1])); err != nil {
					t.Fatal(err)
				}
			}
			if out.String() != whole.String() || !strings.Contains(out.String(), tc.result) {
				t.Errorf("got %q want %q with %q", out.String(), whole.String(), tc.result)
			}
		})
	}
}

func TestEarlyBootPrefixAfterRelease(t *testing.T) {
	for _, tc := range []struct{ start, rest string }{
		{"Sta", "rting network service ... OK\n"},
		{"M", "MC:   OK\n"},
		{"    ", "Loading kernel ... OK\n"},
		{"[   ", " 0.012] boot OK\n"},
	} {
		var out bytes.Buffer
		r := New(&out)
		if _, err := r.Write([]byte(tc.start)); err != nil {
			t.Fatal(err)
		}
		if err := r.ReleasePending(); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Write([]byte(tc.rest)); err != nil {
			t.Fatal(err)
		}
		if stripGeneratedStyles(out.String()) != tc.start+tc.rest || !strings.Contains(out.String(), styled(tokenSuccess, "OK")) {
			t.Errorf("bad continuation %q", out.String())
		}
	}
}

func TestReleasedEchoCannotBecomeLog(t *testing.T) {
	for _, prefix := range []string{"Enter value: ", "Choose action? ", "Starting service, continue? ", "Starting update [y/N] ", "root@board:~# ", "Password: ", "custom> ", "User", "Press a key...", "progress 30%\r"} {
		var out bytes.Buffer
		r := New(&out)
		if _, err := r.Write([]byte(prefix)); err != nil {
			t.Fatal(err)
		}
		if err := r.ReleasePending(); err != nil {
			t.Fatal(err)
		}
		want := out.String()
		for _, echo := range []string{"M", "MC: ", "Starting device... ", "ERROR", "\b \b", "\r", "\n"} {
			if _, err := r.Write([]byte(echo)); err != nil {
				t.Fatal(err)
			}
			want += echo
			if out.String() != want {
				t.Fatalf("prefix %q delayed or styled echo: %q", prefix, out.String())
			}
		}
		if _, err := r.Write([]byte("OK\n")); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(out.String(), styled(tokenSuccess, "OK")+"\n") {
			t.Error("did not recover")
		}
	}
}

func TestSplitBootloaderEchoAfterRelease(t *testing.T) {
	var out bytes.Buffer
	r := New(&out)
	if _, err := r.Write([]byte("U-Boot")); err != nil {
		t.Fatal(err)
	}
	if err := r.ReleasePending(); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{" ", "> ", "echo ERROR"} {
		if _, err := r.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if out.String() != "U-Boot > echo ERROR" {
		t.Fatalf("delayed or restyled prompt %q", out.String())
	}
}

func TestDoneIsAServiceResult(t *testing.T) {
	var out bytes.Buffer
	if _, err := New(&out).Write([]byte("for i in files; do echo $i; done\nStarting job ... not done\n")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), styled(tokenSuccess, "done")) || !strings.Contains(out.String(), styled(tokenError, "not done")) {
		t.Fatalf("misleading result %q", out.String())
	}
}
