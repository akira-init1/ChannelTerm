package config

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
)

// SerialSettings contains optional serial fields. A nil pointer inherits the next layer.
type SerialSettings struct {
	BaudRate    *int    `toml:"baud,omitempty" json:"baud,omitempty"`
	DataBits    *int    `toml:"data_bits,omitempty" json:"data_bits,omitempty"`
	Parity      *string `toml:"parity,omitempty" json:"parity,omitempty"`
	StopBits    *string `toml:"stop_bits,omitempty" json:"stop_bits,omitempty"`
	FlowControl *string `toml:"flow_control,omitempty" json:"flow_control,omitempty"`
	Wake        *bool   `toml:"wake,omitempty" json:"wake,omitempty"`
}

// ResolveSerialSettings combines explicit request, profile and user settings and reports each field's origin.
func ResolveSerialSettings(user, profile, request SerialSettings) (SerialSettings, map[string]string) {
	sources := make(map[string]string)
	return SerialSettings{
		BaudRate:    settingValue("baud", new(115200), user.BaudRate, profile.BaudRate, request.BaudRate, sources),
		DataBits:    settingValue("data_bits", new(8), user.DataBits, profile.DataBits, request.DataBits, sources),
		Parity:      settingValue("parity", new("none"), user.Parity, profile.Parity, request.Parity, sources),
		StopBits:    settingValue("stop_bits", new("1"), user.StopBits, profile.StopBits, request.StopBits, sources),
		FlowControl: settingValue("flow_control", new("none"), user.FlowControl, profile.FlowControl, request.FlowControl, sources),
		Wake:        settingValue("wake", new(false), user.Wake, profile.Wake, request.Wake, sources),
	}, sources
}

// SSHSettings contains optional ssh fields. A nil pointer inherits the next layer.
type SSHSettings struct {
	Port              *int      `toml:"port,omitempty" json:"port,omitempty"`
	IdentityFiles     *[]string `toml:"identity_files,omitempty" json:"identity_files,omitempty"`
	KnownHosts        *string   `toml:"known_hosts,omitempty" json:"known_hosts,omitempty"`
	ConnectTimeout    *string   `toml:"connect_timeout,omitempty" json:"connect_timeout,omitempty"`
	KeepaliveInterval *string   `toml:"keepalive_interval,omitempty" json:"keepalive_interval,omitempty"`
	KeepaliveCount    *int      `toml:"keepalive_count,omitempty" json:"keepalive_count,omitempty"`
	WriteTimeout      *string   `toml:"write_timeout,omitempty" json:"write_timeout,omitempty"`
	Term              *string   `toml:"term,omitempty" json:"term,omitempty"`
}

// ResolveSSHSettings combines explicit request, profile and user settings and reports each field's origin.
func ResolveSSHSettings(user, profile, request SSHSettings) (SSHSettings, map[string]string) {
	sources := make(map[string]string)
	return SSHSettings{
		Port:              settingValue("port", new(22), user.Port, profile.Port, request.Port, sources),
		IdentityFiles:     settingValue("identity_files", nil, user.IdentityFiles, profile.IdentityFiles, request.IdentityFiles, sources),
		KnownHosts:        settingValue("known_hosts", nil, user.KnownHosts, profile.KnownHosts, request.KnownHosts, sources),
		ConnectTimeout:    settingValue("connect_timeout", new("10s"), user.ConnectTimeout, profile.ConnectTimeout, request.ConnectTimeout, sources),
		KeepaliveInterval: settingValue("keepalive_interval", new("0s"), user.KeepaliveInterval, profile.KeepaliveInterval, request.KeepaliveInterval, sources),
		KeepaliveCount:    settingValue("keepalive_count", new(3), user.KeepaliveCount, profile.KeepaliveCount, request.KeepaliveCount, sources),
		WriteTimeout:      settingValue("write_timeout", new("0s"), user.WriteTimeout, profile.WriteTimeout, request.WriteTimeout, sources),
		Term:              settingValue("term", new("xterm-256color"), user.Term, profile.Term, request.Term, sources),
	}, sources
}

// DisplaySettings contains optional display fields. A nil pointer inherits the next layer.
type DisplaySettings struct {
	Encoding   *string `toml:"encoding,omitempty" json:"encoding,omitempty"`
	View       *string `toml:"view,omitempty" json:"view,omitempty"`
	Highlight  *bool   `toml:"highlight,omitempty" json:"highlight,omitempty"`
	StatusBar  *bool   `toml:"status_bar,omitempty" json:"status_bar,omitempty"`
	Timestamps *bool   `toml:"timestamps,omitempty" json:"timestamps,omitempty"`
}

// ResolveDisplaySettings combines explicit request, profile and user settings and reports each field's origin.
func ResolveDisplaySettings(user, profile, request DisplaySettings) (DisplaySettings, map[string]string) {
	sources := make(map[string]string)
	return DisplaySettings{
		Encoding:   settingValue("encoding", new("utf-8"), user.Encoding, profile.Encoding, request.Encoding, sources),
		View:       settingValue("view", new("text"), user.View, profile.View, request.View, sources),
		Highlight:  settingValue("highlight", new(true), user.Highlight, profile.Highlight, request.Highlight, sources),
		StatusBar:  settingValue("status_bar", new(true), user.StatusBar, profile.StatusBar, request.StatusBar, sources),
		Timestamps: settingValue("timestamps", new(false), user.Timestamps, profile.Timestamps, request.Timestamps, sources),
	}, sources
}

func settingValue[T any](field string, builtin, user, profile, request *T, sources map[string]string) *T {
	switch {
	case request != nil:
		sources[field] = "request"
		return request
	case profile != nil:
		sources[field] = "profile"
		return profile
	case user != nil:
		sources[field] = "user"
		return user
	default:
		sources[field] = "builtin"
		return builtin
	}
}
func validateSerialConnection(p SerialConnection) error {
	if !validProfileText(p.Port) {
		return errors.New("serial port must be nonempty without surrounding whitespace or control characters")
	}
	return p.SerialSettings.validate()
}
func (s SerialSettings) validate() error {
	if s.BaudRate != nil && *s.BaudRate <= 0 {
		return errors.New("baud must be positive")
	}
	if s.DataBits != nil && (*s.DataBits < 5 || *s.DataBits > 8) {
		return errors.New("data_bits must be 5..8")
	}
	if !allowedSetting(s.Parity, "none", "even", "odd", "space", "mark") {
		return errors.New("unsupported serial parity")
	}
	if !allowedSetting(s.StopBits, "1", "1.5", "2") {
		return errors.New("unsupported stop_bits")
	}
	if !allowedSetting(s.FlowControl, "none", "software", "hardware") {
		return errors.New("unsupported flow_control")
	}
	return nil
}

func allowedSetting(value *string, options ...string) bool {
	return value == nil || slices.Contains(options, *value)
}

func validateSSHConnection(p SSHConnection) error {
	return validateSSHFields(p, false)
}

func validateSSHFields(p SSHConnection, partial bool) error {
	if (!partial || p.User != "") && (!validProfileText(p.User) || strings.Contains(p.User, "@") || strings.IndexFunc(p.User, unicode.IsSpace) >= 0) {
		return errors.New("invalid SSH user")
	}
	if (!partial || p.Host != "") && !validChannelHost(p.Host) {
		return errors.New("host requires a hostname or unbracketed IP without a port")
	}
	return p.SSHSettings.validate()
}

func (s SSHSettings) validate() error {
	if s.Port != nil && (*s.Port < 1 || *s.Port > 65535) {
		return errors.New("SSH port must be 1..65535")
	}
	if s.IdentityFiles != nil {
		for _, path := range *s.IdentityFiles {
			if !validProfileText(path) {
				return errors.New("invalid identity_files path")
			}
		}
	}
	if s.KnownHosts != nil && !validProfileText(*s.KnownHosts) {
		return errors.New("invalid known_hosts path")
	}
	if s.Term != nil && !validProfileText(*s.Term) {
		return errors.New("invalid SSH terminal type")
	}
	effective, _ := ResolveSSHSettings(SSHSettings{}, s, SSHSettings{})
	timeout, err := time.ParseDuration(*effective.ConnectTimeout)
	if err != nil || timeout <= 0 {
		return errors.New("connect_timeout must be a positive duration")
	}
	write, err := time.ParseDuration(*effective.WriteTimeout)
	if err != nil || write < 0 {
		return errors.New("write_timeout requires a nonnegative duration")
	}
	count := *effective.KeepaliveCount
	interval, err := time.ParseDuration(*effective.KeepaliveInterval)
	if err != nil || interval < 0 || count < 1 || interval > time.Duration(math.MaxInt64)/time.Duration(count) {
		return errors.New("invalid SSH keepalive interval, count or write timeout")
	}
	return nil
}

func validateDisplay(d DisplaySettings, protocol string) error {
	if !allowedSetting(d.View, "text", "hex") {
		return errors.New("unsupported display view")
	}
	if protocol == "ssh" && (!allowedSetting(d.Encoding, "utf-8") || !allowedSetting(d.View, "text")) {
		return errors.New("SSH display requires UTF-8 text")
	}
	if d.Encoding != nil && !slices.Contains(strings.Fields("ascii utf-8 gbk gb18030 big5 shift_jis euc-jp euc-kr windows-874 windows-1250 windows-1251 windows-1252 windows-1253 windows-1254 windows-1255 windows-1256 windows-1257 windows-1258 iso-8859-1 iso-8859-2 iso-8859-3 iso-8859-4 iso-8859-5 iso-8859-6 iso-8859-7 iso-8859-8 iso-8859-9 iso-8859-10 iso-8859-13 iso-8859-14 iso-8859-15 iso-8859-16 koi8-r koi8-u cp437 cp850 cp866"), *d.Encoding) {
		return fmt.Errorf("unsupported display encoding %q", *d.Encoding)
	}
	return nil
}
