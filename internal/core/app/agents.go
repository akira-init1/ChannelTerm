package app

import (
	"context"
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
	Agents   []config.AgentPermission `json:"agents,omitzero"`
	Identity *config.AgentIdentity    `json:"identity,omitempty"`
	Token    string                   `json:"credential,omitempty"`
}

// ManageAgent checks the caller before reading or changing the Host registration
// store. Only successful issuance returns a one-time credential.
func ManageAgent(ctx context.Context, store config.ClientStore, q AgentRequest) (AgentResult, error) {
	// Direct CLI registration management also accepts the local account's
	// filesystem authority, independently of any running Host.
	err := ctx.Err()
	if !localOperator(ctx) {
		err = CheckHostManagement(ctx)
	}
	if err != nil {
		return AgentResult{}, err
	}
	var result AgentResult
	switch q.Action {
	case "list":
		if q.ID != "" || q.Product != "" || q.Name != "" {
			return result, errors.New("unexpected permission list arguments")
		}
		result.Agents, err = store.AgentPermissions()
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
	case "info":
		var identities []config.AgentIdentity
		identities, err = store.Agents()
		if err == nil {
			for _, identity := range identities {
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
