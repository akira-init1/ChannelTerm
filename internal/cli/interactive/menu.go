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
)

// MenuInput belongs to the single input dispatcher. No bytes typed in
// the editor or confirmation are interpreted as terminal shortcuts.
type MenuInput struct {
	Page      MenuPage
	Name      string
	Overwrite bool
}

// Key returns an action byte or zero for a local edit. The caller owns
// page changes after validation and discards pasted tails on transitions.
func (m *MenuInput) Key(key byte) byte {
	if key == 0x1b || key == DefaultEscapeByte {
		return 0x1b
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
