package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/akira-init1/ChannelTerm/internal/core/session"

	"github.com/gofrs/flock"
)

var checkpointID = regexp.MustCompile(`^[a-f0-9]{24}$`)
var checkpointDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

// ErrCheckpointTarget reports missing or conflicting evidence on a manual transfer attempt.
var ErrCheckpointTarget = errors.New("checkpoint target cannot be verified")

// CheckpointTarget identifies the registration on an admitted file lease. An
// optional catalog ID represents an operator-confirmed binding. Neither grants access.
type CheckpointTarget struct {
	Registration string `json:"registration"`
	ChannelID    string `json:"channel_id,omitempty"`
}

func (t CheckpointTarget) valid() bool {
	if len(t.Registration) < 26 || len(t.Registration) > 128 || strings.Trim(t.Registration, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return false
	}
	return len(t.ChannelID) <= 128 && !strings.ContainsFunc(t.ChannelID, unicode.IsControl)
}

// Check compares the saved receipt with a newly admitted lease before device I/O.
func (t CheckpointTarget) Check(live CheckpointTarget) error {
	if !t.valid() || !live.valid() {
		return fmt.Errorf("%w: this operation requires a Host-issued registration identity", ErrCheckpointTarget)
	}
	if t.Registration == live.Registration || (t.ChannelID != "" && t.ChannelID == live.ChannelID) {
		return nil
	}
	return fmt.Errorf("%w: select the original Session or its explicitly rebound saved Channel", ErrCheckpointTarget)
}

// TransferCheckpoint describes a client-owned resumable copy. It contains no
// credentials or Session authority. Peer filters candidates by endpoint. Target
// identifies the admitted registration or the explicitly bound saved Channel.
// Directory transfers use an immutable tar snapshot; offsets count archive bytes.
type TransferCheckpoint struct {
	// Origin is client-retained provenance, not authenticated Host evidence or authority.
	// A resumed execution has a separate current initiator; this stays fixed.
	Origin       session.ClientIdentity   `json:"origin,omitzero"`
	Version      int                      `json:"version"`
	ID           string                   `json:"id"`
	Direction    string                   `json:"direction"`
	Kind         RemotePathKind           `json:"kind"`
	LocalPath    string                   `json:"local_path"`
	RemotePath   string                   `json:"remote_path"`
	Target       CheckpointTarget         `json:"target,omitzero"`
	Peer         string                   `json:"peer"`
	Wire         FileTransferWireEncoding `json:"wire"`
	Size         int64                    `json:"size"`
	SHA256       string                   `json:"sha256"`
	Offset       int64                    `json:"offset"`
	PrefixSHA256 string                   `json:"prefix_sha256"`
	// StorageBytes and StorageEntries retain the directory metadata scan for
	// capacity checks across resume. Zero entries identifies an older record.
	StorageBytes   int64 `json:"storage_bytes,omitempty"`
	StorageEntries int64 `json:"storage_entries,omitempty"`
	// Phase is preparing, transferring, publishing, or completed. Publishing is
	// durable before any final rename, so an uncertain rename is never replayed.
	Phase string `json:"phase"`
}

// CreateTransferCheckpoint snapshots uploads before device access. Downloads
// reserve a local record; remote discovery runs later under the caller's Lease.
// root must be a private, client-owned directory, not a device-supplied path.
func CreateTransferCheckpoint(ctx context.Context, root, direction, localPath, remotePath, peer string, target CheckpointTarget, wire FileTransferWireEncoding) (TransferCheckpoint, error) {
	var c TransferCheckpoint
	if err := ctx.Err(); err != nil {
		return c, err
	}
	if !target.valid() {
		return c, ErrCheckpointTarget
	}
	if direction != "send" && direction != "receive" {
		return c, errors.New("invalid resumable transfer direction")
	}
	if wire != FileTransferWireBase64 && wire != FileTransferWireRaw {
		return c, errors.New("invalid resumable transfer wire encoding")
	}
	if _, err := quoteRemotePath(remotePath); err != nil {
		return c, err
	}
	// Persistent jobs require absolute paths: a later shell may have another cwd.
	if remotePath[0] != '/' {
		return c, errors.New("resumable transfer requires an absolute device path")
	}
	localPath, err := filepath.Abs(localPath)
	if err != nil {
		return c, err
	}
	if err := privateTransferDirectory(root); err != nil {
		return c, err
	}
	var id [12]byte
	if _, err := rand.Read(id[:]); err != nil {
		return c, err
	}
	c = TransferCheckpoint{Version: 2, Target: target, ID: hex.EncodeToString(id[:]), Direction: direction, Kind: RemotePathFile, LocalPath: localPath, RemotePath: remotePath, Peer: peer, Wire: wire, Phase: "preparing", PrefixSHA256: emptyTransferDigest()}
	c.Origin = ClientIdentityFromContext(ctx)
	if !validCheckpointOrigin(c.Origin) {
		return c, errors.New("invalid checkpoint origin")
	}
	dir := filepath.Join(root, c.ID)
	if err := os.Mkdir(dir, 0700); err != nil {
		return c, err
	}
	// Only this freshly created random child is removed on setup failure.
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()
	if direction == "send" {
		info, err := os.Lstat(localPath)
		if err != nil {
			return c, err
		}
		footprint := transferFootprint{bytes: info.Size(), entries: 1}
		var plan directoryPlan
		if info.IsDir() {
			plan, err = makeDirectoryPlan(localPath)
			if err != nil {
				return c, err
			}
			footprint.bytes = plan.size
		}
		if err := checkLocalTransferSpace(dir, footprint); err != nil {
			return c, err
		}
		f, err := os.OpenFile(filepath.Join(dir, "payload"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return c, err
		}
		writer := &transferContextWriter{ctx: ctx, writer: f}
		if info.IsDir() {
			c.Kind = RemotePathDirectory
			c.StorageBytes, c.StorageEntries = plan.footprint().bytes, plan.footprint().entries
			err = plan.writeTo(writer)
		} else if info.Mode().IsRegular() {
			var source *os.File
			source, err = os.Open(localPath)
			if err == nil {
				_, err = io.Copy(writer, source)
				err = errors.Join(err, source.Close())
			}
		} else {
			err = ErrUnsupportedDirectoryEntry
		}
		if err == nil {
			err = f.Sync()
		}
		err = errors.Join(err, f.Close())
		if err != nil {
			return c, err
		}
		c.Size, c.SHA256, err = hashTransferFile(ctx, filepath.Join(dir, "payload"), -1)
		if err != nil {
			return c, err
		}
	}
	if err := saveTransferCheckpoint(dir, c); err != nil {
		return c, err
	}
	keep = true
	return c, nil
}

// ReadTransferCheckpoint loads a bounded, validated record without acquiring
// device authority. Mutating execution separately holds an OS-backed job lock.
func ReadTransferCheckpoint(root, id string) (TransferCheckpoint, error) {
	var c TransferCheckpoint
	if !checkpointID.MatchString(id) {
		return c, errors.New("invalid transfer checkpoint ID")
	}
	dir := filepath.Join(root, id)
	for _, p := range []string{root, dir} {
		info, err := os.Lstat(p)
		if err != nil {
			return c, err
		}
		if !info.IsDir() {
			return c, errors.New("checkpoint directory is not a real directory")
		}
	}
	p := filepath.Join(dir, "checkpoint.json")
	info, err := os.Lstat(p)
	if err != nil {
		return c, err
	}
	if !info.Mode().IsRegular() || info.Size() > 32768 {
		return c, errors.New("invalid checkpoint file")
	}
	f, err := os.Open(p)
	if err != nil {
		return c, err
	}
	data, err := io.ReadAll(io.LimitReader(f, 32769))
	err = errors.Join(err, f.Close())
	if err != nil {
		return c, err
	}
	if len(data) > 32768 {
		return c, errors.New("checkpoint file exceeds size limit")
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, err
	}
	if !validCheckpointOrigin(c.Origin) {
		return c, errors.New("invalid checkpoint origin")
	}
	if (c.Version != 1 && c.Version != 2) || (c.Version == 2 && !c.Target.valid()) || c.ID != id || (c.Direction != "send" && c.Direction != "receive") ||
		(c.Kind != RemotePathFile && c.Kind != RemotePathDirectory) || !filepath.IsAbs(c.LocalPath) ||
		len(c.LocalPath) > 4096 || len(c.Peer) > 8192 || c.RemotePath == "" || c.RemotePath[0] != '/' ||
		(c.Wire != FileTransferWireRaw && c.Wire != FileTransferWireBase64) || c.Size < 0 || c.Offset < 0 || c.Offset > c.Size || c.StorageBytes < 0 || c.StorageEntries < 0 ||
		(c.Offset != c.Size && c.Offset%FileTransferChunkSize != 0) || !checkpointDigest.MatchString(c.PrefixSHA256) {
		return c, errors.New("invalid transfer checkpoint")
	}
	if c.Version == 1 {
		// Addresses in older records cannot establish continuity, even if extra fields exist.
		c.Target = CheckpointTarget{}
	}
	if _, err := quoteRemotePath(c.RemotePath); err != nil {
		return c, err
	}
	switch c.Phase {
	case "preparing":
		if c.Offset != 0 {
			return c, errors.New("invalid preparing checkpoint")
		}
	case "transferring", "publishing", "completed":
		if !checkpointDigest.MatchString(c.SHA256) {
			return c, errors.New("invalid checkpoint digest")
		}
	default:
		return c, errors.New("invalid checkpoint phase")
	}
	return c, nil
}

// normalizeCheckpointEventMetadata keeps only bounded public checkpoint claims.
// The current initiator is supplied independently by the Host's lease authority.
func normalizeCheckpointEventMetadata(metadata map[string]any) error {
	if raw, present := metadata["checkpoint_id"]; present {
		id, ok := raw.(string)
		if !ok || !checkpointID.MatchString(id) {
			return errors.New("invalid checkpoint ID in transfer event")
		}
	}
	if raw, present := metadata["resumed"]; present {
		if _, ok := raw.(bool); !ok {
			return errors.New("invalid resumed flag in transfer event")
		}
	}
	if raw, present := metadata["checkpoint_origin"]; present {
		if _, ok := metadata["checkpoint_id"]; !ok {
			return errors.New("checkpoint origin requires checkpoint ID")
		}
		data, err := json.Marshal(raw)
		if err != nil || len(data) > 4096 {
			return errors.New("invalid checkpoint origin in transfer event")
		}
		var origin session.ClientIdentity
		if json.Unmarshal(data, &origin) != nil || !validCheckpointOrigin(origin) {
			return errors.New("invalid checkpoint origin in transfer event")
		}
		metadata["checkpoint_origin"] = origin
	}
	return nil
}

// validCheckpointOrigin bounds a local display claim; it never validates credentials.
func validCheckpointOrigin(c session.ClientIdentity) bool {
	if c.Kind != "" && c.Kind != "user" && c.Kind != "agent" && c.Kind != "unknown" {
		return false
	}
	for _, s := range []string{c.ID, c.Name, c.Kind, c.InstanceID, c.ParentInstanceID, c.OperationID, c.Entry, c.DeclaredEntry} {
		if len(s) > 128 || strings.ContainsFunc(s, unicode.IsControl) {
			return false
		}
	}
	return len(c.Entry) <= 32 && len(c.DeclaredEntry) <= 32
}

// ListTransferCheckpoints returns at most 128 incomplete jobs. Corrupt records
// fail closed rather than becoming path or process capabilities in a client.
func ListTransferCheckpoints(root string) ([]TransferCheckpoint, error) {
	result := []TransferCheckpoint{}
	directory, err := os.Open(root)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	for {
		entries, readErr := directory.ReadDir(128)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return nil, readErr
		}
		for _, entry := range entries {
			if !entry.IsDir() || !checkpointID.MatchString(entry.Name()) {
				continue
			}
			c, err := ReadTransferCheckpoint(root, entry.Name())
			// Snapshot creation publishes JSON only when it is complete. A running
			// or killed pre-checkpoint copy must not hide other recoverable jobs.
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("read transfer %s: %w", entry.Name(), err)
			}
			if c.Phase != "completed" {
				result = append(result, c)
			}
			if len(result) == 128 {
				return result, nil
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	return result, nil
}

func privateTransferDirectory(root string) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("transfer storage must be a real directory")
	}
	return nil
}

func lockTransferCheckpoint(root, id string) (*flock.Flock, error) {
	if _, err := ReadTransferCheckpoint(root, id); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(root, id, "lock")
	if info, err := os.Lstat(lockPath); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("invalid checkpoint lock")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	lock := flock.New(lockPath)
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		_ = lock.Close()
		return nil, errors.New("transfer checkpoint is already in use")
	}
	return lock, nil
}

func saveTransferCheckpoint(dir string, c TransferCheckpoint) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".checkpoint-*")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, "checkpoint.json"))
}

func emptyTransferDigest() string { sum := sha256.Sum256(nil); return hex.EncodeToString(sum[:]) }

// hashTransferFile rejects symlinks and hashes exactly limit bytes, or the whole
// regular file for -1. Read-only preflight runs before any remote append.
func hashTransferFile(ctx context.Context, path string, limit int64) (int64, string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, "", err
	}
	if !info.Mode().IsRegular() {
		return 0, "", errors.New("transfer payload is not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	if limit < 0 {
		limit = info.Size()
	}
	h := sha256.New()
	n, err := io.CopyN(&transferContextWriter{ctx: ctx, writer: h}, f, limit)
	return n, hex.EncodeToString(h.Sum(nil)), err
}

type transferContextWriter struct {
	ctx    context.Context
	writer io.Writer
}

func (w *transferContextWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.writer.Write(p)
}
