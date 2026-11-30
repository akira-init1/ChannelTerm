package guiapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// AgentActivityPath is the read-only management endpoint for Agent calls.
const AgentActivityPath = "/gui/v1/agent-activity"

// AgentActivityReply combines observed calls with safe registration metadata.
type AgentActivityReply struct {
	app.AgentActivitySnapshot
	Agents []config.AgentIdentity `json:"agents"`
}

// AgentActivityHandler serves a bounded snapshot behind existing Host
// authentication. Querying never opens a Session or renews its usage.
func AgentActivityHandler(store config.ClientStore, tracker *app.AgentActivityTracker, listTransfers func(context.Context) ([]app.TransferSummary, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if len(r.Header.Values("Origin")) != 0 || app.ClientIdentityFromContext(r.Context()).Kind != "user" || app.CheckClientAccess(r.Context(), app.ClientManage) != nil {
			reply(w, http.StatusForbidden, map[string]string{"error": "management_required"})
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			reply(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
			return
		}
		q, err := parseAgentActivityQuery(r.URL.RawQuery)
		if err != nil {
			reply(w, http.StatusBadRequest, map[string]string{"error": "invalid_activity_query"})
			return
		}
		agents, err := store.Agents()
		if err != nil {
			reply(w, http.StatusServiceUnavailable, map[string]string{"error": "agent_registry_unavailable"})
			return
		}
		snapshot := tracker.Snapshot(q)
		if listTransfers != nil {
			if transfers, err := listTransfers(r.Context()); err == nil {
				snapshot.AddTransferProgress(transfers)
			}
		}
		reply(w, http.StatusOK, AgentActivityReply{AgentActivitySnapshot: snapshot, Agents: agents})
	})
}

func parseAgentActivityQuery(raw string) (app.AgentActivityQuery, error) {
	var q app.AgentActivityQuery
	invalid := errors.New("invalid activity query")
	if len(raw) > 8192 {
		return q, invalid
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return q, invalid
	}
	for name, list := range values {
		if len(list) != 1 || list[0] == "" || !utf8.ValidString(list[0]) || strings.ContainsFunc(list[0], unicode.IsControl) {
			return q, invalid
		}
		value := list[0]
		switch name {
		case "agent_id":
			if len(value) > 128 {
				return q, invalid
			}
			q.AgentID = value
		case "channel_id", "session_id":
			if len(value) > 512 {
				return q, invalid
			}
			if name == "channel_id" {
				q.ChannelID = value
			} else {
				q.SessionID = value
			}
		case "status":
			q.Status = app.AgentCallStatus(value)
			if !q.Status.Valid() {
				return q, invalid
			}
		case "limit":
			q.Limit, err = strconv.Atoi(value)
			if err != nil || q.Limit < 1 || q.Limit > 200 {
				return q, invalid
			}
		case "running_before", "recent_before", "uses_before":
			if len(value) > 700 && (name != "uses_before" || len(value) > 768) {
				return q, invalid
			}
			switch name {
			case "running_before":
				q.RunningBefore = value
			case "recent_before":
				q.RecentBefore = value
			case "uses_before":
				q.UsesBefore = value
			}
		default:
			return q, invalid
		}
	}
	return q, nil
}
