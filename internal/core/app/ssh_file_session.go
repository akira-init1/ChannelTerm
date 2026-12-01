package app

import (
	"errors"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

var errSSHConnectionClosed = errors.New("authenticated SSH Session connection closed")

// A closed terminal may still have an independently admitted file worker.
// Keep the execution claim until the original connection and its workers finish.
// A worker can itself initiate terminal cleanup, so never join it on its own stack.
func (a *Application) releaseChannelExecution(ref string, connection *sshtransport.Connection, release func() error) error {
	var pending []<-chan struct{}
	if connection != nil {
		select {
		case <-connection.Done():
		default:
			pending = append(pending, connection.Done())
		}
	}
	a.transfers.mu.Lock()
	for _, run := range a.transfers.runs {
		if run.request.SessionID == ref {
			select {
			case <-run.done:
			default:
				pending = append(pending, run.done)
			}
		}
	}
	a.transfers.mu.Unlock()
	if len(pending) == 0 {
		return release()
	}
	go func() {
		for _, done := range pending {
			<-done
		}
		if err := release(); err != nil && a.observe != nil {
			a.observe(LifecycleEvent{Type: "session_close_error", Reference: ref, Reason: "channel_execution_release"})
		}
	}()
	return nil
}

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
