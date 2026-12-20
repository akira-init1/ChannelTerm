package command

import (
	"fmt"
	"strings"

	"github.com/muesli/termenv"
)

var encodingPages = [...]struct {
	title       string
	first, last int
}{
	{"Common", 1, 12},
	{"ISO", 13, 25},
	{"Windows", 26, 37},
}

func encodingPage(name string) int {
	for page, group := range encodingPages {
		for _, item := range terminalEncodings[group.first-1 : group.last] {
			if item.Name == name {
				return page
			}
		}
	}
	return 0
}

// Keep the same three pages and numbers on resize. Drop whitespace first,
// then descriptions. Short windows use two columns before falling back to
// the one-line prompt used over a remote full-screen application.
func (v menuView) encodingList(cols, rows int) (string, bool) {
	page := v.input.EncodingPage
	group := encodingPages[page]
	hot := func(s string) string { return v.paint("96", s) }
	dim := func(s string) string { return v.paint("2", s) }
	rule := dim(" " + strings.Repeat("─", max(0, min(54, cols-1))))
	current := v.paint("92", v.info.encoding)
	counter := fmt.Sprintf("%d/3", page+1)
	prompt := hot(" Encoding> ") + v.paint("93", v.input.Choice)
	header := hot(" ChannelTerm   ") + v.paint("94", overviewValue(v.info.reference)) + hot("   /   Encoding")
	prev, next := " [←] Prev", " [→] Next"
	if page == 0 {
		prev = "         "
	}
	if page == 2 {
		next = "         "
	}
	footer := hot(prev+"   "+next) + "    " + counter + hot("    [Esc] ") + "Back"
	if cols < 44 {
		footer = hot(" ←/→  ") + counter + hot("    [Esc] ") + "Back"
	}
	if v.notice != "" {
		footer = v.paint("93", " "+v.notice)
	}
	entry := func(number int, details bool) string {
		item := terminalEncodings[number-1]
		numberText := hot(fmt.Sprintf(" %-5s", fmt.Sprintf("[%d]", number)))
		label := fmt.Sprintf("%-15s", item.Name)
		if item.Name == v.info.encoding {
			label = v.paint("92", label+"●")
		} else {
			label += " "
		}
		if details {
			label += dim("    " + item.Description)
		}
		return numberText + label
	}
	lines := []string{header, rule, " Current    " + current, "", hot(" " + group.title)}
	for n := group.first; n <= group.last; n++ {
		if n == 34 {
			lines = append(lines, "", hot(" Other"))
		}
		lines = append(lines, entry(n, cols >= 49))
	}
	lines = append(lines, "", rule, footer, "", prompt)
	if rows < len(lines) {
		tight := make([]string, 0, len(lines))
		for _, line := range lines {
			if line != "" && line != rule {
				tight = append(tight, line)
			}
		}
		lines = tight
	}
	if rows < len(lines) && cols >= 44 {
		title := group.title
		if page == 2 {
			title += " / Other"
		}
		lines = []string{hot(" "+title) + "    Current  " + current}
		count := (group.last - group.first + 2) / 2
		for n := group.first; n < group.first+count; n++ {
			line := entry(n, false)
			if n+count <= group.last {
				line += entry(n+count, false)
			}
			lines = append(lines, line)
		}
		lines = append(lines, footer, prompt)
	}
	if rows >= len(lines) {
		for _, line := range lines {
			if termenv.String(menuColors.ReplaceAllString(line, "")).Width() > cols {
				return clippedMenuLine(prompt+"  "+counter+"  Esc Back", cols), false
			}
		}
		return strings.Join(lines, "\r\n"), true
	}
	return clippedMenuLine(prompt+"  "+counter+"  Esc Back", cols), false
}
