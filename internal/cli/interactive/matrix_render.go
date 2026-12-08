package interactive

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const columnGap = 3

// Render formats one local page. The caller reads the prompt
// separately so redirected snapshots can omit all interactive controls.
func (p Page) Render(width int, hints bool) string {
	return p.render(width, hints, nil)
}

// InlineReview identifies the displayed objects and field under review. The
// marker slots occupy identical display columns in browsing and editing modes.
type InlineReview struct {
	Rows        map[string]bool
	Field, Body string
	// Cells marks only changing keys for each row of a group review.
	Cells map[string]map[string]bool
}

// RenderInline preserves the displayed table and replaces its shortcut area.
func (p Page) RenderInline(width int, review InlineReview) string {
	return p.render(width, true, &review)
}

func (p Page) render(width int, hints bool, review *InlineReview) string {
	if width <= 0 {
		width = 80
	}
	sections := []string{"[ChannelTerm] " + CellText(p.Title)}
	if p.Scope != "" {
		sections[0] += "\n" + CellText(p.Scope)
	}
	if len(p.Rows) == 0 && p.EmptyMessage != "" {
		sections = append(sections, p.EmptyMessage)
	} else if len(p.Fields) > 0 {
		sections = append(sections, p.table(width, hints, review))
	}
	if p.Summary != "" {
		sections = append(sections, p.Summary)
	}
	if len(p.Menu) > 0 {
		sections = append(sections, navigationTable(p.Menu, p.Descriptions, width))
	}
	if hints && slices.ContainsFunc(p.Fields, func(f Field) bool { return f.Sensitive }) {
		sections = append(sections, p.styled("* Security-sensitive setting", "31"))
	}
	if review != nil {
		sections = append(sections, strings.Repeat("-", min(48, width)))
		if review.Body != "" {
			sections = append(sections, review.Body)
		}
		return strings.Join(sections, "\n\n") + "\n\n"
	}
	if hints {
		if guide := p.guide(width); guide != "" {
			sections = append(sections, guide)
		}
		if keys := p.shortcuts(width); keys != "" {
			sections = append(sections, keys)
		}
		return strings.Join(sections, "\n\n") + "\n\n"
	}
	return strings.Join(sections, "\n\n") + "\n"
}

func cellWidth(s string) int { return ansi.StringWidth(s) }

func columnWidths(rows [][]string, columns int) []int {
	widths := make([]int, columns)
	for _, row := range rows {
		for i, s := range row {
			widths[i] = max(widths[i], cellWidth(s))
		}
	}
	return widths
}

func tableWidth(widths []int, gap int) int {
	total := gap * (len(widths) - 1)
	for _, w := range widths {
		total += w
	}
	return total
}

// writeRow pads only between cells, using display columns rather than UTF-8 bytes.
func writeRow(b *strings.Builder, row []string, widths []int, gap int) {
	for i, s := range row {
		b.WriteString(s)
		if i+1 < len(row) {
			b.WriteString(strings.Repeat(" ", gap+widths[i]-cellWidth(s)))
		}
	}
	b.WriteByte('\n')
}

func ruledTable(rows [][]string, widths []int, gap int) string {
	var b strings.Builder
	writeRow(&b, rows[0], widths, gap)
	rule := make([]string, len(widths))
	for i, w := range widths {
		rule[i] = strings.Repeat("-", w)
	}
	writeRow(&b, rule, widths, gap)
	for _, row := range rows[1:] {
		writeRow(&b, row, widths, gap)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func marker(enabled, selected bool) string {
	if !enabled {
		return ""
	}
	if selected {
		return "> "
	}
	return "  "
}

func (p Page) table(width int, marked bool, review *InlineReview) string {
	headings := []string{"#"}
	for _, f := range p.Fields {
		if !marked {
			f.Sensitive = false
		}
		headings = append(headings, p.fieldText(f, f.heading(), false))
	}
	rows := [][]string{headings}
	for i, r := range p.Rows {
		row := []string{strconv.Itoa(i + 1)}
		for j := range p.Fields {
			s := "-"
			if j < len(r.Cells) {
				s = CellText(r.Cells[j])
			}
			row = append(row, s)
		}
		rows = append(rows, row)
	}
	if !p.Property {
		if table, ok := p.horizontalTable(rows, width, marked, review); ok {
			return table
		}
	}
	if len(p.Rows) == 0 {
		return "No entries."
	}
	var records []string
	for i, row := range rows[1:] {
		selected := review != nil && review.Rows[p.Rows[i].ID]
		fields := [][]string{{"Field", "Value"}}
		if p.Property && marked {
			fields[0] = []string{marker(marked, false) + "Key", "Property", "Value"}
			if p.Form {
				fields[0][2] = "Input"
				if p.Current != nil {
					fields[0] = []string{fields[0][0], "Property", "Current", "Draft"}
				}
			}
		}
		for j, s := range row[1:] {
			focus := selected && review.focused(p.Rows[i].ID, p.Fields[j].Key)
			label := marker(marked && p.Property, focus) + headings[j+1]
			value := marker(marked && !p.Property && (p.Fields[j].Kind == Boolean || p.Fields[j].Kind == Value), focus) + s
			if p.Property && marked {
				f := p.Fields[j]
				key := f.binding()
				if f.Sensitive {
					key += "*"
				}
				cells := []string{p.fieldText(f, marker(marked, focus)+key, focus), p.fieldText(f, f.Label, focus)}
				if p.Form && p.Current != nil {
					cells = append(cells, CellText(p.Current[j]))
				}
				if focus {
					value = p.fieldText(f, value, true)
				}
				fields = append(fields, append(cells, value))
			} else {
				if focus {
					value = p.fieldText(p.Fields[j], value, true)
				}
				fields = append(fields, []string{label, value})
			}
		}
		widths := columnWidths(fields, len(fields[0]))
		var record string
		if tableWidth(widths, columnGap) <= width {
			if p.Property || !marked {
				record = ruledTable(fields, widths, columnGap)
			} else {
				var b strings.Builder
				for _, field := range fields[1:] {
					writeRow(&b, field, widths, columnGap)
				}
				record = strings.TrimSuffix(b.String(), "\n")
			}
		} else {
			// Long paths or a narrow console: keep the complete value, and
			// let the terminal wrap it without pushing other fields off screen.
			var b strings.Builder
			for _, field := range fields[1:] {
				if !p.Property {
					fmt.Fprintf(&b, "%s\n  %s\n", field[0], field[1])
				} else {
					fmt.Fprintln(&b, strings.Join(field, "  "))
				}
			}
			record = strings.TrimSuffix(b.String(), "\n")
		}
		if !p.Property {
			id := marker(marked, selected) + "# " + row[0]
			if selected {
				id = p.styled(id, "36")
			}
			if marked {
				id = ansi.Hardwrap(id, width, true)
				record = ansi.Hardwrap(record, width, true)
			}
			record = id + "\n" + record
		}
		records = append(records, record)
	}
	return strings.Join(records, "\n\n")
}

// exampleKey picks a real row for mixed inventories such as discovered devices
// beside saved profiles. Business handlers still revalidate the chosen object.
func (p Page) exampleKey(f Field) string {
	for i, row := range p.Rows {
		if f.Kind == Boolean && !p.BooleanArgument {
			column := slices.IndexFunc(p.Fields, func(field Field) bool { return field.Key == f.Key })
			if column < 0 || column >= len(row.Cells) {
				continue
			}
			if _, known := BooleanState(row.Cells[column]); !known {
				continue
			}
		}
		if slices.Contains(row.Unavailable, f.Key) {
			continue
		}
		if p.Property {
			return f.Key
		}
		return strconv.Itoa(i+1) + f.Key
	}
	return ""
}

func (p Page) guide(width int) string {
	var lines []string
	if p.Instruction != "" {
		return p.Instruction
	}
	if len(p.Rows) == 0 {
		if p.EmptyMessage == "" && len(p.Fields) == 0 && len(p.Actions) > 0 {
			return "Enter a shortcut."
		}
		return ""
	}
	if !p.Property && p.RowDefault != "" && p.exampleKey(Field{}) != "" {
		lines = append(lines, "Enter a row number to "+p.RowDefault+".")
	}
	var boolean, value *Field
	for i := range p.Fields {
		f := &p.Fields[i]
		if p.exampleKey(*f) == "" {
			continue
		}
		if f.Kind == Boolean && boolean == nil {
			boolean = f
		}
		if f.Kind == Value && value == nil {
			value = f
		}
	}
	var examples []string
	if boolean != nil {
		key := p.exampleKey(*boolean)
		hint := "[key] +/- Enable/Disable"
		example := "Example: " + key + "+, " + key + "-"
		if !p.BooleanArgument {
			hint += " | key alone = Edit state"
			example += " or " + key + " to edit"
		}
		lines = append(lines, hint)
		examples = append(examples, example+" "+boolean.Label+".")
	}
	if value != nil {
		key := p.exampleKey(*value)
		example := key + " to edit " + value.Label + "."
		if value.ExampleValue != "" {
			example = key + "=" + value.ExampleValue + " or " + example
		}
		lines = append(lines, "(key) = Set value | key alone = Edit value")
		examples = append(examples, "Example: "+example)
	}
	if len(examples) == 0 {
		for _, f := range p.RowActions {
			if key := p.exampleKey(f); key != "" {
				examples = append(examples, "Example: "+key+" for "+f.Label+".")
				break
			}
		}
	}
	if len(examples) > 0 && len(lines) > 0 {
		lines = append(lines, "")
	}
	return strings.Join(append(lines, examples...), "\n")
}

func (p Page) shortcuts(width int) string {
	var sections []string
	var labels []string
	if len(p.Rows) > 0 {
		if p.BulkBoolean {
			labels = append(labels, p.styled("+:* Enable all", "31"), p.styled("-:* Disable all", "31"))
		}
		for _, f := range p.RowActions {
			if p.exampleKey(f) != "" {
				labels = append(labels, p.fieldText(f, f.heading(), false))
			}
		}
		if len(labels) > 0 && !p.Property {
			sections = append(sections, "Row actions (prefix with row number):\n"+shortcutGrid(labels, width))
			labels = nil
		}
	}
	if p.BulkBoolean && len(p.Rows) > 0 {
		labels = append(labels, p.styled("all+:* Enable all listed", "31"), p.styled("all-:* Disable all listed", "31"))
	}
	for _, f := range p.Actions {
		labels = append(labels, p.fieldText(f, f.heading(), false))
	}
	if p.EscapeLabel != "" {
		labels = append(labels, "Esc: "+p.EscapeLabel)
	}
	if len(labels) > 0 {
		sections = append(sections, "Page actions:\n"+shortcutGrid(labels, width))
	}
	return strings.Join(sections, "\n\n")
}

func shortcutGrid(labels []string, width int) string {
	for cols := min(3, len(labels)); cols > 0; cols-- {
		var rows [][]string
		for start := 0; start < len(labels); start += cols {
			rows = append(rows, labels[start:min(start+cols, len(labels))])
		}
		widths := columnWidths(rows, cols)
		if cols > 1 && tableWidth(widths, columnGap) > width {
			continue
		}
		var b strings.Builder
		for _, row := range rows {
			writeRow(&b, row, widths, columnGap)
		}
		return strings.TrimSuffix(b.String(), "\n")
	}
	return ""
}

func navigationTable(items, descriptions []string, width int) string {
	rows := [][]string{{"#", "Menu"}}
	if len(descriptions) > 0 {
		rows[0] = append(rows[0], "Description")
	}
	for i, item := range items {
		row := []string{strconv.Itoa(i + 1), CellText(item)}
		if len(descriptions) > 0 {
			row = append(row, CellText(descriptions[i]))
		}
		rows = append(rows, row)
	}
	widths := columnWidths(rows, len(rows[0]))
	if tableWidth(widths, columnGap) <= width || len(descriptions) == 0 {
		return ruledTable(rows, widths, columnGap)
	}
	var lines []string
	for _, row := range rows[1:] {
		lines = append(lines, row[0]+"  "+row[1], "   "+row[2])
	}
	return strings.Join(lines, "\n")
}

func (p Page) styled(s, code string) string {
	if !p.Color || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (p Page) fieldText(f Field, s string, selected bool) string {
	switch {
	case selected && f.Sensitive:
		return p.styled(s, "1;31")
	case selected:
		return p.styled(s, "1;36")
	case f.Sensitive:
		return p.styled(s, "31")
	default:
		return s
	}
}

// Help describes the commands accepted by this snapshot without fetching data.
func (p Page) Help() string {
	var b strings.Builder
	fmt.Fprintf(&b, "[ChannelTerm] %s Help\n\n", CellText(p.Title))
	for i, label := range p.Menu {
		fmt.Fprintf(&b, "%2d  %s\n", i+1, CellText(label))
	}
	if len(p.Rows) > 0 {
		if key := p.exampleKey(Field{}); p.RowDefault != "" && key != "" {
			fmt.Fprintf(&b, "%s  Select row %s to %s.\n", key, key, p.RowDefault)
		}
		if p.BulkBoolean {
			for _, f := range p.Fields {
				if key := p.exampleKey(f); f.Bulk && key != "" {
					row := strings.TrimSuffix(key, f.Key)
					fmt.Fprintf(&b, "%s+ / %s-  Enable or disable applicable fields in row %s.\n", row, row, row)
					break
				}
			}
			b.WriteString("all+ / all-  Enable or disable applicable fields for the listed agents.\n")
		}
		for _, f := range p.Fields {
			label := f.Label
			if f.Sensitive {
				label = p.fieldText(f, "* "+label, false)
			}
			key := p.exampleKey(f)
			if key == "" {
				continue
			}
			switch f.Kind {
			case Boolean:
				fmt.Fprintf(&b, "%s+ / %s-  Enable or disable %s.\n", key, key, label)
				if !p.BooleanArgument {
					fmt.Fprintf(&b, "%s  Review a change to %s.\n", key, label)
				}
			case Value:
				fmt.Fprintf(&b, "%s  Edit %s", key, label)
				if f.ExampleValue != "" {
					fmt.Fprintf(&b, " (example: %s=%s)", key, f.ExampleValue)
				}
				b.WriteString(".\n")
			}
		}
		for _, f := range p.RowActions {
			if key := p.exampleKey(f); key != "" {
				fmt.Fprintf(&b, "%s  %s\n", key, f.Label)
			}
		}
	}
	for _, f := range p.Actions {
		fmt.Fprintf(&b, "%s  %s\n", f.Key, f.Label)
	}
	b.WriteString("\nEsc: Back\n\n")
	return b.String()
}
