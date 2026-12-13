package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// saveSSHBinding runs under the configuration lock. Re-encoding File would
// discard comments, unknown fields and the user's formatting.
func saveSSHBinding(path, endpoint, name string) error {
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
	if want.SSH.Bindings[endpoint] == name {
		return nil
	}
	if want.SSH.Bindings == nil {
		want.SSH.Bindings = make(map[string]string)
	}
	want.SSH.Bindings[endpoint] = name
	updated, err := editSSHBinding(data, endpoint, name)
	if err != nil {
		return fmt.Errorf("edit SSH binding in %q: %w", path, err)
	}
	got, err := decodeConfig(path, updated)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(got, want) {
		return fmt.Errorf("cannot safely update SSH binding in %q", path)
	}
	if err := writeFileAtomically(path, updated, 0600); err != nil {
		return fmt.Errorf("write configuration %q: %w", path, err)
	}
	return nil
}

// editSSHBinding uses the TOML parser's byte offsets, so quoted keys and
// table-like text inside comments or multiline strings are unambiguous.
func editSSHBinding(data []byte, endpoint, name string) ([]byte, error) {
	pair, err := toml.Marshal(map[string]string{endpoint: name})
	if err != nil {
		return nil, err
	}
	entry := strings.TrimSpace(string(pair))
	nl := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		nl = "\r\n"
	}

	// By default create a new table. An existing declaration determines
	// where a new key belongs. An exact match replaces only the value.
	insert := len(data)
	text := "[ssh.bindings]" + nl + entry + nl
	if len(data) > 0 && data[len(data)-1] != '\n' {
		text = nl + text
	}
	var parser unstable.Parser
	parser.Reset(data)
	var table []string
	for parser.NextExpression() {
		n := parser.Expression()
		switch n.Kind {
		case unstable.Table, unstable.ArrayTable:
			table, _ = bindingKey(nil, n)
			if len(table) == 2 && isBindingPath(table) {
				header := int(n.Child().Raw.Offset)
				if i := bytes.IndexByte(data[header:], '\n'); i >= 0 {
					insert = header + i + 1
					text = entry + nl
				} else {
					insert = len(data)
					text = nl + entry
				}
			}
		case unstable.KeyValue:
			key, lastKey := bindingKey(table, n)
			if !isBindingPath(key) {
				continue
			}
			value := n.Value()
			if len(key) == 3 && len(table) < 2 {
				// Dotted bindings must stay in the same table as their siblings.
				insert = int(n.Raw.Offset)
				text = string(data[insert:lastKey]) + entry + nl
			}
			// An inline table cannot be extended from outside its braces.
			for len(key) < 3 && value.Kind == unstable.InlineTable {
				insert = int(value.Raw.Offset) + 1
				text = entry
				if len(key) == 1 {
					text = "bindings." + entry
				}
				if value.Child() != nil {
					text += ", "
				}
				child := bindingChild(value, key, endpoint)
				if child == nil {
					break
				}
				key, _ = bindingKey(key, child)
				value = child.Value()
			}
			if len(key) == 3 && key[2] == endpoint {
				return replaceBindingValue(data, value, name)
			}
		}
	}
	if err := parser.Error(); err != nil {
		return nil, err
	}
	return bytes.Join([][]byte{data[:insert], []byte(text), data[insert:]}, nil), nil
}

// Validated identity names need no escaping in either TOML string syntax.
// Replace only the string contents, keeping the user's choice of quotes.
func replaceBindingValue(data []byte, value *unstable.Node, name string) ([]byte, error) {
	if value.Kind != unstable.String || value.Raw.Length < 2 {
		return nil, errors.New("expected a string for the SSH binding")
	}
	start := int(value.Raw.Offset)
	end := start + int(value.Raw.Length)
	width := 1
	if end-start >= 6 && data[start+1] == data[start] && data[start+2] == data[start] {
		width = 3
	}
	return bytes.Join([][]byte{data[:start+width], []byte(name), data[end-width:]}, nil), nil
}

func bindingKey(parent []string, n *unstable.Node) ([]string, int) {
	var offset int
	for it := n.Key(); it.Next(); {
		parent = append(parent, string(it.Node().Data))
		offset = int(it.Node().Raw.Offset)
	}
	return parent, offset
}

func isBindingPath(key []string) bool {
	return len(key) <= 3 && strings.EqualFold(key[0], "ssh") &&
		(len(key) == 1 || strings.EqualFold(key[1], "bindings"))
}

func bindingChild(table *unstable.Node, parent []string, endpoint string) *unstable.Node {
	for it := table.Children(); it.Next(); {
		key, _ := bindingKey(parent, it.Node())
		if isBindingPath(key) && (len(key) < 3 || key[2] == endpoint) {
			return it.Node()
		}
	}
	return nil
}
