package presentation

import (
	"slices"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// Visibility tracks hidden raw byte ranges for one attachment. Feed retained
// events before rendering the corresponding bytes, then apply live updates.
// The caller serializes access. The zero value leaves all bytes visible.
type Visibility struct {
	// legacyActive covers old Hosts that do not include cursor metadata with
	// their lease events. Current Hosts use precise raw-output ranges instead.
	legacyActive bool
	openStart    *session.OutputCursor
	ranges       []hiddenRange

	// Agent commands use the same cursor-based suppression mechanism for their
	// echoed bootstrap only. Command output begins at a structured cursor and
	// remains ordinary raw terminal output.
	commandOpenStart *session.OutputCursor
	commandID        string
	commandActive    bool
}

type hiddenRange struct {
	start, end session.OutputCursor
}

// CommandActive reports whether a structured command is providing its own
// display text, so an observer can avoid a duplicate write preview.
func (p *Visibility) CommandActive() bool { return p.commandActive }

// Observe updates local visibility without changing Session bytes or cursors.
func (p *Visibility) Observe(event session.Event) {
	commandID, _ := event.Metadata["command_id"].(string)
	switch event.Type {
	case session.EventLeaseAcquired:
		if event.Metadata["type"] == "file-transfer" || event.Metadata["type"] == "debug" {
			if cursor, ok := eventCursor(event.Metadata["output_cursor"]); ok {
				p.openStart = &cursor
				p.legacyActive = false
			} else {
				p.legacyActive = true
			}
		}
	case session.EventLeaseReleased:
		if event.Metadata["type"] == "file-transfer" || event.Metadata["type"] == "debug" {
			if p.openStart != nil {
				if cursor, ok := eventCursor(event.Metadata["output_cursor"]); ok && cursor >= *p.openStart {
					outputRange := hiddenRange{start: *p.openStart, end: cursor}
					p.addHiddenRange(outputRange)
				}
				p.openStart = nil
			}
			p.legacyActive = false
		}
		if event.Metadata["type"] == "terminal" {
			p.closeTerminalCommandRange(event.Metadata)
			p.commandActive = false
			p.commandID = ""
		}
	case session.EventTerminalCommandStarted:
		if cursor, ok := eventCursor(event.Metadata["output_cursor"]); ok {
			p.commandOpenStart = &cursor
		}
		p.commandID = commandID
		p.commandActive = true
	case session.EventTerminalCommandOutputStarted:
		if p.commandID == "" || p.commandID == commandID {
			p.closeTerminalCommandRange(event.Metadata)
		}
	case session.EventTerminalCommandCompleted, session.EventTerminalCommandFailed:
		p.addTerminalCommandHiddenRange(event.Metadata)

	case session.EventFileTransferStarted, session.EventFileTransferProgress:
		if p.openStart == nil {
			p.legacyActive = true
		}
	case session.EventFileTransferCompleted, session.EventFileTransferCancelled, session.EventFileTransferFailed:
		if p.openStart == nil {
			p.legacyActive = false
		}
	}
}

func (p *Visibility) addTerminalCommandHiddenRange(metadata map[string]any) {
	start, startOK := eventCursor(metadata["hidden_start"])
	end, endOK := eventCursor(metadata["hidden_end"])
	if !startOK || !endOK || end < start {
		return
	}
	outputRange := hiddenRange{start: start, end: end}
	p.addHiddenRange(outputRange)
}

// addHiddenRange keeps suppression intervals ordered and merged. Retained event
// snapshots are replayed before every raw read, so checking only the last range
// would accumulate the same earlier intervals indefinitely.
func (p *Visibility) addHiddenRange(hidden hiddenRange) {
	if hidden.end <= hidden.start {
		return
	}
	first := 0
	for first < len(p.ranges) && p.ranges[first].end < hidden.start {
		first++
	}
	last := first
	for last < len(p.ranges) && p.ranges[last].start <= hidden.end {
		hidden.start = min(hidden.start, p.ranges[last].start)
		hidden.end = max(hidden.end, p.ranges[last].end)
		last++
	}
	p.ranges = slices.Replace(p.ranges, first, last, hidden)
}

func (p *Visibility) closeTerminalCommandRange(metadata map[string]any) {
	if p.commandOpenStart == nil {
		return
	}
	cursor, ok := eventCursor(metadata["output_cursor"])
	if ok && cursor >= *p.commandOpenStart {
		outputRange := hiddenRange{start: *p.commandOpenStart, end: cursor}
		p.addHiddenRange(outputRange)
	}
	p.commandOpenStart = nil
}

func eventCursor(value any) (session.OutputCursor, bool) {
	switch cursor := value.(type) {
	case uint64:
		return session.OutputCursor(cursor), true
	case int64:
		if cursor >= 0 {
			return session.OutputCursor(cursor), true
		}
	case float64:
		if cursor >= 0 && cursor == float64(uint64(cursor)) {
			return session.OutputCursor(cursor), true
		}
	}
	return 0, false
}

// VisibleParts returns ordered slices of data outside hidden half-open
// intervals. The caller must advance by the full raw length, even if none
// of it was visible. Returned slices alias the input.
func (p *Visibility) VisibleParts(start session.OutputCursor, data []byte) [][]byte {
	if p.legacyActive || len(data) == 0 {
		return nil
	}
	end := start + session.OutputCursor(len(data))
	if p.openStart != nil {
		end = min(end, *p.openStart)
	}
	if p.commandOpenStart != nil {
		end = min(end, *p.commandOpenStart)
	}
	var parts [][]byte
	pos := start
	for _, hidden := range p.ranges {
		if pos >= end || hidden.start >= end {
			break
		}
		if hidden.end <= pos {
			continue
		}
		if pos < hidden.start {
			parts = append(parts, data[pos-start:hidden.start-start])
		}
		pos = hidden.end
	}
	if pos < end {
		parts = append(parts, data[pos-start:end-start])
	}
	return parts
}
