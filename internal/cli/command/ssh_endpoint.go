package command

import (
	"errors"
	"flag"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// normalizeSSHEndpointArgs supplies the implicit Host for a bare --endpoint.
// Skip other flags' operands so labels, paths and literal values are preserved.
func normalizeSSHEndpointArgs(flags *flag.FlagSet, args []string) []string {
	result := append([]string(nil), args...)
	for i := 0; i < len(result); i++ {
		arg := result[i]
		if arg == "--" || !strings.HasPrefix(arg, "-") {
			break
		}
		name, _, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if hasValue {
			continue
		}
		f := flags.Lookup(name)
		if f == nil {
			break
		}
		if name == "endpoint" {
			next := ""
			if i+1 < len(result) {
				next = result[i+1]
			}
			isDestination := strings.Contains(next, "@") && !strings.Contains(next, "://")
			if i+1 == len(result) || strings.HasPrefix(next, "-") || isDestination {
				result[i] = "--endpoint=" + defaultMCPEndpoint
				continue
			}
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !b.IsBoolFlag() {
			i++
		}
	}
	return result
}

// sameMCPPath follows ServeMux's segment-wise decoding. An escaped slash
// belongs to its segment and must never match a route separator.
func sameMCPPath(requested, mounted string) bool {
	a, b := strings.Split(requested, "/"), strings.Split(mounted, "/")
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		left, err := url.PathUnescape(a[i])
		right, otherErr := url.PathUnescape(b[i])
		if err != nil || otherErr != nil || left != right {
			return false
		}
	}
	return true
}

// localSSHHostEndpoint accepts a local port shorthand and explicit loopback
// URLs for Hosts with a custom MCP path or an IPv6 listener.
func localSSHHostEndpoint(value string) (*url.URL, error) {
	invalid := errors.New("SSH --endpoint requires a local MCP port (1..65535) or a loopback HTTP URL with a port and path")
	if port, err := strconv.ParseUint(value, 10, 16); err == nil && port > 0 {
		value = httpEndpoint(net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))), defaultMCPPath)
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(value, "#") || u.Path == "" || u.Path == sshControlPath || u.RawPath != "" {
		return nil, invalid
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return nil, invalid
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return nil, invalid
	}
	return u, nil
}
