package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
	"golang.org/x/term"
)

func runSetupKey(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	const usage = "Usage: channelterm setup key [--name NAME] [--import PRIVATE_KEY_PATH]"
	if len(args) == 0 || args[0] != "key" {
		fmt.Fprintln(output, usage)
		if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
			return nil
		}
		return errors.New("setup requires the key subcommand")
	}
	flags := flag.NewFlagSet("setup key", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.Usage = func() { fmt.Fprintln(output, usage); flags.PrintDefaults() }
	name := flags.String("name", config.DefaultSSHIdentity, "managed key name")
	source := flags.String("import", "", "import a private key without changing its encryption or source")
	if err := flags.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New(usage)
	}
	if flagWasProvided(flags, "import") && *source == "" {
		return errors.New("--import requires a private-key path")
	}
	path, err := config.SSHIdentityPath(*name)
	if err != nil {
		return err
	}
	var prompt func(context.Context, string) ([]byte, error)
	if file, ok := input.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		interaction := sshInteraction{input: file, output: os.Stderr}
		prompt = interaction.keyPassphrase
	}
	pub, err := sshtransport.SetupKey(ctx, path, *source, prompt)
	if err != nil {
		return err
	}
	_, err = output.Write(pub)
	return err
}

func runSSHKeyBinding(args []string, output io.Writer) error {
	const usage = "Usage: channelterm ssh key bind NAME USER@HOST [-p PORT]"
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(output, usage)
		return nil
	}
	if len(args) == 2 && args[0] == "bind" && (args[1] == "--help" || args[1] == "-h") {
		fmt.Fprintln(output, usage)
		return nil
	}
	if len(args) < 3 || args[0] != "bind" {
		return errors.New(usage)
	}
	flags := flag.NewFlagSet("ssh key bind", flag.ContinueOnError)
	flags.SetOutput(output)
	port := flags.Int("port", 22, "SSH server port")
	flags.IntVar(port, "p", 22, "alias for --port")
	flags.Usage = func() { fmt.Fprintln(output, usage) }
	if err := flags.Parse(args[3:]); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	if flags.NArg() != 0 || *port < 1 || *port > 65535 {
		return errors.New(usage)
	}
	user, host, ok := strings.Cut(args[2], "@")
	if !ok {
		return errors.New(usage)
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	cfg := sshtransport.Config{User: user, Host: host, Port: *port}
	endpoint, err := cfg.Endpoint()
	if err != nil {
		return err
	}
	if err := config.BindSSHIdentity(endpoint, args[1]); err != nil {
		return err
	}
	_, err = fmt.Fprintf(output, "Bound %s to SSH identity %s. Existing sessions are unchanged.\n", endpoint, args[1])
	return err
}
