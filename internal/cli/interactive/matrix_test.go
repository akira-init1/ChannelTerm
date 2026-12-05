package interactive

import (
	"strings"
	"testing"
)

func TestMatrixSelectionUsesDisplayedIdentityAndExactValues(t *testing.T) {
	p := Page{Revision: "reviewed", RowDefault: "connect", Fields: []Field{{Key: "n", Label: "Name", Kind: Value}, {Key: "w", Label: "Write", Kind: Boolean}, {Label: "Session"}},
		RowActions: []Field{{Key: "e", Label: "Edit", Kind: ActionField}}, Actions: []Field{{Key: "da", Label: "Delete all", Kind: ActionField}, {Key: "r", Label: "Refresh", Kind: ActionField}}}
	for i := 0; i < 12; i++ {
		p.Rows = append(p.Rows, Row{ID: "other"})
	}
	p.Rows[11].ID = "saved-id"
	for _, tc := range []struct {
		line, key, value string
		assigned         bool
	}{
		{"12N= A=B ", "n", " A=B ", true}, {"12n=", "n", "", true}, {"12n", "n", "", false}, {"12W-", "w", "false", true}, {"12w+", "w", "true", true}, {"12e", "e", "", false}, {"12", "", "", false},
	} {
		got, err := p.Parse(tc.line)
		if err != nil || got.ID != "saved-id" || got.Revision != "reviewed" || got.Key != tc.key || got.Value != tc.value || got.Assigned != tc.assigned {
			t.Errorf("%q: %+v, %v", tc.line, got, err)
		}
	}
	for _, line := range []string{"0w+", "13n", "12w", "12w=true", "12n+", "12e-", "12da", "n=x", "da=x", "12Ｓ", "12w+ 2h", "999999999999999999999e"} {
		if _, err := p.Parse(line); err == nil {
			t.Errorf("accepted %q", line)
		}
	}
	if got, err := p.Parse("DA"); err != nil || got.ID != "" || got.Key != "da" {
		t.Fatal(got, err)
	}
	p.Property = true
	p.Rows = p.Rows[11:]
	if got, err := p.Parse("n=Board"); err != nil || got.ID != "saved-id" || got.Value != "Board" {
		t.Fatal(got, err)
	}
	if _, err := p.Parse("1n=Board"); err == nil {
		t.Fatal("row accepted on property page")
	}
}

func TestMatrixNarrowUnicodeRowsAndEmptyHints(t *testing.T) {
	p := Page{Title: "Profiles", Scope: "User", Fields: []Field{{Key: "n", Label: "Name", Kind: Value}}, Rows: []Row{{ID: "id", Cells: []string{"板e\u0301\x1b[2J"}}}}
	got := p.Render(9, true)
	if strings.ContainsRune(got, 27) || !strings.Contains(got, "# 1\n  (n) Name  板e\u0301\\u001b[2J") || !strings.Contains(got, "1n=value") {
		t.Fatal(got)
	}
	p.Rows = nil
	if got = p.Render(80, true); strings.Contains(got, "1n") || !strings.Contains(got, "No entries.") {
		t.Fatal(got)
	}
}
