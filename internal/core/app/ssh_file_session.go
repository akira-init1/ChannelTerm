package app

import (
	"errors"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

var errSSHConnectionClosed = errors.New("authenticated SSH Session connection closed")

// closeDisconnectedRegistration preserves explicit disconnect semantics. The
// physical owner fences admissions and wakes every use of this registration.
// A terminal that exits normally releases just its PTY through Core.Close.
func (a *Application) closeDisconnectedRegistration(t session.Session, ref, reason string) error {
	var err error
	if connection := a.sshConnections.connection(ref); connection != nil {
		err = a.disconnectSSH(connection, ref)
	}
	return errors.Join(err, a.manager.CloseRemoved(t, ref, reason))
}

func (a *Application) disconnectSSH(c *sshtransport.Connection, ref string) error {
	err := c.Disconnect()
	a.transfers.mu.Lock()
	var workers []*transferRun
	for _, run := range a.transfers.runs {
		if run.request.SessionID == ref {
			run.cancel()
			workers = append(workers, run)
		}
	}
	a.transfers.mu.Unlock()
	for _, run := range workers {
		<-run.done
	}
	return err
}
