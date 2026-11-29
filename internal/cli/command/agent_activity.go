package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func runAgentActivity(ctx context.Context, args []string, output io.Writer) error {
	flags := flag.NewFlagSet("agent activity", flag.ContinueOnError)
	flags.SetOutput(output)
	agent := flags.String("agent", "", "registered Agent ID")
	channel := flags.String("channel", "", "opaque Channel ID")
	session := flags.String("session", "", "opaque Session ID")
	status := flags.String("status", "", "running, completed, failed, cancelled or timeout")
	limit := flags.Int("limit", 50, "maximum rows per section (1..200)")
	endpoint := flags.String("endpoint", "", "target Host MCP URL (HTTPS or loopback HTTP)")
	lang := flags.String("lang", "", "display language (defaults to the environment locale)")
	raw := flags.Bool("json", false, "emit stable JSON (one object per refresh with --watch)")
	watch := flags.Bool("watch", false, "refresh until interrupted")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *limit < 1 || *limit > 200 || *status != "" && !app.AgentCallStatus(*status).Valid() ||
		len(*agent) > 128 || len(*channel) > 512 || len(*session) > 512 || strings.ContainsFunc(*agent+*channel+*session, unicode.IsControl) {
		return errors.New("invalid activity filters; see agent activity --help")
	}

	address := *endpoint
	if address == "" {
		address = defaultMCPEndpoint
	}
	u, err := agentManagementEndpoint(address)
	if err != nil {
		return err
	}
	var token string
	if *endpoint == "" && os.Getenv(httpAuthTokenEnvVar) == "" {
		token, err = config.ReadLocalManagementToken()
	} else {
		token, err = explicitHTTPClientToken()
	}
	if err != nil {
		return err
	}
	u.Path, u.RawPath = guiapi.AgentActivityPath, ""
	q := url.Values{"limit": {strconv.Itoa(*limit)}}
	for key, value := range map[string]string{"agent_id": *agent, "channel_id": *channel, "session_id": *session, "status": *status} {
		if value != "" {
			q.Set(key, value)
		}
	}
	u.RawQuery = q.Encode()
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	catalog := agentActivityLanguage(*lang)
	return monitorAgentActivity(ctx, *watch, func(ctx context.Context) (guiapi.AgentActivityReply, error) {
		return queryAgentActivity(ctx, client, u.String(), token)
	}, func(snapshot guiapi.AgentActivityReply) error {
		if *raw {
			return json.NewEncoder(output).Encode(snapshot)
		}
		return printAgentActivity(output, catalog, snapshot, *watch)
	})
}

func queryAgentActivity(ctx context.Context, client *http.Client, endpoint, token string) (guiapi.AgentActivityReply, error) {
	var result guiapi.AgentActivityReply
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return result, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return result, fmt.Errorf("Host Agent activity: HTTP %d", resp.StatusCode)
	}
	const maxBytes = 2 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return result, err
	}
	if len(body) > maxBytes || json.Unmarshal(body, &result) != nil || result.ObservedAt.IsZero() ||
		result.Running == nil || result.Recent == nil || result.Uses == nil || result.Agents == nil {
		return result, errors.New("invalid Host Agent activity response")
	}
	return result, nil
}

func monitorAgentActivity(ctx context.Context, watch bool, fetch func(context.Context) (guiapi.AgentActivityReply, error), render func(guiapi.AgentActivityReply) error) error {
	for {
		snapshot, err := fetch(ctx)
		if ctx.Err() != nil && watch {
			return nil
		}
		if err != nil {
			return err
		}
		if err := render(snapshot); err != nil {
			return err
		}
		if !watch {
			return nil
		}
		delay := 3 * time.Second
		if len(snapshot.Running) != 0 {
			delay = time.Second
		}
		for _, call := range snapshot.Recent {
			if call.Progress.JobState == "running" {
				delay = time.Second
				break
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

func printAgentActivity(output io.Writer, catalog activityCatalog, snapshot guiapi.AgentActivityReply, watch bool) error {
	var view strings.Builder
	if watch {
		fmt.Fprintln(&view, snapshot.ObservedAt.Local().Format(time.DateTime))
	}
	names := make(map[string]string, len(snapshot.Agents))
	for _, agent := range snapshot.Agents {
		names[agent.ID] = agent.Name
	}
	printCalls := func(title string, rows []app.AgentCallActivity, next string) {
		fmt.Fprintln(&view, catalog.label(title))
		if len(rows) == 0 {
			fmt.Fprintln(&view, "  "+catalog.label("empty"))
			return
		}
		for _, call := range rows {
			name := names[call.AgentID]
			if name == "" {
				name = call.DisplayName
			}
			target := catalog.label("global")
			if call.SessionID != "" {
				target = catalog.label("channel") + " " + call.ChannelID + " · " + catalog.label("session") + " " + call.SessionID
			}
			fmt.Fprintf(&view, "  %s (%s) · %s · %s · %s · %s\n", activitySafeText(name), activitySafeText(call.AgentID),
				activitySafeText(call.ToolName), activitySafeText(target), catalog.label(string(call.Status)), time.Duration(call.DurationMS)*time.Millisecond)
			description := catalog.tool(call.ToolName)
			details := displayAgentDetails(catalog, call)
			if description != call.ToolName {
				details = append([]string{description}, details...)
			}
			if len(details) != 0 {
				fmt.Fprintln(&view, "    "+strings.Join(details, " · "))
			}
		}
		if next != "" {
			fmt.Fprintln(&view, "  "+catalog.label("more"))
		}
	}
	printCalls("running_calls", snapshot.Running, snapshot.RunningNext)
	printCalls("recent_calls", snapshot.Recent, snapshot.RecentNext)
	fmt.Fprintln(&view, catalog.label("channel_uses"))
	if len(snapshot.Uses) == 0 {
		fmt.Fprintln(&view, "  "+catalog.label("empty"))
	}
	for _, use := range snapshot.Uses {
		fmt.Fprintf(&view, "  %s · %s · %s\n", activitySafeText(use.AgentID), activitySafeText(use.ChannelID), use.LastActiveAt.Local().Format(time.DateTime))
	}
	if snapshot.UsesNext != "" {
		fmt.Fprintln(&view, "  "+catalog.label("more"))
	}
	if watch {
		fmt.Fprintln(&view)
	}
	_, err := io.WriteString(output, view.String())
	return err
}

func displayAgentDetails(catalog activityCatalog, call app.AgentCallActivity) []string {
	d := call.OperationDetails
	var fields []string
	text := func(key, value string) {
		if value != "" {
			fields = append(fields, catalog.label(key)+" "+activitySafeText(value))
		}
	}
	enum := func(key, value string) {
		if value != "" {
			text(key, catalog.label("value."+value))
		}
	}
	count := func(key string, value *int64) {
		if value != nil {
			text(key, strconv.FormatInt(*value, 10))
		}
	}
	enum("action", d.Action)
	enum("kind", d.Kind)
	text("device", d.Device)
	if d.Baud > 0 {
		text("baud", strconv.Itoa(d.Baud))
	}
	enum("transport", d.Transport)
	enum("direction", d.Direction)
	if d.TimeoutMS > 0 {
		text("timeout_ms", strconv.FormatInt(d.TimeoutMS, 10))
	}
	if d.RequestedBytes > 0 {
		text("requested_bytes", strconv.FormatInt(d.RequestedBytes, 10))
	}
	count("bytes_read", d.BytesRead)
	count("bytes_written", d.BytesWritten)
	count("size_bytes", d.SizeBytes)
	count("count", d.Count)
	count("exit_code", d.ExitCode)
	if p := call.Progress; p != (app.AgentCallProgress{}) {
		if p.JobState != "" {
			text("job_state", catalog.label(p.JobState))
		}
		progress := strconv.FormatInt(p.Bytes, 10)
		if p.Total > 0 {
			progress += fmt.Sprintf("/%d (%.0f%%)", p.Total, 100*float64(p.Bytes)/float64(p.Total))
		}
		text("progress", progress)
	}
	return fields
}

func activitySafeText(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
}

func systemActivityLocale() string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if raw := os.Getenv(name); raw != "" {
			return raw
		}
	}
	return ""
}
