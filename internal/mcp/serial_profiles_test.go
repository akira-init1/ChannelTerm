package mcp

import "testing"

func TestSerialInventoryMetadata(t *testing.T) {
	const name = "terminal_list_serial_profiles"
	if _, ok := terminalOutputSchema(name); !ok {
		t.Fatal("missing inventory result schema")
	}
	hints, ok := terminalToolAnnotations(name)
	if !ok || !hints.ReadOnlyHint || hints.OpenWorldHint == nil || *hints.OpenWorldHint {
		t.Fatal("expected read-only local inventory")
	}
}
