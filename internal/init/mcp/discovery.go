package mcp

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// SetupMode describes the action available for a single client transport.
type SetupMode string

const (
	// Auto permits a confirmed, locally verifiable installation.
	Auto SetupMode = "Auto"
	// Manual opens instructions without changing configuration.
	Manual SetupMode = "Manual"
	// Unsupported is reserved for an explicit negative registry declaration.
	Unsupported SetupMode = "N/A"
	// Unknown means the registry has no evidence for this transport.
	Unknown SetupMode = "Unknown"
)

// Discovery is a snapshot of one manifest and its passive PATH/version/help checks.
type Discovery struct {
	Product                 Product
	Binary, Version, Status string
	HTTP, Stdio             SetupMode
	Adapter                 Adapter
}

// Discover checks only the manifest executable. Errors belong to this row.
// Registration status and connection probes must never run during discovery.
func (p Product) Discover(ctx context.Context, adapters []Adapter) Discovery {
	d := Discovery{Product: p, Status: "Not found", HTTP: Unknown, Stdio: Unknown}
	if p.Repair != nil {
		for _, a := range adapters {
			if a.ID() == p.Repair.Adapter {
				d.Adapter = a
				break
			}
		}
	}
	if d.Adapter != nil || p.Status.Config != nil || p.Guide != nil {
		d.HTTP = Manual
	}
	switch p.Stdio {
	case "adapter", "manual":
		d.Stdio = Manual
	case "unsupported":
		d.Stdio = Unsupported
	}
	binary, err := p.locateCLI("")
	d.Binary = binary
	if err != nil {
		d.Status = "Unknown"
		return d
	}
	if binary == "" {
		return d
	}
	version, compatible, err := p.CheckCLI(ctx, binary)
	d.Version = version
	switch {
	case err != nil:
		d.Status = "Unknown"
	case !compatible:
		d.Status = "Incompatible"
	default:
		d.Status = "Installed"
	}
	if compatible && slices.Contains(p.Operations, "register") && slices.Contains(p.Auth, "bearer-env") && len(p.Commands["registerBearer"]) > 0 && p.Status.NameField != "" {
		d.HTTP = Auto
	}
	// Enable file installation only for a recognized CLI with a reviewed format.
	if p.Stdio == "adapter" && d.Adapter != nil && version != "" {
		adapter, ok := d.stdioLocation()
		d.Adapter = adapter
		if ok && compatible {
			d.Stdio = Auto
		}
	}
	return d
}

// stdioLocation honors the client process's overrides without changing another
// discovery's adapter. An ambiguous location remains a manual operation.
func (d Discovery) stdioLocation() (Adapter, bool) {
	switch a := d.Adapter.(type) {
	case *codexAdapter:
		if dir := os.Getenv("CODEX_HOME"); dir != "" {
			copy := *a
			copy.path = filepath.Join(dir, filepath.Base(a.path))
			return &copy, filepath.IsAbs(dir)
		}
	case *claudeAdapter:
		location := d.Product.Status.Config
		if location == nil {
			return a, false
		}
		if dir := os.Getenv(location.DirectoryEnv); dir != "" {
			copy := *a
			copy.path = filepath.Join(dir, location.File)
			return &copy, filepath.IsAbs(dir)
		}
	case *openCodeAdapter:
		if d.Product.Guide == nil {
			return a, false
		}
		major, _, _ := strings.Cut(d.Version, ".")
		guide, ok := d.Product.Guide.Versions[major]
		if !ok {
			return a, false
		}
		copy := *a
		copy.section = guide.Section
		dir := os.Getenv("XDG_CONFIG_HOME")
		if dir == "" {
			dir = filepath.Join(a.options.home, ".config")
		}
		copy.path = filepath.Join(dir, d.Product.Guide.ConfigDirectory, d.Product.Guide.File)
		shadowed, err := fileExists(copy.path + "c")
		if !filepath.IsAbs(dir) || err != nil || shadowed {
			return &copy, false
		}
		for _, key := range []string{d.Product.Guide.ConfigEnv, "OPENCODE_CONFIG_DIR", "OPENCODE_CONFIG_CONTENT"} {
			if os.Getenv(key) != "" {
				return &copy, false
			}
		}
		return &copy, true
	}
	return d.Adapter, true
}
