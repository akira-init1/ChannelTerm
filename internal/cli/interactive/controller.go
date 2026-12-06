// Package interactive translates local terminal bytes into remote writes and
// local escape commands.
//
// It has no dependency on a console, Session, or Transport. Callers own the
// actual writes and local presentation so the same byte-level controller can
// serve serial, SSH, and future interactive terminal clients.
package interactive

import (
	"bytes"
	"strconv"
	"strings"
)

// DefaultEscapeByte is the byte conventionally emitted by Ctrl+].
const DefaultEscapeByte byte = 0x1D

// ActionKind identifies the result of processing local terminal input.
type ActionKind uint8

const (
	// ActionRemote writes Data to the connected Session without changing it.
	ActionRemote ActionKind = iota
	// ActionMenuEcho echoes local line editing without forwarding device input.
	ActionMenuEcho
	// ActionQuit asks the local interactive client to end its Session.
	ActionQuit
	// ActionHelp asks the local interactive client to display escape help.
	ActionHelp
	// ActionRefresh reloads the current root menu context.
	ActionRefresh
	// ActionLocalPage opens the management page named by Command.
	ActionLocalPage
	// ActionFileTransfer asks the local interactive client to open its
	// file-transfer menu. The menu and transfer remain local to that client.
	ActionFileTransfer
	// ActionTakeControl requests confirmation for the captured shared operation.
	ActionTakeControl
	// ActionAllowAI requests explicit removal of the shared AI pause.
	ActionAllowAI
	// ActionControlResult reads the last captured takeover result without retrying it.
	ActionControlResult
	// ActionEscapePending reports that the controller has entered local escape
	// mode and is waiting for submission of a local menu line.
	ActionEscapePending
	// ActionCancelEscape reports that Esc returned the controller from local
	// escape mode to normal remote-input mode without forwarding Esc.
	ActionCancelEscape
	// ActionUnknownEscape reports an invalid local menu selection.
	ActionUnknownEscape
)

// Action describes one ordered effect requested by a Controller.
//
// Data contains copied remote bytes. Command identifies a local page or the
// unsupported key that was consumed by the menu.
type Action struct {
	Kind    ActionKind
	Data    []byte
	Command byte
}

// Controller maintains the escape-prefix state for one interactive input
// stream. Its zero value uses DefaultEscapeByte.
//
// Controller is intentionally not safe for concurrent use because terminal
// input must be processed in read order by one input loop.
type Controller struct {
	escapeByte byte
	pending    bool
	line       []byte
	overflow   bool
	skipLF     bool
}

// NewController creates a Controller whose local escape prefix is escapeByte.
//
// escapeByte is kept as a constructor argument so future CLI configuration can
// change the prefix without changing the state machine. A zero value uses
// DefaultEscapeByte so a Controller can be constructed from an omitted setting.
func NewController(escapeByte byte) *Controller {
	return &Controller{escapeByte: escapeByte}
}

// MenuOpen reports whether the next byte belongs to the local escape menu.
func (c *Controller) MenuOpen() bool { return c.pending }

// EscapeByte returns the configured local escape prefix.
func (c *Controller) EscapeByte() byte {
	if c.escapeByte == 0 {
		return DefaultEscapeByte
	}
	return c.escapeByte
}

// Process translates one input batch. In menu mode help and unknown input
// stay local. Returning to the terminal discards the rest of the same batch
// so appended command text cannot become a device write.
func (c *Controller) Process(data []byte) []Action {
	var actions []Action
	if c.skipLF && len(data) > 0 {
		c.skipLF = false
		if data[0] == 10 {
			data = data[1:]
		}
	}
	for len(data) > 0 {
		if !c.pending {
			i := bytes.IndexByte(data, c.EscapeByte())
			if i < 0 {
				return append(actions, Action{Kind: ActionRemote, Data: bytes.Clone(data)})
			}
			if i > 0 {
				actions = append(actions, Action{Kind: ActionRemote, Data: bytes.Clone(data[:i])})
			}
			c.pending = true
			actions = append(actions, Action{Kind: ActionEscapePending})
			data = data[i+1:]
			continue
		}
		key := data[0]
		data = data[1:]
		switch key {
		case 3, 27:
			if len(c.line) > 0 || c.overflow {
				c.line = nil
				c.overflow = false
				return append(actions, Action{Kind: ActionMenuEcho, Data: []byte("\r\nChannelTerm> ")})
			}
			c.pending = false
			return append(actions, Action{Kind: ActionCancelEscape})
		case 8, 127:
			if len(c.line) > 0 && !c.overflow {
				c.line = c.line[:len(c.line)-1]
				actions = append(actions, Action{Kind: ActionMenuEcho, Data: []byte("\b \b")})
			}
		case 13, 10:
			line := strings.ToLower(string(c.line))
			if c.overflow {
				line = "invalid"
			}
			c.line = nil
			c.overflow = false
			actions = append(actions, Action{Kind: ActionMenuEcho, Data: []byte("\r\n")})
			switch line {
			case "q":
				return append(actions, Action{Kind: ActionQuit})
			case "?":
				return append(actions, Action{Kind: ActionHelp})
			case "]":
				c.pending = false
				c.skipLF = key == 13
				return append(actions, Action{Kind: ActionRemote, Data: []byte{c.EscapeByte()}})
			case "t":
				return append(actions, Action{Kind: ActionTakeControl})
			case "r":
				return append(actions, Action{Kind: ActionRefresh})
			case "3":
				return append(actions, Action{Kind: ActionFileTransfer})
			}
			n, err := strconv.Atoi(line)
			if err == nil && n >= 1 && n <= 6 && strconv.Itoa(n) == line {
				return append(actions, Action{Kind: ActionLocalPage, Command: byte(n)})
			}
			return append(actions, Action{Kind: ActionUnknownEscape})
		default:
			if key >= 32 && key < 127 && len(c.line) < 16 && !c.overflow {
				c.line = append(c.line, key)
				actions = append(actions, Action{Kind: ActionMenuEcho, Data: []byte{key}})
			} else {
				c.overflow = true
			}
		}
	}
	return actions
}
