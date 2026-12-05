package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func runFileReload(ctx context.Context, args []string, output io.Writer) error {
	flags := flag.NewFlagSet("file reload", flag.ContinueOnError)
	flags.SetOutput(output)
	endpoint := flags.String("endpoint", "", "target Host MCP URL (HTTPS or loopback HTTP); requires an explicit management credential")
	importGrants := flags.Bool("import-grants", false, "replace temporary file permissions from the Host's reviewed TOML")
	var channelID string
	flags.Func("channel-id", "apply only this saved Channel's file rule on its executing Host", func(id string) error {
		if channelID != "" || !config.ValidChannelID(id) {
			return errors.New("expected one immutable Channel ID")
		}
		channelID = id
		return nil
	})
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm file reload [--import-grants [--channel-id CHANNEL_ID]] [--endpoint MCP_URL]")
		fmt.Fprintln(output, "Apply the Host's file service settings. --import-grants also replaces temporary file permissions.")
		fmt.Fprintln(output, "For saved Channels, bind the verified registration first, then reload on its executing Host.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("file reload takes no positional arguments")
	}
	path := guiapi.FileTransferReloadPath
	if *importGrants {
		path = guiapi.FileGrantImportPath
	} else if channelID != "" {
		return errors.New("--channel-id requires --import-grants")
	}
	u, token, err := hostManagementTarget(ctx, *endpoint, path)
	if err != nil {
		return err
	}
	if channelID != "" {
		q := u.Query()
		q.Set("channel_id", channelID)
		u.RawQuery = q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		if channelID != "" {
			_, err := fmt.Fprintf(output, "Executing Host published file permissions for %s. Check affected tasks for cleanup status.\n", channelID)
			return err
		}
		if *importGrants {
			_, err := fmt.Fprintln(output, "Host replaced temporary file permissions from the reviewed configuration. Check affected tasks for cleanup status.")
			return err
		}
		_, err := fmt.Fprintln(output, "Host file transfer configuration reloaded.")
		return err
	case http.StatusConflict:
		if channelID != "" {
			return errors.New("this Host does not own the requested Channel registration; check its current executing Host")
		}
		return errors.New("Host reported a conflict while reloading file transfer settings")
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("file reload requires a human management credential (HTTP %d)", resp.StatusCode)
	case http.StatusUnprocessableEntity:
		return errors.New("Host could not load or validate config.toml; check the transfer root, target and file permissions")
	default:
		return fmt.Errorf("Host file transfer reload: HTTP %d", resp.StatusCode)
	}
}
