package command

import (
	"strconv"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/presentation"
)

// Positions are stable menu numbers, independent of the window size.
var terminalEncodings = presentation.Encodings()

func findEncoding(name string) *presentation.Encoding {
	name = strings.TrimSpace(name)
	for i := range terminalEncodings {
		item := &terminalEncodings[i]
		if strings.EqualFold(item.Name, name) {
			return item
		}
		for _, alias := range strings.Fields(item.Aliases) {
			if strings.EqualFold(alias, name) {
				return item
			}
		}
	}
	return nil
}

func encodingChoice(text string) *presentation.Encoding {
	if n, err := strconv.Atoi(text); err == nil && n >= 1 && n <= len(terminalEncodings) {
		return &terminalEncodings[n-1]
	}
	return findEncoding(text)
}
