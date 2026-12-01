package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"
)

// ErrChannelOwned means another live registration holds the Channel or its verified peer.
var ErrChannelOwned = errors.New("Channel or device already has an execution owner")

// ClaimExecution reserves the Channel ID and its verified backend identity in this
// local catalog. The caller keeps the returned release function through cleanup.
// Lock files stay in place: unlinking one while another process is opening it
// would create independent locks for the same resource. Process exit drops the locks.
func (s ChannelCatalog) ClaimExecution(id, backend, peer string) (func() error, error) {
	if s.Path == "" || !channelIDPattern.MatchString(id) || peer == "" || (backend != "ssh" && backend != "serial") {
		return nil, errors.New("missing verified Channel execution identity")
	}
	dir := filepath.Join(filepath.Dir(s.Path), "channel-owners")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	var held []*flock.Flock
	release := func() error {
		var err error
		for _, lock := range held {
			err = errors.Join(err, lock.Close())
		}
		return err
	}
	for _, key := range []string{"channel:" + id, backend + ":" + peer} {
		lock, err := reserveExecutionKey(dir, key)
		if err != nil {
			return nil, errors.Join(err, release())
		}
		held = append(held, lock)
	}
	return release, nil
}

func reserveExecutionKey(dir, key string) (*flock.Flock, error) {
	name := fmt.Sprintf("%x.lock", sha256.Sum256([]byte(key)))
	lock := flock.New(filepath.Join(dir, name), flock.SetPermissions(0600))
	ok, err := lock.TryLock()
	if ok && err == nil {
		return lock, nil
	}
	if err == nil {
		err = ErrChannelOwned
	}
	return nil, errors.Join(err, lock.Close())
}
