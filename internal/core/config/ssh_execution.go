package config

import (
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/gofrs/flock"
)

// SSHExecutionOwner keeps independent connections of one local runtime under
// the same ownership. Its namespace is independent of a Host's catalog or
// credential directory. The zero value is ready to use; do not copy after use.
type SSHExecutionOwner struct {
	mu   sync.Mutex
	held map[string]*sshClaim
}

type sshClaim struct {
	lock *flock.Flock
	uses int
}

// Acquire reserves both the authenticated peer key and the actual network
// endpoint before any SSH shell or file subsystem is opened. The owner may
// acquire another reference. The last closed connection releases its claims.
func (o *SSHExecutionOwner) Acquire(peerKey, address string) (func() error, error) {
	if peerKey == "" || address == "" {
		return nil, errors.New("missing SSH peer identity")
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(base, "channelterm", "execution-owners")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	keys := []string{"ssh-key:" + peerKey, "ssh-address:" + address}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.held == nil {
		o.held = make(map[string]*sshClaim)
	}
	for i, key := range keys {
		if claim := o.held[key]; claim != nil {
			claim.uses++
			continue
		}
		lock, err := reserveExecutionKey(dir, key)
		if err != nil {
			return nil, errors.Join(err, o.releaseLocked(keys[:i]))
		}
		o.held[key] = &sshClaim{lock: lock, uses: 1}
	}
	return sync.OnceValue(func() error {
		o.mu.Lock()
		defer o.mu.Unlock()
		return o.releaseLocked(keys)
	}), nil
}

func (o *SSHExecutionOwner) releaseLocked(keys []string) error {
	var err error
	for _, key := range keys {
		claim := o.held[key]
		claim.uses--
		if claim.uses == 0 {
			err = errors.Join(err, claim.lock.Close())
			delete(o.held, key)
		}
	}
	return err
}
