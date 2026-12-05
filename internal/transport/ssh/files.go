package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"sync"
	"time"

	"github.com/pkg/sftp"
)

// FileInfo describes a remote entry without exposing SSH/SFTP backend types.
type FileInfo struct {
	Name     string      `json:"name"`
	Size     int64       `json:"size"`
	Mode     fs.FileMode `json:"mode"`
	Modified time.Time   `json:"modified"`
}

// FileStorage reports available allocation units and inodes from the peer.
// It is a snapshot, not a reservation. Zero TotalFiles means
// the server does not advertise an inode limit.
type FileStorage struct {
	AvailableBlocks uint64
	BlockSize       uint64
	AvailableFiles  uint64
	TotalFiles      uint64
}

// Storage queries the destination filesystem without creating anything. SFTP
// uses statvfs on the nearest existing ancestor. Managed SCP checks the existing
// parent with stat -f. Missing capacity information is an error.
func (f *Files) Storage(remote string) (FileStorage, error) {
	if f.sftp == nil {
		return f.scpStorage(remote)
	}
	if err := f.requireSFTP(); err != nil {
		return FileStorage{}, err
	}
	for {
		_, err := f.Stat(remote)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return FileStorage{}, err
		}
		parent := path.Dir(remote)
		if parent == remote {
			return FileStorage{}, err
		}
		remote = parent
	}
	v, err := f.sftp.StatVFS(remote)
	if err != nil {
		return FileStorage{}, fmt.Errorf("SFTP statvfs is required for capacity checks: %w", err)
	}
	return FileStorage{AvailableBlocks: v.Bavail, BlockSize: v.Frsize, AvailableFiles: v.Favail, TotalFiles: v.Files}, nil
}

// fileInfo rejects uint64 wire sizes that overflow the backend's int64 view
// before an application can open or truncate a local destination using them.
func fileInfo(info fs.FileInfo) (FileInfo, error) {
	if info.Size() < 0 {
		return FileInfo{}, fmt.Errorf("invalid SFTP file size for %q", info.Name())
	}
	return FileInfo{Name: info.Name(), Size: info.Size(), Mode: info.Mode(), Modified: info.ModTime()}, nil
}

// Files owns a dedicated SSH connection for file operations, never a PTY or
// terminal Session. Operations are caller-serialized. Close may run concurrently
// to interrupt blocked I/O; cancellation of the opening context also closes the
// connection. Call Close even after cancellation to join owned client workers.
type Files struct {
	client *liveClient
	sftp   *sftp.Client
	ctx    context.Context
	stop   func() bool
	done   chan struct{}
	once   sync.Once
	err    error
}

// OpenFiles authenticates a dedicated file connection. protocol is "sftp" or
// "scp". SFTP requests a subsystem; SCP opens an exec channel per transfer.
// Config.Timeout bounds setup while ctx bounds the complete file-client lifetime.
// The returned connection is not registered with the shared Session Manager.
func (t *Transport) OpenFiles(ctx context.Context, protocol string) (*Files, error) {
	if protocol != "sftp" && protocol != "scp" {
		return nil, errors.New("file protocol must be sftp or scp")
	}
	f := &Files{ctx: ctx, done: make(chan struct{})}
	client, err := t.open(ctx, func(client *liveClient) error {
		if protocol == "scp" {
			return nil
		}
		var err error
		f.sftp, err = sftp.NewClient(client.Client)
		if err != nil {
			return stageError("subsystem", fmt.Errorf("start SFTP subsystem: %w", err))
		}
		return nil
	})
	if err != nil {
		if f.sftp != nil {
			_ = f.sftp.Close()
		}
		return nil, err
	}
	f.client = client
	f.stop = context.AfterFunc(ctx, func() { _ = client.Close(); close(f.done) })
	if ctx.Err() != nil {
		_ = f.Close()
		return nil, ctx.Err()
	}
	return f, nil
}

// Close interrupts active file operations and releases their SSH client. A Session-bound
// client closes only its logical file channels.
// It is idempotent and safe to call concurrently with cancellation or I/O.
func (f *Files) Close() error {
	f.once.Do(func() {
		f.err = f.client.Close()
		if !f.stop() {
			<-f.done
		}
		if f.sftp != nil {
			_ = f.sftp.Close()
		}
		if errors.Is(f.err, net.ErrClosed) || errors.Is(f.err, io.EOF) {
			f.err = nil
		}
		f.err = errors.Join(f.err, f.client.failure())
	})
	return f.err
}

func (f *Files) requireSFTP() error {
	if err := f.ctx.Err(); err != nil {
		return err
	}
	if f.sftp == nil {
		return errors.New("operation requires SFTP")
	}
	return nil
}

// List returns the immediate children of a remote directory, including symlinks.
func (f *Files) List(path string) ([]FileInfo, error) {
	if f.sftp == nil {
		return f.scpList(path)
	}
	if err := f.requireSFTP(); err != nil {
		return nil, err
	}
	infos, err := f.sftp.ReadDirContext(f.ctx, path)
	if err != nil {
		return nil, err
	}
	result := make([]FileInfo, 0, len(infos))
	for _, info := range infos {
		entry, err := fileInfo(info)
		if err != nil {
			return nil, err
		}
		result = append(result, entry)
	}
	return result, nil
}

// Stat reports an entry itself, without following its final symlink.
func (f *Files) Stat(path string) (FileInfo, error) {
	if f.sftp == nil {
		return f.scpStat(path)
	}
	if err := f.requireSFTP(); err != nil {
		return FileInfo{}, err
	}
	info, err := f.sftp.Lstat(path)
	if err != nil {
		return FileInfo{}, err
	}
	return fileInfo(info)
}

// Mkdir creates exactly one remote directory; its parent must already exist.
func (f *Files) Mkdir(path string) error {
	if err := f.requireSFTP(); err != nil {
		return err
	}
	return f.sftp.Mkdir(path)
}

// Rename moves an entry. Replacement requires the server's POSIX rename
// extension; no delete-then-rename fallback risks destroying the destination.
func (f *Files) Rename(oldPath, newPath string, overwrite bool) error {
	if err := f.requireSFTP(); err != nil {
		return err
	}
	if overwrite {
		return f.sftp.PosixRename(oldPath, newPath)
	}
	return f.sftp.Rename(oldPath, newPath)
}

// RequirePOSIXRename checks for the server extension needed to replace a
// remote file without a delete-first fallback. Call before staging an upload.
func (f *Files) RequirePOSIXRename() error {
	if err := f.requireSFTP(); err != nil {
		return err
	}
	if version, ok := f.sftp.HasExtension("posix-rename@openssh.com"); !ok || version != "1" {
		return errors.New("safe upload replacement requires the SFTP POSIX rename extension")
	}
	return nil
}

// Remove removes a file/symlink, or an empty directory when directory is true.
// Recursive deletion is deliberately not implicit in either operation.
func (f *Files) Remove(path string, directory bool) error {
	if err := f.requireSFTP(); err != nil {
		return err
	}
	if directory {
		return f.sftp.RemoveDirectory(path)
	}
	info, err := f.sftp.Lstat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("rm requires a file or symlink; use rmdir for an empty directory")
	}
	return f.sftp.Remove(path)
}

// Open reads a remote file. The caller must close the handle before Files.Close.
func (f *Files) Open(path string) (io.ReadCloser, error) {
	if err := f.requireSFTP(); err != nil {
		return nil, err
	}
	return f.sftp.Open(path)
}

// Create creates a remote regular file, rejecting an existing path unless
// overwrite is explicitly requested. A failed transfer may leave partial bytes.
func (f *Files) Create(path string, overwrite bool) (io.WriteCloser, error) {
	if err := f.requireSFTP(); err != nil {
		return nil, err
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if overwrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	return f.sftp.OpenFile(path, flags)
}

// OpenResume opens a regular file without truncation and returns its current
// length. Existing must reflect the caller's explicit preflight: a missing new
// destination uses exclusive creation, and a missing existing one is an error.
// The caller compares the existing prefix before writing through the same handle.
// Concurrent remote writers are not excluded by SFTP and must be avoided.
func (f *Files) OpenResume(path string, existing bool) (io.ReadWriteCloser, int64, error) {
	if err := f.requireSFTP(); err != nil {
		return nil, 0, err
	}
	flags := os.O_RDWR | os.O_CREATE | os.O_EXCL
	if existing {
		flags = os.O_RDWR
	}
	file, err := f.sftp.OpenFile(path, flags)
	if err != nil {
		return nil, 0, err
	}
	info, err := file.Stat()
	if err == nil && (!info.Mode().IsRegular() || info.Size() < 0) {
		err = errors.New("resume destination must be a regular file with a valid size")
	}
	if err != nil {
		return nil, 0, errors.Join(err, file.Close())
	}
	return file, info.Size(), nil
}
