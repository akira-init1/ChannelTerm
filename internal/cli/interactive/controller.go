// Package interactive translates local terminal bytes into remote writes and
// local escape commands.
//
// It has no dependency on a console, Session, or Transport. Callers own the
// actual writes and local presentation so the same byte-level controller can
// serve serial, SSH, and future interactive terminal clients.
package interactive

import "bytes"

// DefaultEscapeByte is the byte conventionally emitted by Ctrl+].
const DefaultEscapeByte byte = 0x1D

// ActionKind identifies the result of processing local terminal input.
type ActionKind uint8

const (
	// ActionRemote writes Data to the connected Session without changing it.
	ActionRemote ActionKind = iota
	// ActionQuit asks the local interactive client to end its Session.
	ActionQuit
	// ActionHelp asks the local interactive client to display escape help.
	ActionHelp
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
	// mode and is waiting for its command byte.
	ActionEscapePending
	// ActionCancelEscape reports that Esc returned the controller from local
	// escape mode to normal remote-input mode without forwarding Esc.
	ActionCancelEscape
	// ActionUnknownEscape reports an unsupported byte following the escape byte.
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
		switch key {
		case 'q':
			return append(actions, Action{Kind: ActionQuit})
		case '?':
			return append(actions, Action{Kind: ActionHelp})
		case 'f':
			c.pending = false
			return append(actions, Action{Kind: ActionFileTransfer})
		case 'p', 'g', 'v', 'c', 'u', 'l', 's', 'i':
			return append(actions, Action{Kind: ActionLocalPage, Command: key})
		case ']':
			c.pending = false
			return append(actions, Action{Kind: ActionRemote, Data: []byte{c.EscapeByte()}})
		case 0x03, 0x1b:
			c.pending = false
			return append(actions, Action{Kind: ActionCancelEscape})
		default:
			return append(actions, Action{Kind: ActionUnknownEscape, Command: key})
		}
	}
	return actions
}
