package presentation

import (
	"bytes"
	"net"
	"net/netip"
	"regexp"
)

var networkInterface = regexp.MustCompile(`^(?:lo|(?:eth|wlan|sit|ens)[0-9]+|enp[0-9]+s[0-9]+(?:f[0-9]+)?)(?:@[[:alnum:]_.-]+)?$`)

// A field name or flag on its own can also be ordinary prose.
var ifconfigLine = regexp.MustCompile(`^[ \t]*(?:(?:UP|DOWN)[ \t]+(?:BROADCAST|LOOPBACK)|(?:RX|TX)[ \t]+(?:packets|bytes)|(?:inet6?|Link)[ \t]|collisions:)`)

// networkMatches uses whole tokens. A partial address in a path or a version
// string should not take priority over the normal numeric and version rules.
func networkMatches(matches []match, line []byte, offset, first, last int) []match {
	fields := ifconfigLine.Match(line)
	if !fields && !bytes.ContainsAny(line, ":./<") &&
		!bytes.Contains(line, []byte("state ")) && !bytes.Contains(line, []byte("Link is ")) {
		return matches
	}
	flags := false
	var previous []byte
	add := func(start, end int, kind tokenKind, priority int) {
		if start >= first {
			matches = append(matches, match{start - offset, end - offset, kind, priority})
		}
	}
	for pos := 0; pos < last; {
		if !tokenByte(line[pos]) {
			switch line[pos] {
			case '<':
				flags = true
			case '>':
				flags = false
			}
			pos++
			continue
		}
		start := pos
		for pos < len(line) && tokenByte(line[pos]) {
			pos++
		}
		if pos > last {
			break
		}
		value := line[start:pos]
		switch string(value) {
		case "link/ether", "link/loopback", "link/can", "link/sit":
			add(start, pos, tokenInterface, 100)
		case "HWaddr", "inet", "inet6", "brd", "netmask", "broadcast":
			add(start, pos, tokenField, 100)
		case "Up", "Down", "UP", "LOWER_UP", "DOWN", "NO-CARRIER", "RUNNING", "BROADCAST", "MULTICAST", "LOOPBACK":
			if flags || fields || string(previous) == "state" || bytes.HasSuffix(line[:start], []byte("Link is ")) {
				kind := tokenInterface
				switch string(value) {
				case "Up", "UP", "LOWER_UP", "RUNNING":
					kind = tokenSuccess
				case "Down", "DOWN", "NO-CARRIER":
					kind = tokenWarning
				}
				add(start, pos, kind, 125)
			}
		default:
			name := bytes.TrimSuffix(value, []byte(":"))
			if networkInterface.Match(name) {
				add(start, start+len(name), tokenInterface, 100)
				break
			}
			// BusyBox puts the address immediately after the field colon.
			// Do not split the colons inside an IPv6 or Ethernet address.
			if i := bytes.IndexByte(value, ':'); fields && i > 0 {
				switch string(value[:i]) {
				case "addr", "Mask", "Bcast", "P-t-P", "HWaddr", "MTU", "Metric",
					"packets", "errors", "dropped", "overruns", "frame", "carrier", "collisions", "txqueuelen", "bytes":
					add(start, start+i+1, tokenField, 100)
					start += i + 1
					value = value[i+1:]
				}
			}
			if networkAddress(value) {
				add(start, pos, tokenAddress, 137)
			}
		}
		previous = line[start:pos]
	}
	return matches
}

func networkAddress(value []byte) bool {
	if len(value) < 2 {
		return false
	}
	colons := bytes.Count(value, []byte(":"))
	if colons < 2 && bytes.Count(value, []byte(".")) != 3 {
		return false
	}
	if len(value) == 17 && colons == 5 {
		if _, err := net.ParseMAC(string(value)); err == nil {
			return true
		}
	}
	if bytes.IndexByte(value, '/') >= 0 {
		_, err := netip.ParsePrefix(string(value))
		return err == nil
	}
	_, err := netip.ParseAddr(string(value))
	return err == nil
}
