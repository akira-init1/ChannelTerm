package interactive

import (
	"fmt"
	"github.com/charmbracelet/x/ansi"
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
		{"12N= A=B ", "n", " A=B ", true}, {"12n=", "n", "", true}, {"12n", "n", "", false}, {"12W-", "w", "false", true}, {"12w+", "w", "true", true}, {"12W", "w", "", false}, {"12e", "e", "", false}, {"12", "", "", false},
	} {
		got, err := p.Parse(tc.line)
		if err != nil || got.ID != "saved-id" || got.Revision != "reviewed" || got.Key != tc.key || got.Value != tc.value || got.Assigned != tc.assigned {
			t.Errorf("%q: %+v, %v", tc.line, got, err)
		}
	}
	for _, line := range []string{"0w+", "13n", "12w=true", "12n+", "12e-", "12da", "n=x", "da=x", "12Ｓ", "12w+ 2h", "999999999999999999999e"} {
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
	p := Page{Title: "Profiles", Scope: "User", Fields: []Field{{Key: "n", Label: "Name", Kind: Value, ExampleValue: "Bench"}}, Rows: []Row{{ID: "id", Cells: []string{"板e\u0301\x1b[2J"}}}}
	got := p.Render(9, true)
	if strings.ContainsRune(got, 27) || !strings.Contains(got, "# 1\n(n) Name\n    板e\u0301\\u\n001b[2J") || !strings.Contains(got, "1n=Bench") {
		t.Fatal(got)
	}
	p.Rows = nil
	if got = p.Render(80, true); strings.Contains(got, "1n") || !strings.Contains(got, "No entries.") {
		t.Fatal(got)
	}
}

func TestMatrixSectionsAndPlainSnapshot(t *testing.T) {
	p := Page{Title: "Profiles", Scope: "Local", RowDefault: "connect", Fields: []Field{
		{Key: "n", Label: "Name", Kind: Value, ExampleValue: "Bench"}, {Key: "w", Label: "Write", Kind: Boolean}},
		Rows: []Row{{ID: "first", Cells: []string{"Lab", "OFF"}}}, RowActions: []Field{{Key: "i", Label: "Details", Kind: ActionField}},
		Actions: []Field{{Key: "a", Label: "Add", Kind: ActionField}, {Key: "q", Label: "Quit", Kind: ActionField}}}
	plain := "[ChannelTerm] Profiles\nLocal\n\n#   (n) Name   [w] Write\n-   --------   ---------\n1   Lab        OFF\n"
	if got := p.Render(80, false); got != plain {
		t.Fatalf("plain output:\n%s", got)
	}
	want := "[ChannelTerm] Profiles\nLocal\n\n  #     (n) Name     [w] Write\n---   ----------   -----------\n  1     Lab          OFF\n\nEnter a row number to connect.\n[key] +/- Enable/Disable | key alone = Edit state\n(key) = Set value | key alone = Edit value\n\nExample: 1w+, 1w- or 1w to edit Write.\nExample: 1n=Bench or 1n to edit Name.\n\nRow actions (prefix with row number):\ni: Details\n\nPage actions:\na: Add   q: Quit\n\n"
	if got := p.Render(80, true); got != want {
		t.Fatalf("interactive output:\n%s", got)
	}
	p.Property = true
	if got := p.Render(80, true); !strings.Contains(got, "  Key   Property   Value\n-----") || !strings.Contains(got, "Example: w+, w-") || strings.Contains(got, "1n=") {
		t.Fatal(got)
	}
	p.Rows = nil
	if got := p.Render(80, true); strings.Contains(got, "Example:") || strings.Contains(got, "1i:") || !strings.Contains(got, "a: Add") {
		t.Fatal(got)
	}
}

func TestShortcutColumnsFollowDisplayWidth(t *testing.T) {
	p := Page{Title: "Menu", Actions: []Field{
		{Key: "a", Label: "板", Kind: ActionField}, {Key: "b", Label: "Go", Kind: ActionField}, {Key: "c", Label: "Up", Kind: ActionField},
		{Key: "d", Label: "On", Kind: ActionField}, {Key: "e", Label: "e\u0301x", Kind: ActionField}, {Key: "f", Label: "No", Kind: ActionField}}}
	for _, tc := range []struct {
		width int
		keys  string
	}{
		{120, "a: 板   b: Go   c: Up\nd: On   e: e\u0301x   f: No"},
		{21, "a: 板   b: Go   c: Up\nd: On   e: e\u0301x   f: No"},
		{20, "a: 板   b: Go\nc: Up   d: On\ne: e\u0301x   f: No"},
		{12, "a: 板\nb: Go\nc: Up\nd: On\ne: e\u0301x\nf: No"},
	} {
		if got := p.Render(tc.width, true); got != "[ChannelTerm] Menu\n\nEnter a shortcut.\n\nPage actions:\n"+tc.keys+"\n\n" {
			t.Errorf("width %d:\n%s", tc.width, got)
		}
	}
}

func TestHelpUsesOnlyDisplayedRowsAndBindings(t *testing.T) {
	p := Page{Title: "Serial", RowDefault: "connect", Fields: []Field{{Key: "n", Label: "Channel", Kind: Value, ExampleValue: "Board"}}, Rows: []Row{{ID: "opaque"}}, Actions: []Field{{Key: "r", Label: "Refresh", Kind: ActionField}}}
	text := p.Help()
	for _, want := range []string{"Serial Help", "1n=Board", "r  Refresh", "Esc: Back"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %s", want, text)
		}
	}
	p.Rows = nil
	if strings.Contains(p.Help(), "1n") {
		t.Fatal("empty list advertised a row edit")
	}
}

func TestMixedRowsShowApplicableExamples(t *testing.T) {
	p := Page{Rows: []Row{{ID: "inactive", Unavailable: []string{"w", "d"}}, {ID: "active", Cells: []string{"ON"}, Unavailable: []string{"d"}}},
		Fields:     []Field{{Key: "w", Label: "Write", Kind: Boolean}},
		RowActions: []Field{{Key: "d", Label: "Delete", Kind: ActionField}}}
	for _, output := range []string{p.Render(80, true), p.Help()} {
		if !strings.Contains(output, "2w+") || strings.Contains(output, "1w+") || strings.Contains(output, "Delete") {
			t.Fatalf("misleading mixed-row example: %s", output)
		}
	}
}

func TestMatrixRejectsUnavailableBindingsBeforeDispatch(t *testing.T) {
	p := Page{
		Fields:     []Field{{Key: "n", Label: "Name", Kind: Value}, {Key: "w", Label: "Write", Kind: Boolean}},
		RowActions: []Field{{Key: "d", Label: "Delete", Kind: ActionField}},
		Actions:    []Field{{Key: "d", Label: "Defaults", Kind: ActionField}},
		Rows:       []Row{{ID: "disabled", Unavailable: []string{"n", "w", "d"}}, {ID: "enabled"}},
	}
	for _, line := range []string{"1N", "1n=New Name", "1W", "1w+", "1w-", "1D"} {
		if _, err := p.Parse(line); err == nil || !strings.Contains(err.Error(), "unavailable") {
			t.Errorf("%s: got %v, want unavailable", line, err)
		}
	}
	for _, line := range []string{"2n", "2n=New Name", "2w", "2w+", "2w-", "2d", "d"} {
		if _, err := p.Parse(line); err != nil {
			t.Errorf("%s: %v", line, err)
		}
	}
	p.Property, p.Rows = true, p.Rows[:1]
	if _, err := p.Parse("n=value"); err == nil {
		t.Fatal("unavailable property accepted an assignment")
	}
	if cmd, err := p.Parse("d"); err != nil || cmd.Kind != ActionField {
		t.Fatalf("page action inherited a row restriction: %v, %v", cmd, err)
	}
}

func TestInlineMarkersKeepBrowseGeometry(t *testing.T) {
	p := Page{Title: "Permissions", Fields: []Field{{Label: "Agent"}, {Key: "w", Label: "Write", Kind: Boolean}}, Rows: []Row{{ID: "one", Cells: []string{"板e\u0301", "ON"}}, {ID: "two", Cells: []string{"Claude", "OFF"}}}}
	for _, width := range []int{12, 40, 120} {
		browse := p.Render(width, true)
		review := p.RenderInline(width, InlineReview{Rows: map[string]bool{"two": true}, Field: "w", Body: "Editing: Claude / Write"})
		table, _, _ := strings.Cut(review, "\n\n"+strings.Repeat("-", min(48, width))+"\n\n")
		if !strings.HasPrefix(browse, strings.ReplaceAll(table, "> ", "  ")) || strings.Count(table, "> ") != 2 || strings.Contains(review, "Page actions:") {
			t.Errorf("width %d: %s", width, review)
		}
	}
	p.Property = true
	p.Rows = p.Rows[1:]
	view := p.RenderInline(50, InlineReview{Rows: map[string]bool{"two": true}, Field: "w", Body: "Editing: Write"})
	if strings.Count(view, "> ") != 1 || !strings.Contains(view, "> [w]   Write") {
		t.Fatal(view)
	}
}

func TestSensitiveMarkersAndColorKeepTheSameCellWidths(t *testing.T) {
	p := Page{Fields: []Field{{Label: "Agent"}, {Key: "w", Label: "Write", Kind: Boolean, Sensitive: true}}, Rows: []Row{{ID: "id", Cells: []string{"開発", "OFF"}}}}
	review := InlineReview{Rows: map[string]bool{"id": true}, Field: "w"}
	plain := p.RenderInline(80, review)
	p.Color = true
	color := p.RenderInline(80, review)
	if !strings.Contains(plain, "[w]* Write") || !strings.Contains(color, "\x1b[1;31m> OFF\x1b[0m") || !strings.Contains(color, "\x1b[36m> 1\x1b[0m") {
		t.Fatal(plain, color)
	}
	a, b := strings.Split(plain, "\n"), strings.Split(color, "\n")
	if len(a) != len(b) {
		t.Fatal(plain, color)
	}
	for i := range a {
		if cellWidth(a[i]) != cellWidth(b[i]) {
			t.Fatal(a[i], b[i])
		}
	}
}

func TestPageKeyConflictsRespectNamespaces(t *testing.T) {
	p := Page{Fields: []Field{{Key: "r", Kind: Boolean}}, Actions: []Field{{Key: "r", Kind: ActionField}}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	p.Property = true
	if err := p.Validate(); err == nil {
		t.Fatal("accepted reserved property key")
	}
	p.Property = false
	p.RowActions = p.Actions
	if err := p.Validate(); err == nil {
		t.Fatal("accepted conflicting row key")
	}
}

func TestAdaptiveMatrixAndReviewedBooleanSelection(t *testing.T) {
	p := Page{Title: "AI Access", BulkBoolean: true, Fields: []Field{{Label: "Agent", Shorten: true}}}
	for i, key := range []string{"r", "w", "e", "b", "x"} {
		p.Fields = append(p.Fields, Field{Key: key, Label: []string{"Read", "Write", "Exec", "U-Boot", "RSP"}[i], Kind: Boolean, Bulk: true, Sensitive: true})
	}
	p.Rows = []Row{{ID: "one", Cells: []string{"A", "OFF", "ON", "OFF", "OFF", "OFF"}}, {ID: "two", Cells: []string{"日本語", "OFF", "ON", "OFF", "OFF", "N/A"}, Unavailable: []string{"x"}}}
	for _, count := range []int{1, 2, 10, 50, 100} {
		rows := make([]Row, count)
		for i := range rows {
			rows[i] = p.Rows[i%2]
			rows[i].ID = fmt.Sprint(i)
		}
		for _, width := range []int{160, 120, 100, 80, 60, 40, 24} {
			page := p
			page.Rows = rows
			output := page.table(width, true, nil)
			if (width >= 60 && strings.Contains(output, "# 1\n")) || (width == 24 && !strings.Contains(output, "# 1\n")) || strings.Contains(output, "Field   Value") {
				t.Fatal(count, width, output)
			}
			for _, line := range strings.Split(output, "\n") {
				if cellWidth(line) > width {
					t.Fatalf("%d: %q", width, line)
				}
			}
		}
	}
	for _, tc := range []struct {
		width int
		key   string
	}{{120, "[r]* Read"}, {60, "[r]*Read"}, {40, "Fields:"}, {24, "# 1\n"}} {
		if got := p.table(tc.width, true, nil); !strings.Contains(got, tc.key) {
			t.Fatal(tc, got)
		}
	}
	p.Rows[1].Cells[0] = strings.Repeat("日本語", 40)
	review := InlineReview{Rows: map[string]bool{"two": true}, Cells: map[string]map[string]bool{"two": {"r": true, "e": true}}}
	for _, width := range []int{24, 60, 80, 120} {
		p.Color = false
		plain := p.table(width, true, &review)
		p.Color = true
		color := p.table(width, true, &review)
		if ansi.Strip(color) != plain || strings.Count(plain, "> ") != 3 || strings.Count(color, "\x1b[1;31m") != 2 {
			t.Fatal(width, plain, color)
		}
		if width >= 60 && !strings.Contains(plain, "…") {
			t.Fatal(width, plain)
		}
	}
	for _, input := range []string{"1+", "2-", "aLl+", "ALL-"} {
		got, err := p.Parse(input)
		if err != nil || !got.Bulk || !got.Sensitive || !got.Assigned {
			t.Fatal(input, got, err)
		}
	}
	for _, input := range []string{"3+", "all", "all+=", "all+ 2h", "1all+", "+"} {
		if _, err := p.Parse(input); err == nil {
			t.Fatal(input)
		}
	}
	p.BulkBoolean = false
	if _, err := p.Parse("all+"); err == nil || strings.Contains(p.Help(), "all+") {
		t.Fatal("unadvertised group accepted")
	}
}

func BenchmarkAdaptiveMatrix(b *testing.B) {
	for _, n := range []int{1, 2, 10, 50, 100} {
		p := Page{Fields: []Field{{Label: "Agent", Shorten: true}}}
		for _, key := range []string{"r", "w", "e", "b", "x"} {
			p.Fields = append(p.Fields, Field{Key: key, Label: "Permission", Kind: Boolean, Sensitive: true})
		}
		for i := 0; i < n; i++ {
			p.Rows = append(p.Rows, Row{ID: fmt.Sprint(i), Cells: []string{"日本語 Agent", "ON", "OFF", "ON", "OFF", "OFF"}})
		}
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				p.Render(60, true)
			}
		})
	}
}
