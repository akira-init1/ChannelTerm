package ssh

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
)

// scpMetadataCommand binds a normalized managed path once. Check searchable
// ancestors without following links. Like the subsequent SCP operations these
// checks cannot reserve a name against another process changing the namespace.
func scpMetadataCommand(remote, operation string) (string, error) {
	if !path.IsAbs(remote) || path.Clean(remote) != remote || remote == "/" {
		return "", errors.New("SCP metadata requires an absolute normalized child path")
	}
	q, err := scpPath(remote)
	if err != nil {
		return "", err
	}
	const guard = `; a=${p%/*}; while [ -n "$a" ]; do [ ! -L "$a" ] && [ -d "$a" ] && [ -x "$a" ] || exit 1; a=${a%/*}; done; `
	return "p=" + q + guard + operation, nil
}

const scpStatFormat = "LC_ALL=C stat -c '%f %s'"

func (f *Files) scpStat(remote string) (FileInfo, error) {
	command, err := scpMetadataCommand(remote, `if [ ! -e "$p" ] && [ ! -L "$p" ]; then printf missing; else `+scpStatFormat+` "$p"; fi`)
	if err != nil {
		return FileInfo{}, err
	}
	out, err := f.runFileCheck(command)
	if err != nil {
		return FileInfo{}, fmt.Errorf("SCP entry check requires searchable directories and stat -c: %w", err)
	}
	if out == "missing" {
		return FileInfo{}, fs.ErrNotExist
	}
	return parseSCPStat(path.Base(remote), out)
}

// POSIX stat mode bits differ from Go's fs.FileMode type bits. Only a
// regular file or directory may enter a manifest. Keep links and all other
// special objects distinguishable from regular files, including dangling links.
func parseSCPStat(name, out string) (FileInfo, error) {
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return FileInfo{}, errors.New("invalid SCP entry metadata")
	}
	raw, err := strconv.ParseUint(fields[0], 16, 16)
	if err != nil {
		return FileInfo{}, errors.New("invalid SCP entry mode")
	}
	size, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || size < 0 {
		return FileInfo{}, errors.New("invalid SCP entry size")
	}
	mode := fs.FileMode(raw & 0777)
	switch raw & 0170000 {
	case 0100000:
	case 0040000:
		mode |= fs.ModeDir
	case 0120000:
		mode |= fs.ModeSymlink
	default:
		mode |= fs.ModeIrregular
	}
	return FileInfo{Name: name, Mode: mode, Size: size}, nil
}

func (f *Files) scpList(remote string) ([]FileInfo, error) {
	// NUL separates each literal basename from its metadata. Validate even
	// names supplied by a hostile peer before joining them to a parent path.
	const list = `[ ! -L "$p" ] && cd "$p" && [ -r . ] && [ -x . ] || exit 1
n=0
for e in ./* ./.[!.]* ./..?*; do
    [ -e "$e" ] || [ -L "$e" ] || continue
    n=$((n+1)); [ "$n" -le 10000 ] || exit 1
    printf '%s\0' "${e#./}" && ` + scpStatFormat + ` "$e" || exit 1
done`
	command, err := scpMetadataCommand(remote, list)
	if err != nil {
		return nil, err
	}
	out, err := f.runFileCheckLimit(command, 4<<20)
	if err != nil {
		return nil, fmt.Errorf("SCP directory metadata: %w", err)
	}
	return parseSCPList(out)
}

func parseSCPList(out string) ([]FileInfo, error) {
	var entries []FileInfo
	for out != "" {
		name, rest, ok := strings.Cut(out, "\x00")
		if !ok || !ValidFileName(name) || len(entries) >= 10000 {
			return nil, errors.New("invalid or oversized SCP directory listing")
		}
		attr, tail, ok := strings.Cut(rest, "\n")
		if !ok {
			return nil, errors.New("incomplete SCP directory metadata")
		}
		info, err := parseSCPStat(name, attr)
		if err != nil {
			return nil, err
		}
		entries = append(entries, info)
		out = tail
	}
	return entries, nil
}

func (f *Files) scpStorage(remote string) (FileStorage, error) {
	// SCP creates the final entry in an existing parent. The four counters
	// correspond to the capacity check used for POSIX serial targets.
	command, err := scpMetadataCommand(remote, `d=${p%/*}; LC_ALL=C stat -f -c '%a %S %d %c' "${d:-/}"`)
	if err != nil {
		return FileStorage{}, err
	}
	out, err := f.runFileCheck(command)
	if err != nil {
		return FileStorage{}, fmt.Errorf("SCP capacity check requires stat -f -c: %w", err)
	}
	fields := strings.Fields(out)
	if len(fields) != 4 {
		return FileStorage{}, errors.New("invalid SCP filesystem metadata")
	}
	var storage FileStorage
	for i, p := range []*uint64{&storage.AvailableBlocks, &storage.BlockSize, &storage.AvailableFiles, &storage.TotalFiles} {
		if i >= 2 && fields[i] == "-1" {
			*p = ^uint64(0)
			continue
		}
		*p, err = strconv.ParseUint(fields[i], 10, 64)
		if err != nil {
			return FileStorage{}, errors.New("invalid SCP filesystem counter")
		}
	}
	return storage, nil
}
