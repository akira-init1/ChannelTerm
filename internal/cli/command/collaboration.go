package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func runCollab(ctx context.Context, args []string, input io.Reader, out io.Writer) error {
	const usage = "Usage: channelterm collab start --agent ID (--channel ID | --session ID) --registration GENERATION --effects terminal.exec,terminal.write [--duration fixed|2h|manual]\n       channelterm collab list\n       channelterm collab status|pause|resume|end ID\nAll actions accept --endpoint MCP_URL. All runs using this Agent issuance can submit independent operations. fixed = 1h. Private control remains operation-specific."
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	q := app.CollaborationRequest{Action: args[0]}
	f := flag.NewFlagSet("collab "+q.Action, flag.ContinueOnError)
	f.SetOutput(out)
	endpoint := f.String("endpoint", "", "executing Host MCP URL")
	args = args[1:]
	switch q.Action {
	case "start":
		f.StringVar(&q.AgentID, "agent", "", "approved Agent ID")
		f.StringVar(&q.ChannelID, "channel", "", "immutable saved Channel ID")
		f.StringVar(&q.SessionID, "session", "", "current Terminal Session ID")
		f.StringVar(&q.Registration, "registration", "", "reviewed registration generation")
		f.StringVar(&q.Duration, "duration", "fixed", "fixed, custom duration or manual")
		f.Func("effects", "comma-separated terminal permissions", func(value string) error { q.Effects = strings.Split(value, ","); return nil })
	case "list":
		return runCollaborationList(ctx, args, input, out)

	case "status", "pause", "resume", "end":
		if len(args) == 0 || !strings.HasPrefix(args[0], "CA-") {
			return errors.New("expected original collaboration ID before options")
		}
		q.ID, args = args[0], args[1:]
	default:
		return errors.New("unknown collaboration action")
	}
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected collaboration arguments")
	}
	rows, err := requestCollaborations(ctx, *endpoint, q)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(rows)
}

func requestCollaborations(ctx context.Context, endpoint string, q app.CollaborationRequest) ([]app.Collaboration, error) {
	resp, err := channelManagementRequest(ctx, endpoint, guiapi.CollaborationPath, q)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("collaboration rejected (HTTP %d): %q", resp.StatusCode, strings.TrimSpace(string(detail)))
	}
	var rows []app.Collaboration
	d := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if d.Decode(&rows) != nil || d.Decode(new(any)) != io.EOF || rows == nil || q.Action != "list" && len(rows) != 1 {
		return nil, errors.New("invalid collaboration receipt")
	}
	for _, row := range rows {
		if !strings.HasPrefix(row.ID, "CA-") || q.ID != "" && row.ID != q.ID || row.AgentID == "" || row.Registration == "" || q.Action == "start" && (row.AgentID != q.AgentID || row.Registration != q.Registration || row.State != "active") {
			return nil, errors.New("invalid collaboration scope in receipt")
		}
	}
	return rows, nil
}
