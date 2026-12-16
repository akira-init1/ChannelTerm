package interactive

import "unicode/utf8"

// MenuPage selects the local page interpreting keystrokes.
type MenuPage uint8

const (
	// MenuHome accepts single-key shortcuts.
	MenuHome MenuPage = iota
	// MenuName edits one UTF-8 alias.
	MenuName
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
)

// MenuInput belongs to the single input dispatcher. No bytes typed in
// the editor or confirmation are interpreted as terminal shortcuts.
type MenuInput struct {
	Page         MenuPage
	Name         string
	Overwrite    bool
	EncodingPage int
	Choice       string
	PendingBaud  int
	arrow        string
}

// PendingArrow distinguishes an isolated Esc from a split VT arrow sequence.
func (m *MenuInput) PendingArrow() bool { return m.arrow != "" }

func (m *MenuInput) encodingKey(key byte) byte {
	if key == DefaultEscapeByte || key == 3 {
		return 0x1b
	}
	if m.arrow != "" {
		if m.arrow == "\x1b" && (key == '[' || key == 'O') {
			m.arrow += string(key)
			return 0
		}
		prefix := m.arrow
		m.arrow = ""
		if prefix == "\x1b" {
			return 0x1b
		}
		switch key {
		case 'C':
			m.EncodingPage = min(2, m.EncodingPage+1)
		case 'D':
			m.EncodingPage = max(0, m.EncodingPage-1)
		default:
			return '!'
		}
		return 0
	}
	switch key {
	case 0x1b:
		m.arrow = "\x1b"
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
	if m.Page == MenuEncoding {
		return m.encodingKey(key)
	}
	if key == 0x1b || key == DefaultEscapeByte {
		return 0x1b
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
	if m.Page == MenuConfirmBaud {
		switch key {
		case 'Y', 'y':
			return 'b'
		case '\r', '\n', 3, 'n', 'N':
			return 0x1b
		default:
			return '!'
		}
	}
	if m.Page == MenuName {
		switch key {
		case 3:
			return 0x1b
		case '\r', '\n':
			return 'n'
		case 8, 127:
			_, size := utf8.DecodeLastRuneInString(m.Name)
			m.Name = m.Name[:len(m.Name)-size]
		case '=':
			if m.Name != "" {
				return '!'
			}
		default:
			if key < 32 || len(m.Name) >= 128 {
				return '!'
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
			return 0x1b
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
	case 'q', 'f', 's', 't', ']', 3:
		return key
	case '\r', '\n':
		return 0
	default:
		return '!'
	}
}
