package interactive

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/muesli/termenv"
)

// FieldKind determines the syntax and presentation of a Matrix field.
type FieldKind uint8

const (
	// ReadOnly fields have no input binding.
	ReadOnly FieldKind = iota
	// Boolean requires an explicit plus or minus.
	Boolean
	// Value accepts an assignment or a request to edit the field.
	Value
	// ActionField invokes a named page or row operation.
	ActionField
)

// Field describes a page-local binding. Keys are lowercase ASCII.
type Field struct {
	Key, Label string
	Kind       FieldKind
}

// Row belongs to one displayed snapshot. ID is opaque to the presentation layer.
type Row struct {
	ID    string
	Cells []string
}

// Page is an append-only view. A property page operates on a single object,
// so its fields omit the row number. Only RowDefault accepts a bare list row.
type Page struct {
	Title, Scope, Prompt, Revision string
	Property                       bool
	// BooleanArgument permits one duration after an explicit enable, on approval pages.
	BooleanArgument             bool
	RowDefault                  string
	Fields, RowActions, Actions []Field
	Rows                        []Row
}

// Selection carries the displayed identity and revision to the caller for
// revalidation. Assignment distinguishes an explicit empty value from a prompt.
type Selection struct {
	ID, Revision, Key, Value string
	Argument                 string
	Kind                     FieldKind
	Assigned                 bool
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
	if i != 0 {
		if p.Property {
			return result, errors.New("omit the row number on a property page")
		}
		n, err := strconv.Atoi(head[:i])
		if err != nil || n < 1 || n > len(p.Rows) {
			return result, fmt.Errorf("row %s does not exist (%d displayed)", head[:i], len(p.Rows))
		}
		result.ID = p.Rows[n-1].ID
		head = head[i:]
		if head == "" && !assigned && p.RowDefault != "" {
			result.Kind = ActionField
			return result, nil
		}
		fields = appendCopy(p.Fields, p.RowActions)
	} else if p.Property {
		fields = appendCopy(p.Fields, p.Actions)
		if len(p.Rows) == 1 {
			result.ID = p.Rows[0].ID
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
	for _, f := range fields {
		if f.Key == "" || !strings.EqualFold(f.Key, head) {
			continue
		}
		result.Key, result.Kind = f.Key, f.Kind
		switch f.Kind {
		case Boolean:
			if assigned || sign == "" {
				return result, fmt.Errorf("%s requires + or -", f.Label)
			}
			result.Value, result.Assigned = strconv.FormatBool(sign == "+"), true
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

func (f Field) heading() string {
	switch f.Kind {
	case Boolean:
		return "[" + f.Key + "] " + f.Label
	case Value:
		return "(" + f.Key + ") " + f.Label
	case ActionField:
		return f.Key + ": " + f.Label
	default:
		return f.Label
	}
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

// Render formats the snapshot for the given terminal width. Narrow terminals
// get labelled rows so a long endpoint cannot hide a row's selection number.
func (p Page) Render(width int, hints bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s | %s\n", CellText(p.Title), CellText(p.Scope))
	headings := []string{"#"}
	for _, f := range p.Fields {
		headings = append(headings, f.heading())
	}
	lines := [][]string{headings}
	for i, row := range p.Rows {
		line := []string{strconv.Itoa(i + 1)}
		for j := range p.Fields {
			value := "-"
			if j < len(row.Cells) {
				value = CellText(row.Cells[j])
			}
			line = append(line, value)
		}
		lines = append(lines, line)
	}
	widths := make([]int, len(headings))
	for _, line := range lines {
		for j, s := range line {
			widths[j] = max(widths[j], termenv.String(s).Width())
		}
	}
	total := 2 * (len(widths) - 1)
	for _, w := range widths {
		total += w
	}
	if p.Property || width > 0 && total > width {
		for _, line := range lines[1:] {
			if !p.Property {
				fmt.Fprintf(&b, "# %s\n", line[0])
			}
			for j, s := range line[1:] {
				fmt.Fprintf(&b, "  %s  %s\n", headings[j+1], s)
			}
		}
	} else {
		for _, line := range lines {
			for j, s := range line {
				b.WriteString(s)
				if j < len(line)-1 {
					b.WriteString(strings.Repeat(" ", 2+widths[j]-termenv.String(s).Width()))
				}
			}
			b.WriteByte('\n')
		}
	}
	if len(p.Rows) == 0 {
		b.WriteString("No entries.\n")
	}
	if hints {
		prefix := "1"
		if p.Property {
			prefix = ""
		}
		if len(p.Rows) > 0 {
			if !p.Property && p.RowDefault != "" {
				fmt.Fprintf(&b, "Enter a row number to %s.\n", p.RowDefault)
			}
			var boolean, value bool
			for _, f := range p.Fields {
				switch {
				case f.Kind == Boolean && !boolean:
					fmt.Fprintf(&b, "Use %s%s+ or %s%s- to set %s.\n", prefix, f.Key, prefix, f.Key, f.Label)
					boolean = true
				case f.Kind == Value && !value:
					fmt.Fprintf(&b, "Use %s%s=value or %s%s to edit %s.\n", prefix, f.Key, prefix, f.Key, f.Label)
					value = true
				}
			}
		}
		var actions []string
		if len(p.Rows) > 0 {
			for _, f := range p.RowActions {
				actions = append(actions, prefix+f.heading())
			}
		}
		for _, f := range p.Actions {
			actions = append(actions, f.heading())
		}
		if len(actions) > 0 {
			fmt.Fprintln(&b, strings.Join(actions, "   "))
		}
	}
	return b.String()
}
