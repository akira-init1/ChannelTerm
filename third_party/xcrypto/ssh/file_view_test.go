// ChannelTerm: regression tests for file-view cancellation and channel isolation.

package ssh

import (
	"errors"
	"io"
	"testing"
	"time"
)

func fvWait[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(3 * time.Second):
		t.Fatal("fixture operation did not finish")
		var zero T
		return zero
	}
}
func fvMux(t *testing.T, parent *mux) (*mux, *fileView) {
	t.Helper()
	v, err := parent.newFileView()
	if err != nil {
		t.Fatal(err)
	}
	return newMux(v), v
}
func fvEcho(t *testing.T, a, b Channel) {
	t.Helper()
	if _, err := a.Write([]byte{91}); err != nil {
		t.Fatal(err)
	}
	var got [1]byte
	if _, err := io.ReadFull(b, got[:]); err != nil || got[0] != 91 {
		t.Fatalf("sibling echo: %v", err)
	}
}
func TestFileViewPending(t *testing.T) {
	peer, pty, main := channelPair(t)
	server := peer.mux
	defer func() { main.Close(); main.Wait(); server.Wait() }()
	var pending []NewChannel
	for i := 0; i < fileChannelLimit; i++ {
		m, v := fvMux(t, main)
		result := make(chan error, 1)
		go func() { _, err := m.openChannel("session", nil); result <- err }()
		pending = append(pending, fvWait(t, server.incomingChannels))
		v.Close()
		m.Wait()
		if fvWait(t, result) == nil {
			t.Fatal("closed view unexpectedly opened channel")
		}
	}
	if _, err := main.newFileView(); err == nil {
		t.Fatal("unbounded pending wire IDs")
	}
	fvEcho(t, pty, peer)
	for i, nc := range pending {
		if i%2 == 1 {
			if err := nc.Reject(ResourceShortage, "test quota"); err != nil {
				t.Fatal(err)
			}
			continue
		}
		c, _, err := nc.Accept()
		if err != nil {
			t.Fatal(err)
		}
		var b [1]byte
		if _, err = c.Read(b[:]); !errors.Is(err, io.EOF) {
			t.Fatal("late open sent data", err)
		}
	}
	// The sibling exchange orders the peer's preceding close replies.
	fvEcho(t, peer, pty)
	deadline := time.Now().Add(time.Second)
	for {
		main.files.mu.Lock()
		n := len(main.files.bindings)
		main.files.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d remaining IDs", n)
		}
		time.Sleep(time.Millisecond)
	}
	m, v := fvMux(t, main)
	result := make(chan error, 1)
	go func() { _, err := m.openChannel("session", nil); result <- err }()
	fvWait(t, server.incomingChannels).Reject(ResourceShortage, "test quota")
	var oe *OpenChannelError
	if !errors.As(fvWait(t, result), &oe) || oe.Reason != ResourceShortage {
		t.Fatal("lost typed rejection")
	}
	v.Close()
	m.Wait()
	fvEcho(t, pty, peer)
}

type fvGate struct {
	packetConn
	class            byte
	entered, release chan struct{}
}

func (g *fvGate) writePacket(p []byte) error {
	if p[0] == g.class {
		select {
		case g.entered <- struct{}{}:
		default:
		}
		<-g.release
	}
	return g.packetConn.writePacket(p)
}
func TestFileViewCancelBlockedOpenWrite(t *testing.T) {
	l, r := memPipe()
	g := &fvGate{l, msgChannelOpen, make(chan struct{}, 1), make(chan struct{})}
	main, server := newMux(g), newMux(r)
	defer func() { main.Close(); main.Wait(); server.Wait() }()
	m, v := fvMux(t, main)
	done := make(chan error, 1)
	go func() { _, err := m.openChannel("session", nil); done <- err }()
	fvWait(t, g.entered)
	v.Close()
	m.Wait()
	if fvWait(t, done) == nil {
		t.Fatal("blocked open survived cancellation")
	}
	close(g.release)
	if err := fvWait(t, server.incomingChannels).Reject(ResourceShortage, "late"); err != nil {
		t.Fatal(err)
	}
}

func TestFileViewCancelRunningSession(t *testing.T) {
	l, r := memPipe()
	g := &fvGate{r, msgChannelClose, make(chan struct{}, 1), make(chan struct{})}
	main, server := newMux(l), newMux(g)
	defer func() { main.Close(); main.Wait(); server.Wait() }()
	m, v := fvMux(t, main)
	accepted := make(chan error, 1)
	go func() {
		nc := fvWait(t, server.incomingChannels)
		_, reqs, e := nc.Accept()
		if e == nil {
			e = fvWait(t, reqs).Reply(true, nil)
		}
		accepted <- e
	}()
	ch, e := m.openChannel("session", nil)
	if e != nil {
		t.Fatal(e)
	}
	session, e := newSession(ch, ch.incomingRequests)
	if e != nil {
		t.Fatal(e)
	}
	if e = session.Start("fixture"); e != nil {
		t.Fatal(e)
	}
	if e = fvWait(t, accepted); e != nil {
		t.Fatal(e)
	}
	wait := make(chan error, 1)
	go func() { wait <- session.Wait() }()
	v.Close()
	m.Wait()
	fvWait(t, g.entered)
	if fvWait(t, wait) == nil {
		t.Fatal("cancelled command reported success")
	}
	close(g.release)
}

func TestFileViewCancelUndrainedRequests(t *testing.T) {
	left, right := memPipe()
	parent, peer := newMux(left), newMux(right)
	defer func() { parent.Close(); parent.Wait(); peer.Wait() }()
	m, v := fvMux(t, parent)
	accepted := make(chan Channel, 1)
	go func() {
		pending := <-peer.incomingChannels
		ch, _, err := pending.Accept()
		if err != nil {
			t.Error(err)
		}
		accepted <- ch
	}()
	local, err := m.openChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	remote := fvWait(t, accepted)
	for i := 0; i < chanSize+2; i++ {
		if _, err := remote.SendRequest("fixture", false, nil); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(local.incomingRequests) < cap(local.incomingRequests) {
		if time.Now().After(deadline) {
			t.Fatal("fixture did not fill the request queue")
		}
		time.Sleep(time.Millisecond)
	}
	v.Close()
	done := make(chan error, 1)
	go func() { done <- m.Wait() }()
	if fvWait(t, done) == nil {
		t.Fatal("closed logical mux reported success")
	}
}

// Check the bookkeeping limit without filling a live network connection.
func TestFileViewQueueBudget(t *testing.T) {
	left, right := memPipe()
	main, server := newMux(left), newMux(right)
	defer func() { main.Close(); main.Wait(); server.Wait() }()
	v, err := main.newFileView()
	if err != nil {
		t.Fatal(err)
	}
	b := &fileBinding{view: v, confirmed: true}
	h := v.hub
	h.mu.Lock()
	h.bindings[b] = true
	h.mu.Unlock()
	// Exercise byte accounting independently of the 128-slot ceiling.
	packet := make([]byte, channelMaxPacket)
	packet[0] = msgChannelData
	for range channelWindowSize / len(packet) {
		if err := b.receive(packet); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := v.readPacket(); err != nil {
		t.Fatal(err)
	}
	if err := b.receive(packet); err != nil {
		t.Fatal(err)
	}
	if err := b.receive(packet); err != nil {
		t.Fatal(err)
	}
	if v.cause() == nil || v.queuedBytes != 0 || len(v.packets) != 0 {
		t.Fatal("queue was not bounded and drained")
	}
}

func TestFileViewPeerIDOwnership(t *testing.T) {
	peer, pty, parent := channelPair(t)
	defer func() { parent.Close(); parent.Wait(); peer.mux.Wait() }()
	v, err := parent.newFileView()
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	h := v.hub
	h.mu.Lock()
	ptyOwned := h.peerInUseLocked(pty.remoteId)
	b := &fileBinding{view: v, confirmed: true, peer: pty.remoteId + 1}
	h.bindings[b] = true
	fileOwned := h.peerInUseLocked(b.peer)
	b.closeStarted = true
	halfClosed := h.peerInUseLocked(b.peer)
	b.peerClosed = true
	retired := !h.peerInUseLocked(b.peer)
	delete(h.bindings, b)
	h.mu.Unlock()
	if !ptyOwned || !fileOwned || !halfClosed || !retired {
		t.Fatal("incorrect peer channel ID lifetime")
	}
	fvEcho(t, pty, peer)
}
