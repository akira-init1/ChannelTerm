package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// runConfiguration serves the local Matrix and JSON configuration interfaces.
func runConfiguration(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	flags := flag.NewFlagSet("config", flag.ContinueOnError)
	flags.SetOutput(output)
	path := flags.String("config", "", "global TOML path (profiles share the sibling connections directory)")
	revision := flags.String("revision", "", "revision returned by list/read; required for writes")
	id := flags.String("id", "", "exact CP-ID for update, delete or default; omit to clear default")
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm config [--config PATH]")
		fmt.Fprintln(output, "       channelterm config [options] serial|ssh list|get|resolve|create|update|delete|delete-all|default")
		fmt.Fprintln(output, "       channelterm config [options] defaults read|update")
		fmt.Fprintln(output, "Create, update and resolve read one JSON object from stdin. Results are JSON. Refresh after a revision conflict.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *path == "" {
		var err error
		*path, err = config.DefaultPath()
		if err != nil {
			return err
		}
	}
	if flags.NArg() == 0 && !flagWasProvided(flags, "revision") && !flagWasProvided(flags, "id") {
		return showConfiguration(ctx, standaloneMatrixAt(input, output, false, *path), *path)
	}
	if flags.NArg() != 2 {
		return errors.New("config requires a scope and action; see config --help")
	}
	scope, action := flags.Arg(0), flags.Arg(1)
	if action != "read" && action != "list" && action != "get" && action != "resolve" && *revision == "" {
		return errors.New("a reviewed --revision is required")
	}
	var body []byte
	if action == "create" || action == "update" || action == "resolve" {
		const maxEdit = 1 << 20
		var err error
		body, err = io.ReadAll(io.LimitReader(input, maxEdit+1))
		if err != nil {
			return err
		}
		if len(body) > maxEdit || !strings.HasPrefix(strings.TrimSpace(string(body)), "{") || !json.Valid(body) {
			return errors.New("expected one JSON object of at most 1 MiB on stdin")
		}
	}
	if action == "resolve" {
		return resolveConfiguration(*path, scope, *id, body, output)
	}
	var result any
	var err error
	switch scope {
	case "defaults":
		switch action {
		case "read":
			result, err = config.ReadDefaults(*path)
		case "update":
			result, err = config.UpdateDefaults(ctx, *path, *revision, func(d *config.UserDefaults) error { return decodeConfigEdit(body, d) })
		default:
			return errors.New("defaults supports read or update")
		}
	case "serial":
		result, err = editProfiles(ctx, config.SerialStore(*path), action, *id, *revision, body)
	case "ssh":
		result, err = editProfiles(ctx, config.SSHStore(*path), action, *id, *revision, body)
	default:
		return errors.New("configuration scope must be defaults, serial or ssh")
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(result)
}

func editProfiles[T config.SerialConnection | config.SSHConnection](ctx context.Context, store config.ProfileStore[T], action, id, revision string, body []byte) (any, error) {
	switch action {
	case "list":
		return store.List()
	case "get":
		if id == "" {
			return nil, errors.New("get requires --id")
		}
		snapshot, err := store.List()
		if err != nil {
			return nil, err
		}
		profile, err := store.Select(snapshot, id, false)
		return struct {
			Profile  T      `json:"profile"`
			Revision string `json:"revision"`
		}{profile, snapshot.Revision}, err
	case "create":
		var draft T
		if err := decodeConfigEdit(body, &draft); err != nil {
			return nil, err
		}
		return store.Create(ctx, revision, draft, false)
	case "update":
		return store.Update(ctx, revision, id, func(p *T) error { return decodeConfigEdit(body, p) })
	case "delete":
		return store.Delete(ctx, revision, id)
	case "delete-all":
		if id != "" {
			return nil, errors.New("delete-all operates on the entire protocol and does not accept --id")
		}
		return store.DeleteAll(ctx, revision)
	case "default":
		return store.SetDefault(ctx, revision, id)
	default:
		return nil, errors.New("unknown profile action; see config --help")
	}
}

func decodeConfigEdit(body []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

func resolveConfiguration(path, scope, id string, body []byte, out io.Writer) error {
	var effective any
	var sources map[string]string
	switch scope {
	case "serial":
		var request config.SerialOverrides
		if err := decodeConfigEdit(body, &request); err != nil {
			return err
		}
		snapshot, err := config.ReadSerialSnapshot(path)
		if err != nil {
			return err
		}
		profile, origins, err := snapshot.ResolveConnection(id, request)
		if err != nil {
			return err
		}
		if profile.Port == "" {
			return config.ErrSerialPortRequired
		}
		effective, sources = profile, origins
	case "ssh":
		var request struct {
			User string `json:"user"`
			Host string `json:"host"`
			config.SSHSettings
		}
		if err := decodeConfigEdit(body, &request); err != nil {
			return err
		}
		if (request.User == "") != (request.Host == "") {
			return errors.New("an explicit SSH destination requires both user and host")
		}
		profile, display, origins, err := config.ResolveSSHConnection(path, id, request.User, request.Host, request.SSHSettings)
		if err != nil {
			return err
		}
		profile.Display = display
		effective, sources = profile, origins
	default:
		return errors.New("resolve requires serial or ssh")
	}
	return json.NewEncoder(out).Encode(struct {
		Connection any               `json:"connection"`
		Sources    map[string]string `json:"sources"`
	}{effective, sources})
}
