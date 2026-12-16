package config

import "errors"

// Preferences contains user-owned presentation preferences.
//
// Encoding names are keyed by alias in separate namespaces. They never enter
// connection resolution, a Transport, or shared Session metadata.
type Preferences struct {
	SerialEncoding map[string]string `toml:"serial_encoding,omitempty"`
	SSHEncoding    map[string]string `toml:"ssh_encoding,omitempty"`
}

// DefaultPreferences returns the default user preferences.
func DefaultPreferences() Preferences {
	return Preferences{}
}

// Write the preference in the same locked document edit as its alias. A
// changed encoding invalidates a review even if the endpoint is unchanged.
func (d *tomlDocument) setEncoding(section, name, encoding string, current *map[string]string, reviewed map[string]string) error {
	old, exists := (*current)[name]
	prior, present := reviewed[name]
	if exists != present || old != prior {
		return errors.New("terminal encoding changed, review again")
	}
	if old == encoding || (!exists && encoding == "UTF-8") {
		return nil
	}
	if *current == nil {
		*current = make(map[string]string)
	}
	(*current)[name] = encoding
	return d.set([]string{"preferences", section, name}, encoding, false)
}
