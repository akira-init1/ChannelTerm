package config

import "errors"

// StoreSSHAlias saves an exact user@host:port destination and encoding independently of
// SSH credentials. Reject stale reviews under the same lock as key binding edits.
func StoreSSHAlias(path, name, endpoint, encoding string, reviewed File) error {
	return withConfigLock(path, func() error {
		return editDocument(path, func(file *File, doc *tomlDocument) error {
			old, exists := file.SSH.Aliases[name]
			prior, present := reviewed.SSH.Aliases[name]
			if exists != present || old != prior || file.SSH.Bindings[endpoint] != reviewed.SSH.Bindings[endpoint] {
				return errors.New("SSH alias or key binding changed, review again")
			}
			if err := doc.setEncoding("ssh_encoding", name, encoding, &file.Preferences.SSHEncoding, reviewed.Preferences.SSHEncoding); err != nil {
				return err
			}
			if file.SSH.Aliases == nil {
				file.SSH.Aliases = make(map[string]string)
			}
			file.SSH.Aliases[name] = endpoint
			return doc.set([]string{"ssh", "aliases", name}, endpoint, old == endpoint)
		})
	})
}

// saveSSHBinding runs under the configuration lock.
func saveSSHBinding(path, endpoint, name string) error {
	return editDocument(path, func(file *File, doc *tomlDocument) error {
		if file.SSH.Bindings[endpoint] == name {
			return nil
		}
		if file.SSH.Bindings == nil {
			file.SSH.Bindings = make(map[string]string)
		}
		file.SSH.Bindings[endpoint] = name
		return doc.set([]string{"ssh", "bindings", endpoint}, name, false)
	})
}
