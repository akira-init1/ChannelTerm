package config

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
