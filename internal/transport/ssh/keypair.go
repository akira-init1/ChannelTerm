package ssh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
	gossh "golang.org/x/crypto/ssh"
)

// SetupKey creates or imports a managed login identity, or returns its existing
// public key. An existing private key is never replaced. A missing public half
// is recovered from the private key. An import retains the original encryption.
func SetupKey(ctx context.Context, path, source string, passphrase func(context.Context, string) ([]byte, error)) ([]byte, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("SSH identities path must be a directory")
	}
	if err := protectIdentityPath(dir, true); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(dir, ".setup.lock"))
	locked, err := lock.TryLockContext(ctx, 50*time.Millisecond)
	if err != nil {
		return nil, err
	}
	if !locked {
		return nil, errors.New("could not lock SSH identities directory")
	}
	defer lock.Close()

	privateExists, err := regularKeyExists(path)
	if err != nil {
		return nil, err
	}
	publicExists, err := regularKeyExists(path + ".pub")
	if err != nil {
		return nil, err
	}
	if publicExists && !privateExists {
		return nil, errors.New("public key exists without its private key; refusing to replace it")
	}
	if source != "" && privateExists {
		return nil, errors.New("managed identity already exists; choose a different --name")
	}
	var data []byte
	switch {
	case privateExists:
		if err = protectIdentityPath(path, false); err != nil {
			return nil, err
		}
		data, err = os.ReadFile(path)
	case source != "":
		info, statErr := os.Stat(source)
		if statErr != nil {
			return nil, statErr
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("import source must be a regular private-key file")
		}
		data, err = os.ReadFile(source)
	default:
		data, err = generateIdentity()
	}
	if err != nil {
		return nil, err
	}
	defer clear(data)
	displayPath := source
	if displayPath == "" {
		displayPath = path
	}
	key, err := identityPublicKey(ctx, data, displayPath, passphrase)
	if err != nil {
		return nil, err
	}
	pub := gossh.MarshalAuthorizedKey(key)
	if publicExists {
		existing, err := os.ReadFile(path + ".pub")
		if err != nil {
			return nil, err
		}
		parsed, _, _, rest, err := gossh.ParseAuthorizedKey(existing)
		if err != nil || len(bytes.TrimSpace(rest)) != 0 || !bytes.Equal(parsed.Marshal(), key.Marshal()) {
			return nil, errors.New("managed public and private keys do not match; existing files preserved")
		}
		return pub, nil
	}
	if !privateExists {
		if err := publishIdentityFile(path, data); err != nil {
			return nil, err
		}
	}
	if err := publishIdentityFile(path+".pub", pub); err != nil {
		return nil, err
	}
	return pub, nil
}

func regularKeyExists(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("expected a regular key file at %q", path)
	}
	return true, nil
}

func generateIdentity() ([]byte, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := gossh.MarshalPrivateKey(key, "ChannelTerm")
	if err != nil {
		return nil, err
	}
	defer clear(block.Bytes)
	return pem.EncodeToMemory(block), nil
}

func identityPublicKey(ctx context.Context, data []byte, source string, passphrase func(context.Context, string) ([]byte, error)) (gossh.PublicKey, error) {
	signer, err := gossh.ParsePrivateKey(data)
	if err == nil {
		return signer.PublicKey(), nil
	}
	var locked *gossh.PassphraseMissingError
	if !errors.As(err, &locked) {
		return nil, fmt.Errorf("parse SSH private key: %w", err)
	}
	if locked.PublicKey != nil {
		return locked.PublicKey, nil
	}
	if passphrase == nil {
		return nil, errors.New("this encrypted key format requires a local terminal to derive the public key")
	}
	secret, err := passphrase(ctx, source)
	if err != nil {
		return nil, err
	}
	defer clear(secret)
	signer, err = gossh.ParsePrivateKeyWithPassphrase(data, secret)
	if err != nil {
		return nil, fmt.Errorf("unlock SSH identity: %w", err)
	}
	return signer.PublicKey(), nil
}

// Publish a complete file without replacing any destination. If the second
// publication fails, a later setup can regenerate the public half.
func publishIdentityFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".key-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := protectIdentityPath(tmp.Name(), false); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Link(tmp.Name(), path)
}
