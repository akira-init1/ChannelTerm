package interactive

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// FieldKind determines the syntax and presentation of a Matrix field.
type FieldKind uint8

const (
	// ReadOnly fields have no input binding.
	ReadOnly FieldKind = iota
	// Boolean accepts an explicit sign or a request to review a state change.
	Boolean
	// Value accepts an assignment or a request to edit the field.
	Value
	// ActionField invokes a named page or row operation.
	ActionField
)

// Field describes a page-local binding. Keys are lowercase ASCII.
type Field struct {
	Key, Label string
	// ExampleValue is a valid, non-sensitive assignment for this field, when available.
	ExampleValue string
	// Choices describes the finite input domain shown by the field editor.
	Choices string
	Kind    FieldKind
	// Sensitive marks operations whose impact should remain visible without color.
	Sensitive bool
	// Bulk admits this Boolean into the page's reviewed group edit.
	Bulk bool
	// Shorten permits an ellipsis in a display name whose full value is available in details.
	Shorten bool
	// ConfirmTarget means the business handler supplies the final scoped Boolean preview.
	ConfirmTarget bool
}

// Row belongs to one displayed snapshot. ID is opaque to the presentation layer.
type Row struct {
	// Label supplies the operator-facing object name when the first cell is a status.
	Label string
	ID    string
	Cells []string
	// Unavailable lists bindings that do not apply to this displayed object.
	Unavailable []string
}

// Page is a local management snapshot. A property page operates on a single object,
// so its fields omit the row number. Only RowDefault accepts a bare list row.
type Page struct {
	Title, Scope, Prompt, Revision string
	// Summary describes the displayed snapshot. EmptyMessage is local guidance
	// shown in place of a table when the snapshot contains no rows.
	Summary, EmptyMessage string
	// Instruction and EscapeLabel describe local controls handled outside Parse.
	Instruction, EscapeLabel string
	Property                 bool
	// BulkBoolean enables signed row and whole-list edits for explicitly marked fields.
	BulkBoolean bool
	// BooleanArgument permits one duration after an explicit enable, on approval pages.
	BooleanArgument             bool
	RowDefault                  string
	Fields, RowActions, Actions []Field
	Rows                        []Row
	// Menu lists fixed numbered destinations in display order.
	Menu         []string
	Descriptions []string
	// Form holds draft values, optionally paired with the saved field values.
	Form    bool
	Current []string
	// Color is set by the console only when interactive styling is available.
	Color bool
}

// Selection carries the displayed identity and revision to the caller for
// revalidation. Assignment distinguishes an explicit empty value from a prompt.
type Selection struct {
	ID, Revision, Key, Value string
	// ReviewedState is set only after an operator confirms a displayed Boolean.
	ReviewedState *bool
	Argument      string
	Kind          FieldKind
	Assigned      bool
	// Bulk selects all participating fields of the displayed ID, or all displayed rows for an empty ID.
	Bulk      bool
	Sensitive bool
}

// Parse interprets a complete local input line against this exact snapshot.
func (p Page) Parse(line string) (Selection, error) {
	head, value, assigned := strings.Cut(line, "=")
	head = strings.TrimSpace(head)
	result := Selection{Revision: p.Revision}
	if p.BooleanArgument && !assigned {
		parts := strings.Fields(head)
		if len(parts) == 2 && strings.HasSuffix(parts[0], "+") {
			head, result.Argument = parts[0], parts[1]
		}
	}
	i := 0
	for i < len(head) && head[i] >= '0' && head[i] <= '9' {
		i++
	}
	fields := p.Actions
	var unavailable []string
	if i != 0 && len(p.Menu) > 0 {
		n, err := strconv.Atoi(head)
		if err != nil || assigned || n < 1 || n > len(p.Menu) || strconv.Itoa(n) != head {
			return result, fmt.Errorf("enter a menu number from 1 to %d", len(p.Menu))
		}
		result.Key, result.Kind = head, ActionField
		return result, nil
	}
	if i != 0 {
		if p.Property {
			return result, errors.New("omit the row number on a property page")
		}
		n, err := strconv.Atoi(head[:i])
		if err != nil || n < 1 || n > len(p.Rows) {
			return result, fmt.Errorf("row %s does not exist (%d displayed)", head[:i], len(p.Rows))
		}
		row := p.Rows[n-1]
		result.ID, unavailable = row.ID, row.Unavailable
		head = head[i:]
		if head == "" && !assigned && p.RowDefault != "" {
			if slices.Contains(unavailable, "") {
				return result, errors.New("default operation unavailable on this object; select a displayed row action")
			}
			result.Kind = ActionField
			return result, nil
		}
		fields = appendCopy(p.Fields, p.RowActions)
	} else if p.Property {
		fields = appendCopy(p.Fields, p.Actions)
		if len(p.Rows) == 1 {
			result.ID = p.Rows[0].ID
			unavailable = p.Rows[0].Unavailable
		}
	}
	sign := ""
	if strings.HasSuffix(head, "+") || strings.HasSuffix(head, "-") {
		sign = head[len(head)-1:]
		head = head[:len(head)-1]
	}
	for _, c := range head {
		if c > unicode.MaxASCII {
			return result, errors.New("operation keys must be ASCII")
		}
	}
	if p.BulkBoolean && !p.Property && len(p.Rows) > 0 && !assigned && sign != "" && result.Argument == "" &&
		(i > 0 && head == "" || i == 0 && strings.EqualFold(head, "all")) {
		result.Bulk, result.Assigned, result.Sensitive = true, true, true
		result.Kind, result.Value = Boolean, strconv.FormatBool(sign == "+")
		return result, nil
	}
	for index, f := range fields {
		if f.Key == "" || !strings.EqualFold(f.Key, head) {
			continue
		}
		if (!p.Property || index < len(p.Fields)) && slices.Contains(unavailable, f.Key) {
			return result, fmt.Errorf("%s is unavailable for the selected object; enter ? for available operations", f.Label)
		}
		result.Key, result.Kind, result.Sensitive = f.Key, f.Kind, f.Sensitive
		switch f.Kind {
		case Boolean:
			if assigned {
				return result, fmt.Errorf("use + or - to set %s", f.Label)
			}
			if sign != "" {
				result.Value, result.Assigned = strconv.FormatBool(sign == "+"), true
			} else if p.BooleanArgument {
				return result, errors.New("use + or - to review the approval lifecycle")
			}
		case Value:
			if sign != "" {
				return result, fmt.Errorf("use = to set %s", f.Label)
			}
			result.Value, result.Assigned = value, assigned
		case ActionField:
			if sign != "" || assigned {
				return result, fmt.Errorf("%s takes no assignment", f.Label)
			}
		default:
			return result, fmt.Errorf("%s is read-only", f.Label)
		}
		return result, nil
	}
	return result, errors.New("unknown operation for this page; enter ? for help")
}

func appendCopy(a, b []Field) []Field {
	fields := make([]Field, 0, len(a)+len(b))
	return append(append(fields, a...), b...)
}

func (f Field) binding() string {
	switch f.Kind {
	case Boolean:
		return "[" + f.Key + "]"
	case Value:
		return "(" + f.Key + ")"
	case ActionField:
		return f.Key + ":"
	}
	return ""
}

func (f Field) heading() string {
	key := f.binding()
	if key == "" {
		return f.Label
	}
	if f.Sensitive {
		key += "*"
	}
	return key + " " + f.Label
}

// BulkField records a displayed Boolean and its eligibility for a group edit.
type BulkField struct {
	Field    Field
	Current  bool
	Excluded string
}

// BulkFields reads only explicitly participating bindings in the displayed row.
func (p Page) BulkFields(row Row) []BulkField {
	var fields []BulkField
	for j, f := range p.Fields {
		if !p.BulkBoolean || !f.Bulk || f.Kind != Boolean {
			continue
		}
		item := BulkField{Field: f}
		switch {
		case slices.Contains(row.Unavailable, f.Key):
			item.Excluded = "unavailable on this object"
		case j >= len(row.Cells):
			item.Excluded = "missing value"
		default:
			value, known := BooleanState(row.Cells[j])
			if !known {
				item.Excluded = "unknown state"
			}
			item.Current = value
		}
		fields = append(fields, item)
	}
	return fields
}

// Validate checks the bindings that share an input namespace before displaying a page.
func (p Page) Validate() error {
	check := func(fields []Field) error {
		seen := make(map[string]bool)
		for _, f := range fields {
			if f.Key == "" {
				continue
			}
			if seen[f.Key] {
				return fmt.Errorf("duplicate Matrix key %q on %s", f.Key, p.Title)
			}
			seen[f.Key] = true
		}
		return nil
	}
	if p.BulkBoolean && (p.Property || p.BooleanArgument || !slices.ContainsFunc(p.Fields, func(f Field) bool { return f.Bulk && f.Kind == Boolean })) {
		return errors.New("bulk edits require independent Boolean fields on a list")
	}
	for _, f := range p.Fields {
		if f.Bulk && (!p.BulkBoolean || f.Kind != Boolean || f.Key == "") {
			return errors.New("invalid bulk Boolean field")
		}
	}
	if p.Current != nil && len(p.Current) != len(p.Fields) {
		return errors.New("draft field count differs from its saved values")
	}
	if len(p.Descriptions) > 0 && len(p.Menu) != len(p.Descriptions) {
		return errors.New("menu description count differs from its destinations")
	}
	if p.Property {
		for _, f := range p.Fields {
			if f.Key == "r" && f.Kind != ReadOnly {
				return fmt.Errorf("r is reserved for Refresh on %s", p.Title)
			}
		}
		return check(appendCopy(p.Fields, p.Actions))
	}
	if err := check(appendCopy(p.Fields, p.RowActions)); err != nil {
		return err
	}
	return check(p.Actions)
}

// CellText escapes untrusted controls before values reach a local management
// display. Remote terminal bytes never pass through this formatter.
func CellText(value string) string {
	var b strings.Builder
	for _, r := range value {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '\u200d' || r == '\u2028' || r == '\u2029' {
			fmt.Fprintf(&b, "\\u%04x", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// BooleanState returns the reviewed state for a Boolean cell. Inherited and
// built-in values carry the same explicit ON/OFF labels as saved values.
func BooleanState(cell string) (bool, bool) {
	switch strings.TrimSuffix(strings.TrimSuffix(cell, " (built-in)"), " (inherited)") {
	case "ON":
		return true, true
	case "OFF":
		return false, true
	default:
		return false, false
	}
}
