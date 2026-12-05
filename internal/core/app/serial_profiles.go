package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

// ErrSerialProfileExists requires an explicit replacement decision when saving.
var ErrSerialProfileExists = config.ErrProfileExists

// SerialProfiles reports resolved profiles and the persisted default name.
// It contains no configuration path or unrelated configuration sections.
type SerialProfiles struct {
	Revision string
	Default  string
	Profiles []SerialProfileInfo
}

// ReadSerialProfiles reads the Host's configured profile file without creating
// it or opening hardware. The same path resolver is used by OpenSerial.
func (a *Application) ReadSerialProfiles(ctx context.Context) (SerialProfiles, error) {
	if err := ctx.Err(); err != nil {
		return SerialProfiles{}, err
	}
	path, err := a.serial.configPath()
	if err != nil {
		return SerialProfiles{}, err
	}
	return readSerialProfiles(ctx, path)
}

func readSerialProfiles(ctx context.Context, path string) (SerialProfiles, error) {
	file, err := config.ReadSerialSnapshot(path)
	if err != nil {
		return SerialProfiles{}, err
	}
	result := SerialProfiles{Revision: file.Profiles.Revision, Profiles: []SerialProfileInfo{}}
	for _, entry := range file.Profiles.Connections {
		profile, err := file.Resolve(entry.ID, config.SerialOverrides{})
		if err != nil {
			return SerialProfiles{}, err
		}
		result.Profiles = append(result.Profiles, SerialProfileInfo{ID: entry.ID, Name: entry.Name, Profile: profile})
		if entry.ID == file.Profiles.DefaultID {
			result.Default = entry.Name
		}
	}
	sort.Slice(result.Profiles, func(i, j int) bool { return result.Profiles[i].Name < result.Profiles[j].Name })
	return result, ctx.Err()
}

// SaveSerialProfile persists a complete profile without connecting. Existing
// names require replace; the first saved profile becomes default as in the CLI.
// SetSerialDefault provides an independent, explicit default-selection operation.
func (a *Application) SaveSerialProfile(ctx context.Context, name string, profile config.SerialProfile, replace bool, revision string) error {
	if strings.TrimSpace(name) == "" || name != strings.TrimSpace(name) {
		return errors.New("invalid serial profile name")
	}
	if err := config.RequireSerialPort(profile); err != nil {
		return err
	}
	// Construction validates transport settings but performs no device I/O.
	if _, err := serialtransport.New(serialProfileToTransportConfig(profile)); err != nil {
		return fmt.Errorf("validate serial profile: %w", err)
	}
	path, err := a.serial.configPath()
	if err != nil {
		return err
	}
	snapshot, err := config.SerialStore(path).List()
	if err != nil {
		return err
	}
	if revision != snapshot.Revision {
		return config.ErrRevisionConflict
	}
	return config.SaveSerialSelection(ctx, path, snapshot, name, profile, replace)
}

// SetSerialDefault selects an existing profile in the same locked configuration
// transaction used by saves. It neither rewrites that profile nor opens a device.
func (a *Application) SetSerialDefault(ctx context.Context, name, revision string) error {
	path, err := a.serial.configPath()
	if err != nil {
		return err
	}
	store := config.SerialStore(path)
	snapshot, err := store.List()
	if err != nil {
		return err
	}
	if revision != snapshot.Revision {
		return config.ErrRevisionConflict
	}
	profile, err := store.Select(snapshot, name, false)
	if err != nil {
		return err
	}
	_, err = store.SetDefault(ctx, snapshot.Revision, profile.ID)
	return err
}
