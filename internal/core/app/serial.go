// Package app coordinates ChannelTerm application use cases.
//
// It composes configuration, transports, and Session ownership without adding
// protocol behavior to the Session Core or presentation behavior to adapters.
package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode"

	"github.com/akira-init1/ChannelTerm/internal/core/channel"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

const (
	serialTransportName = "serial"
	wakeByte            = 0x0D
)

var (
	// ErrNilSessionManager is returned when a SerialService has no Session owner.
	ErrNilSessionManager = errors.New("session manager must not be nil")
)

// SerialSessionFactory creates one unconnected serial Session for an ID.
type SerialSessionFactory func(string, serialtransport.Config) (ConnectedSession, error)

// SerialDependencies supplies replaceable boundaries for SerialService tests
// and for presentation adapters that need an in-memory terminal implementation.
// Nil values use the normal production implementation.
type SerialDependencies struct {
	ConfigPath   configPathResolver
	LoadConfig   configLoader
	SaveConfig   configSaver
	UpdateConfig configUpdater
	NewSession   SerialSessionFactory
	NewSessionID sessionIDGenerator
}

type configPathResolver func() (string, error)
type configLoader func(string) (config.File, error)
type configSaver func(string, config.File) error
type configUpdater func(string, func(*config.File) error) error

// SerialService owns serial connection use cases over one shared Session Manager.
//
// The service resolves a profile, creates the Serial Transport and Session,
// connects it, and registers fixed Session metadata as one operation. It does
// not own the Manager itself; the embedding application closes that owner at
// process shutdown.
type SerialService struct {
	manager      *session.Manager
	configPath   configPathResolver
	loadConfig   configLoader
	saveProfile  func(string, string, config.SerialProfile) error
	newSession   SerialSessionFactory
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

// NewSerialService creates the normal production serial application service.
func NewSerialService(manager *session.Manager) (*SerialService, error) {
	return NewSerialServiceWithDependencies(manager, SerialDependencies{})
}

// NewSerialServiceWithDependencies creates a serial application service with
// explicitly replaceable construction dependencies.
//
// It is intended for adapters and unit tests that must avoid opening physical
// serial hardware. Production callers should use NewSerialService.
func NewSerialServiceWithDependencies(manager *session.Manager, dependencies SerialDependencies) (*SerialService, error) {
	if manager == nil {
		return nil, ErrNilSessionManager
	}
	service := &SerialService{
		manager:      manager,
		configPath:   config.DefaultPath,
		loadConfig:   config.LoadOrCreate,
		saveProfile:  config.StoreSerialProfile,
		newSession:   newSerialSession,
		newSessionID: newSessionID,
	}
	if dependencies.ConfigPath != nil {
		service.configPath = dependencies.ConfigPath
	}
	if dependencies.LoadConfig != nil {
		service.loadConfig = dependencies.LoadConfig
	}
	if dependencies.UpdateConfig != nil {
		service.saveProfile = func(path, name string, p config.SerialProfile) error {
			return dependencies.UpdateConfig(path, func(f *config.File) error { f.SaveSerialProfile(name, p); return nil })
		}
	} else if dependencies.SaveConfig != nil {
		service.saveProfile = func(path, name string, p config.SerialProfile) error {
			file, err := service.loadConfig(path)
			if err != nil {
				return err
			}
			file.SaveSerialProfile(name, p)
			return dependencies.SaveConfig(path, file)
		}
	}
	if dependencies.NewSession != nil {
		service.newSession = dependencies.NewSession
	}
	if dependencies.NewSessionID != nil {
		service.newSessionID = dependencies.NewSessionID
	}
	return service, nil
}

// OpenSerial resolves configuration and opens or reuses one Manager-owned
// serial Session.
//
// ctx cancels profile opening, connection, and duplicate-open waiting. A wake
// carriage return is sent only when the final resolved profile explicitly
// enables it. Reuse leaves the Session's current settings and metadata intact.
func (s *SerialService) OpenSerial(ctx context.Context, request OpenSerialRequest) (OpenSerialResult, error) {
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
		if strings.TrimSpace(request.Profile) == "" && strings.TrimSpace(file.Serial.Default) != "" {
			return OpenSerialResult{}, fmt.Errorf("%w: serial.default is ignored, specify a port or profile explicitly", err)
		}
		return OpenSerialResult{}, err
	}
	if strings.TrimSpace(request.Save) != "" {
		if err := s.saveProfile(path, request.Save, profile); err != nil {
			return OpenSerialResult{}, err
		}
	}
	serialConfig := serialProfileToTransportConfig(profile)
	info, created, err := s.manager.GetOrCreate(ctx, session.SessionMetadata{
		Transport: serialTransportName,
		Endpoint:  serialConfig.Port,
		Label:     serialDisplayName(request),
	}, func() (session.Session, error) {
		return s.createConnectedSerialSession(ctx, profile, serialConfig)
	})
	if err != nil {
		return OpenSerialResult{}, err
	}
	return OpenSerialResult{Info: info, Profile: profile, Reused: !created}, nil
}

// createConnectedSerialSession keeps failed candidates outside Manager ownership.
func (s *SerialService) createConnectedSerialSession(ctx context.Context, profile config.SerialProfile, serialConfig serialtransport.Config) (session.Session, error) {
	id, err := allocateSessionID(ctx, s.manager, s.newSessionID)
	if err != nil {
		return nil, err
	}
	terminal, err := s.newSession(id, serialConfig)
	if err != nil {
		return nil, fmt.Errorf("create serial session: %w", err)
	}
	if native, ok := terminal.(*serialSession); ok {
		native.profile = profile
	}
	if err := terminal.Connect(ctx); err != nil {
		return nil, closeSessionCandidate(fmt.Errorf("connect serial port %q: %w", profile.Port, err), terminal, "serial session")
	}
	if err := ctx.Err(); err != nil {
		return nil, closeSessionCandidate(err, terminal, "serial session")
	}
	if profile.Wake {
		if err := writeAll(ctx, terminal, session.WriteRequest{Actor: session.ActorSystem, Data: []byte{wakeByte}}); err != nil {
			return nil, closeSessionCandidate(fmt.Errorf("wake serial session %q: %w", id, err), terminal, "serial session")
		}
	}
	return terminal, nil
}

// Profile names can come from hand-edited TOML. Keep control characters
// out of display metadata even when the name itself is a valid lookup key.
func serialDisplayName(request OpenSerialRequest) string {
	name := cmp.Or(request.Label, request.Save, strings.TrimSpace(request.Profile))
	if strings.ContainsFunc(name, unicode.IsControl) {
		return ""
	}
	return name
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

// Keep the current configuration with the owning instance. Resolving a
// profile again on reuse may give a different value from the one in use.
type serialSession struct {
	*session.Core
	mu        sync.Mutex
	profile   config.SerialProfile
	connector serialConnector
}

type serialBaudControl interface {
	SetBaudRate(int) error
}

// serialConnector captures only the optional rate operation during Connect.
// The Session remains the sole owner of the returned Channel and its lifetime.
type serialConnector struct {
	transport *serialtransport.Transport
	control   serialBaudControl
}

// Connect hands the live stream to the Session after recording its capability.
func (c *serialConnector) Connect(ctx context.Context) (channel.Channel, error) {
	stream, err := c.transport.Connect(ctx)
	if err == nil {
		c.control, _ = stream.(serialBaudControl)
	}
	return stream, err
}

// SerialBaudRate returns the configured rate of an open native serial Session
// by opaque ID. A short reference may have been reassigned since discovery.
func (a *Application) SerialBaudRate(id string) (int, bool) {
	profile, ok := a.SerialSettings(id)
	return profile.BaudRate, ok
}

// SerialSettings snapshots the current settings of a local serial Session.
// A second client's requested settings may have been ignored during reuse.
func (a *Application) SerialSettings(id string) (config.SerialProfile, bool) {
	current, ok := a.manager.Get(id)
	if !ok || current.ID() != id {
		return config.SerialProfile{}, false
	}
	serial, ok := current.(*serialSession)
	if !ok {
		return config.SerialProfile{}, false
	}
	serial.mu.Lock()
	defer serial.mu.Unlock()
	if serial.State() != session.StateOpen {
		return config.SerialProfile{}, false
	}
	return serial.profile, true
}

// SetSerialBaudRate applies a rate to the reviewed open serial Session.
// The same gate as an ordinary write excludes competing writes and leases.
// Once the driver is entered, its synchronous mode change cannot be cancelled.
func (a *Application) SetSerialBaudRate(ctx context.Context, id, reference string, expected, rate int) (config.SerialProfile, error) {
	if err := ctx.Err(); err != nil {
		return config.SerialProfile{}, err
	}
	current, ok := a.manager.Get(id)
	serial, native := current.(*serialSession)
	if !ok || !native || serial.ID() != id || reference == "" {
		return config.SerialProfile{}, ErrSessionNotFound
	}
	var result config.SerialProfile
	_, err := a.leases.write(id, "", reference, func() (int, error) {
		serial.mu.Lock()
		defer serial.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		ref, ok := a.manager.Reference(id)
		if !ok || ref != reference || serial.State() != session.StateOpen {
			return 0, ErrSessionNotFound
		}
		if serial.profile.BaudRate != expected {
			return 0, errors.New("baud rate changed, review the current rate again")
		}
		if serial.connector.control == nil {
			return 0, errors.New("serial rate changes unavailable")
		}
		if err := serial.connector.control.SetBaudRate(rate); err != nil {
			return 0, err
		}
		serial.profile.BaudRate = rate
		result = serial.profile
		return 0, nil
	})
	return result, err
}

// newSerialSession constructs the normal Serial Transport and its Session Core.
func newSerialSession(id string, configuration serialtransport.Config) (ConnectedSession, error) {
	transport, err := serialtransport.New(configuration)
	if err != nil {
		return nil, err
	}
	native := &serialSession{connector: serialConnector{transport: transport}}
	core, err := session.New(id, &native.connector)
	if err != nil {
		return nil, err
	}
	native.Core = core
	return native, nil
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
