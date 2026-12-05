package command

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

func nameProfileChannel[T config.SerialConnection | config.SSHConnection](ctx context.Context, c matrixConsole, path string, defaults config.UserDefaults, list config.ProfileList[T], store config.ProfileStore[T], profile T, discovery *serialtransport.Port, catalog config.ChannelCatalog, channels []config.SavedChannel, cmd interactive.Selection) (bool, error) {
	name := cmd.Value
	if !cmd.Assigned {
		var err error
		name, err = c.prompt(ctx, "Channel name: ")
		if err != nil || name == "" {
			return false, err
		}
	}
	if name == "" {
		return false, errors.New("enter a Channel name")
	}
	header, backend, target, port := config.ProfileAliasTarget(defaults, profile)
	var selected *config.SavedChannel
	var candidates []config.SavedChannel
	for _, v := range channels {
		if v.ID == header.ChannelID {
			selected = &v
		}
		if v.Backend == backend && v.Endpoint == target && v.SSHPort == port {
			candidates = append(candidates, v)
		}
	}
	if header.ChannelID != "" && selected == nil {
		return false, errors.New("the profile references an unavailable Channel; review its CH-ID in Details")
	}
	if selected == nil && len(candidates) > 0 {
		fmt.Fprintln(c.out, "Select the Channel definition to link, or 0 to create a new one:")
		for i, v := range candidates {
			fmt.Fprintf(c.out, "  %d. %s (%s)\n", i+1, interactive.CellText(v.Name), v.ID)
		}
		line, err := c.prompt(ctx, "Channel number (empty cancels): ")
		if err != nil || line == "" {
			return false, err
		}
		n, err := strconv.Atoi(line)
		if err != nil || n < 0 || n > len(candidates) {
			return false, errors.New("select a displayed Channel number")
		}
		if n > 0 {
			selected = &candidates[n-1]
			if selected.Name != name {
				return false, errors.New("enter the selected Channel's existing name to link it; rename after linking")
			}
		}
	}
	action := "Create"
	details := fmt.Sprintf("Create Channel %q for %s", name, target)
	if selected != nil {
		action = "Link"
		details = fmt.Sprintf("Link %s to existing Channel %q (%s)", target, selected.Name, selected.ID)
		if header.ChannelID != "" {
			action = "Rename"
			details = fmt.Sprintf("Rename Channel %q (%s) to %q", selected.Name, selected.ID, name)
		}
	}
	if discovery != nil {
		profileName := name
		for _, saved := range list.Connections {
			h, _, _, _ := config.ProfileAliasTarget(defaults, saved)
			if h.Name == profileName {
				var err error
				profileName, err = c.prompt(ctx, "Profile name already used. New profile name (empty cancels): ")
				if err != nil || profileName == "" {
					return false, err
				}
				break
			}
		}
		any(&profile).(*config.SerialConnection).Name = profileName
		details += fmt.Sprintf(" and save new serial profile %q", profileName)
	} else {
		details += fmt.Sprintf(" (profile %s, %s)", header.Name, header.ID)
	}
	if c.confirm == nil {
		return false, errors.New("fresh confirmation unavailable")
	}
	yes, err := c.confirm(ctx, interactive.CellText(details)+"? [y/N] ")
	if err != nil || !yes {
		return false, err
	}
	if err := verifyProfileSnapshot(path, store, list.Revision, defaults.Revision); err != nil {
		return false, err
	}
	if discovery != nil {
		ports, err := c.scanPorts(ctx)
		if err != nil {
			return false, err
		}
		if !slices.Contains(ports, *discovery) {
			return false, errors.New("discovered port changed; refresh and review")
		}
	}
	result, err := store.SaveAlias(ctx, catalog, list.Revision, profile, config.ProfileAliasRequest{Name: name, Existing: selected, Defaults: defaults})
	if err != nil {
		return false, err
	}
	if discovery != nil {
		fmt.Fprintln(c.out, "[ChannelTerm] Connection profile saved.")
	}
	switch action {
	case "Rename":
		fmt.Fprintf(c.out, "[ChannelTerm] Channel renamed: %s -> %s.\n", interactive.CellText(selected.Name), interactive.CellText(result.Name))
	case "Link":
		fmt.Fprintf(c.out, "[ChannelTerm] Channel linked: %s.\n", interactive.CellText(result.Name))
	default:
		fmt.Fprintf(c.out, "[ChannelTerm] Channel created: %s.\n", interactive.CellText(result.Name))
	}
	return true, nil
}

// Show the independent profile name when a Channel column alone cannot
// distinguish the operator's choices. A port or hostname never selects a CH-ID.
func addChannelNames[T config.SerialConnection | config.SSHConnection](page *interactive.Page, d config.UserDefaults, list config.ProfileList[T], channels []config.SavedChannel) {
	byID := make(map[string]config.SavedChannel, len(channels))
	for _, v := range channels {
		byID[v.ID] = v
	}
	seen := make(map[string]bool)
	showProfiles := false
	names := make([]string, len(list.Connections))
	for i, record := range list.Connections {
		h, backend, _, _ := config.ProfileAliasTarget(d, record)
		names[i] = h.Name
		ch, ok := byID[h.ChannelID]
		label := "Unbound"
		if h.ChannelID != "" {
			label = "Unavailable"
			if ok && ch.Backend == backend {
				label = ch.Name
			}
		}
		page.Rows[i].Cells[0] = label
		showProfiles = showProfiles || !ok || seen[label]
		seen[label] = true
	}
	if showProfiles {
		page.Fields = append(page.Fields, interactive.Field{Label: "Profile"})
		for i := range page.Rows {
			page.Rows[i].Cells = append(page.Rows[i].Cells, names[i])
		}
	}
}
