package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

// OpenSSHRequest supplies explicit SSH connection settings and display-only
// metadata. Config contains ordinary settings and file paths, not SSH-library
// objects. Authentication stays inside Transport and never enters SessionInfo.
type OpenSSHRequest struct {
	Origin config.ProfileOrigin
	Config sshtransport.Config
	Label  string
	// Independent requests a fresh PTY shell outside endpoint-based reuse.
	Independent bool
}

// OpenSSHResult identifies a Manager-owned SSH PTY shell Session.
type OpenSSHResult struct {
	Info   session.SessionInfo
	Reused bool
	// ResizeOwner is a private size-control capability returned only to the
	// creator. Adapters must never put it in public metadata or renderer IPC.
	ResizeOwner string
}

// OpenSSH opens or reuses a Session for the exact SSH user, host, and port.
// ctx cancels connection setup and duplicate-open waiting. Reuse retains the
// original credentials, PTY settings, and label. An explicit host-key pin must
// match the authenticated connection even when no new handshake is needed.
// Manager owns successful Sessions, and closes them through existing lifecycle
// handling. No SSH configuration file or discovery state is created.
func (a *Application) OpenSSH(ctx context.Context, request OpenSSHRequest) (OpenSSHResult, error) {
	return a.openSSH(ctx, request, openSSHShell)
}

func openSSHShell(ctx context.Context, id string, transport *sshtransport.Transport) (session.Session, *sshtransport.Connection, error) {
	connection, stream, err := transport.OpenShellConnection(ctx)
	if err != nil {
		return nil, nil, err
	}
	core, err := session.New(id, stream)
	if err != nil {
		return nil, nil, errors.Join(err, stream.Close())
	}
	return core, connection, nil
}

// openSSH keeps the construction seam private while using the same candidate
// ownership and Manager coordination as serial opens.
func (a *Application) openSSH(ctx context.Context, request OpenSSHRequest, connect func(context.Context, string, *sshtransport.Transport) (session.Session, *sshtransport.Connection, error)) (OpenSSHResult, error) {
	if a == nil || a.manager == nil {
		return OpenSSHResult{}, ErrNilApplicationManager
	}
	if !request.Origin.Valid("ssh") {
		return OpenSSHResult{}, errors.New("invalid SSH profile origin")
	}
	if err := a.checkOpenAccess(ctx); err != nil {
		return OpenSSHResult{}, err
	}
	ctx, finish, err := a.beginHostWork(ctx, "")
	if err != nil {
		return OpenSSHResult{}, err
	}
	defer finish()
	request.Config.AcquirePeer = a.sshOwner.Acquire
	transport, err := sshtransport.New(request.Config)
	if err != nil {
		return OpenSSHResult{}, err
	}
	var connection *sshtransport.Connection
	info, created, err := a.manager.Open(ctx, session.SessionMetadata{
		ProfileOrigin: string(request.Origin), Transport: "ssh", Endpoint: transport.Endpoint(), Label: request.Label,
	}, transport.Endpoint(), request.Independent, func(ctx context.Context) (session.Session, error) {
		id, err := allocateSessionID(ctx, a.manager, newSessionID)
		if err != nil {
			return nil, err
		}
		candidate, owner, err := connect(ctx, id, transport)
		if err != nil {
			err = fmt.Errorf("connect SSH %s: %w", transport.Endpoint(), err)
			if candidate != nil {
				err = closeSessionCandidate(err, candidate, "SSH session")
			}
			return nil, err
		}
		connection = owner
		return candidate, nil
	}, func(info session.SessionInfo) {
		if connection != nil {
			a.sshConnections.register(info, connection)
		}
	})
	if err != nil {
		return OpenSSHResult{}, err
	}
	if !created && request.Origin != "" && info.Metadata.ProfileOrigin != string(request.Origin) {
		return OpenSSHResult{}, errors.New("existing SSH Session was opened with different or unknown profile settings; attach it explicitly or release it before opening this profile")
	}
	if pin := request.Config.HostKeyFingerprint; !created && pin != "" {
		// Another opener may have authenticated a different trusted key at
		// this address. Check the connection published for this exact result.
		owner := a.sshConnections.connection(info.Metadata.Reference)
		if owner == nil || owner.HostFingerprint() != pin {
			return OpenSSHResult{}, &sshtransport.StageError{Stage: "host-key", Err: errors.New("reused SSH connection does not match the requested host key")}
		}
	}
	result := OpenSSHResult{Info: info, Reused: !created}
	if created {
		result.ResizeOwner, err = a.takeResizeControl(ctx, info.Metadata.Reference, true)
		if err != nil {
			return result, fmt.Errorf("initialize SSH size control: %w", err)
		}
	}
	return result, nil
}
