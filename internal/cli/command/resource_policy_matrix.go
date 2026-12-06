package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func requestDiscoveryPolicy(ctx context.Context, endpoint string, q app.DiscoveryPolicyRequest) (bool, error) {
	resp, err := channelManagementRequest(ctx, endpoint, guiapi.DiscoveryPolicyPath, q)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("Host rejected discovery policy (HTTP %d); refresh and review", resp.StatusCode)
	}
	var visible *bool
	d := json.NewDecoder(io.LimitReader(resp.Body, 64))
	if d.Decode(&visible) != nil || visible == nil || d.Decode(new(any)) != io.EOF {
		return false, errors.New("invalid discovery policy receipt")
	}
	return *visible, nil
}

func reviewResourcePolicy(ctx context.Context, c matrixConsole, endpoint string, v app.BusinessGrantView) error {
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		q := app.DiscoveryPolicyRequest{Channel: v.Channel, AgentID: v.AgentID, Generation: v.Generation}
		visible, err := requestDiscoveryPolicy(ctx, endpoint, q)
		if err != nil {
			return false, err
		}
		p := interactive.Page{Title: "Resource policy", Scope: v.Channel.Name + " | " + v.AgentID, Property: true, Prompt: "ChannelTerm:resource> ", Fields: []interactive.Field{{Key: "v", Label: "Catalog visibility", Kind: interactive.Boolean, Sensitive: true, ConfirmTarget: true}}, Rows: []interactive.Row{{Cells: []string{onOff(visible)}}}, Actions: matrixNavigation()}
		if v.Channel.Backend == "ssh" {
			p.Fields = append(p.Fields, interactive.Field{Label: "Login delegation"})
			p.Rows[0].Cells = append(p.Rows[0].Cells, v.LoginMode)
			p.Actions = append(p.Actions, interactive.Field{Key: "l", Label: "Review login policy JSON", Sensitive: true, Kind: interactive.ActionField})
		}
		loginUpdated := false
		refresh, err := c.interact(ctx, p, func(c matrixConsole, s interactive.Selection) (bool, error) {
			if s.Key == "v" {
				want := s.Value == "true"
				if want == visible {
					return false, nil
				}
				ok, err := c.confirmAction(ctx, fmt.Sprintf("Set catalog visibility to %s for %s on %s? [y/N] ", onOff(want), q.AgentID, q.Channel.ID))
				if !ok || err != nil {
					return false, err
				}
				q.Previous, q.Visible = &visible, &want
				actual, err := requestDiscoveryPolicy(ctx, endpoint, q)
				if err == nil {
					fmt.Fprintf(c.out, "Catalog visibility: %s\n", onOff(actual))
				}
				return true, err
			}
			path, err := c.prompt(ctx, "Local login policy JSON path (empty cancels): ")
			if path == "" || err != nil {
				return false, err
			}
			var login app.ChannelLoginPolicy
			if err := readChannelRequest(normalizeShortcutLocalPath(path), &login); err != nil {
				return false, err
			}
			if login.ChannelID != v.Channel.ID || login.AgentID != v.AgentID || login.Generation != v.Generation || login.ExecutorID != v.ExecutorID {
				return false, errors.New("policy must match the displayed Agent issuance, Channel and executor")
			}
			switch login.Mode {
			case "manual":
				if login.Login != nil {
					return false, errors.New("manual login accepts no key settings")
				}
			case "persistent", "on-demand":
				if login.Login == nil || login.Login.Validate(v.Channel.ID) != nil || !login.Login.Matches(v.Channel) {
					return false, errors.New("provide the independently verified pinned SSH account and Host credential paths")
				}
			default:
				return false, errors.New("invalid login mode")
			}
			if err := c.details(login); err != nil {
				return false, err
			}
			ok, err := c.confirmAction(ctx, "Publish this login-only policy on the selected Host? [y/N] ")
			if !ok || err != nil {
				return false, err
			}
			code, err := postChannelManagement(ctx, endpoint, guiapi.ChannelLoginPolicyPath, login)
			if err == nil && code != http.StatusNoContent {
				err = fmt.Errorf("Host rejected login policy (HTTP %d); refresh and review", code)
			}
			// The parent reloads the full grant view, including the effective login mode.
			loginUpdated = err == nil
			return loginUpdated, err
		})
		if loginUpdated {
			return false, err
		}
		return refresh, err
	})
}
