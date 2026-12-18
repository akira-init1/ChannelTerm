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
				result[i] = "--endpoint=" + configuredHostEndpoint()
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

// hostEndpointFlag normalizes explicit values only. The command still decides
// whether a remote URL is permitted and whether to start a Host.
func hostEndpointFlag(flags *flag.FlagSet, description string) *string {
	endpoint := configuredHostEndpoint()
	flags.Func("endpoint", description+" (port, loopback IP:port or HTTP(S) URL, default "+endpoint+")", func(value string) error {
		normalized, err := normalizeHostEndpoint(value)
		if err != nil {
			return err
		}
		endpoint = normalized
		return nil
	})
	return &endpoint
}

// Only full URLs can opt into an existing remote workflow. An IP shorthand
// must never route the local bearer credential to another computer.
func normalizeHostEndpoint(value string) (string, error) {
	value = strings.TrimSpace(value)
	invalid := errors.New("endpoint requires a port (1..65535), loopback IP:port or HTTP(S) URL without credentials")
	if !strings.Contains(value, "://") {
		host, port := "127.0.0.1", value
		if strings.Contains(value, ":") {
			var err error
			host, port, err = net.SplitHostPort(value)
			if strings.EqualFold(host, "localhost") {
				host = "127.0.0.1"
			}
			if err != nil || !net.ParseIP(host).IsLoopback() {
				return "", invalid
			}
		}
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", invalid
		}
		return httpEndpoint(net.JoinHostPort(host, strconv.Itoa(int(n))), defaultMCPPath), nil
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || strings.Contains(value, "#") {
		return "", invalid
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.ParseUint(p, 10, 16); err != nil || n == 0 {
			return "", invalid
		}
	}
	return u.String(), nil
}

// pinLocalhost keeps the HTTP and operator sockets on the same address
// without resolving a name. Preserve HTTPS names for certificate checks.
func pinLocalhost(u *url.URL) {
	if u.Scheme == "http" && strings.EqualFold(u.Hostname(), "localhost") && u.Port() != "" {
		u.Host = net.JoinHostPort("127.0.0.1", u.Port())
	}
}

// localSSHHostEndpoint accepts a local port shorthand and explicit loopback
// URLs for Hosts with a custom MCP path or an IPv6 listener.
func localSSHHostEndpoint(value string) (*url.URL, error) {
	invalid := errors.New("SSH --endpoint requires a local MCP port (1..65535) or a loopback HTTP URL with a port and path")
	value, err := normalizeHostEndpoint(value)
	if err != nil {
		return nil, invalid
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(value, "#") || u.Path == "" || u.Path == sshControlPath || u.RawPath != "" {
		return nil, invalid
	}
	pinLocalhost(u)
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

func endpointArgument(endpoint string) string {
	if strings.ContainsAny(endpoint, "[]$&;()!*'") {
		return "'" + strings.ReplaceAll(endpoint, "'", "%27") + "'"
	}
	return endpoint
}
