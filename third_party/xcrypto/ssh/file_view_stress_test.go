// ChannelTerm: stress tests for concurrent file views and repeated channel reuse.

package ssh

import (
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

// A packetConn may reuse or encrypt the outbound buffer before returning.
type consumingFilePacketConn struct{ packetConn }

func (c consumingFilePacketConn) writePacket(p []byte) error {
	err := c.packetConn.writePacket(p)
	clear(p)
	return err
}

func TestFileViewParallelBodies(t *testing.T) {
	left, right := memPipe()
	main, server := newMux(consumingFilePacketConn{left}), newMux(right)
	var serverWorkers sync.WaitGroup
	served := make(chan struct{})
	go func() {
		defer close(served)
		for nc := range server.incomingChannels {
			c, _, err := nc.Accept()
			if err != nil {
				return
			}
			serverWorkers.Add(1)
			go func() { defer serverWorkers.Done(); defer c.Close(); io.Copy(c, c) }()
		}
	}()
	defer func() { main.Close(); main.Wait(); server.Wait(); <-served; serverWorkers.Wait() }()
	var workers sync.WaitGroup
	for i := 0; i < 4; i++ {
		m, v := fvMux(t, main)
		workers.Add(1)
		go func(num int) {
			defer workers.Done()
			defer func() { v.Close(); m.Wait() }()
			payload := []byte{byte(num + 1), 0, 77}
			for j := 0; j < 80; j++ {
				c, err := m.openChannel("session", nil)
				if err != nil {
					t.Errorf("view %d open %d: %v", num, j, err)
					return
				}
				if _, err = c.Write(payload); err != nil {
					t.Error(err)
					return
				}
				var got [3]byte
				if _, err = io.ReadFull(c, got[:]); err != nil || string(got[:]) != string(payload) {
					t.Errorf("view %d received %x: %v", num, got, err)
					return
				}
				if err = c.CloseWrite(); err != nil {
					t.Error(err)
					return
				}
				if _, err = c.Read(got[:]); !errors.Is(err, io.EOF) {
					t.Error(err)
					return
				}
			}
		}(i)
	}
	workers.Wait()
	deadline := time.Now().Add(time.Second)
	for {
		main.files.mu.Lock()
		n := len(main.files.bindings)
		main.files.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d unreclaimed wire bindings", n)
		}
		time.Sleep(time.Millisecond)
	}
}
