package app

import (
	"sort"
	"sync"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

// A registration remains addressable for explicit disconnect while its file
// uses outlive the terminal. The registry supplies no resource reference or
// idle retention. The driver closes the last reference and signals Done.
type sshConnections struct {
	mu          sync.Mutex
	byReference map[string]registeredSSHConnection
}

type registeredSSHConnection struct {
	id, reference, endpoint, generation string
	connection                          *sshtransport.Connection
}

func (s *sshConnections) register(info session.SessionInfo, c *sshtransport.Connection) {
	ref := info.Metadata.Reference
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.byReference[ref]; exists {
		return
	}
	if s.byReference == nil {
		s.byReference = make(map[string]registeredSSHConnection)
	}
	s.byReference[ref] = registeredSSHConnection{
		id: info.ID, reference: ref, endpoint: info.Metadata.Endpoint,
		generation: info.Generation, connection: c,
	}
	go func() {
		<-c.Done()
		s.mu.Lock()
		delete(s.byReference, ref)
		s.mu.Unlock()
	}()
}

func (s *sshConnections) connection(ref string) *sshtransport.Connection {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byReference[ref].connection
}

func (s *sshConnections) snapshot() []registeredSSHConnection {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := make([]registeredSSHConnection, 0, len(s.byReference))
	for _, row := range s.byReference {
		select {
		case <-row.connection.Done():
		default:
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].reference < rows[j].reference })
	return rows
}
