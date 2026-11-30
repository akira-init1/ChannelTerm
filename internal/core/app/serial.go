// Package app coordinates ChannelTerm application use cases.
//
// It composes configuration, transports, and Session ownership without adding
// protocol behavior to the Session Core or presentation behavior to adapters.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

const (
	serialTransportName = "serial"
	wakeByte            = 0x0D
)

var (
	// ErrNilSessionManager is returned when a serialService has no Session owner.
	ErrNilSessionManager = errors.New("session manager must not be nil")
)

// SerialSessionOpener returns a Session with an established terminal stream.
// The opening service owns any returned candidate until Manager publishes it.
type SerialSessionOpener func(context.Context, string, serialtransport.Config) (session.Session, error)

// SerialDependencies supplies replaceable boundaries for serialService tests
// and for presentation adapters that need an in-memory terminal implementation.
// Nil values use the normal production implementation.
type SerialDependencies struct {
	ConfigPath   configPathResolver
	LoadConfig   configLoader
	SaveConfig   configSaver
	UpdateConfig configUpdater
	OpenSession  SerialSessionOpener
	NewSessionID sessionIDGenerator
}

type configPathResolver func() (string, error)
type configLoader func(string) (config.File, error)
type configSaver func(string, config.File) error
type configUpdater func(string, func(*config.File) error) error

// serialService owns serial connection use cases over one shared Session Manager.
//
// The service resolves a profile, creates the Serial Transport and Session,
// connects it, and registers fixed Session metadata as one operation. It does
// not own the Manager itself; the embedding application closes that owner at
// process shutdown.
type serialService struct {
	guardAccess  func(context.Context, config.ManualConnection) (context.Context, func() error, error)
	manager      *session.Manager
	configPath   configPathResolver
	loadConfig   configLoader
	saveConfig   configSaver
	updateConfig configUpdater
	openSession  SerialSessionOpener
	newSessionID sessionIDGenerator
}

// OpenSerialRequest describes a caller's serial connection intent.
//
// Overrides must contain only explicitly supplied values, preserving profile
// inheritance. Label is display metadata and is never used as an identifier.
type OpenSerialRequest struct {
	Profile    string
	ConfigPath string
	Overrides  config.SerialOverrides
	Save       string
	Label      string
}

// OpenSerialResult reports the Manager-owned Session created or reused by OpenSerial.
type OpenSerialResult struct {
	Info    session.SessionInfo
	Profile config.SerialProfile
	Reused  bool
}

func newSerialService(manager *session.Manager, dependencies SerialDependencies) (*serialService, error) {
	if manager == nil {
		return nil, ErrNilSessionManager
	}
	service := &serialService{
		manager:      manager,
		configPath:   config.DefaultPath,
		loadConfig:   config.LoadOrCreate,
		saveConfig:   config.Save,
		updateConfig: config.Update,
		openSession:  openSerialSession,
		newSessionID: newSessionID,
	}
	if dependencies.ConfigPath != nil {
		service.configPath = dependencies.ConfigPath
	}
	if dependencies.LoadConfig != nil {
		service.loadConfig = dependencies.LoadConfig
	}
	if dependencies.SaveConfig != nil {
		service.saveConfig = dependencies.SaveConfig
		service.updateConfig = func(path string, update func(*config.File) error) error {
			file, err := service.loadConfig(path)
			if err != nil {
				return err
			}
			if err := update(&file); err != nil {
				return err
			}
			return service.saveConfig(path, file)
		}
	}
	if dependencies.UpdateConfig != nil {
		service.updateConfig = dependencies.UpdateConfig
	}
	if dependencies.OpenSession != nil {
		service.openSession = dependencies.OpenSession
	}
	if dependencies.NewSessionID != nil {
		service.newSessionID = dependencies.NewSessionID
	}
	return service, nil
}

// open resolves configuration and opens or reuses one Manager-owned
// serial Session.
//
// ctx cancels profile opening, connection, and duplicate-open waiting. A wake
// carriage return is sent only when the final resolved profile explicitly
// enables it. A reused Session keeps the metadata and connection settings from
// its original open operation.
func (s *serialService) open(ctx context.Context, request OpenSerialRequest) (opened OpenSerialResult, openErr error) {
	if err := ctx.Err(); err != nil {
		return OpenSerialResult{}, err
	}
	if s == nil || s.manager == nil {
		return OpenSerialResult{}, ErrNilSessionManager
	}
	path := strings.TrimSpace(request.ConfigPath)
	if path == "" {
		var err error
		path, err = s.configPath()
		if err != nil {
			return OpenSerialResult{}, fmt.Errorf("resolve serial configuration path: %w", err)
		}
	}
	file, err := s.loadConfig(path)
	if err != nil {
		return OpenSerialResult{}, fmt.Errorf("load serial configuration %q: %w", path, err)
	}
	profile, err := file.ResolveSerial(request.Profile)
	if err != nil {
		return OpenSerialResult{}, fmt.Errorf("resolve serial profile: %w", err)
	}
	profile = config.ApplySerialOverrides(profile, request.Overrides)
	if err := config.RequireSerialPort(profile); err != nil {
		return OpenSerialResult{}, err
	}
	key := connectionKey("serial", profile.Port)
	if s.guardAccess != nil {
		var finish func() error
		ctx, finish, err = s.guardAccess(ctx, key)
		if err != nil {
			return OpenSerialResult{}, err
		}
		defer func() {
			if denied := finish(); denied != nil {
				opened = OpenSerialResult{}
				openErr = denied
			}
		}()
	}

	if strings.TrimSpace(request.Save) != "" {
		if err := s.updateConfig(path, func(latest *config.File) error {
			latest.SaveSerialProfile(request.Save, profile)
			return nil
		}); err != nil {
			return OpenSerialResult{}, err
		}
	}
	serialConfig := serialProfileToTransportConfig(profile)
	info, created, err := s.manager.Open(ctx, session.SessionMetadata{
		Transport: serialTransportName,
		Endpoint:  serialConfig.Port,
		Label:     request.Label,
	}, key.Endpoint, false, func(ctx context.Context) (session.Session, error) {
		return s.createConnectedSerialSession(ctx, profile, serialConfig)
	}, nil)
	if err != nil {
		return OpenSerialResult{}, err
	}
	return OpenSerialResult{Info: info, Profile: profile, Reused: !created}, nil
}

// createConnectedSerialSession keeps failed candidates outside Manager ownership.
func (s *serialService) createConnectedSerialSession(ctx context.Context, profile config.SerialProfile, serialConfig serialtransport.Config) (session.Session, error) {
	id, err := allocateSessionID(ctx, s.manager, s.newSessionID)
	if err != nil {
		return nil, err
	}
	terminal, err := s.openSession(ctx, id, serialConfig)
	if err != nil {
		if terminal != nil {
			err = closeSessionCandidate(err, terminal, "serial session")
		}
		return nil, err
	}
	if terminal == nil {
		return nil, errors.New("serial opener returned no Session")
	}
	if err := ctx.Err(); err != nil {
		return nil, closeSessionCandidate(err, terminal, "serial session")
	}
	if profile.Wake {
		// Closing this unpublished stream is the only way to interrupt an OS
		// write blocked by serial flow control. Join it before releasing the reservation.
		closed := make(chan error, 1)
		stop := context.AfterFunc(ctx, func() { closed <- terminal.Close() })
		err := writeAll(ctx, terminal, session.WriteRequest{Actor: session.ActorSystem, Data: []byte{wakeByte}})
		if !stop() {
			return nil, errors.Join(ctx.Err(), err, <-closed)
		}
		if err != nil {
			return nil, closeSessionCandidate(fmt.Errorf("wake serial session %q: %w", id, err), terminal, "serial session")
		}
	}
	return terminal, nil
}

// serialProfileToTransportConfig converts configuration storage values at the
// application boundary, leaving Transport independent from configuration files.
func serialProfileToTransportConfig(profile config.SerialProfile) serialtransport.Config {
	return serialtransport.Config{
		Port:        profile.Port,
		BaudRate:    profile.BaudRate,
		DataBits:    profile.DataBits,
		Parity:      serialtransport.Parity(profile.Parity),
		StopBits:    serialtransport.StopBits(profile.StopBits),
		FlowControl: serialtransport.FlowControl(profile.FlowControl),
	}
}

// openSerialSession acquires the serial port under the Host endpoint reservation.
// The returned stream owns the physical handle. If Session cannot accept the
// stream, the opening service must release it before yielding the reservation.
func openSerialSession(ctx context.Context, id string, configuration serialtransport.Config) (session.Session, error) {
	transport, err := serialtransport.New(configuration)
	if err != nil {
		return nil, fmt.Errorf("create serial session: %w", err)
	}
	stream, err := transport.Connect(ctx)
	if err != nil {
		return nil, fmt.Errorf("connect serial port %q: %w", configuration.Port, err)
	}
	core, err := session.NewFromChannel(id, stream)
	if err != nil {
		return nil, errors.Join(err, stream.Close())
	}
	return core, nil
}

// writeAll retries short writes so the opt-in wake byte follows Session's
// normal write semantics even with a Transport that accepts short writes.
func writeAll(ctx context.Context, terminal session.Session, request session.WriteRequest) error {
	for len(request.Data) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := terminal.Write(request)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		request.Data = request.Data[n:]
	}
	return nil
}
