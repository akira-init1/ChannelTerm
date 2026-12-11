package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	userconfig "github.com/akira-init1/ChannelTerm/internal/core/config"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
	"golang.org/x/term"
)

// sshInteraction keeps prompts in the CLI and SSH backend types in Transport.
// Future adapters can provide the same callbacks without terminal I/O.
type sshInteraction struct {
	input       *os.File
	output      io.Writer
	destination string
}

// configureSSHAuthentication shares path resolution and interactive callbacks
// between terminal and dedicated file connections. It never opens a connection.
func configureSSHAuthentication(config *sshtransport.Config, input io.Reader, output io.Writer) error {
	if err := configureSSHPrompts(config, input, output); err != nil {
		return err
	}
	return selectSSHIdentity(config)
}

func configureSSHPrompts(config *sshtransport.Config, input io.Reader, output io.Writer) error {
	if config.KnownHostsPath == "" {
		path, err := userconfig.DefaultSSHKnownHostsPath()
		if err != nil {
			return err
		}
		config.KnownHostsPath = path
	}
	if file, ok := input.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		interaction := sshInteraction{input: file, output: output, destination: config.User + "@" + config.Host}
		config.Password = interaction.password
		config.KeyPassphrase = interaction.keyPassphrase
		config.ConfirmHostKey = interaction.confirmHostKey
		config.ConfirmChangedHostKey = interaction.confirmHostKey
	}
	return nil
}

// selectSSHIdentity leaves explicit CLI choices intact and never searches OpenSSH's directory.
func selectSSHIdentity(config *sshtransport.Config) error {
	if config.PrivateKeyPath != "" || len(config.PrivateKeyPaths) > 0 {
		return nil
	}
	endpoint, err := config.Endpoint()
	if err != nil {
		return err
	}
	path, err := userconfig.SelectedSSHIdentity(endpoint)
	if err != nil {
		return &sshtransport.StageError{Stage: "identity", Err: err}
	}
	config.PrivateKeyPath = path
	if path == "" && config.Password == nil {
		return &sshtransport.StageError{Stage: "identity", Err: errors.New("no ChannelTerm SSH key; use channelterm setup key, specify -i, or log in from a local terminal with a password")}
	}
	return nil
}

// identityFlags preserves explicit CLI order across --identity and -i. An
// explicit list replaces default discovery; it never changes password fallback.
type identityFlags []string

// String supplies flag package presentation without reading key contents.
func (f *identityFlags) String() string { return strings.Join(*f, ", ") }

// Set appends one explicitly selected identity in command-line order.
func (f *identityFlags) Set(value string) error {
	if value == "" {
		return errors.New("SSH identity path must not be empty")
	}
	*f = append(*f, value)
	return nil
}
func (f identityFlags) configure(config *sshtransport.Config) {
	if len(f) > 0 {
		config.PrivateKeyPath = f[0]
		config.PrivateKeyPaths = append([]string(nil), f[1:]...)
	}
}

func (p sshInteraction) keyPassphrase(ctx context.Context, path string) ([]byte, error) {
	return terminalinput.ReadLine(ctx, p.input, p.output, fmt.Sprintf("Passphrase for SSH identity %q: ", path), true)
}

func (p sshInteraction) password(ctx context.Context) ([]byte, error) {
	return terminalinput.ReadLine(ctx, p.input, p.output, fmt.Sprintf("%s's password: ", p.destination), true)
}

func (p sshInteraction) confirmHostKey(ctx context.Context, key sshtransport.HostKey) (bool, error) {
	prompt := fmt.Sprintf("The authenticity of host %q cannot be established.\r\n%s key fingerprint is %s.\r\nVerify this fingerprint with the server administrator.\r\nTrust and save this host key (yes/no)? ", key.Address, key.Algorithm, key.Fingerprint)
	if key.PreviousFingerprint != "" {
		prompt = fmt.Sprintf("SSH host key changed for %q.\r\nStored fingerprint: %s\r\nNew %s fingerprint: %s\r\nVerify the new fingerprint with the server administrator.\r\nReplace this host key and connect (yes/no)? ", key.Address, key.PreviousFingerprint, key.Algorithm, key.Fingerprint)
	}
	answer, err := terminalinput.ReadLine(ctx, p.input, p.output, prompt, false)
	return strings.TrimSpace(string(answer)) == "yes", err
}
