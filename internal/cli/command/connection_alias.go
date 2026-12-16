package command

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

var aliasPattern = regexp.MustCompile("^[\\p{L}\\p{N}_][\\p{L}\\p{N}_.-]*$")
var sessionAliasPattern = regexp.MustCompile("(?i)^(SER|SSH)-[0-9]+$")

func validateConnectionAlias(name string, serial bool) error {
	if len(name) > 128 || !aliasPattern.MatchString(name) {
		return errors.New("use letters, numbers, _ and internal dots or hyphens (128 bytes max)")
	}
	if name == "list" || (!serial && name == "key") || sessionAliasPattern.MatchString(name) || (serial && isNativeSerialTarget(name)) {
		return fmt.Errorf("%q is reserved, choose another alias", name)
	}
	return nil
}

// An alias always resolves to one exact account, host and port. Login still
// uses the normal trust checks and current key binding for that endpoint.
func resolveSSHArgument(arg string, port *int, label *string, portSet bool) (string, string, error) {
	if user, host, ok := strings.Cut(arg, "@"); ok {
		if user == "" || host == "" {
			return "", "", errors.New("SSH destination must be USER@HOST")
		}
		return user, host, nil
	}
	if err := validateConnectionAlias(arg, false); err != nil {
		return "", "", err
	}
	file, err := overviewSources().readConfig("")
	if err != nil {
		return "", "", err
	}
	endpoint, ok := file.SSH.Aliases[arg]
	if !ok {
		return "", "", fmt.Errorf("SSH destination must be USER@HOST or a saved alias (unknown %q, see cterm ssh list)", arg)
	}
	user, host, p, err := (app.SSHInventoryTarget{Endpoint: endpoint}).Destination()
	if err != nil {
		return "", "", fmt.Errorf("invalid SSH alias %q in [ssh.aliases]: %w", arg, err)
	}
	if portSet && *port != p {
		return "", "", fmt.Errorf("alias %q uses port %d, specify USER@HOST to select a different port", arg, p)
	}
	*port = p
	if *label == "" {
		*label = arg
	}
	return user, host, nil
}

// Include alias-only destinations without treating them as key bindings.
func sshInventoryAliases(settings config.SSH) (map[string][]string, error) {
	names := make(map[string][]string)
	var problems []error
	for _, name := range slices.Sorted(maps.Keys(settings.Aliases)) {
		target := app.SSHInventoryTarget{Endpoint: settings.Aliases[name]}
		if err := validateConnectionAlias(name, false); err != nil {
			problems = append(problems, fmt.Errorf("invalid SSH alias %q: %w", name, err))
			continue
		}
		if _, _, _, err := target.Destination(); err != nil {
			problems = append(problems, fmt.Errorf("invalid destination for %q in [ssh.aliases]", name))
			continue
		}
		names[target.Endpoint] = append(names[target.Endpoint], name)
	}
	return names, errors.Join(problems...)
}

func (info connectionInfo) isSerial() bool {
	return info.serial != nil || info.transport == "serial"
}

func (info connectionInfo) changeName(ctx context.Context, name string) error {
	if err := validateConnectionAlias(name, info.isSerial()); err != nil {
		return err
	}
	if info.private {
		return nil
	}
	if info.rename != nil {
		return info.rename(name)
	}
	host, err := localSSHHostEndpoint(info.endpoint)
	if err != nil || info.id == "" {
		return errors.New("renaming requires the local Session Host")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err = localHostRequest(ctx, host.Host, sshSetupMessage{Kind: "session-label", MCPPath: host.EscapedPath(), SessionID: info.id, Reference: info.reference, Label: name})
	if err != nil {
		return fmt.Errorf("rename failed, check the local Host version: %w", err)
	}
	return nil
}

type profileReview struct {
	path          string
	file          config.File
	saved, exists bool
	previous, key string
}

func (info connectionInfo) savedEncoding(file config.File, name string) string {
	var value string
	if info.isSerial() {
		value = file.Preferences.SerialEncoding[name]
	} else {
		value = file.Preferences.SSHEncoding[name]
	}
	if value == "" {
		return "UTF-8"
	}
	if item := findEncoding(value); item != nil {
		return item.name
	}
	return value
}

// An explicit alias can differ from the live label when the Host reuses an
// existing Session. Never infer a local codec from a label alone.
func (info connectionInfo) withEncoding(profile string) connectionInfo {
	info.encoding = "UTF-8"
	if profile == "" {
		profile = info.name
	}
	if profile == "" {
		return info
	}
	path := info.configPath
	if path == "" {
		var err error
		path, err = config.DefaultPath()
		if err != nil {
			return info
		}
	}
	file, err := config.Load(path)
	if err != nil {
		return info
	}
	if info.isSerial() {
		if file.Serial.Profiles[profile].Port != info.target {
			return info
		}
	} else if file.SSH.Aliases[profile] != info.target {
		return info
	}
	if item := findEncoding(info.savedEncoding(file, profile)); item != nil {
		info.encoding = item.name
	}
	return info
}

func reviewProfile(info connectionInfo) (profileReview, error) {
	path := info.configPath
	if path == "" {
		var err error
		path, err = config.DefaultPath()
		if err != nil {
			return profileReview{}, err
		}
	}
	file, err := config.Load(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return profileReview{}, err
	}
	review := profileReview{path: path, file: file}
	if info.isSerial() {
		if info.serial == nil || info.serial.Port != info.target {
			return profileReview{}, errors.New("serial settings unavailable, check the local Host version")
		}
		if _, ok := file.Serial.Profiles[info.name]; ok {
			old, err := file.ResolveSerial(info.name)
			if err != nil {
				return profileReview{}, err
			}
			review.exists = true
			review.saved = old == *info.serial
			review.previous = fmt.Sprintf("%s  %d", old.Port, old.BaudRate)
		}
	} else {
		if _, _, _, err := (app.SSHInventoryTarget{Endpoint: info.target}).Destination(); err != nil {
			return profileReview{}, err
		}
		review.previous, review.exists = file.SSH.Aliases[info.name]
		review.saved = review.exists && review.previous == info.target
		review.key = "default"
		if key, bound := file.SSH.IdentityName(info.target); bound {
			review.key = key
		}
	}
	if review.exists {
		previous := info.savedEncoding(file, info.name)
		review.saved = review.saved && previous == info.encoding
		if previous != info.encoding {
			review.previous += "  " + previous
		}
	}
	return review, nil
}

func (r profileReview) save(info connectionInfo) error {
	if err := validateConnectionAlias(info.name, info.isSerial()); err != nil {
		return err
	}
	if info.isSerial() {
		if info.serial == nil {
			return errors.New("serial settings unavailable")
		}
		return config.StoreReviewedSerialProfile(r.path, info.name, *info.serial, info.encoding, r.file)
	}
	return config.StoreSSHAlias(r.path, info.name, info.target, info.encoding, r.file)
}
