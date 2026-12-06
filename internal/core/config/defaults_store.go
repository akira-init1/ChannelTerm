package config

import (
	"context"
	"errors"
	"fmt"

	"github.com/pelletier/go-toml/v2"
)

// UserDefaults is the ordinary configuration. Device authority and live state have separate owners.
type UserDefaults struct {
	SchemaVersion int `toml:"schema_version" json:"schema_version"`
	Serial        struct {
		Defaults SerialSettings `toml:"defaults" json:"defaults"`
	} `toml:"serial" json:"serial"`
	SSH struct {
		Defaults struct {
			Backend *string `toml:"backend,omitempty" json:"backend,omitempty"`
			SSHSettings
		} `toml:"defaults" json:"defaults"`
	} `toml:"ssh" json:"ssh"`
	Terminal     DisplaySettings `toml:"terminal" json:"terminal"`
	FileTransfer struct {
		DirectoryMode *string `toml:"directory_mode,omitempty" json:"directory_mode,omitempty"`
	} `toml:"file_transfer" json:"file_transfer"`
	CLI struct {
		MenuRefresh *string `toml:"menu_refresh,omitempty" json:"menu_refresh,omitempty"`
	} `toml:"cli" json:"cli"`
	Revision string `toml:"-" json:"revision"`
}

func (d UserDefaults) validate() error {
	if d.SchemaVersion != 2 {
		return fmt.Errorf("unsupported config.toml schema_version %d; preserve the original and review it before initializing version 2", d.SchemaVersion)
	}
	if !allowedSetting(d.CLI.MenuRefresh, "inline", "append") {
		return errors.New("cli.menu_refresh must be inline or append")
	}
	if !allowedSetting(d.SSH.Defaults.Backend, "builtin") {
		return errors.New("ssh.defaults.backend must be builtin")
	}
	if err := d.Serial.Defaults.validate(); err != nil {
		return err
	}
	if err := d.SSH.Defaults.SSHSettings.validate(); err != nil {
		return err
	}
	if !allowedSetting(d.FileTransfer.DirectoryMode, "ask", "tar", "files") {
		return errors.New("file_transfer.directory_mode must be ask, tar or files")
	}
	return validateDisplay(d.Terminal, "serial")
}

// ReadDefaults reads a revisioned snapshot. Missing files inherit built-ins without any writes.
func ReadDefaults(path string) (UserDefaults, error) {
	var d UserDefaults
	data, rev, err := configBytes(path)
	if err != nil {
		return d, err
	}
	if rev == "missing" {
		d.SchemaVersion = 2
	} else {
		if err := decodeSettings(data, path, &d); err != nil {
			return d, err
		}
		if err := d.validate(); err != nil {
			return d, err
		}
	}
	d.Revision = rev
	return d, nil
}

// UpdateDefaults validates and replaces only the reviewed ordinary defaults. The callback cannot modify grants.
func UpdateDefaults(ctx context.Context, path, revision string, edit func(*UserDefaults) error) (UserDefaults, error) {
	var result UserDefaults
	if _, _, err := configBytes(path); err != nil {
		return result, err
	}
	err := withConfigLock(ctx, path, 0700, func() error {
		current, err := ReadDefaults(path)
		if err != nil {
			return err
		}
		if current.Revision != revision {
			return ErrRevisionConflict
		}
		if err := edit(&current); err != nil {
			return err
		}
		if err := current.validate(); err != nil {
			return &InvalidEditError{Err: err}
		}
		data, err := toml.Marshal(current)
		if err != nil {
			return err
		}
		if err := replaceReviewed(ctx, path, data, revision); err != nil {
			return err
		}
		result, err = ReadDefaults(path)
		return err
	})
	return result, err
}

// EnsureDefaults initializes a missing global file through the same checked write as ordinary edits.
func EnsureDefaults(ctx context.Context, path string) (UserDefaults, error) {
	d, err := ReadDefaults(path)
	if err != nil || d.Revision != "missing" {
		return d, err
	}
	d, err = UpdateDefaults(ctx, path, d.Revision, func(*UserDefaults) error { return nil })
	if errors.Is(err, ErrRevisionConflict) {
		return ReadDefaults(path)
	}
	return d, err
}
