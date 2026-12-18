package interactive

import "unicode/utf8"

// MenuPage selects the local page interpreting keystrokes.
type MenuPage uint8

const (
	// MenuHome accepts single-key shortcuts.
	MenuHome MenuPage = iota
	// MenuName edits one UTF-8 alias.
	MenuName
	// MenuSaveName edits a draft alias without changing the live label.
	MenuSaveName
	// MenuSave waits for a separate confirmation.
	MenuSave
	// MenuFiles selects a transfer direction before entering a path.
	MenuFiles
	// MenuHelp lists less common shortcuts.
	MenuHelp
	// MenuEncoding selects a local text encoding by number or name.
	MenuEncoding
	// MenuBaud selects a numbered serial baud rate.
	MenuBaud
	// MenuCustomBaud accepts a literal rate, including b=RATE.
	MenuCustomBaud
	// MenuConfirmBaud requires an explicit yes for a shared port.
	MenuConfirmBaud
	// MenuConfirmDetach reviews interruption of a busy Session on last detach.
	MenuConfirmDetach
	// MenuConfirmClose waits for explicit approval to close a shared Session.
	MenuConfirmClose
	// MenuSessions accepts navigation and session manager actions.
	MenuSessions
)

// MenuInput belongs to the single input dispatcher. No bytes typed in
// the editor or confirmation are interpreted as terminal shortcuts.
type MenuInput struct {
	Page          MenuPage
	Name          string
	Overwrite     bool
	EncodingPage  int
	Choice        string
	PendingBaud   int
	escape        string
	pasting       bool
	pasteLineDone bool
	nameTooLong   bool
}

// PendingEscape reports a possible standalone Esc awaiting a VT suffix.
func (m *MenuInput) PendingEscape() bool { return m.escape == "\x1b" }

// Pasting reports whether a bracketed paste is in progress.
func (m *MenuInput) Pasting() bool { return m.pasting }

// Consume CSI and SS3 sequences on every page, including across reads.
// Only the encoding picker binds arrows. Retain a bounded prefix for paste
// markers and swallow longer sequences through their final byte.
func (m *MenuInput) escapeKey(key byte) byte {
	if key == 0x1b {
		m.escape = "\x1b"
		return 0
	}
	if m.PendingEscape() {
		if key == '[' || key == 'O' {
			m.escape += string(key)
			return 0
		}
		m.escape = ""
		if m.pasting && key != DefaultEscapeByte {
			return 0
		}
		m.pasting = false
		return 0x1b
	}
	if key >= 0x20 && key < 0x40 {
		if len(m.escape) < 8 {
			m.escape += string(key)
		}
		return 0
	}
	prefix := m.escape
	m.escape = ""
	if prefix == "\x1b[200" && key == '~' {
		m.pasting = true
		m.pasteLineDone = false
	} else if prefix == "\x1b[201" && key == '~' {
		m.pasting = false
	} else if !m.pasting && m.Page == MenuSessions && (prefix == "\x1b[" || prefix == "\x1bO") && (key == 'A' || key == 'B') {
		return key
	} else if !m.pasting && m.Page == MenuEncoding {
		switch key {
		case 'C':
			m.EncodingPage = min(2, m.EncodingPage+1)
		case 'D':
			m.EncodingPage = max(0, m.EncodingPage-1)
		}
	}
	return 0
}

func (m *MenuInput) encodingKey(key byte) byte {
	switch key {
	case 3:
		return 0x1b
	case '\r', '\n':
		return 'e'
	case 8, 127:
		if m.Choice != "" {
			m.Choice = m.Choice[:len(m.Choice)-1]
		}
	case '=':
		if m.Choice != "" {
			return '!'
		}
	default:
		if key < 32 || key > 126 || len(m.Choice) >= 32 {
			return '!'
		}
		m.Choice += string(key)
	}
	return 0
}

// Key returns an action byte or zero for a local edit. The caller owns
// page changes after validation and discards pasted tails on transitions.
func (m *MenuInput) Key(key byte) byte {
	if key == 0x1b || m.escape != "" {
		return m.escapeKey(key)
	}
	if m.pasting {
		// Only the first line may fill an editor. Pasted control keys and
		// confirmation letters must never act as menu shortcuts.
		if key < 32 || key == 127 {
			m.pasteLineDone = true
		}
		if m.pasteLineDone {
			return 0
		}
		switch m.Page {
		case MenuName, MenuSaveName, MenuCustomBaud, MenuEncoding:
		default:
			return 0
		}
	}
	if key == DefaultEscapeByte {
		return 0x1b
	}
	if m.Page == MenuSessions {
		switch key {
		case 'q', 3, 'k', 'r', 'x', 'y', 'n', '\r', '\n':
			return key
		}
		return 0
	}
	if m.Page == MenuEncoding {
		return m.encodingKey(key)
	}
	if m.Page == MenuBaud || m.Page == MenuCustomBaud {
		switch key {
		case 3:
			return 0x1b
		case '\r', '\n':
			return 'b'
		case 8, 127:
			if m.Choice != "" {
				m.Choice = m.Choice[:len(m.Choice)-1]
			}
		case 'c', 'C', '=':
			if m.Page != MenuBaud || m.Choice != "" {
				m.Choice = ""
				return '!'
			}
			m.Page = MenuCustomBaud
		default:
			if key < '0' || key > '9' || len(m.Choice) >= 10 {
				m.Choice = ""
				return '!'
			}
			m.Choice += string(key)
		}
		return 0
	}
	if m.Page == MenuConfirmDetach {
		switch key {
		case 'q', 'Q':
			return 'Q'
		case 'k', 'K':
			return 'K'
		case 3:
			return 0x1b
		}
		return 0
	}
	if m.Page == MenuConfirmClose {
		if key == 'y' || key == 'Y' {
			return 'X'
		}
		return 0x1b
	}
	if m.Page == MenuConfirmBaud {
		switch key {
		case 'Y', 'y':
			return 'b'
		case 3, 'n', 'N':
			return 0x1b
		default:
			return '!'
		}
	}
	if m.Page == MenuName || m.Page == MenuSaveName {
		if m.nameTooLong && key != 8 && key != 127 && key != 3 {
			return 'L'
		}
		switch key {
		case 3:
			return 0x1b
		case '\r', '\n':
			return 'n'
		case 8, 127:
			m.nameTooLong = false
			_, size := utf8.DecodeLastRuneInString(m.Name)
			m.Name = m.Name[:len(m.Name)-size]
		case '=':
			if m.Name != "" {
				return '!'
			}
		default:
			if key < 32 {
				return '!'
			}
			if len(m.Name) >= 128 {
				for !utf8.ValidString(m.Name) {
					m.Name = m.Name[:len(m.Name)-1]
				}
				m.nameTooLong = true
				return 'L'
			}
			m.Name += string([]byte{key})
		}
		return 0
	}
	if m.Page == MenuSave {
		switch key {
		case 'Y', 'y':
			return 's'
		case '\r', '\n':
			if !m.Overwrite {
				return 's'
			}
			return '!'
		case 3, 'n', 'N':
			return 0x1b
		default:
			return '!'
		}
	}
	if m.Page == MenuFiles {
		switch key {
		case 's', 'S', 'r', 'R':
			return 'f'
		case 3:
			return 0x1b
		default:
			return '!'
		}
	}
	if m.Page == MenuHelp {
		return 0x1b
	}
	switch key {
	case 'b':
		m.Page = MenuBaud
		return 0
	case 'e':
		m.Page = MenuEncoding
		return 0
	case 'n':
		m.Page = MenuName
		m.Name = ""
		return 0
	case '?':
		m.Page = MenuHelp
		return 0
	case 'q', 'k', 'x', 'f', 's', 't', ']', 3:
		return key
	case '\r', '\n':
		return 0
	default:
		return '!'
	}
}
