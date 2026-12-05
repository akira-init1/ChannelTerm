package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// ProfileOrigin records the profile and resolved connection settings declared
// by an opener. It is display metadata, never a resource or grant selector.
type ProfileOrigin string

// ID returns the saved profile identifier portion of an origin.
func (o ProfileOrigin) ID() string {
	id, _, _ := strings.Cut(string(o), "@")
	return id
}

// Valid accepts an absent origin or a bounded identifier and settings digest.
func (o ProfileOrigin) Valid(protocol string) bool {
	if o == "" {
		return true
	}
	id, stamp, ok := strings.Cut(string(o), "@")
	prefix := "CP-" + protocol + "-"
	if !ok || !strings.HasPrefix(id, prefix) || !profileIDSuffix.MatchString(strings.TrimPrefix(id, prefix)) || len(stamp) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(stamp)
	return err == nil && stamp == strings.ToLower(stamp)
}

// Origin returns an observation of a fully resolved serial profile. Renaming
// a profile or changing its presentation does not alter its wire settings.
func (p SerialConnection) Origin() ProfileOrigin {
	id := p.ID
	p.ProfileHeader = ProfileHeader{}
	return profileOrigin(id, p)
}

// Origin returns an observation of a fully resolved SSH profile. The digest
// includes login options and path references, never the contents of key files.
func (p SSHConnection) Origin() ProfileOrigin {
	id := p.ID
	p.ProfileHeader = ProfileHeader{}
	return profileOrigin(id, p)
}

func profileOrigin(id string, settings any) ProfileOrigin {
	if id == "" {
		return ""
	}
	// Connection settings contain only JSON string, integer, boolean and list fields.
	data, err := json.Marshal(settings)
	if err != nil {
		return ""
	}
	stamp := sha256.Sum256(data)
	return ProfileOrigin(id + "@" + hex.EncodeToString(stamp[:]))
}
