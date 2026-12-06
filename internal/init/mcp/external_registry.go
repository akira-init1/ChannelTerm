package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/google/jsonschema-go/jsonschema"
)

// RegistryEntry describes one complete definition and its validation result.
// Only entries without a problem may be passed to discovery.
type RegistryEntry struct {
	ID, Source, Path string
	Product          Product
	Problem          error
}

// RegistryPath resolves the per-user registry independently of the executable and working directory.
func RegistryPath() (string, error) {
	p, err := config.DefaultPath()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(p) {
		return "", errors.New("user configuration directory must be absolute")
	}
	return filepath.Join(filepath.Dir(p), "registry"), nil
}

var idPattern = regexp.MustCompile("^[a-z][a-z0-9-]{0,47}$")
var reservedComponent = regexp.MustCompile("(?i)^(con|prn|aux|nul|com[1-9]|lpt[1-9])([.]|$)")

func portableComponent(s string) bool {
	return filepath.IsLocal(s) && !strings.ContainsAny(s, "/\\:") && !strings.HasSuffix(s, ".") && !reservedComponent.MatchString(s)
}
func validID(s string) bool { return idPattern.MatchString(s) && portableComponent(s) }

const registryFileLimit = 128 * 1024

// openRegistry pins the directory for all child operations. Refuse redirected
// registry or product directories even when their targets happen to be local.
func openRegistry(dir string, create bool) (*os.Root, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("registry directory must be absolute")
	}
	if parent, err := os.Lstat(filepath.Dir(dir)); err == nil && !parent.IsDir() {
		return nil, errors.New("registry parent must be an ordinary directory")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("registry must be an ordinary directory")
	}
	return os.OpenRoot(dir)
}

func readResource(root *os.Root, path string) ([]byte, error) {
	if parent := filepath.Dir(path); parent != "." {
		info, err := root.Lstat(parent)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, errors.New("expected ordinary agent directory")
		}
	}
	info, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > registryFileLimit {
		return nil, errors.New("expected regular JSON file within 128 KiB")
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, registryFileLimit+1))
	if err == nil && len(data) > registryFileLimit {
		return nil, errors.New("JSON file exceeds 128 KiB")
	}
	return data, err
}

var compiledRegistrySchema = sync.OnceValues(func() (*jsonschema.Resolved, error) {
	data, err := manifests.ReadFile("registry/schema.json")
	if err != nil {
		return nil, err
	}
	var schema jsonschema.Schema
	if err = json.Unmarshal(data, &schema); err != nil {
		return nil, err
	}
	return schema.Resolve(nil)
})

// LoadRegistry merges whole definitions by directory ID. An unreadable external
// definition shadows its bundled counterpart so discovery cannot silently run it.
func LoadRegistry(dir string) ([]RegistryEntry, error) {
	products, err := Products()
	if err != nil {
		return nil, err
	}
	entries := make(map[string]RegistryEntry, len(products))
	for _, p := range products {
		entries[p.ID] = RegistryEntry{ID: p.ID, Product: p, Source: "Built-in", Path: "embedded registry/" + p.ID + "/agent.json"}
	}
	root, err := openRegistry(dir, false)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if root != nil {
		defer root.Close()
		folder, err := root.Open(".")
		if err != nil {
			return nil, err
		}
		children, err := folder.ReadDir(-1)
		folder.Close()
		if err != nil {
			return nil, err
		}
		var ambiguous []string
		for _, child := range children {
			id := child.Name()
			_, official := entries[id]
			if !official && !child.IsDir() && child.Type()&os.ModeSymlink == 0 {
				continue
			}
			if folded := strings.ToLower(id); folded != id && validID(folded) {
				ambiguous = append(ambiguous, folded)
			}
			relative := filepath.Join(id, "agent.json")
			entry := RegistryEntry{ID: id, Source: "Custom", Path: filepath.Join(dir, relative)}
			if official {
				entry.Source = "External"
			}
			switch {
			case !validID(id):
				entry.Problem = errors.New("invalid agent directory ID")
			case !child.IsDir():
				entry.Problem = errors.New("expected ordinary agent directory")
			default:
				data, err := readResource(root, relative)
				if errors.Is(err, os.ErrNotExist) {
					if _, pendingErr := root.Lstat(relative + ".update"); errors.Is(pendingErr, os.ErrNotExist) {
						continue
					}
					err = errors.New("interrupted registry update; inspect agent.json.update/previous before restoring the definition")
				}
				if err == nil {
					entry.Product, err = decodeDefinition(id, data)
				}
				entry.Problem = err
			}
			entries[id] = entry
		}
		for _, id := range ambiguous {
			if e, ok := entries[id]; ok {
				e.Problem = errors.New("ambiguous directory spelling; use one lowercase directory matching the ID")
				entries[id] = e
			}
		}
	}
	result := make([]RegistryEntry, 0, len(entries))
	for _, e := range entries {
		e.Product.registryDir = dir
		result = append(result, e)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}

func decodeDefinition(id string, data []byte) (Product, error) {
	if !utf8.Valid(data) {
		return Product{}, errors.New("JSON must be UTF-8")
	}
	if err := uniqueJSON(data); err != nil {
		return Product{}, err
	}
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return Product{}, errors.New("expected JSON object")
	}
	schema, err := compiledRegistrySchema()
	if err != nil {
		return Product{}, fmt.Errorf("internal registry schema: %w", err)
	}
	for _, field := range schema.Schema().Required {
		if _, ok := object[field]; !ok {
			return Product{}, fmt.Errorf("missing required field %q", field)
		}
	}
	if version, present := object["schemaVersion"]; present && version != float64(1) {
		return Product{}, errors.New("unsupported schemaVersion (expected 1)")
	}
	if err := schema.Validate(object); err != nil {
		// Validator messages may quote the entire object, including credentials.
		for cause := err; cause != nil; cause = errors.Unwrap(cause) {
			for name := range schema.Schema().Properties {
				if strings.HasPrefix(cause.Error(), "validating /properties/"+name+":") ||
					strings.HasPrefix(cause.Error(), "validating /properties/"+name+"/") {
					return Product{}, fmt.Errorf("invalid %s field; check its type, format and allowed values", name)
				}
			}
		}
		return Product{}, errors.New("definition violates the bundled schema (check field names, types, required fields and allowed values)")
	}
	var p Product
	if err := json.Unmarshal(data, &p); err != nil {
		return Product{}, errors.New("invalid product definition")
	}
	if p.ID != id || !validID(id) {
		return Product{}, errors.New("agent ID must match its directory")
	}
	if err := validateCapabilities(p, object); err != nil {
		return Product{}, err
	}
	if object["draft"] == true {
		return Product{}, errors.New("draft disabled; review the executable and commands, then set draft to false")
	}
	p.definitionHash = digestResource(data)
	return p, nil
}

// CheckDefinition rejects a selection whose effective file changed while the
// operator was considering confirmation. A new scan provides fresh choices.
func (p Product) CheckDefinition() error {
	if p.registryDir == "" {
		return nil
	}
	entries, err := LoadRegistry(p.registryDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.ID == p.ID && entry.Problem == nil && entry.Product.definitionHash == p.definitionHash {
			return nil
		}
	}
	return errors.New("Agent definition changed or is disabled; scan again")
}

var helpWord = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_-]*$")

func validateCapabilities(p Product, obj map[string]any) error {
	if !portableComponent(p.Executable) {
		return errors.New("invalid executable name")
	}
	cap := p.Commands["capability"]
	if !slices.Equal(p.Commands["version"], []string{"--version"}) || len(cap) == 0 || cap[len(cap)-1] != "--help" {
		return errors.New("discovery requires --version and a capability command ending in --help")
	}
	for _, word := range cap[:len(cap)-1] {
		if !helpWord.MatchString(word) {
			return errors.New("capability accepts only subcommand names before --help")
		}
	}
	files := []string{}
	if p.Guide != nil {
		files = append(files, p.Guide.File, p.Guide.ConfigDirectory)
	}
	if cfg := p.Status.Config; cfg != nil {
		files = append(files, cfg.File)
		files = append(files, cfg.Home...)
	}
	for _, f := range files {
		if !portableComponent(f) {
			return errors.New("invalid configuration path component")
		}
	}
	if p.Repair != nil {
		// File adapters own specific client formats. A custom ID cannot claim another client's writer.
		data, err := manifests.ReadFile("registry/" + p.ID + "/agent.json")
		var bundled Product
		if err != nil || json.Unmarshal(data, &bundled) != nil || bundled.Repair == nil || bundled.Repair.Adapter != p.Repair.Adapter {
			return errors.New("repair adapter does not belong to this Agent")
		}
	}
	if p.Stdio == "adapter" && p.Repair == nil {
		return errors.New("stdio adapter requires a supported repair adapter")
	}
	register := slices.Contains(p.Operations, "register")
	remove := slices.Contains(p.Operations, "remove")
	bearer := slices.Contains(p.Auth, "bearer-env") || slices.Contains(p.Auth, "bearer-header")
	if p.ReplaceInPlace && !register {
		return errors.New("replaceInPlace requires register")
	}
	requiredCommands := map[string]bool{
		"register":       register && slices.Contains(p.Auth, "none"),
		"registerBearer": register && bearer,
		"remove":         remove,
	}
	for name, required := range requiredCommands {
		if required != (len(p.Commands[name]) > 0) {
			return fmt.Errorf("commands.%s disagrees with operations or auth", name)
		}
	}
	status := p.Status.NameField != ""
	fileStatus, commandStatus := p.Status.Config != nil, len(p.Commands["status"]) > 0
	if status != (fileStatus || commandStatus) || (fileStatus && commandStatus) {
		return errors.New("status requires exactly one configuration file or status command")
	}
	if len(p.Operations) > 0 && (!status || len(p.Auth) == 0) {
		return errors.New("operations require authentication and a status check")
	}
	hasURL := func(m map[string]any) bool {
		for _, v := range m {
			if v == "{{url}}" {
				return true
			}
		}
		return false
	}
	if status && !hasURL(p.Status.Match) {
		return errors.New("status.match must identify the endpoint URL")
	}
	probe, _ := obj["probe"].(map[string]any)
	if (probe != nil) != (len(p.Commands["probe"]) > 0) {
		return errors.New("probe and commands.probe must be defined together")
	}
	if probe != nil {
		match, _ := probe["match"].(map[string]any)
		if !status || !hasURL(match) || (probe["format"] == "json") != (probe["rows"] != nil) {
			return errors.New("inconsistent probe format or match")
		}
	}
	match, _ := json.Marshal(obj["status"])
	for _, values := range []map[string]any{p.Status.Match, p.Status.BearerMatch, probe} {
		if !validMatchPlaceholders(values) {
			return errors.New("unknown placeholder in status or probe")
		}
	}
	for key, args := range p.Commands {
		template := strings.Join(args, "\n")
		if (key == "register" || key == "registerBearer") && (!strings.Contains(template, "{{url}}") || !strings.Contains(template, "{{name}}")) {
			return errors.New("registration requires name and URL placeholders")
		}
		if key == "remove" && !strings.Contains(template, "{{name}}") {
			return errors.New("remove requires a name placeholder")
		}
		if strings.Contains(template, "{{token}}") && (key != "registerBearer" || !slices.Contains(p.Auth, "bearer-header")) {
			return errors.New("invalid token placeholder")
		}
		if key == "registerBearer" && slices.Contains(p.Auth, "bearer-env") && (!strings.Contains(template, "{{token_env") || !strings.Contains(string(match), "{{token_env") || strings.Contains(template, "{{token}}")) {
			return errors.New("bearer-env requires credential variable references in registration and status")
		}
		if key == "registerBearer" && slices.Contains(p.Auth, "bearer-header") && (!strings.Contains(template, "{{token}}") || !strings.Contains(string(match), "{{token}}")) {
			return errors.New("bearer-header requires matching credential placeholders")
		}
	}
	return nil
}

func validMatchPlaceholders(values map[string]any) bool {
	for _, value := range values {
		switch v := value.(type) {
		case map[string]any:
			if !validMatchPlaceholders(v) {
				return false
			}
		case string:
			expanded := strings.ReplaceAll((AgentConfiguration{}).expand(v), "{{token}}", "")
			if strings.Contains(expanded, "{{") || strings.Contains(expanded, "}}") {
				return false
			}
		}
	}
	return true
}
