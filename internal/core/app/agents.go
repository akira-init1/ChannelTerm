package app

import (
	"errors"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// AgentRequest describes a single bounded identity-management operation.
type AgentRequest struct {
	Action  string `json:"action"`
	ID      string `json:"agent_id,omitempty"`
	Product string `json:"agent_type,omitempty"`
	Name    string `json:"display_name,omitempty"`
}

// AgentResult carries a one-time secret only for successful issuance.
type AgentResult struct {
	Permissions *[]config.AgentPermission `json:"permissions,omitempty"`
	Agents      []config.AgentIdentity    `json:"agents,omitempty"`
	Identity    *config.AgentIdentity     `json:"identity,omitempty"`
	Token       string                    `json:"credential,omitempty"`
}

// ManageAgent dispatches trusted local or authenticated HTTP requests to the
// Host's registration store. It never selects a local third-party executable.
func ManageAgent(store config.ClientStore, q AgentRequest) (AgentResult, error) {
	var result AgentResult
	var err error
	switch q.Action {
	case "list_permissions":
		if q.ID != "" || q.Product != "" || q.Name != "" {
			return result, errors.New("unexpected permission list arguments")
		}
		var permissions []config.AgentPermission
		permissions, err = store.AgentPermissions()
		result.Permissions = &permissions
	case "grant_write", "revoke_write":
		if q.ID == "" || q.Product != "" || q.Name != "" {
			return result, errors.New("expected only an agent identity")
		}
		err = store.SetWriteAllowed(q.ID, q.Action == "grant_write")
	case "add":
		var identity config.AgentIdentity
		identity, result.Token, err = store.AddAgent(q.Product, q.Name)
		if err == nil {
			result.Identity = &identity
		}
	case "list", "info":
		result.Agents, err = store.Agents()
		if err == nil && q.Action == "info" {
			for _, identity := range result.Agents {
				if identity.ID == q.ID {
					return AgentResult{Identity: &identity}, nil
				}
			}
			return AgentResult{}, config.ErrAgentNotFound
		}
	case "rename":
		err = store.RenameAgent(q.ID, q.Name)
	case "rotate":
		result.Token, err = store.RotateAgent(q.ID)
	case "revoke":
		err = store.RevokeAgent(q.ID)
	case "remove":
		err = store.RemoveAgent(q.ID)
	default:
		err = errors.New("unknown agent operation")
	}
	return result, err
}
