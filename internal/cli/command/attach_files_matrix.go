package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func (d *attachInputDispatcher) configurationPath() (string, error) {
	if d.menuView != nil && d.menuView.configPath != "" {
		return d.menuView.configPath, nil
	}
	return config.DefaultPath()
}

func (d *attachInputDispatcher) filesPage(c matrixConsole) error {
	return c.browse(d.ctx, func(c matrixConsole) (bool, error) {
		if d.ctx.Err() != nil || d.transferDone != nil {
			d.returnToFiles = d.transferDone != nil
			return false, d.ctx.Err()
		}
		scope, protocol := "Current shared terminal", ""
		if d.menuView != nil {
			scope = "Session: " + d.menuView.ref
			protocol = d.menuView.protocol
		}
		if source, ok := d.terminal.(interface{ menuAttachment() *mcpAttachSession }); ok {
			row, err := source.menuAttachment().reviewedRegistration(d.ctx)
			if err != nil {
				return false, err
			}
			scope = "Channel: " + bindingLabel(row) + " | Session: " + row.Reference
			protocol = row.Transport
		}
		checkpoints := "Shared serial only"
		if protocol == "serial" {
			checkpoints = "Review retained checkpoints"
		} else if protocol == "ssh" {
			checkpoints = "N/A (requires shared serial)"
		}
		page := interactive.Page{Title: "Files", Scope: scope, Prompt: "ChannelTerm:file> ", RowDefault: "open an operation",
			Fields:  []interactive.Field{{Label: "Operation"}, {Label: "Capability"}},
			Rows:    []interactive.Row{{ID: "s", Cells: []string{"Send files", "Attached shell"}}, {ID: "g", Cells: []string{"Receive files", "Attached shell"}}, {ID: "b", Cells: []string{"Browse remote directory", "Idle POSIX shell"}}, {ID: "j", Cells: []string{"Resume transfer", checkpoints}}, {ID: "o", Cells: []string{"Transfer settings", "User defaults"}}},
			Actions: matrixNavigation()}
		if protocol == "ssh" {
			page.Rows[2].Cells[1] = "N/A (requires shared serial; use SFTP for SSH)"
			page.Rows[2].Unavailable = []string{""}
			page.Rows[3].Unavailable = []string{""}
		}
		return c.interact(d.ctx, page, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
			switch cmd.ID {
			case "s", "g":
				direction := "send"
				if cmd.ID == "g" {
					direction = "receive"
				}
				return true, d.transferDraft(c.withParent(), direction, protocol)
			case "j":
				return true, d.checkpointsPage(c)
			case "o":
				path, err := d.configurationPath()
				if err != nil {
					return false, err
				}
				return true, editDefaultsPage(d.ctx, c.withParent(), path, "f")
			case "b":
				if err := c.frame(page.RenderInline(c.renderWidth(), interactive.InlineReview{Rows: map[string]bool{"b": true}})); err != nil {
					return false, err
				}
				remote, err := c.prompt(d.ctx, "Remote directory (empty cancels): ")
				if err != nil || strings.TrimSpace(remote) == "" {
					return false, err
				}
				yes, err := c.confirmAction(d.ctx, "List "+interactive.CellText(remote)+" using the attached idle POSIX shell? [y/N] ")
				if err == nil && yes {
					d.keepCheckpoint = false
					d.startTransfer("browse", remote, "")
				}
				return yes, err
			}
			return false, nil
		})
	})
}

// transferDraft is request-local. Optional paths are resolved visibly before
// starting the existing leased transfer worker, including its cancellation flow.
func (d *attachInputDispatcher) transferDraft(c matrixConsole, direction, protocol string) error {
	local, remote, wire, mode := "", "", "base64", "preferred"
	keep := false
	for {
		source, dest := local, remote
		if direction == "send" && source != "" && dest == "" {
			dest = defaultRemoteTransferPath(source)
		}
		if direction == "receive" {
			source, dest = remote, local
			if source != "" && dest == "" {
				dest = defaultLocalTransferPath(source)
			}
		}
		shownLocal, shownRemote := source, dest
		if direction == "receive" {
			shownLocal, shownRemote = dest, source
		}
		p := interactive.Page{Title: strings.ToUpper(direction[:1]) + direction[1:] + " file or directory", Scope: "This transfer through the attached terminal", Property: true, Form: true, Prompt: "ChannelTerm:file:" + direction + "> ",
			Fields: []interactive.Field{{Key: "l", Label: "Local path", Kind: interactive.Value}, {Key: "d", Label: "Remote path", Kind: interactive.Value}, {Key: "m", Label: "Directory mode (preferred/tar/files)", Choices: "preferred, tar, files", Kind: interactive.Value}, {Key: "w", Label: "Wire (base64/raw)", Choices: "base64, raw", Kind: interactive.Value}, {Key: "k", Label: "Retain serial checkpoint", Kind: interactive.Boolean}},
			Rows:   []interactive.Row{{Cells: []string{shownLocal, shownRemote, mode, wire, onOff(keep)}}}, Actions: append([]interactive.Field{{Key: "a", Label: "Start transfer", Kind: interactive.ActionField}}, matrixNavigation()...)}
		if protocol == "ssh" {
			p.Fields[4] = interactive.Field{Label: "Retain serial checkpoint"}
			p.Rows[0].Cells[4] = "N/A"
		}
		refresh, err := c.interact(d.ctx, p, func(c matrixConsole, s interactive.Selection) (bool, error) {
			if s.Key == "a" {
				if strings.TrimSpace(source) == "" || strings.TrimSpace(dest) == "" {
					return false, errors.New("provide the source path and review the destination")
				}
				if keep && mode == "files" {
					return false, errors.New("checkpoint directories require TAR")
				}
				var yes bool
				yes, err := c.confirmAction(d.ctx, fmt.Sprintf("%s %s -> %s via the attached terminal (%s)? Existing files may be replaced after verification. [y/N] ", direction, interactive.CellText(source), interactive.CellText(dest), wire))
				if err != nil || !yes {
					return false, err
				}
				d.keepCheckpoint, d.directoryMode, d.fileWire = keep, mode, wire
				d.startTransfer(direction, source, dest)
				return true, nil
			}
			value := s.Value
			switch s.Key {
			case "l":
				local = normalizeShortcutLocalPath(value)
			case "d":
				remote = value
			case "w":
				if value != "base64" && value != "raw" {
					return false, &fieldValueError{errors.New("wire must be base64 or raw")}
				}
				wire = value
			case "m":
				if value != "preferred" && value != "tar" && value != "files" {
					return false, &fieldValueError{errors.New("directory mode must be preferred, tar or files")}
				}
				mode = value
			case "k":
				keep = value == "true"
			}
			return true, nil
		})
		if err != nil || !refresh || d.transferDone != nil {
			return err
		}
	}
}

func (d *attachInputDispatcher) checkpointsPage(c matrixConsole) error {
	return c.browse(d.ctx, func(c matrixConsole) (bool, error) {
		var buf bytes.Buffer
		if err := runAttachCheckpoint(d.ctx, nonClosingAttachSession{attachSession: d.terminal}, &buf, nil, "jobs-json", "", ""); err != nil {
			return false, err
		}
		var result struct{ Jobs []fileCheckpointSummary }
		if err := json.Unmarshal(buf.Bytes(), &result); err != nil {
			return false, err
		}
		p := interactive.Page{Title: "Retained serial checkpoints", Scope: "Current Host and peer", Prompt: "ChannelTerm:file:jobs> ", RowDefault: "review resume", Fields: []interactive.Field{{Label: "Name"}, {Label: "Direction"}, {Label: "Confirmed bytes"}, {Label: "Phase"}}, RowActions: []interactive.Field{{Key: "i", Label: "Receipt", Kind: interactive.ActionField}}, Actions: matrixNavigation()}
		for _, j := range result.Jobs {
			p.Rows = append(p.Rows, interactive.Row{ID: j.ID, Cells: []string{j.Name, j.Direction, fmt.Sprintf("%d/%d", j.Offset, j.Total), j.Phase}})
		}
		refresh, err := c.interact(d.ctx, p, func(c matrixConsole, s interactive.Selection) (bool, error) {
			for _, j := range result.Jobs {
				if j.ID != s.ID {
					continue
				}
				if s.Key == "i" {
					return false, c.details(j)
				}
				if !j.TargetRecorded || j.Phase == "publishing" {
					return false, errors.New("inspect this checkpoint and destination before starting a new transfer")
				}
				yes, err := c.confirmAction(d.ctx, fmt.Sprintf("Resume %s (%s) after rechecking its source and target? [y/N] ", interactive.CellText(j.Name), j.ID))
				if err != nil || !yes {
					return false, err
				}
				d.startTransfer("resume", j.ID, "")
				return true, nil
			}
			return false, errors.New("checkpoint unavailable; refresh")
		})
		if d.transferDone != nil {
			return false, err
		}
		return refresh, err
	})
}
