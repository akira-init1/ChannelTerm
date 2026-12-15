package ssh

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Keep the address (including a hashed address), comments and line endings
// exactly as written. The backend identifies which record matches this peer.
var rawHostRecord = regexp.MustCompile(`^([ \t]*)([^ \t]+)([ \t]+)([^ \t]+)([ \t]+)([^ \t\r\n]+)`)

type hostKeyReplacement struct {
	original, updated string
	oldFingerprint    string
	line              int
}

func prepareHostKeyReplacement(path, address string, known knownhosts.KnownKey, key gossh.PublicKey) (*hostKeyReplacement, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read SSH trust record: %w", err)
	}
	original := string(data)
	lines := strings.SplitAfter(original, "\n")
	if known.Line < 1 || known.Line > len(lines) {
		return nil, errors.New("SSH trust record changed before confirmation")
	}
	line := lines[known.Line-1]
	fields := rawHostRecord.FindStringSubmatch(line)
	if fields == nil || strings.ContainsAny(fields[2], "*?!,") || (fields[2] != address && !strings.HasPrefix(fields[2], "|1|")) ||
		fields[4] != known.Key.Type() || fields[6] != base64.StdEncoding.EncodeToString(known.Key.Marshal()) {
		return nil, errors.New("SSH key mismatch: only a single host-specific public key record can be replaced")
	}
	lines[known.Line-1] = fields[1] + fields[2] + fields[3] + key.Type() + fields[5] +
		base64.StdEncoding.EncodeToString(key.Marshal()) + line[len(fields[0]):]
	return &hostKeyReplacement{original: original, updated: strings.Join(lines, ""), line: known.Line, oldFingerprint: gossh.FingerprintSHA256(known.Key)}, nil
}

// save runs under the same lock as first-use writes. Prepare and verify the
// complete replacement before publishing it, so no reader sees a missing key.
func (r *hostKeyReplacement) save(ctx context.Context, path, host string, remote net.Addr, key gossh.PublicKey) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0200 == 0 {
		return errors.New("SSH key replacement requires a writable regular trust file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if string(data) != r.original {
		return errors.New("SSH known_hosts changed during confirmation; reconnect to review the current record")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".known_hosts-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.WriteString(r.updated); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	verify, err := knownhosts.New(file.Name())
	if err != nil {
		return err
	}
	if err := verify(host, remote, key); err != nil {
		return fmt.Errorf("verify replacement SSH key: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return publishHostKeyFile(file.Name(), path)
}
