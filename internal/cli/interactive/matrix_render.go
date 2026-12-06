package interactive

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/muesli/termenv"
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
		sections = append(sections, numberedMenu(p.Menu, width))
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

func cellWidth(s string) int { return termenv.String(s).Width() }

func columnWidths(rows [][]string, columns int) []int {
	widths := make([]int, columns)
	for _, row := range rows {
		for i, s := range row {
			widths[i] = max(widths[i], cellWidth(s))
		}
	}
	return widths
}

func fits(widths []int, width int) bool {
	total := columnGap * (len(widths) - 1)
	for _, w := range widths {
		total += w
	}
	return total <= width
}

// writeRow pads only between cells, using display columns rather than UTF-8 bytes.
func writeRow(b *strings.Builder, row []string, widths []int) {
	for i, s := range row {
		b.WriteString(s)
		if i+1 < len(row) {
			b.WriteString(strings.Repeat(" ", columnGap+widths[i]-cellWidth(s)))
		}
	}
	b.WriteByte('\n')
}

func ruledTable(rows [][]string, widths []int) string {
	var b strings.Builder
	writeRow(&b, rows[0], widths)
	rule := make([]string, len(widths))
	for i, w := range widths {
		rule[i] = strings.Repeat("-", w)
	}
	writeRow(&b, rule, widths)
	for _, row := range rows[1:] {
		writeRow(&b, row, widths)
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
		headings = append(headings, f.heading())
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
	widths := columnWidths(rows, len(headings))
	// Reserve a row marker in column zero and a field marker at editable
	// values. Use the original cells below for the narrow vertical layout.
	if marked {
		widths[0] += 2
		for j, f := range p.Fields {
			if f.Kind == Boolean || f.Kind == Value {
				widths[j+1] += 2
			}
		}
	}
	if !p.Property && fits(widths, width) {
		for i, row := range rows {
			selected := review != nil && i > 0 && review.Rows[p.Rows[i-1].ID]
			row[0] = marker(marked, selected) + row[0]
			for j, f := range p.Fields {
				row[j+1] = marker(marked && (f.Kind == Boolean || f.Kind == Value), selected && review.Field != "" && review.Field == f.Key) + row[j+1]
			}
		}
		table := ruledTable(rows, widths)
		if len(p.Rows) == 0 {
			table += "\nNo entries."
		}
		return table
	}
	if len(p.Rows) == 0 {
		return "No entries."
	}
	var records []string
	for i, row := range rows[1:] {
		selected := review != nil && review.Rows[p.Rows[i].ID]
		fields := [][]string{{marker(marked && p.Property, false) + "Field", "Value"}}
		for j, s := range row[1:] {
			focus := selected && review.Field != "" && p.Fields[j].Key == review.Field
			label := marker(marked && p.Property, focus) + headings[j+1]
			value := marker(marked && !p.Property && (p.Fields[j].Kind == Boolean || p.Fields[j].Kind == Value), focus) + s
			fields = append(fields, []string{label, value})
		}
		widths := columnWidths(fields, 2)
		var record string
		if fits(widths, width) {
			record = ruledTable(fields, widths)
		} else {
			// Long paths or a narrow console: keep the complete value, and
			// let the terminal wrap it without pushing other fields off screen.
			var b strings.Builder
			for _, field := range fields[1:] {
				fmt.Fprintf(&b, "%s\n  %s\n", field[0], field[1])
			}
			record = strings.TrimSuffix(b.String(), "\n")
		}
		if !p.Property {
			record = marker(marked, selected) + "# " + row[0] + "\n" + record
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
	if !p.Property && p.RowDefault != "" {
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
		for _, f := range p.RowActions {
			if p.exampleKey(f) != "" {
				labels = append(labels, f.heading())
			}
		}
		if len(labels) > 0 && !p.Property {
			sections = append(sections, "Row actions (prefix with row number):\n"+shortcutGrid(labels, width))
			labels = nil
		}
	}
	for _, f := range p.Actions {
		labels = append(labels, f.heading())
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
		if cols > 1 && !fits(widths, width) {
			continue
		}
		var b strings.Builder
		for _, row := range rows {
			writeRow(&b, row, widths)
		}
		return strings.TrimSuffix(b.String(), "\n")
	}
	return ""
}

func numberedMenu(items []string, width int) string {
	labels := make([]string, len(items))
	for i, name := range items {
		labels[i] = fmt.Sprintf("%2d. %s", i+1, name)
	}
	half := (len(labels) + 1) / 2
	rows := make([][]string, half)
	for i := 0; i < half; i++ {
		rows[i] = []string{labels[i]}
		if i+half < len(labels) {
			rows[i] = append(rows[i], labels[i+half])
		}
	}
	widths := columnWidths(rows, 2)
	if !fits(widths, width) {
		return strings.Join(labels, "\n")
	}
	var b strings.Builder
	for _, row := range rows {
		writeRow(&b, row, widths)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// Help describes the commands accepted by this snapshot without fetching data.
func (p Page) Help() string {
	var b strings.Builder
	fmt.Fprintf(&b, "[ChannelTerm] %s Help\n\n", CellText(p.Title))
	for i, label := range p.Menu {
		fmt.Fprintf(&b, "%2d  %s\n", i+1, CellText(label))
	}
	if len(p.Rows) > 0 {
		if p.RowDefault != "" {
			fmt.Fprintf(&b, "1  Select row 1 to %s.\n", p.RowDefault)
		}
		for _, f := range p.Fields {
			key := p.exampleKey(f)
			if key == "" {
				continue
			}
			switch f.Kind {
			case Boolean:
				fmt.Fprintf(&b, "%s+ / %s-  Enable or disable %s.\n", key, key, f.Label)
				if !p.BooleanArgument {
					fmt.Fprintf(&b, "%s  Review a change to %s.\n", key, f.Label)
				}
			case Value:
				fmt.Fprintf(&b, "%s  Edit %s", key, f.Label)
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
