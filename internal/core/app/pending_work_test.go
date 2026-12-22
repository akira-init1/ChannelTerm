package app

import (
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"testing"
)

func TestPendingWorkAfterSessionRemoval(t *testing.T) {
	a, err := New(Dependencies{Manager: session.NewManager()})
	if err != nil {
		t.Fatal(err)
	}
	a.leases.fileTransfers["a"] = &fileTransferControl{}
	if !a.HasPendingWork() {
		t.Fatal("transfer missed")
	}
	delete(a.leases.fileTransfers, "a")
	done := make(chan struct{})
	a.debug.runs = map[string]*debugRun{"d": {finished: done}}
	if !a.HasPendingWork() {
		t.Fatal("debug missed")
	}
	close(done)
	done = make(chan struct{})
	a.bridges.runs = map[string]*bridgeRun{"b": {finished: done}}
	if !a.HasPendingWork() {
		t.Fatal("bridge missed")
	}
	close(done)
	if a.HasPendingWork() {
		t.Fatal("completed work still busy")
	}
}
