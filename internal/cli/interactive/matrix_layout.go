package interactive

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

func (r *InlineReview) focused(id, key string) bool {
	return key != "" && (r.Field == key || r.Cells[id][key])
}

type tableMode int

const (
	standardTable tableMode = iota
	compactTable
	abbreviatedTable
)

// horizontalTable measures escaped cells once. Standard preserves the original
// marker slots. Denser headings share space with the markers on the value lines.
func (p Page) horizontalTable(rows [][]string, width int, marked bool, review *InlineReview) (string, bool) {
	values := columnWidths(rows[1:], len(rows[0]))
	last := standardTable
	if marked {
		last = abbreviatedTable
	}
	for mode := standardTable; mode <= last; mode++ {
		gap := columnGap
		if mode != standardTable {
			gap = 1
		}
		header := []string{marker(marked, false) + "#"}
		widths := []int{max(1, values[0]) + len(marker(marked, false))}
		var legend []string
		minima := []int{widths[0]}
		for j, f := range p.Fields {
			if !marked {
				f.Sensitive = false
			}
			h := f.heading()
			slot := marker(marked && (f.Kind == Boolean || f.Kind == Value), false)
			if mode == standardTable {
				h = slot + h
			} else if key := f.binding(); key != "" {
				if f.Sensitive {
					key += "*"
				}
				h = key + f.Label
				if mode == abbreviatedTable {
					h = key
					legend = append(legend, p.fieldText(f, key+" "+f.Label, false))
				}
			}
			header = append(header, p.fieldText(f, h, false))
			n := max(cellWidth(h), len(slot)+values[j+1])
			widths = append(widths, n)
			minimum := n
			if mode != standardTable && f.Shorten {
				minimum = max(cellWidth(h), min(n, len(slot)+4))
			} else if mode == abbreviatedTable && f.Kind != Boolean {
				// Keep full identifiers and scopes on aligned continuation lines.
				minimum = max(cellWidth(h), min(n, len(slot)+8))
			}
			minima = append(minima, minimum)
		}
		if tableWidth(minima, gap) > width {
			continue
		}
		// Share spare columns between long values so one path cannot squeeze
		// the neighboring revision or endpoint down to its minimum.
		for spare := width - tableWidth(minima, gap); spare > 0; {
			pending := 0
			for j := range widths {
				if minima[j] < widths[j] {
					pending++
				}
			}
			if pending == 0 {
				break
			}
			share := max(1, spare/pending)
			for j := range widths {
				n := min(share, widths[j]-minima[j], spare)
				minima[j] += n
				spare -= n
			}
		}
		widths = minima
		var table strings.Builder
		table.WriteString(ruledTable([][]string{header}, widths, gap))
		table.WriteByte('\n')
		for i, row := range rows[1:] {
			p.writeObjectRow(&table, i, row, widths, gap, width, marked, review)
		}
		body := strings.TrimSuffix(table.String(), "\n")
		if len(p.Rows) == 0 {
			body += "\nNo entries."
		}
		if len(legend) > 0 {
			body += "\n\nFields:\n" + shortcutGrid(legend, width)
		}
		return body, true
	}
	return "", false
}

func (p Page) writeObjectRow(table *strings.Builder, i int, row []string, widths []int, gap, width int, marked bool, review *InlineReview) {
	id := p.Rows[i].ID
	selected := review != nil && review.Rows[id]
	number := marker(marked, selected) + row[0]
	if selected {
		number = p.styled(number, "36")
	}
	lines := [][]string{make([]string, len(row))}
	lines[0][0] = number
	var continuations []string
	for j, f := range p.Fields {
		focus := selected && review.focused(id, f.Key)
		slot := marker(marked && (f.Kind == Boolean || f.Kind == Value), focus)
		room := widths[j+1] - len(slot)
		value := row[j+1]
		if cellWidth(value) > room {
			if f.Shorten {
				value = ansi.Truncate(value, room, "…")
			} else if f.Kind == ReadOnly {
				// Keep addresses and IDs together on a full-width, labelled
				// continuation immediately below their own numbered row.
				continuations = append(continuations, ansi.Wrap("  "+f.Label+": "+value, width, "/\\\\"))
				value = "…"
			} else {
				value = ansi.Wrap(value, room, "/\\\\")
			}
		}
		for k, part := range strings.Split(value, "\n") {
			if k == len(lines) {
				lines = append(lines, make([]string, len(row)))
			}
			if k == 0 {
				part = slot + part
			} else {
				part = strings.Repeat(" ", len(slot)) + part
			}
			if focus {
				part = p.fieldText(f, part, true)
			} else if selected {
				part = p.styled(part, "36")
			}
			lines[k][j+1] = part
		}
	}
	for _, line := range lines {
		writeRow(table, line, widths, gap)
	}
	for _, line := range continuations {
		table.WriteString(line)
		table.WriteByte('\n')
	}

}
