package config

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/pelletier/go-toml/v2"
)

const (
	applicationDirectory = "channelterm"
	configurationFile    = "config.toml"
	stateFile            = "state.json"
)

// DefaultPath returns the platform's normal location for config.toml.
//
// The path is based on os.UserConfigDir, which uses the appropriate Windows or
// Unix user configuration directory. It does not create files or directories.
func DefaultPath() (string, error) {
	directory, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user configuration directory: %w", err)
	}
	return filepath.Join(directory, applicationDirectory, configurationFile), nil
}

// DefaultStatePath returns the platform's normal location for state.json.
//
// State is kept beside the user configuration but has a separate lifecycle:
// it is maintained by ChannelTerm to retain discovered device identities and
// must never be treated as user connection configuration.
func DefaultStatePath() (string, error) {
	directory, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user configuration directory: %w", err)
	}
	return filepath.Join(directory, applicationDirectory, stateFile), nil
}

// DefaultTransferPath returns the private client checkpoint directory beside
// config.toml. It holds file snapshots and resume records, never credentials.
func DefaultTransferPath() (string, error) {
	configuration, err := DefaultPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(configuration), "transfers"), nil
}

// Load reads and decodes a TOML configuration file at path.
//
// It begins with DefaultPreferences so fields added in future releases can
// default correctly when absent from an existing config.toml. It validates the
// connection discovery policy and client preferences but leaves serial value validation to the serial
// opening boundary, preserving the existing resolution lifecycle.
func Load(path string) (File, error) {
	return loadConfiguration(path, readSettings)
}

type configReadMode uint8

const (
	readSettings configReadMode = iota
	startHost
	editSettings
)

func loadConfiguration(path string, mode configReadMode) (File, error) {
	f, err := os.Open(path)
	if err != nil {
		return File{}, fmt.Errorf("read configuration %q: %w", path, err)
	}
	defer f.Close()
	file := File{Preferences: DefaultPreferences()}
	switch mode {
	case startHost:
		// Startup publishes file permissions from this same configuration snapshot.
		err = decodeGrantSection(f, "file_transfer", &file)
	case editSettings:
		// The update rewrites the whole file and must recognize every field.
		err = toml.NewDecoder(f).DisallowUnknownFields().Decode(&file)
		var unknown *toml.StrictMissingError
		if errors.As(err, &unknown) {
			return File{}, fmt.Errorf("cannot update configuration %q with unrecognized fields; review it with a compatible editor", path)
		}
	default:
		err = toml.NewDecoder(f).Decode(&file)
	}
	if err != nil {
		return File{}, fmt.Errorf("decode configuration %q: %w", path, err)
	}
	if _, err := file.ConnectionPolicy(); err != nil {
		return File{}, err
	}
	if _, err := file.Preferences.FileTransfer.Mode(); err != nil {
		return File{}, err
	}
	return file, nil
}

// LoadFileTransfer reads a fresh grant from an existing Host configuration.
// Other sections may evolve independently. Unknown fields within the grant
// are errors so a misspelled setting cannot silently replace a live policy.
func LoadFileTransfer(path string) (FileTransfer, error) {
	var candidate struct {
		Grant FileTransfer `toml:"file_transfer"`
	}
	if err := loadGrantSection(path, "file_transfer", &candidate); err != nil {
		return FileTransfer{}, err
	}
	return candidate.Grant, nil
}

// LoadTerminalAccess reads only the durable terminal grant section for an
// explicit owner publication. Unknown fields in this section reject the change.
func LoadTerminalAccess(path string) (map[string]TerminalAccessRule, error) {
	var candidate struct {
		Grants map[string]TerminalAccessRule `toml:"terminal_access"`
	}
	if err := loadGrantSection(path, "terminal_access", &candidate); err != nil {
		return nil, err
	}
	return candidate.Grants, nil
}

func loadGrantSection(path, section string, candidate any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return decodeGrantSection(f, section, candidate)
}

func decodeGrantSection(r io.Reader, section string, candidate any) error {
	err := toml.NewDecoder(r).DisallowUnknownFields().Decode(candidate)
	var unknown *toml.StrictMissingError
	if errors.As(err, &unknown) {
		for _, field := range unknown.Errors {
			if key := field.Key(); len(key) > 0 && strings.EqualFold(key[0], section) {
				return fmt.Errorf("unknown %s configuration field", section)
			}
		}
	} else if err != nil {
		return err
	}
	return nil
}

// LoadOrCreate loads a TOML configuration file, creating the minimal template
// when it does not exist. Existing configuration files are read only.
//
// The template omits preferences, whose zero values resolve to defaults.
func LoadOrCreate(path string) (File, error) {
	return loadOrCreate(path, readSettings)
}

// LoadHostOrCreate loads one startup snapshot and rejects unknown fields in
// the file grant it will publish. Missing configuration uses the normal template.
func LoadHostOrCreate(path string) (File, error) {
	return loadOrCreate(path, startHost)
}

func loadOrCreate(path string, mode configReadMode) (File, error) {
	file, err := loadConfiguration(path, mode)
	if err == nil {
		return file, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return File{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return File{}, fmt.Errorf("create configuration directory for %q: %w", path, err)
	}
	configuration, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return loadConfiguration(path, mode)
	}
	if err != nil {
		return File{}, fmt.Errorf("create configuration %q: %w", path, err)
	}
	if _, err := configuration.WriteString(defaultTemplate); err != nil {
		_ = configuration.Close()
		return File{}, fmt.Errorf("write configuration %q: %w", path, err)
	}
	if err := configuration.Sync(); err != nil {
		_ = configuration.Close()
		return File{}, fmt.Errorf("sync configuration %q: %w", path, err)
	}
	if err := configuration.Close(); err != nil {
		return File{}, fmt.Errorf("close configuration %q: %w", path, err)
	}
	return loadConfiguration(path, mode)
}

// Save writes file as TOML to path, creating its parent directory if needed.
//
// It persists all populated File sections through their shared config.toml
// lifecycle. An empty Preferences value is omitted, so saving a serial profile
// does not add an empty preferences table.
func Save(path string, file File) error {
	data, err := toml.Marshal(file)
	if err != nil {
		return fmt.Errorf("encode configuration %q: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create configuration directory for %q: %w", path, err)
	}
	if err := writeFileAtomically(path, data, 0o600); err != nil {
		return fmt.Errorf("write configuration %q: %w", path, err)
	}
	return nil
}

// Update serializes one read-modify-write transaction across ChannelTerm
// processes. update receives the latest on-disk value while an adjacent lock
// file is held. Unrecognized fields reject the transaction before its callback
// runs. Returning an error from the callback leaves the configuration unchanged.
func Update(path string, update func(*File) error) error {
	return UpdateContext(context.Background(), path, update)
}

// UpdateContext is Update with cancellable lock acquisition. Cancellation before
// saving leaves existing contents intact; once atomic saving starts its result
// may be committed even if the caller stops waiting. Callers must not replay it.
func UpdateContext(ctx context.Context, path string, update func(*File) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if update == nil {
		return errors.New("configuration update function must not be nil")
	}
	return withConfigLock(ctx, path, 0o755, func() error {
		file, err := loadOrCreate(path, editSettings)
		if err != nil {
			return err
		}
		if err := update(&file); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return Save(path, file)
	})
}

// withConfigLock serializes local writers sharing a configuration path.
// The transaction checks cancellation before publishing its final value.
func withConfigLock(ctx context.Context, path string, directoryMode os.FileMode, transaction func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), directoryMode); err != nil {
		return fmt.Errorf("create configuration directory for %q: %w", path, err)
	}
	lock := flock.New(path + ".lock")
	defer func() { _ = lock.Close() }()
	locked, err := lock.TryLockContext(ctx, 25*time.Millisecond)
	if err != nil {
		return fmt.Errorf("lock configuration %q: %w", path, err)
	}
	if !locked {
		return errors.New("configuration lock was not acquired")
	}
	defer func() { _ = lock.Unlock() }()
	return transaction()
}

// writeFileAtomically replaces path only after a complete same-directory
// temporary file has reached stable storage. The rename is atomic where the
// operating system provides that guarantee; every platform avoids writing a
// partial new value directly over the previous file.
func writeFileAtomically(path string, data []byte, mode os.FileMode) (err error) {
	return writeTemporaryAndPublish(path, data, mode, os.Rename)
}

// writeTemporaryAndPublish flushes a complete file before the caller's final revision check and replacement.
func writeTemporaryAndPublish(path string, data []byte, mode os.FileMode, publish func(string, string) error) (err error) {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() {
		_ = temporary.Close()
		_ = os.Remove(temporaryPath)
	}()
	if err := temporary.Chmod(mode); err != nil {
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		return err
	}
	if err := temporary.Sync(); err != nil {
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := publish(temporaryPath, path); err != nil {
		return err
	}
	return syncDirectory(directory)
}

const defaultTemplate = "# ChannelTerm configuration.\n# Add named serial profiles before connecting without --port.\n\n[serial]\n# default = \"profile-name\"\n\n[connection]\n# default_policy = \"ask\"\n"
