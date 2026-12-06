package command

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	initmcp "github.com/akira-init1/ChannelTerm/internal/init/mcp"
)

const registryUsage = "Usage: channelterm registry list | path | validate [ID] | add ID | export ID | reset ID"
const registryTrust = "Agent definitions select local programs and command arguments. Review and trust the source before enabling one; schema validation does not establish trust."

func confirmYesNo(input io.Reader, out io.Writer, question string, defaultYes bool) bool {
	choices := "[y/N]"
	if defaultYes {
		choices = "[Y/n] (default: y)"
	}
	fmt.Fprintf(out, "%s %s: ", question, choices)
	answer, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	// A submitted empty line selects the default. EOF without an answer cancels.
	if answer == "\n" || answer == "\r\n" {
		return defaultYes
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}

func runRegistry(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help")) {
		fmt.Fprintln(out, registryUsage)
		fmt.Fprintln(out, registryTrust)
		return nil
	}
	dir, err := initmcp.RegistryPath()
	if err != nil {
		return err
	}
	id := ""
	if len(args) == 2 {
		id = args[1]
	}
	switch args[0] {
	case "list", "path":
		if len(args) != 1 {
			return errors.New(registryUsage)
		}
	case "validate":
		if len(args) > 2 || (len(args) == 2 && id == "") {
			return errors.New(registryUsage)
		}
	case "add", "export", "reset":
		if id == "" {
			return errors.New(registryUsage)
		}
	default:
		return errors.New(registryUsage)
	}
	switch args[0] {
	case "path":
		fmt.Fprintln(out, dir)
		return nil
	case "add":
		path, err := initmcp.AddDefinition(dir, id, id, id)
		if err != nil {
			return err
		}
		printDraft(out, id, path)
		return nil
	case "reset", "export":
		reset := args[0] == "reset"
		if reset && !confirmYesNo(in, out, "Back up the existing definition and restore the bundled copy?", false) {
			return errors.New("reset cancelled")
		}
		path, err := initmcp.ExportDefinition(dir, id, reset)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, path)
		return nil
	}
	entries, err := initmcp.LoadRegistry(dir)
	if err != nil {
		return err
	}
	found := false
	invalid := false
	for _, entry := range entries {
		if id != "" && id != entry.ID {
			continue
		}
		found = true
		if entry.Problem != nil {
			invalid = true
			fmt.Fprintf(out, "[ERROR] %q (%s) %q: %v\n", entry.ID, entry.Source, entry.Path, entry.Problem)
			continue
		}
		fmt.Fprintf(out, "[OK] %s (%s) %s; schema v1\n", entry.ID, entry.Source, entry.Product.Name)
	}
	if id != "" && !found {
		return errors.New("unknown Agent ID")
	}
	if invalid && args[0] == "validate" {
		return errors.New("one or more Agent definitions are disabled")
	}
	return nil
}

func printDraft(out io.Writer, id, path string) {
	fmt.Fprintf(out, "Configuration created: %s\nDraft disabled. Review and edit agent.json, set draft to false, then run cterm registry validate %s and reopen cterm init --mcp.\n%s\n", path, id, registryTrust)
}

func effectiveProducts(out io.Writer) ([]initmcp.Product, error) {
	dir, err := initmcp.RegistryPath()
	if err != nil {
		return nil, err
	}
	entries, err := initmcp.LoadRegistry(dir)
	if err != nil {
		return nil, err
	}
	var products []initmcp.Product
	for _, e := range entries {
		if e.Problem != nil {
			fmt.Fprintf(out, "[ERROR] %q %q disabled: %v\n", e.ID, e.Path, e.Problem)
			continue
		}
		products = append(products, e.Product)
	}
	return products, nil
}
