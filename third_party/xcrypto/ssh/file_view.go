// ChannelTerm: local extension for independently cancellable file channels
// on an authenticated SSH connection.

package ssh

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"sync"
)

const fileChannelLimit = 16

// fileHub joins its one writer when the physical mux terminates. A primary
// terminal may reserve one separate view and wire ID. File callers retain
// their own quota, including wire IDs that still await peer cleanup.
type fileHub struct {
	mu                 sync.Mutex
	owner              *mux
	terminal           *fileView
	views              map[*fileView]bool
	bindings           map[*fileBinding]bool
	jobs               chan fileWrite
	wake, stop, joined chan struct{}
	dead               bool
}
type fileView struct {
	hub         *fileHub
	done        chan struct{}
	packets     chan []byte
	err         error // guarded by hub.mu
	queuedBytes int   // guarded by hub.mu, includes packets awaiting delivery
	slots       map[uint32]*fileBinding
	terminal    *terminalPackets // only for the primary PTY, guarded by hub.mu
}

// A PTY peer can split a single receive window across many one-byte packets.
// Pack their boundaries into one FIFO so a burst consumes neither one Go
// allocation per queued item nor a file view's 128-slot control budget.
type terminalPackets struct {
	buf           bytes.Buffer
	ready         chan struct{}
	data, control int
	controlCount  int
}

// Account ordinary and extended data by payload. A header-only packet costs
// one byte, so even the maximum framing overhead is bounded by the window.
func terminalPacketCost(p []byte) (int, bool) {
	switch p[0] {
	case msgChannelData:
		return max(1, len(p)-9), true
	case msgChannelExtendedData:
		return max(1, len(p)-13), true
	}
	return len(p), false
}

func (q *terminalPackets) fits(p []byte) bool {
	n, data := terminalPacketCost(p)
	if data {
		return n <= channelWindowSize-q.data
	}
	return q.controlCount < 128 && n <= channelWindowSize-q.control
}

func (q *terminalPackets) account(p []byte, sign int) {
	n, data := terminalPacketCost(p)
	if data {
		q.data += sign * n
	} else {
		q.control += sign * n
		q.controlCount += sign
	}
}

func (q *terminalPackets) push(p []byte) {
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(p)))
	q.buf.Write(size[:])
	q.buf.Write(p)
	q.account(p, 1)
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *terminalPackets) pop() []byte {
	n := binary.BigEndian.Uint32(q.buf.Next(4))
	p := bytes.Clone(q.buf.Next(int(n)))
	q.account(p, -1)
	if q.buf.Len() == 0 && q.buf.Cap() > 2*channelMaxPacket {
		q.buf = bytes.Buffer{}
	}
	return p
}

type fileBinding struct {
	view                                           *fileView
	logical, wire, peer                            uint32
	confirmed, peerClosed, closeStarted, closeSent bool
	ambiguous                                      bool // retain the wire ID until disconnect; never address an ambiguous peer ID
}
type fileWrite struct {
	v     *fileView
	p     []byte
	reply chan error
}

func (m *mux) newSessionView(primary bool) (*fileView, error) {
	h := &m.files
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.dead {
		return nil, io.EOF
	}
	if h.owner == nil {
		h.owner = m
		h.views = make(map[*fileView]bool)
		h.bindings = make(map[*fileBinding]bool)
		h.jobs = make(chan fileWrite)
		h.wake = make(chan struct{}, 1)
		h.connectionDoneLocked()
		h.joined = make(chan struct{})
		go h.writeLoop()
	}
	if primary {
		if h.terminal != nil {
			return nil, errors.New("primary SSH terminal view already allocated")
		}
	} else {
		files := len(h.views)
		if h.views[h.terminal] {
			files--
		}
		if files >= fileChannelLimit || h.fileBindingsLocked() >= fileChannelLimit {
			return nil, fileLimitError()
		}
	}
	v := &fileView{hub: h, done: make(chan struct{}), packets: make(chan []byte, 128), slots: make(map[uint32]*fileBinding)}
	h.views[v] = true
	if primary {
		h.terminal = v
		v.terminal = &terminalPackets{ready: make(chan struct{}, 1)}
	}
	return v, nil
}

func (h *fileHub) fileBindingsLocked() int {
	n := len(h.bindings)
	if h.terminal != nil {
		n -= len(h.terminal.slots)
	}
	return n
}

// connectionDoneLocked can be observed before the first file channel is opened.
// Physical shutdown signals it before waking file workers with channel errors.
func (h *fileHub) connectionDoneLocked() <-chan struct{} {
	if h.stop == nil {
		h.stop = make(chan struct{})
		if h.dead {
			close(h.stop)
		}
	}
	return h.stop
}

// FileConnectionDone signals physical connection loss, including a remote
// disconnect, before file clients are woken. It returns nil for a Client that
// does not own the underlying authenticated connection.
func (c *Client) FileConnectionDone() <-chan struct{} {
	parent, ok := c.Conn.(*connection)
	if !ok {
		return nil
	}
	h := &parent.mux.files
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.connectionDoneLocked()
}

func fileLimitError() error {
	return &OpenChannelError{Reason: ResourceShortage, Message: "SSH file channel limit reached or previous channels await peer cleanup"}
}

func (h *fileHub) notify() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}
func (v *fileView) failLocked(err error) {
	if v.err != nil {
		return
	}
	v.err = err
	close(v.done)
	delete(v.hub.views, v)
	if v.terminal != nil {
		v.terminal.buf = bytes.Buffer{}
	}
	// A peer can leave a wire ID pending indefinitely. Drop buffered payloads
	// while retaining only the small binding needed to reply to a late close.
	for len(v.packets) != 0 {
		select {
		case p := <-v.packets:
			v.queuedBytes -= len(p)
		default:
		}
	}
	v.hub.notify()
}
func (v *fileView) Close() error {
	v.hub.mu.Lock()
	defer v.hub.mu.Unlock()
	v.failLocked(io.EOF)
	return nil
}
func (v *fileView) cause() error {
	v.hub.mu.Lock()
	defer v.hub.mu.Unlock()
	return v.err
}
func (v *fileView) readPacket() ([]byte, error) {
	if q := v.terminal; q != nil {
		for {
			v.hub.mu.Lock()
			if v.err != nil {
				err := v.err
				v.hub.mu.Unlock()
				return nil, err
			}
			if q.buf.Len() > 0 {
				p := q.pop()
				v.hub.mu.Unlock()
				return p, nil
			}
			v.hub.mu.Unlock()
			select {
			case <-v.done:
			case <-q.ready:
			}
		}
	}
	select {
	case <-v.done:
		return nil, v.cause()
	default:
	}
	select {
	case <-v.done:
		return nil, v.cause()
	case p := <-v.packets:
		v.hub.mu.Lock()
		v.queuedBytes -= len(p)
		v.hub.mu.Unlock()
		return p, nil
	}
}
func (v *fileView) writePacket(p []byte) error {
	j := fileWrite{v: v, p: append([]byte(nil), p...), reply: make(chan error, 1)}
	select {
	case <-v.done:
		return v.cause()
	case v.hub.jobs <- j:
	}
	select {
	case <-v.done:
		return v.cause()
	case err := <-j.reply:
		return err
	}
}
func (h *fileHub) retire(b *fileBinding) {
	if !h.bindings[b] {
		return
	}
	delete(h.bindings, b)
	if b.view.slots[b.logical] == b {
		delete(b.view.slots, b.logical)
	}
	h.owner.chanList.remove(b.wire)
}
func (h *fileHub) finishClose(b *fileBinding, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err != nil {
		// Delivery of a failed wire write is uncertain. Keep its IDs reserved.
		b.ambiguous = true
		b.view.failLocked(err)
		return
	}
	b.closeSent = true
	if b.peerClosed {
		h.retire(b)
	}
}
func (h *fileHub) nextClose() *fileBinding {
	h.mu.Lock()
	defer h.mu.Unlock()
	for b := range h.bindings {
		if b.confirmed && !b.closeStarted && b.view.err != nil {
			b.closeStarted = true
			return b
		}
	}
	return nil
}
func (h *fileHub) writeLoop() {
	defer close(h.joined)
	for {
		select {
		case <-h.stop:
			return
		default:
		}
		if b := h.nextClose(); b != nil {
			err := h.owner.sendMessage(channelCloseMsg{PeersID: b.peer})
			h.finishClose(b, err)
			continue
		}
		select {
		case <-h.stop:
			return
		case <-h.wake:
		case j := <-h.jobs:
			p, b, err := h.prepare(j)
			if err == nil && p != nil {
				// Stream ciphers may encrypt p in place. Capture the operation first.
				closing := b != nil && p[0] == msgChannelClose
				err = h.owner.conn.writePacket(p)
				if closing {
					h.finishClose(b, err)
				}
				if err != nil {
					h.mu.Lock()
					j.v.failLocked(err)
					h.mu.Unlock()
				}
			}
			j.reply <- err
		}
	}
}

// prepare translates only client-side session channels. Each view's peer ID
// matches its logical local ID, so a late close never names another view's PTY.
func (h *fileHub) prepare(j fileWrite) ([]byte, *fileBinding, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, p := j.v, j.p
	if v.err != nil {
		return nil, nil, v.err
	}
	if len(p) == 0 {
		return nil, nil, errors.New("empty SSH file packet")
	}
	if p[0] == msgChannelOpen {
		var msg channelOpenMsg
		if err := Unmarshal(p, &msg); err != nil {
			return nil, nil, err
		}
		if msg.ChanType != "session" {
			return nil, nil, errors.New("file views only open SSH session channels")
		}
		if v.slots[msg.PeersID] != nil || (v == h.terminal && len(v.slots) != 0) || (v != h.terminal && h.fileBindingsLocked() >= fileChannelLimit) {
			return nil, nil, fileLimitError()
		}
		physical := h.owner.newChannel("session", channelOutbound, nil)
		b := &fileBinding{view: v, logical: msg.PeersID, wire: physical.localId}
		physical.file.Store(b)
		h.bindings[b] = true
		v.slots[b.logical] = b
		msg.PeersID = b.wire
		return Marshal(msg), b, nil
	}
	if len(p) < 5 {
		return nil, nil, errors.New("unexpected SSH file packet")
	}
	switch p[0] {
	case msgChannelData, msgChannelExtendedData, msgChannelEOF, msgChannelRequest, msgChannelWindowAdjust, msgChannelSuccess, msgChannelFailure, msgChannelClose:
	default:
		return nil, nil, errors.New("SSH file view rejected a connection-level operation")
	}
	b := v.slots[binary.BigEndian.Uint32(p[1:])]
	if b == nil || !b.confirmed {
		if p[0] == msgChannelClose {
			return nil, nil, nil
		}
		return nil, nil, io.EOF
	}
	if p[0] == msgChannelClose {
		if b.closeStarted {
			return nil, nil, nil
		}
		b.closeStarted = true
	} else if b.closeStarted || b.peerClosed {
		return nil, nil, io.EOF
	}
	binary.BigEndian.PutUint32(p[1:], b.peer)
	return p, b, nil
}

// filePeerInUseLocked includes cancelled opens until both close halves are
// accounted for. Once the peer closed and the serialized writer started our
// close, subsequent file writes necessarily follow it.
func (h *fileHub) filePeerInUseLocked(id uint32) bool {
	for b := range h.bindings {
		if b.confirmed && b.peer == id && !(b.peerClosed && b.closeStarted && !b.ambiguous) {
			return true
		}
	}
	return false
}

func (h *fileHub) filePeerInUse(id uint32) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.filePeerInUseLocked(id)
}

// Called only by the physical reader, which assigns every ordinary remoteId.
// The list lock covers concurrent local channel allocation and removal.
func (h *fileHub) peerInUseLocked(id uint32) bool {
	if h.filePeerInUseLocked(id) {
		return true
	}
	list := &h.owner.chanList
	list.Lock()
	defer list.Unlock()
	for _, ch := range list.chans {
		if ch != nil && ch.file.Load() == nil && (ch.direction == channelInbound || ch.established.Load()) && ch.remoteId == id {
			return true
		}
	}
	return false
}

func (b *fileBinding) receive(packet []byte) error {
	h, v := b.view.hub, b.view
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.dead || !h.bindings[b] || b.ambiguous {
		return nil
	}
	// Reserve no more than one SSH receive window of queued packet bytes per
	// view. Account even non-data messages before allocating their copy.
	if !b.confirmed && packet[0] != msgChannelOpenConfirm && packet[0] != msgChannelOpenFailure {
		return nil
	}
	if b.peerClosed {
		return nil
	}
	if v.err == nil {
		if v.terminal != nil {
			if !v.terminal.fits(packet) {
				v.failLocked(errors.New("SSH terminal channel input exceeded its receive budget"))
			}
		} else if len(packet) > channelWindowSize-v.queuedBytes || len(v.packets) == cap(v.packets) {
			v.failLocked(errors.New("SSH file channel input exceeded its bounded queue"))
		}
	}
	if v.err != nil {
		switch packet[0] {
		case msgChannelOpenConfirm, msgChannelOpenFailure, msgChannelClose:
		default:
			return nil
		}
	}
	p := append([]byte(nil), packet...)
	binary.BigEndian.PutUint32(p[1:], b.logical)
	switch p[0] {
	case msgChannelOpenConfirm:
		var confirm channelOpenConfirmMsg
		if err := Unmarshal(p, &confirm); err != nil {
			v.failLocked(err)
			return nil
		}
		if b.confirmed {
			v.failLocked(errors.New("duplicate SSH file channel confirmation"))
			return nil
		}
		if h.peerInUseLocked(confirm.MyID) {
			b.ambiguous = true
			v.failLocked(errors.New("SSH peer reused an active channel ID"))
			return nil
		}
		b.confirmed = true
		b.peer = confirm.MyID
		confirm.MyID = b.logical
		p = Marshal(confirm)
		if v.err != nil {
			h.notify()
		}
	case msgChannelOpenFailure:
		var failure channelOpenFailureMsg
		if err := Unmarshal(p, &failure); err != nil {
			v.failLocked(err)
			return nil
		}
		if b.confirmed {
			v.failLocked(errors.New("unexpected rejection on an open SSH file channel"))
			return nil
		}
		h.retire(b)
	case msgChannelClose:
		if len(p) != 5 {
			v.failLocked(errors.New("invalid SSH file close packet"))
			return nil
		}
		b.peerClosed = true
		// The logical mux acknowledges the peer close before reusing its ID.
		// File-view shutdown may instead require the physical writer to ack.
		if b.closeSent {
			h.retire(b)
		}
		if v.err != nil {
			h.notify()
		}
	}
	if v.err == nil {
		if v.terminal != nil {
			v.terminal.push(p)
		} else {
			v.queuedBytes += len(p)
			v.packets <- p // the single physical reader checked capacity under hub.mu
		}
	}
	return nil
}

func (h *fileHub) shutdown() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dead = true
	if h.stop != nil {
		close(h.stop)
	}
	for v := range h.views {
		v.failLocked(io.EOF)
	}
}

func (h *fileHub) join() {
	h.mu.Lock()
	joined := h.joined
	h.mu.Unlock()
	if joined != nil {
		<-joined
		h.mu.Lock()
		clear(h.bindings)
		h.mu.Unlock()
	}
}

// fileConn intentionally exposes no path to close or reauthenticate its parent.
type fileConn struct {
	ConnMetadata
	*mux
	view *fileView
	stop func() bool
}

func (c *fileConn) Close() error {
	c.stop()
	c.view.Close()
	c.mux.Wait()
	return nil
}

// FileClient derives a cancellable client for session channels on this
// authenticated connection. Closing it interrupts its own blocked file I/O.
func (c *Client) FileClient(ctx context.Context) (*Client, error) {
	return c.sessionViewClient(ctx, false)
}

// TerminalClient reserves an independently closable view for one primary
// terminal on this authenticated connection. Its channel has its own capacity
// while files are active or waiting for peer cleanup. The caller owns Close.
func (c *Client) TerminalClient(ctx context.Context) (*Client, error) {
	return c.sessionViewClient(ctx, true)
}

func (c *Client) sessionViewClient(ctx context.Context, primary bool) (*Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	connection, ok := c.Conn.(*connection)
	if !ok {
		return nil, errors.New("SSH client does not own an authenticated connection")
	}
	v, err := connection.mux.newSessionView(primary)
	if err != nil {
		return nil, err
	}
	m := newMux(v)
	fc := &fileConn{ConnMetadata: connection, mux: m, view: v}
	fc.stop = context.AfterFunc(ctx, func() { v.hub.mu.Lock(); defer v.hub.mu.Unlock(); v.failLocked(ctx.Err()) })
	return NewClient(fc, m.incomingChannels, m.incomingRequests), nil
}
