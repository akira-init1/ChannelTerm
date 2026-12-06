package mcp

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gofrs/flock"
)

// registryWriter serializes installer and management writes. os.Root confines
// publication, backups and cleanup to the selected user's registry directory.
type registryWriter struct {
	*os.Root
	lock *flock.Flock
}

func registryForWrite(dir string) (*registryWriter, error) {
	root, err := openRegistry(dir, true)
	if err != nil {
		return nil, err
	}
	const lockName = ".registry.lock"
	if info, statErr := root.Lstat(lockName); statErr == nil && !info.Mode().IsRegular() {
		root.Close()
		return nil, errors.New("registry lock must be an ordinary file")
	} else if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		root.Close()
		return nil, statErr
	}
	lock := flock.New(filepath.Join(dir, lockName))
	ok, err := lock.TryLock()
	if err != nil || !ok {
		root.Close()
		if err == nil {
			err = errors.New("another registry update is active")
		}
		return nil, err
	}
	return &registryWriter{root, lock}, nil
}
func (w *registryWriter) close() {
	w.lock.Close()
	w.Root.Close()
}

// publish syncs a sibling temporary file before making it visible. Hard-link
// publication gives new files exclusive creation without a check/rename race.
func (w *registryWriter) publish(path string, data []byte, replace bool) error {
	parent := filepath.Dir(path)
	if parent != "." {
		if err := w.Mkdir(parent, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		info, err := w.Lstat(parent)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("expected ordinary agent directory")
		}
	}
	temp := filepath.Join(parent, ".registry-"+rand.Text())
	f, err := w.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer w.Remove(temp)
	_, err = f.Write(data)
	err = errors.Join(err, f.Sync(), f.Close())
	if err != nil {
		return err
	}
	if !replace {
		return w.Link(temp, path)
	}
	return w.Rename(temp, path)
}

// replaceDefinition claims the exact directory entry before checking its bytes.
// An editor that saves during publication wins exclusive creation of the path.
// Leave the displaced file available if it cannot safely be returned.
func (w *registryWriter) replaceDefinition(path string, old, data []byte) error {
	pending := path + ".update"
	if err := w.Mkdir(pending, 0700); err != nil {
		return fmt.Errorf("inspect pending registry update %s: %w", pending, err)
	}
	defer w.Remove(pending) // Only an empty directory can be removed.
	previous := filepath.Join(pending, "previous")
	if err := w.Rename(path, previous); err != nil {
		return err
	}
	current, err := readResource(w.Root, previous)
	if err == nil && !bytes.Equal(current, old) {
		err = errors.New("definition changed during update")
	}
	// A nil replacement rolls back a file first created by this transaction.
	if err == nil && data != nil {
		err = w.publish(path, data, false)
	}
	if err != nil {
		if restore := w.Link(previous, path); restore != nil {
			return fmt.Errorf("%w; previous file preserved at %s", err, previous)
		}
	}
	if cleanup := w.Remove(previous); cleanup != nil {
		return errors.Join(err, fmt.Errorf("inspect %s: %w", previous, cleanup))
	}
	return err
}

func (w *registryWriter) writeDefinition(path string, old, data []byte, exists bool) error {
	if exists {
		return w.replaceDefinition(path, old, data)
	}
	if _, err := w.Lstat(path + ".update"); err == nil {
		return fmt.Errorf("inspect interrupted update at %s.update", path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return w.publish(path, data, false)
}

// AddDefinition creates a disabled, schema-shaped template and refuses any
// collision with bundled IDs or an existing directory.
func AddDefinition(dir, id, name, exe string) (string, error) {
	if !validID(id) {
		return "", errors.New("invalid Agent ID")
	}
	if _, err := manifests.ReadFile("registry/" + id + "/agent.json"); err == nil {
		return "", errors.New("Agent ID already bundled")
	}
	obj := map[string]any{
		"schemaVersion": 1, "id": id, "name": name, "executable": exe,
		"auth": []string{}, "operations": []string{}, "stdio": "manual",
		"commands": map[string][]string{"version": {"--version"}, "capability": {"--help"}},
	}
	data, err := json.Marshal(obj)
	if err != nil {
		return "", err
	}
	if _, err = decodeDefinition(id, data); err != nil {
		return "", err
	}
	obj["draft"] = true
	data, err = json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return "", err
	}
	w, err := registryForWrite(dir)
	if err != nil {
		return "", err
	}
	defer w.close()
	children, err := fs.ReadDir(w.FS(), ".")
	if err != nil {
		return "", err
	}
	for _, child := range children {
		if strings.EqualFold(child.Name(), id) {
			return "", fmt.Errorf("Agent directory %s already exists", id)
		}
	}
	if err := w.Mkdir(id, 0700); err != nil {
		return "", fmt.Errorf("create %s: %w", id, err)
	}
	path := filepath.Join(id, "agent.json")
	if err = w.publish(path, append(data, '\n'), false); err != nil {
		_ = w.Remove(id)
		return "", err
	}
	return filepath.Join(dir, path), nil
}

const baselinePath = ".install-baseline.json"

type registryBaseline struct {
	Version int               `json:"version"`
	Files   map[string]string `json:"files"`
}

func digestResource(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func (w *registryWriter) baseline() (registryBaseline, error) {
	var b registryBaseline
	data, err := readResource(w.Root, baselinePath)
	if errors.Is(err, fs.ErrNotExist) {
		return registryBaseline{1, map[string]string{}}, nil
	}
	if err != nil {
		return b, err
	}
	if uniqueJSON(data) != nil || json.Unmarshal(data, &b) != nil || b.Version != 1 || b.Files == nil {
		return registryBaseline{}, errors.New("invalid registry installation baseline")
	}
	for key, hash := range b.Files {
		id, suffix, found := strings.Cut(key, "/")
		if (key != "schema.json" && (!found || !validID(id) || suffix != "agent.json")) || len(hash) != 64 || strings.Trim(hash, "0123456789abcdef") != "" {
			return registryBaseline{}, errors.New("invalid registry installation baseline entry")
		}
	}
	return b, nil
}

func (w *registryWriter) saveBaseline(b registryBaseline) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return w.publish(baselinePath, append(data, '\n'), true)
}

// ExportDefinition writes an official definition. A confirmed reset retains
// the exact previous bytes in a uniquely named sibling before replacement.
func ExportDefinition(dir, id string, reset bool) (string, error) {
	if !validID(id) {
		return "", errors.New("invalid Agent ID")
	}
	key := id + "/agent.json"
	data, err := manifests.ReadFile("registry/" + key)
	if err != nil {
		return "", errors.New("no bundled definition for this ID")
	}
	w, err := registryForWrite(dir)
	if err != nil {
		return "", err
	}
	defer w.close()
	b, err := w.baseline()
	if err != nil {
		return "", err
	}
	path := filepath.FromSlash(key)
	old, err := readResource(w.Root, path)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if exists && !reset {
		return "", errors.New("definition exists; use registry reset to back up and replace it")
	}
	backup := ""
	if exists && !bytes.Equal(old, data) {
		backup = path + ".backup-" + rand.Text()
		if err = w.publish(backup, old, false); err != nil {
			return "", err
		}
	}
	if !exists || !bytes.Equal(old, data) {
		if err = w.writeDefinition(path, old, data, exists); err != nil {
			return "", err
		}
	}
	b.Files[key] = digestResource(data)
	if err = w.saveBaseline(b); err != nil {
		return "", fmt.Errorf("definition written, baseline update failed: %w", err)
	}
	message := filepath.Join(dir, path)
	if backup != "" {
		message += " (backup " + filepath.Join(dir, backup) + ")"
	}
	return message, nil
}

// SyncRegistry installs new bundled JSON and replaces only bytes matching the
// last successful installation. Unknown or invalid user data remains in place.
// A failed run can be retried: a stale baseline never authorizes overwriting a
// file with different bytes.
func SyncRegistry(dir string) (_ []string, returnErr error) {
	w, err := registryForWrite(dir)
	if err != nil {
		return nil, err
	}
	defer w.close()
	type change struct {
		path      string
		previous  []byte
		published string
		existed   bool
	}
	var changes []change
	// Recover completed publications on an ordinary write failure. If an
	// editor changed a file after publication, preserve the editor's bytes.
	defer func() {
		if returnErr == nil {
			return
		}
		for i := len(changes) - 1; i >= 0; i-- {
			c := changes[i]
			current, err := readResource(w.Root, c.path)
			if err == nil && digestResource(current) == c.published {
				if c.existed {
					err = w.replaceDefinition(c.path, current, c.previous)
				} else {
					err = w.replaceDefinition(c.path, current, nil)
				}
			}
			if err != nil {
				returnErr = errors.Join(returnErr, fmt.Errorf("restore %s: %w", c.path, err))
			}
		}
	}()
	b, baselineErr := w.baseline()
	var report []string
	if baselineErr != nil {
		b = registryBaseline{1, map[string]string{}}
		report = append(report, "Baseline unreadable; existing files preserved. Inspect "+filepath.Join(dir, baselinePath))
	}
	products, err := Products()
	if err != nil {
		return report, err
	}
	keys := []string{"schema.json"}
	official := map[string]bool{}
	for _, p := range products {
		keys = append(keys, p.ID+"/agent.json")
		official[p.ID] = true
	}
	for _, key := range keys {
		data, err := manifests.ReadFile("registry/" + key)
		if err != nil {
			return report, err
		}
		path := filepath.FromSlash(key)
		old, err := readResource(w.Root, path)
		exists := err == nil
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			report = append(report, key+": unreadable, preserved")
			continue
		}
		hash, tracked := b.Files[key]
		switch {
		case exists && !tracked:
			report = append(report, key+": no baseline, preserved")
			continue
		case exists && digestResource(old) != hash:
			report = append(report, key+": modified by user, preserved")
			continue
		case exists && bytes.Equal(old, data):
			report = append(report, key+": unchanged")
			continue
		}
		if err = w.writeDefinition(path, old, data, exists); err != nil {
			return report, fmt.Errorf("publish %s: %w", key, err)
		}
		b.Files[key] = digestResource(data)
		changes = append(changes, change{path, old, b.Files[key], exists})
		action := "initialized"
		if exists {
			action = "updated"
		}
		report = append(report, key+": "+action)
	}
	entries, err := LoadRegistry(dir)
	if err != nil {
		return report, err
	}
	for _, entry := range entries {
		if !official[entry.ID] {
			status := "custom, preserved"
			if _, retired := b.Files[entry.ID+"/agent.json"]; retired {
				status = "no longer bundled, preserved; review compatibility"
			}
			report = append(report, entry.ID+": "+status)
		}
		if entry.Problem != nil {
			report = append(report, fmt.Sprintf("%q: disabled: %s", entry.Path, entry.Problem))
		}
	}
	sort.Strings(report)
	if len(changes) > 0 && baselineErr == nil {
		if err := w.saveBaseline(b); err != nil {
			return report, fmt.Errorf("publish registry baseline: %w", err)
		}
	}
	return report, nil
}
