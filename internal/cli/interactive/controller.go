// Package interactive translates local terminal bytes into remote writes and
// local escape commands.
//
// It has no dependency on a console, Session, or Transport. Callers own the
// actual writes and local presentation so the same byte-level controller can
// serve serial, SSH, and future interactive terminal clients.
package interactive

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
	// ActionTogglePromptTimestamp asks the local interactive client to toggle
	// its presentation-only shell prompt timestamps.
	ActionTogglePromptTimestamp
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
// Data is populated for ActionRemote and contains caller-owned bytes copied by
// Controller. Command is populated for ActionUnknownEscape. ActionQuit,
// ActionHelp, ActionTogglePromptTimestamp, ActionFileTransfer, ActionTakeControl,
// ActionAllowAI, ActionControlResult, ActionEscapePending, and
// ActionCancelEscape do not carry payload data.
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

// Process consumes data in input order and returns the remote and local
// actions it represents.
//
// In normal mode, Ctrl+C is byte 0x03 and is emitted as ActionRemote. In local
// escape mode, Ctrl+C cancels that mode and is still emitted as ActionRemote.
// Esc emits ActionCancelEscape without reaching the remote input. An
// unsupported command after the escape prefix is reported locally and always
// returns the controller to normal input mode.
func (c *Controller) Process(data []byte) []Action {
	var actions []Action
	remoteStart := 0
	flushRemote := func(end int) {
		if end == remoteStart {
			return
		}
		payload := append([]byte(nil), data[remoteStart:end]...)
		actions = append(actions, Action{Kind: ActionRemote, Data: payload})
	}

	for index, value := range data {
		if c.pending {
			flushRemote(index)
			switch value {
			case 'q':
				actions = append(actions, Action{Kind: ActionQuit})
			case '?':
				actions = append(actions, Action{Kind: ActionHelp})
			case 't':
				actions = append(actions, Action{Kind: ActionTogglePromptTimestamp})
			case 'f':
				actions = append(actions, Action{Kind: ActionFileTransfer})
			case 'i':
				actions = append(actions, Action{Kind: ActionTakeControl})
			case 'a':
				actions = append(actions, Action{Kind: ActionAllowAI})
			case 'r':
				actions = append(actions, Action{Kind: ActionControlResult})
			case ']':
				actions = append(actions, Action{Kind: ActionRemote, Data: []byte{c.EscapeByte()}})
			case 0x03:
				actions = append(actions, Action{Kind: ActionRemote, Data: []byte{value}})
			case 0x1B:
				actions = append(actions, Action{Kind: ActionCancelEscape})
			default:
				actions = append(actions, Action{Kind: ActionUnknownEscape, Command: value})
			}
			c.pending = false
			remoteStart = index + 1
			continue
		}
		if value == c.EscapeByte() {
			flushRemote(index)
			c.pending = true
			actions = append(actions, Action{Kind: ActionEscapePending})
			remoteStart = index + 1
		}
	}
	flushRemote(len(data))
	return actions
}
