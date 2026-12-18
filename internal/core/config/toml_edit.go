package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// editDocument runs under the same file lock for profiles, SSH bindings and Host settings.
// The typed copy verifies the intended change; only the original TOML bytes
// are edited so unmodelled fields and comments survive.
func editDocument(path string, change func(*File, *tomlDocument) error) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		data = []byte(defaultTemplate)
	} else if err != nil {
		return fmt.Errorf("read configuration %q: %w", path, err)
	}
	want, err := decodeConfig(path, data)
	if err != nil {
		return err
	}
	doc := tomlDocument{data: data, nl: "\n"}
	if bytes.Contains(data, []byte("\r\n")) {
		doc.nl = "\r\n"
	}
	if err := change(&want, &doc); err != nil {
		return fmt.Errorf("edit configuration %q: %w", path, err)
	}
	if bytes.Equal(data, doc.data) {
		return nil
	}
	got, err := decodeConfig(path, doc.data)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(got, want) {
		return fmt.Errorf("cannot safely update configuration %q", path)
	}
	if err := writeFileAtomically(path, doc.data, 0600); err != nil {
		return fmt.Errorf("write configuration %q: %w", path, err)
	}
	return nil
}

type tomlDocument struct {
	data []byte
	nl   string
}

// set edits one scalar. Reparse after each edit to keep byte offsets valid.
// Map keys, when present, are case sensitive.
func (d *tomlDocument) set(path []string, value any, unchanged bool) error {
	parts := make([]string, len(path))
	for i, key := range path {
		field, err := toml.Marshal(map[string]bool{key: true})
		if err != nil {
			return err
		}
		parts[i] = strings.TrimSuffix(strings.TrimSpace(string(field)), " = true")
	}
	raw, err := toml.Marshal(map[string]any{"v": value})
	if err != nil {
		return err
	}
	literal := strings.TrimPrefix(strings.TrimSpace(string(raw)), "v = ")
	parent := len(path) - 1
	pair := func(depth int) string { return strings.Join(parts[depth:], ".") + " = " + literal }
	// A new section is safe unless its table already exists, has been
	// declared with dotted keys, or is sealed inside an inline table.
	pos := len(d.data)
	text := "[" + strings.Join(parts[:parent], ".") + "]" + d.nl + pair(parent) + d.nl
	if pos > 0 && d.data[pos-1] != '\n' {
		text = d.nl + text
	}
	var table []string
	var parser unstable.Parser
	parser.Reset(d.data)
	for parser.NextExpression() {
		n := parser.Expression()
		switch n.Kind {
		case unstable.Table, unstable.ArrayTable:
			table = tomlKey(nil, n)
			if len(table) == parent && matchesPath(table, path) {
				header := int(n.Child().Raw.Offset)
				if i := bytes.IndexByte(d.data[header:], '\n'); i >= 0 {
					pos = header + i + 1
					text = pair(parent) + d.nl
				} else {
					pos = len(d.data)
					text = d.nl + pair(parent)
				}
			}
		case unstable.KeyValue:
			key := tomlKey(table, n)
			if len(key) == len(path) && len(table) < parent && matchesPath(key[:parent], path) {
				pos = int(n.Raw.Offset)
				text = pair(len(table)) + d.nl
			}
			if !matchesPath(key, path) {
				continue
			}
			v := n.Value()
			for len(key) < len(path) && v.Kind == unstable.InlineTable {
				pos = int(v.Raw.Offset) + 1
				text = pair(len(key))
				if v.Child() != nil {
					text += ", "
				}
				child := matchingChild(v, key, path)
				if child == nil {
					break
				}
				key = tomlKey(key, child)
				v = child.Value()
			}
			if len(key) == len(path) {
				if unchanged {
					return nil
				}
				return d.replaceValue(v, literal, value)
			}
		}
	}
	if err := parser.Error(); err != nil {
		return err
	}
	d.data = bytes.Join([][]byte{d.data[:pos], []byte(text), d.data[pos:]}, nil)
	return nil
}

func (d *tomlDocument) replaceValue(v *unstable.Node, literal string, value any) error {
	start := int(v.Raw.Offset)
	end := start + int(v.Raw.Length)
	if end <= start || end > len(d.data) {
		return errors.New("invalid TOML value range")
	}
	// Preserve the old quote style when the replacement needs no escaping.
	if s, ok := value.(string); ok && v.Kind == unstable.String && !strings.ContainsAny(s, "'\"\\\r\n") {
		width := 1
		if end-start >= 6 && d.data[start+1] == d.data[start] && d.data[start+2] == d.data[start] {
			width = 3
		}
		literal = string(d.data[start:start+width]) + s + string(d.data[end-width:end])
	}
	d.data = bytes.Join([][]byte{d.data[:start], []byte(literal), d.data[end:]}, nil)
	return nil
}

func tomlKey(parent []string, n *unstable.Node) []string {
	for it := n.Key(); it.Next(); {
		parent = append(parent, string(it.Node().Data))
	}
	return parent
}

func matchesPath(key, path []string) bool {
	if len(key) > len(path) {
		return false
	}
	for i, part := range key {
		if part != path[i] && (i == 2 || !strings.EqualFold(part, path[i])) {
			return false
		}
	}
	return true
}

func matchingChild(table *unstable.Node, parent, path []string) *unstable.Node {
	for it := table.Children(); it.Next(); {
		if matchesPath(tomlKey(parent, it.Node()), path) {
			return it.Node()
		}
	}
	return nil
}

// StoreHostSetting changes one validated field under the same lock used by
// serial and SSH edits. Unknown sections and comments remain intact.
func StoreHostSetting(path, key, value string) error {
	return withConfigLock(path, func() error {
		return editDocument(path, func(f *File, d *tomlDocument) error {
			var scalar any = value
			if value == "" {
				return errors.New("empty Host setting")
			}
			switch key {
			case "keep_detached":
				if value != "true" && value != "false" {
					return errors.New("keep-detached requires true or false")
				}
				f.Host.KeepDetached = value == "true"
				scalar = f.Host.KeepDetached
			case "idle_timeout", "agent_idle_timeout":
				n, err := strconv.Atoi(value)
				if err != nil {
					return errors.New(strings.ReplaceAll(key, "_", "-") + " requires whole seconds")
				}
				if key == "agent_idle_timeout" {
					f.Host.AgentIdleTimeout = &n
				} else {
					f.Host.IdleTimeout = &n
				}
				scalar = n
			case "listen":
				f.Host.Listen = value
			case "path":
				f.Host.Path = value
			default:
				return errors.New("unknown Host setting")
			}
			if err := f.Host.Validate(); err != nil {
				return err
			}
			return d.set([]string{"host", key}, scalar, false)
		})
	})
}
