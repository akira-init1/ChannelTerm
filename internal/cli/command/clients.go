package command

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// runClients manages local Host registrations. Filesystem access to the Host's
// configuration is the authority; these commands do not expose a remote admin API.
func runClients(args []string, output io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(output, "Usage: channelterm clients <add|list|grant-ref|grant|revoke|remove> [options]")
		fmt.Fprintln(output, "  add --name NAME --kind user|agent --credential-file NEW_FILE")
		fmt.Fprintln(output, "  list                  List public client registrations and grants as JSON")
		fmt.Fprintln(output, "  grant-ref CLIENT_ID   Print the issuance reference for SSH login, terminal and file permissions")
		fmt.Fprintln(output, "  grant CLIENT_ID       Enable write admission for this credential, subject to resource permissions and control")
		fmt.Fprintln(output, "  revoke CLIENT_ID      Disable write admission on subsequent requests")
		fmt.Fprintln(output, "  New Agents start with write admission disabled. Manage the same setting in AI Integration > Agent identities > Agent permissions.")
		fmt.Fprintln(output, "  remove CLIENT_ID      Reject this credential on subsequent HTTP requests")
		fmt.Fprintln(output, "These commands update the registration store. Each executing Host handles resource withdrawal and cancellation of active work.")
		fmt.Fprintln(output, "Run on the Host account. CHANNELTERM_HOST_CONFIG_DIR selects its identity and registrations. Never share credential files.")
		return nil
	}
	flags := flag.NewFlagSet("clients "+args[0], flag.ContinueOnError)
	flags.SetOutput(output)
	var name, kind, destination string
	if args[0] == "add" {
		flags.StringVar(&name, "name", "", "public display name")
		flags.StringVar(&kind, "kind", "agent", "registered source: user or agent")
		flags.StringVar(&destination, "credential-file", "", "new private file receiving the credential (never stdout)")
	} else if args[0] != "list" && args[0] != "remove" && args[0] != "grant" && args[0] != "revoke" && args[0] != "grant-ref" {
		return errors.New("expected clients add, list, grant-ref, grant, revoke, or remove")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	needsID := args[0] != "add" && args[0] != "list"
	if (needsID && flags.NArg() != 1) || (!needsID && flags.NArg() != 0) {
		return errors.New("unexpected client arguments; see clients --help")
	}
	if args[0] == "add" && (name == "" || destination == "") {
		return errors.New("clients add requires --name and --credential-file")
	}
	store, err := config.DefaultClientStore()
	if err != nil {
		return err
	}
	switch args[0] {
	case "grant-ref":
		ref, err := store.GrantReference(flags.Arg(0))
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(output, ref)
		return err
	case "list":
		clients, err := store.List()
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(clients)
	case "grant", "revoke":
		return store.SetWriteAllowed(flags.Arg(0), args[0] == "grant")
	case "remove":
		return store.Remove(flags.Arg(0))
	default:
		file, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return fmt.Errorf("create new credential file: %w", err)
		}
		identity, credential, err := store.Register(name, kind)
		if err == nil {
			_, err = io.WriteString(file, credential+"\n")
		}
		if err == nil {
			err = file.Sync()
		}
		err = errors.Join(err, file.Close())
		if err != nil {
			if identity.ID != "" {
				err = errors.Join(err, store.Remove(identity.ID))
			}
			return errors.Join(err, os.Remove(destination))
		}
		return json.NewEncoder(output).Encode(identity)
	}
}
