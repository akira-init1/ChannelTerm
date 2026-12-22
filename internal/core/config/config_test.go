package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestLoadOrCreateCreatesMinimalTemplateOnlyOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.toml")
	file, err := LoadOrCreate(path)
	if err != nil {
		t.Fatalf("LoadOrCreate() error = %v", err)
	}
	if file.Serial.Default != "" || len(file.Serial.Profiles) != 0 {
		t.Errorf("new file = %+v, want an empty serial configuration", file)
	}
	policy, err := file.ConnectionPolicy()
	if err != nil {
		t.Fatalf("ConnectionPolicy() error = %v", err)
	}
	if policy != "ask" {
		t.Errorf("ConnectionPolicy() = %q, want ask", policy)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.Contains(string(before), "[serial]") || strings.Contains(string(before), "default =") {
		t.Errorf("template = %q, want serial section", before)
	}
	if !strings.Contains(string(before), "[connection]") {
		t.Errorf("template = %q, want connection section", before)
	}
	if _, err := LoadOrCreate(path); err != nil {
		t.Fatalf("second LoadOrCreate() error = %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() after second load error = %v", err)
	}
	if string(after) != string(before) {
		t.Error("LoadOrCreate() changed an existing configuration file")
	}
}

func TestSaveAtomicallyReplacesConfigurationWithoutTemporaryFiles(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "config.toml")
	if err := os.WriteFile(path, []byte("invalid = ["), 0o600); err != nil {
		t.Fatal(err)
	}
	want := File{Serial: Serial{Default: "board", Profiles: map[string]SerialProfile{"board": {Port: "COM8", BaudRate: 115200}}}}
	if err := Save(path, want); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load() after Save error = %v", err)
	}
	if got.Serial.Default != "board" || got.Serial.Profiles["board"].Port != "COM8" {
		t.Errorf("saved configuration = %+v, want board profile", got)
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.toml" {
		t.Errorf("configuration directory entries = %v, want only config.toml", entries)
	}
}

func TestUpdatePreservesConcurrentChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	errs := make(chan error, 2)
	for _, name := range []string{"left", "right"} {
		name := name
		go func() {
			errs <- Update(path, func(file *File) error {
				started <- struct{}{}
				if name == "left" {
					<-release
				}
				file.SaveSerialProfile(name, SerialProfile{Port: name})
				return nil
			})
		}()
	}
	<-started
	close(release)
	if err := <-errs; err != nil {
		t.Fatalf("first Update() error = %v", err)
	}
	if err := <-errs; err != nil {
		t.Fatalf("second Update() error = %v", err)
	}
	file, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"left", "right"} {
		if file.Serial.Profiles[name].Port != name {
			t.Errorf("profile %q = %+v, want preserved", name, file.Serial.Profiles[name])
		}
	}
}

func TestReadHTTPAuthTokenWithoutProvisioning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if _, err := ReadHTTPAuthToken(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing token: %v", err)
	}
	for _, token := range []string{"invalid", strings.Repeat("A", 43)} {
		if err := os.WriteFile(path, []byte(token+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := ReadHTTPAuthToken(path)
		if token == "invalid" {
			if err == nil || got != "" {
				t.Fatal("accepted malformed token")
			}
		} else if err != nil || got != token {
			t.Fatalf("read token: %v", err)
		}
	}
	if _, err := os.Stat(path + ".lock"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only discovery created a lock: %v", err)
	}
}

func TestLoadOrCreateHTTPAuthTokenPersistsOwnerOnlyCredential(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "http-auth-token")
	first, err := LoadOrCreateHTTPAuthToken(path)
	if err != nil {
		t.Fatalf("LoadOrCreateHTTPAuthToken() error = %v", err)
	}
	second, err := LoadOrCreateHTTPAuthToken(path)
	if err != nil {
		t.Fatalf("second LoadOrCreateHTTPAuthToken() error = %v", err)
	}
	if first == "" || second != first {
		t.Errorf("tokens = %q and %q, want one stable non-empty token", first, second)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows reports synthesized mode bits; access there is controlled by the
	// ACL inherited from the per-user configuration directory.
	if runtime.GOOS != "windows" {
		if permissions := info.Mode().Perm(); permissions != 0o600 {
			t.Errorf("token permissions = %o, want 600", permissions)
		}
	}
}

func TestLoadOrCreateHTTPAuthTokenSerializesConcurrentCreation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "http-auth-token")
	const callers = 16
	results := make(chan string, callers)
	errs := make(chan error, callers)
	for range callers {
		go func() {
			token, err := LoadOrCreateHTTPAuthToken(path)
			results <- token
			errs <- err
		}()
	}
	var want string
	for range callers {
		if err := <-errs; err != nil {
			t.Fatalf("LoadOrCreateHTTPAuthToken() error = %v", err)
		}
		token := <-results
		if want == "" {
			want = token
		}
		if token != want {
			t.Errorf("concurrent token = %q, want %q", token, want)
		}
	}
}

func TestLoadOrCreateHTTPAuthTokenRejectsTruncatedCredential(t *testing.T) {
	path := filepath.Join(t.TempDir(), "http-auth-token")
	if err := os.WriteFile(path, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateHTTPAuthToken(path); err == nil || !strings.Contains(err.Error(), "32-byte Base64URL") {
		t.Fatalf("LoadOrCreateHTTPAuthToken() error = %v, want credential length rejection", err)
	}
}

func TestLoadResolvesConnectionPolicyAndRejectsInvalidValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, tt := range []struct {
		name    string
		policy  string
		wantErr string
	}{
		{name: "auto", policy: "auto"},
		{name: "deny", policy: "deny"},
		{name: "invalid", policy: "xxx", wantErr: `connection default policy is invalid: "xxx"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			content := "[connection]\ndefault_policy = \"" + tt.policy + "\"\n"
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			file, err := Load(path)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Errorf("Load() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			policy, err := file.ConnectionPolicy()
			if err != nil {
				t.Fatalf("ConnectionPolicy() error = %v", err)
			}
			if string(policy) != tt.policy {
				t.Errorf("ConnectionPolicy() = %q, want %q", policy, tt.policy)
			}
		})
	}
}

func TestLoadIgnoresLegacyDefaultAndResolvesExplicitProfiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `[serial]
default = "imx6ull"

[serial.profiles.imx6ull]
port = "/dev/ttyUSB0"
baud = 115200
wake = false

[serial.profiles.zynq]
port = "/dev/ttyUSB1"
baud = 57600
data_bits = 7
parity = "even"
stop_bits = "2"
wake = true
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	file, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	for _, legacy := range []string{"imx6ull", "zynq", "missing"} {
		file.Serial.Default = legacy
		if got, err := file.ResolveSerial(""); err != nil || got != builtinSerialProfile() {
			t.Fatalf("implicit profile with legacy default %q = %+v, %v", legacy, got, err)
		}
	}
	imx, err := file.ResolveSerial("imx6ull")
	if err != nil || imx.Port != "/dev/ttyUSB0" || imx.BaudRate != 115200 || imx.DataBits != 8 || imx.Parity != "none" || imx.StopBits != "1" || imx.FlowControl != "none" {
		t.Errorf("explicit profile = %+v, %v, want imx6ull with 8-N-1 defaults", imx, err)
	}
	zynq, err := file.ResolveSerial("zynq")
	if err != nil {
		t.Fatalf("ResolveSerial(zynq) error = %v", err)
	}
	if zynq.Port != "/dev/ttyUSB1" || zynq.BaudRate != 57600 || zynq.DataBits != 7 || zynq.Parity != "even" || zynq.StopBits != "2" || zynq.FlowControl != "none" || !zynq.Wake {
		t.Errorf("zynq profile = %+v, want saved settings", zynq)
	}
}

// TestLoadInitializesDefaultPreferencesWithoutChangingProfiles protects legacy
// config.toml files that have serial profiles but no preferences section.
func TestLoadInitializesDefaultPreferencesWithoutChangingProfiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `[serial]
default = "board"

[serial.profiles.board]
port = "COM11"
baud = 57600
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	file, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if !reflect.DeepEqual(file.Preferences, DefaultPreferences()) {
		t.Errorf("Preferences = %#v, want default %#v", file.Preferences, DefaultPreferences())
	}
	profile, err := file.ResolveSerial("board")
	if err != nil {
		t.Fatalf("ResolveSerial() error = %v", err)
	}
	if profile.Port != "COM11" || profile.BaudRate != 57600 {
		t.Errorf("resolved profile = %+v, want saved serial profile", profile)
	}
}

// TestResolveSerialDoesNotDependOnPreferences protects the connection-profile
// boundary from future user-preference fields.
func TestResolveSerialDoesNotDependOnPreferences(t *testing.T) {
	serial := Serial{
		Default: "board",
		Profiles: map[string]SerialProfile{
			"board": {Port: "COM12", BaudRate: 38400},
		},
	}
	withoutPreferences, err := (File{Serial: serial}).ResolveSerial("board")
	if err != nil {
		t.Fatalf("ResolveSerial() without preferences error = %v", err)
	}
	withPreferences, err := (File{Serial: serial, Preferences: DefaultPreferences()}).ResolveSerial("board")
	if err != nil {
		t.Fatalf("ResolveSerial() with preferences error = %v", err)
	}
	if withPreferences != withoutPreferences {
		t.Errorf("ResolveSerial() with preferences = %+v, want %+v", withPreferences, withoutPreferences)
	}
}

// TestSaveSerialProfileDoesNotChangePreferences keeps profile persistence
// ownership independent from the user-preferences model.
func TestSaveSerialProfileDoesNotChangePreferences(t *testing.T) {
	file := File{Preferences: DefaultPreferences()}
	profile := SerialProfile{Port: "COM14", BaudRate: 115200}
	file.SaveSerialProfile("board", profile)
	if file.Serial.Default != "" || file.Serial.Profiles["board"] != profile {
		t.Errorf("SaveSerialProfile() file = %+v, want board profile without a default", file)
	}
	if !reflect.DeepEqual(file.Preferences, DefaultPreferences()) {
		t.Errorf("SaveSerialProfile() preferences = %#v, want default %#v", file.Preferences, DefaultPreferences())
	}
}

func TestResolveSerialRejectsUnknownProfileAndMissingPort(t *testing.T) {
	file := File{Serial: Serial{Profiles: map[string]SerialProfile{"empty": {}}}}
	if _, err := file.ResolveSerial("missing"); !errors.Is(err, ErrProfileNotFound) {
		t.Errorf("ResolveSerial(missing) error = %v, want ErrProfileNotFound", err)
	}
	profile, err := file.ResolveSerial("empty")
	if err != nil {
		t.Fatalf("ResolveSerial(empty) error = %v", err)
	}
	if err := RequireSerialPort(profile); !errors.Is(err, ErrSerialPortRequired) {
		t.Errorf("RequireSerialPort() error = %v, want ErrSerialPortRequired", err)
	}
}

func TestApplySerialOverridesTakesPrecedence(t *testing.T) {
	port := "COM9"
	baud := 9600
	wake := true
	flowControl := "hardware"
	profile := ApplySerialOverrides(SerialProfile{Port: "COM3", BaudRate: 115200, DataBits: 8, Parity: "none", StopBits: "1"}, SerialOverrides{
		Port:        &port,
		BaudRate:    &baud,
		FlowControl: &flowControl,
		Wake:        &wake,
	})
	if profile.Port != "COM9" || profile.BaudRate != 9600 || profile.FlowControl != "hardware" || !profile.Wake {
		t.Errorf("ApplySerialOverrides() = %+v, want CLI overrides", profile)
	}
}

func TestSaveRoundTripsProfiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	want := File{Serial: Serial{
		Default: "zynq",
		Profiles: map[string]SerialProfile{
			"zynq": {Port: "COM7", BaudRate: 115200, DataBits: 8, Parity: "none", StopBits: "1", FlowControl: "none", Wake: true},
		},
	}}
	if err := Save(path, want); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if strings.Contains(string(data), "[preferences]") {
		t.Errorf("saved configuration = %q, must not add an empty preferences section", data)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	profile, err := got.ResolveSerial("zynq")
	if err != nil {
		t.Fatalf("ResolveSerial() error = %v", err)
	}
	if profile != want.Serial.Profiles["zynq"] {
		t.Errorf("saved profile = %+v, want %+v", profile, want.Serial.Profiles["zynq"])
	}
}

func TestDefaultPathUsesUserConfigDirectory(t *testing.T) {
	path, err := DefaultPath()
	if err != nil {
		t.Fatalf("DefaultPath() error = %v", err)
	}
	directory, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("UserConfigDir() error = %v", err)
	}
	want := filepath.Join(directory, applicationDirectory, configurationFile)
	if path != want {
		t.Errorf("DefaultPath() = %q, want %q", path, want)
	}
}

func TestDefaultStatePathUsesUserConfigDirectory(t *testing.T) {
	path, err := DefaultStatePath()
	if err != nil {
		t.Fatalf("DefaultStatePath() error = %v", err)
	}
	directory, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("UserConfigDir() error = %v", err)
	}
	want := filepath.Join(directory, applicationDirectory, stateFile)
	if path != want {
		t.Errorf("DefaultStatePath() = %q, want %q", path, want)
	}
}

func TestHostIdleTimeout(t *testing.T) {
	for _, n := range []int{0, 1, 300, -1, 2147483648} {
		p := filepath.Join(t.TempDir(), "config.toml")
		err := Save(p, File{Host: Host{IdleTimeout: &n}})
		if n < 0 || n > 2147483647 {
			if err == nil {
				t.Fatal("invalid timeout saved")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		f, err := Load(p)
		if err != nil || f.Host.IdleSeconds() != n {
			t.Fatalf("timeout %d: %+v %v", n, f.Host, err)
		}
	}
}
