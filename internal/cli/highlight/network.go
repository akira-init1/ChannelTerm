package highlight

import (
	"bytes"
	"net/netip"
	"regexp"
)

// The shared palette and regexp definitions also serve Electron. These CLI
// additions use whole network tokens so a path or version cannot supply a
// substring that merely looks like an interface or a CIDR prefix.
var networkInterface = regexp.MustCompile(`^(?:wlan[0-9]+|sit[0-9]+(?:@[[:alnum:]_.-]+)?|ens[0-9]+|enp[0-9]+s[0-9]+(?:f[0-9]+)?)$`)

// Fixed-width MACs can be complete even at an idle release. Each octet
// still has to match the shared address rule before it receives a style.
func ethernetAddress(value []byte) bool {
	return len(value) == 17 && value[2] == ':' && value[5] == ':' &&
		value[8] == ':' && value[11] == ':' && value[14] == ':'
}

func validAddressMatch(line []byte, start, end int) bool {
	value := line[start:end]
	if bytes.IndexByte(value, ':') < 0 {
		return true
	}
	if start > 0 && tokenByte(line[start-1]) || end < len(line) && tokenByte(line[end]) {
		return false
	}
	if ethernetAddress(value) {
		return true
	}
	return ipLiteral(value)
}

func ipLiteral(value []byte) bool {
	if bytes.IndexByte(value, '/') >= 0 {
		_, err := netip.ParsePrefix(string(value))
		return err == nil
	}
	_, err := netip.ParseAddr(string(value))
	return err == nil
}

func (r *Renderer) networkMatches(matches []match, line []byte, offset, first, last int) []match {
	// Scan the bounded lookbehind for the opening '<' as well. A comma in
	// ordinary prose or after a closed flag list cannot introduce a flag.
	inFlags := false
	for pos := 0; pos < last; {
		if !tokenByte(line[pos]) {
			if line[pos] != ',' {
				inFlags = line[pos] == '<'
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
		if start < first {
			continue
		}
		token := line[start:pos]
		end := pos
		kind := tokenKind("")
		priority := 100
		// Interface labels in ip output end in a colon. The label's colon
		// remains available to the existing field rule.
		name := bytes.TrimSuffix(token, []byte(":"))
		switch {
		case bytes.HasPrefix(token, []byte("link/")):
			switch string(token) {
			case "link/ether", "link/loopback", "link/can", "link/sit":
				kind = tokenInterface
			}
		case networkInterface.Match(name), string(token) == "lo:":
			kind, end = tokenInterface, start+len(name)
		case string(token) == "UP" || string(token) == "LOWER_UP" || string(token) == "DOWN":
			// Only flag-list entries use this shorthand; prose uses the
			// existing contextual "state" and "link is" rules.
			if inFlags && pos < len(line) && (line[pos] == ',' || line[pos] == '>') {
				kind = tokenSuccess
				if string(token) == "DOWN" {
					kind = tokenWarning
				}
			}
		case bytes.ContainsAny(token, ":/") || bytes.Count(token, []byte(".")) == 3 && followsAddressField(line[:start]):
			if ipLiteral(token) {
				kind, priority = tokenAddress, 137
			}
		}
		if kind != "" {
			matches = append(matches, match{start - offset, end - offset, r.theme.style(kind), priority})
		}
	}
	return matches
}

func followsAddressField(prefix []byte) bool {
	field := bytes.TrimRight(prefix, " \t")
	if len(field) == len(prefix) {
		return false
	}
	start := len(field)
	for start > 0 && tokenByte(field[start-1]) {
		start--
	}
	switch string(field[start:]) {
	case "inet", "brd", "via":
		return true
	}
	return false
}
