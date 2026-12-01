package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func runFileReload(ctx context.Context, args []string, output io.Writer) error {
	flags := flag.NewFlagSet("file reload", flag.ContinueOnError)
	flags.SetOutput(output)
	endpoint := flags.String("endpoint", "", "target Host MCP URL (HTTPS or loopback HTTP); requires an explicit management credential")
	flags.Usage = func() {
		fmt.Fprintln(output, "Usage: channelterm file reload [--endpoint MCP_URL]")
		fmt.Fprintln(output, "Apply [file_transfer] from the running HTTP Host's config.toml and cancel transfers whose grants were revoked.")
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
	u, token, err := hostManagementTarget(*endpoint, guiapi.FileTransferReloadPath)
	if err != nil {
		return err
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
		_, err := fmt.Fprintln(output, "Host file transfer configuration reloaded.")
		return err
	case http.StatusConflict:
		return errors.New("this Host requires active managed file transfers to finish before reload")
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("file reload requires a human management credential (HTTP %d)", resp.StatusCode)
	case http.StatusUnprocessableEntity:
		return errors.New("Host could not load or validate config.toml; check [file_transfer], its root directory and SSH profiles")
	default:
		return fmt.Errorf("Host file transfer reload: HTTP %d", resp.StatusCode)
	}
}
