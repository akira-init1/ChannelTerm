package ssh

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// HostKey is the non-secret identity displayed for an SSH server.
// Address uses OpenSSH's normalized host/port form; Fingerprint uses SHA256.
// Adapters approve this identity, never supply replacement key material.
type HostKey struct {
	Address     string
	Algorithm   string
	Fingerprint string
	// PreviousFingerprint identifies the single stored key being replaced.
	// It is empty for first-use confirmation.
	PreviousFingerprint string
}

// ChangedHostKey reports whether verification failed against an existing trust record.
func ChangedHostKey(err error) bool {
	var mismatch *knownhosts.KeyError
	return errors.As(err, &mismatch) && len(mismatch.Want) > 0
}

// UnknownHostKey reports that the server offered a key for an unrecognized destination.
func UnknownHostKey(err error) bool {
	var keyError *knownhosts.KeyError
	return errors.As(err, &keyError) && len(keyError.Want) == 0
}

// loadHostKeyAuthorities snapshots the marker metadata omitted from KnownKey.
// Line numbers and key bytes tie hints to matching verifier records, so a CA
// for another host cannot promote certificates here. Verification remains
// authoritative even if the file changes between the two construction reads.
func loadHostKeyAuthorities(path string) (map[int]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	authorities := make(map[int]string)
	scanner := bufio.NewScanner(file)
	for line := 1; scanner.Scan(); line++ {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 || fields[0] != "@cert-authority" {
			continue
		}
		key, err := base64.StdEncoding.DecodeString(fields[3])
		if err != nil {
			return nil, err
		}
		authorities[line] = string(key)
	}
	return authorities, scanner.Err()
}

// preferredHostKeyAlgorithms asks the existing trust snapshot for matching
// records. Its KeyError retains hostname, port, wildcard and hash matching;
// the empty probe cannot equal a parsed key and never verifies a signature.
// These are negotiation hints only: checkHostKey still validates the real key.
func preferredHostKeyAlgorithms(verify gossh.HostKeyCallback, authorities map[int]string, host string, remote net.Addr) []string {
	var mismatch *knownhosts.KeyError
	if !errors.As(verify(host, remote, hostKeyProbe{}), &mismatch) {
		return nil
	}
	trusted := make(map[string]bool)
	trustedAuthority := false
	for _, known := range mismatch.Want {
		if authorities[known.Line] == string(known.Key.Marshal()) {
			trustedAuthority = true
		} else {
			trusted[known.Key.Type()] = true
		}
	}
	// A matching authority can certify any supported host-key type. Without
	// one, prefer raw keys so unknown hosts can reach explicit confirmation
	// instead of failing certificate validation before the adapter can prompt.
	algorithms := append(gossh.SupportedAlgorithms().HostKeys, gossh.InsecureAlgorithms().HostKeys...)
	var certificates, preferred, remaining []string
	for _, algorithm := range algorithms {
		keyType := algorithm
		if algorithm == gossh.KeyAlgoRSASHA256 || algorithm == gossh.KeyAlgoRSASHA512 {
			keyType = gossh.KeyAlgoRSA
		}
		switch {
		case strings.HasSuffix(algorithm, "-cert-v01@openssh.com"):
			certificates = append(certificates, algorithm)
		case trusted[keyType]:
			preferred = append(preferred, algorithm)
		default:
			remaining = append(remaining, algorithm)
		}
	}
	// Retain other algorithms so an unavailable trusted key is still diagnosed
	// by the verifier as a mismatch.
	if trustedAuthority {
		return append(append(certificates, preferred...), remaining...)
	}
	return append(append(preferred, remaining...), certificates...)
}

// hostKeyProbe requests the callback's matching records without supplying a
// real key. It is used only for lookup, never as a negotiated server identity.
type hostKeyProbe struct{}

// Type returns no real SSH algorithm for the lookup-only probe.
func (hostKeyProbe) Type() string { return "" }

// Marshal cannot match any nonempty, parsed known_hosts key encoding.
func (hostKeyProbe) Marshal() []byte { return nil }

// Verify rejects every signature; the lookup path must never authenticate.
func (hostKeyProbe) Verify([]byte, *gossh.Signature) error {
	return errors.New("host-key lookup probe cannot verify signatures")
}

func (t *Transport) checkHostKey(ctx context.Context, budget *setupBudget, host string, remote net.Addr, key gossh.PublicKey) error {
	err := t.verifyHostKey(host, remote, key)
	var mismatch *knownhosts.KeyError
	if !errors.As(err, &mismatch) {
		return err
	}
	display := HostKey{Address: knownhosts.Normalize(host), Algorithm: key.Type(), Fingerprint: gossh.FingerprintSHA256(key)}
	confirm := t.config.ConfirmHostKey
	var replacement *hostKeyReplacement
	if len(mismatch.Want) > 0 {
		confirm = t.config.ConfirmChangedHostKey
		if _, certificate := key.(*gossh.Certificate); certificate || confirm == nil || len(mismatch.Want) != 1 {
			return err
		}
		known := mismatch.Want[0]
		if _, certificate := known.Key.(*gossh.Certificate); certificate {
			return err
		}
		replacement, err = prepareHostKeyReplacement(t.config.KnownHostsPath, display.Address, known, key)
		if err != nil {
			return err
		}
		display.PreviousFingerprint = gossh.FingerprintSHA256(known.Key)
	}
	if confirm == nil {
		return err
	}
	budget.pause()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	approved, promptErr := confirm(ctx, display)
	budget.resume()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if promptErr != nil {
		return fmt.Errorf("confirm SSH host key: %w", promptErr)
	}
	if !approved {
		return fmt.Errorf("SSH host key not trusted: %w", mismatch)
	}
	return saveHostKey(ctx, t.config.KnownHostsPath, host, remote, key, replacement)
}

// saveHostKey rechecks under an interprocess lock after user interaction.
// Another ChannelTerm process may have trusted a different key while the prompt
// was open. Only replace the file snapshot covered by an explicit approval.
func saveHostKey(ctx context.Context, path, host string, remote net.Addr, key gossh.PublicKey, replacement *hostKeyReplacement) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create SSH trust directory: %w", err)
	}
	lock := flock.New(path + ".lock")
	locked, err := lock.TryLockContext(ctx, 25*time.Millisecond)
	if err != nil {
		return fmt.Errorf("lock SSH known_hosts: %w", err)
	}
	if !locked {
		return errors.New("SSH known_hosts lock unavailable")
	}
	defer lock.Close()
	verify, err := knownhosts.New(path)
	if err == nil {
		err = verify(host, remote, key)
		if err == nil {
			return nil
		}
		if replacement != nil {
			var current *knownhosts.KeyError
			if errors.As(err, &current) && len(current.Want) == 1 && current.Want[0].Line == replacement.line && gossh.FingerprintSHA256(current.Want[0].Key) == replacement.oldFingerprint {
				return replacement.save(ctx, path, host, remote, key)
			}
			return fmt.Errorf("SSH known_hosts changed during confirmation: %w", err)
		}
		if !UnknownHostKey(err) {
			return fmt.Errorf("SSH known_hosts changed during confirmation: %w", err)
		}
	} else if replacement != nil || !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reload SSH known_hosts: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0600)
	if err != nil {
		return fmt.Errorf("save SSH known_hosts: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	line := knownhosts.Line([]string{host}, key) + "\n"
	if info.Size() > 0 {
		var last [1]byte
		if _, err := file.ReadAt(last[:], info.Size()-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			line = "\n" + line
		}
	}
	if n, err := io.WriteString(file, line); err != nil {
		return fmt.Errorf("save SSH known_hosts: %w", err)
	} else if n != len(line) {
		return io.ErrShortWrite
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync SSH known_hosts: %w", err)
	}
	return nil
}
