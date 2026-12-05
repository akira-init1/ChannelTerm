package config

import (
	"context"
	"errors"
)

// TransferPreferences controls how local clients select directory transfers.
// An omitted DirectoryMode means ask; it does not authorize a transfer.
type TransferPreferences struct {
	DirectoryMode string `toml:"directory_mode,omitempty"`
}

// Mode resolves the omitted preference and rejects unsupported values.
func (p TransferPreferences) Mode() (string, error) {
	switch p.DirectoryMode {
	case "", "ask":
		return "ask", nil
	case "tar", "files":
		return p.DirectoryMode, nil
	default:
		return "", errors.New("file_transfer.directory_mode must be ask, tar or files")
	}
}

// LoadTransferPreferences reads a local client preference without creating a
// file. Empty path selects the platform default; missing files resolve to ask.
func LoadTransferPreferences(path string) (TransferPreferences, error) {
	if path == "" {
		var err error
		path, err = DefaultPath()
		if err != nil {
			return TransferPreferences{}, err
		}
	}
	file, err := ReadDefaults(path)
	if err != nil || file.FileTransfer.DirectoryMode == nil {
		return TransferPreferences{}, err
	}
	return TransferPreferences{DirectoryMode: *file.FileTransfer.DirectoryMode}, nil
}

// SaveTransferPreferences edits the ordinary transfer preference in a checked transaction.
func SaveTransferPreferences(ctx context.Context, path string, preference TransferPreferences) error {
	current, err := ReadDefaults(path)
	if err != nil {
		return err
	}
	_, err = UpdateDefaults(ctx, path, current.Revision, func(d *UserDefaults) error { d.FileTransfer.DirectoryMode = &preference.DirectoryMode; return nil })
	return err
}
