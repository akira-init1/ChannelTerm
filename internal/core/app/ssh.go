package app

import (
	"context"
	"fmt"

	"github.com/akira-init1/ChannelTerm/internal/core/channel"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

// OpenSSHRequest supplies explicit SSH connection settings and display-only
// metadata. Config contains ordinary settings and file paths, not SSH-library
// objects. Authentication stays inside Transport and never enters SessionInfo.
type OpenSSHRequest struct {
	Config sshtransport.Config
	Label  string
	// DrainOutput is for a dedicated owner that reads from cursor zero and
	// closes its own Manager after the shell ends. Shared Hosts leave it off.
	DrainOutput bool
	// PrepareAuthentication selects credentials only when the Manager needs a new connection.
	PrepareAuthentication func(*sshtransport.Config) error
}

// OpenSSHResult identifies a Manager-owned SSH PTY shell Session.
type OpenSSHResult struct {
	Info   session.SessionInfo
	Reused bool
}

// Each shell has its own transport adapter and keeps its original reuse key.
type sshShellTransport struct {
	source   *sshtransport.Transport
	peerIP   string
	hostname func(context.Context) string
}

// Connect records the peer before registration and transfers the Channel
// to the Session. The adapter is used once and never owns the live stream.
func (t *sshShellTransport) Connect(ctx context.Context) (channel.Channel, error) {
	stream, err := t.source.Connect(ctx)
	if err != nil {
		return nil, err
	}
	if peer, ok := stream.(interface{ PeerIP() string }); ok {
		t.peerIP = peer.PeerIP()
	}
	if source, ok := stream.(interface{ Hostname(context.Context) string }); ok {
		t.hostname = source.Hostname
	}
	return stream, nil
}

type sshSession struct {
	*session.Core
	shell *sshShellTransport
}

// SSHPeerIP returns the actual peer of an open SSH shell by opaque Session ID.
// Missing, closed or unsupported Sessions have no verified peer address.
func (a *Application) SSHPeerIP(id string) string {
	if shell := a.openSSHShell(id); shell != nil {
		return shell.peerIP
	}
	return ""
}

// SSHHostname requests the fixed hostname lookup for one live shell. It
// returns an empty string when unavailable. Cancelling ctx stops this wait.
func (a *Application) SSHHostname(ctx context.Context, id string) string {
	if shell := a.openSSHShell(id); shell != nil && shell.hostname != nil {
		return shell.hostname(ctx)
	}
	return ""
}

func (a *Application) openSSHShell(id string) *sshShellTransport {
	current, _ := a.manager.Get(id)
	ssh, ok := current.(*sshSession)
	if !ok || ssh.ID() != id || ssh.State() != session.StateOpen {
		return nil
	}
	return ssh.shell
}

// OpenSSH opens or reuses a Session for the exact SSH user, host, and port.
// ctx cancels connection setup and duplicate-open waiting. Reuse retains the
// original credentials, PTY settings, and label; it does not reauthenticate.
// Manager owns successful Sessions, and closes them through existing lifecycle
// handling. No SSH configuration file or discovery state is created.
func (a *Application) OpenSSH(ctx context.Context, request OpenSSHRequest) (OpenSSHResult, error) {
	return a.openSSH(ctx, request, func(id string, transport *sshtransport.Transport) (ConnectedSession, error) {
		shell := &sshShellTransport{source: transport}
		var options []session.Option
		if request.DrainOutput {
			options = append(options, session.WithOutputDrain())
		}
		core, err := session.New(id, shell, options...)
		if err != nil {
			return nil, err
		}
		return &sshSession{Core: core, shell: shell}, nil
	})
}

// openSSH keeps the construction seam private while using the same candidate
// ownership and Manager coordination as serial opens.
func (a *Application) openSSH(ctx context.Context, request OpenSSHRequest, create func(string, *sshtransport.Transport) (ConnectedSession, error)) (OpenSSHResult, error) {
	if a == nil || a.manager == nil {
		return OpenSSHResult{}, ErrNilApplicationManager
	}
	if err := ctx.Err(); err != nil {
		return OpenSSHResult{}, err
	}
	endpoint, err := request.Config.Endpoint()
	if err != nil {
		return OpenSSHResult{}, err
	}
	info, created, err := a.manager.GetOrCreate(ctx, session.SessionMetadata{
		Transport: "ssh", Endpoint: endpoint, Label: request.Label,
	}, func() (session.Session, error) {
		cfg := request.Config
		if request.PrepareAuthentication != nil {
			if err := request.PrepareAuthentication(&cfg); err != nil {
				return nil, err
			}
		}
		transport, err := sshtransport.New(cfg)
		if err != nil {
			return nil, err
		}
		id, err := allocateSessionID(ctx, a.manager, newSessionID)
		if err != nil {
			return nil, err
		}
		candidate, err := create(id, transport)
		if err != nil {
			return nil, fmt.Errorf("create SSH session: %w", err)
		}
		if err := candidate.Connect(ctx); err != nil {
			return nil, closeSessionCandidate(fmt.Errorf("connect SSH %s: %w", transport.Endpoint(), err), candidate, "SSH session")
		}
		if err := ctx.Err(); err != nil {
			return nil, closeSessionCandidate(err, candidate, "SSH session")
		}
		return candidate, nil
	})
	if err != nil {
		return OpenSSHResult{}, err
	}
	return OpenSSHResult{Info: info, Reused: !created}, nil
}
