package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func (d *attachInputDispatcher) configurationPath() (string, error) {
	if d.menuView != nil && d.menuView.configPath != "" {
		return d.menuView.configPath, nil
	}
	return config.DefaultPath()
}

func (d *attachInputDispatcher) filesPage(c matrixConsole) error {
	scope := "Current shared terminal"
	if d.menuView != nil {
		scope = "Session: " + d.menuView.ref
	}
	page := interactive.Page{Title: "Files", EscapeLabel: "Back", Scope: scope, Prompt: "ChannelTerm:file> ", Actions: []interactive.Field{
		{Key: "s", Label: "Send", Kind: interactive.ActionField}, {Key: "g", Label: "Receive", Kind: interactive.ActionField}, {Key: "b", Label: "Browse remote directory", Kind: interactive.ActionField}, {Key: "j", Label: "Retained checkpoints", Kind: interactive.ActionField}, {Key: "o", Label: "Saved transfer settings", Kind: interactive.ActionField}, {Key: "r", Label: "Refresh", Kind: interactive.ActionField}, {Key: "?", Label: "Help", Kind: interactive.ActionField}}}
	for d.ctx.Err() == nil && d.transferDone == nil {
		if err := c.frame(page.Render(c.renderWidth(), true)); err != nil {
			return err
		}
		line, err := c.prompt(d.ctx, page.Prompt)
		if err != nil {
			return err
		}
		if line == "" {
			continue
		}
		cmd, err := page.Parse(line)
		if err == nil {
			switch cmd.Key {
			case "?":
				if err := c.help(d.ctx, page); err != nil {
					return err
				}
				continue
			case "r":
				continue
			case "s", "g":
				direction := "send"
				if cmd.Key == "g" {
					direction = "receive"
				}
				err = d.transferDraft(c, direction)
			case "j":
				err = d.checkpointsPage(c)
			case "o":
				var path string
				path, err = d.configurationPath()
				if err == nil {
					err = editDefaultsPage(d.ctx, c, path, "f")
				}
			case "b":
				var remote string
				remote, err = c.prompt(d.ctx, "Remote directory (empty cancels): ")
				if err == nil && strings.TrimSpace(remote) != "" {
					var yes bool
					yes, err = c.confirm(d.ctx, "List "+interactive.CellText(remote)+" using the attached idle POSIX shell? [y/N] ")
					if err == nil && yes {
						d.keepCheckpoint = false
						d.startTransfer("browse", remote, "")
					}
				}
			}
		}
		if err != nil && !errors.Is(err, terminalinput.ErrPromptEscape) {
			if errors.Is(err, io.EOF) || d.ctx.Err() != nil {
				return err
			}
			fmt.Fprintln(c.out, interactive.CellText(err.Error()))
		}
	}
	if d.transferDone != nil {
		d.returnToFiles = true
	}
	return d.ctx.Err()
}

// transferDraft is request-local. Optional paths are resolved visibly before
// starting the existing leased transfer worker, including its cancellation flow.
func (d *attachInputDispatcher) transferDraft(c matrixConsole, direction string) error {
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
		p := interactive.Page{Title: strings.ToUpper(direction[:1]) + direction[1:] + " file or directory", Scope: "This transfer through the attached terminal", Property: true, Prompt: "ChannelTerm:file:" + direction + "> ",
			Fields: []interactive.Field{{Key: "l", Label: "Local path", Kind: interactive.Value}, {Key: "d", Label: "Remote path", Kind: interactive.Value}, {Key: "m", Label: "Directory mode (preferred/tar/files)", Kind: interactive.Value}, {Key: "w", Label: "Wire (base64/raw)", Kind: interactive.Value}, {Key: "k", Label: "Retain serial checkpoint", Kind: interactive.Boolean}},
			Rows:   []interactive.Row{{Cells: []string{shownLocal, shownRemote, mode, wire, onOff(keep)}}}, Actions: append([]interactive.Field{{Key: "a", Label: "Start transfer", Kind: interactive.ActionField}}, matrixNavigation()...)}
		refresh, err := c.interact(d.ctx, p, func(s interactive.Selection) (bool, error) {
			if s.Key == "a" {
				if strings.TrimSpace(source) == "" || strings.TrimSpace(dest) == "" {
					return false, errors.New("provide the source path and review the destination")
				}
				if keep && mode == "files" {
					return false, errors.New("checkpoint directories require TAR")
				}
				var yes bool
				yes, err := c.confirm(d.ctx, fmt.Sprintf("%s %s -> %s via the attached terminal (%s)? Existing files may be replaced after verification. [y/N] ", direction, interactive.CellText(source), interactive.CellText(dest), wire))
				if err != nil || !yes {
					return false, err
				}
				d.keepCheckpoint, d.directoryMode, d.fileWire = keep, mode, wire
				d.startTransfer(direction, source, dest)
				return true, nil
			}
			value := s.Value
			if !s.Assigned {
				var err error
				value, err = c.prompt(d.ctx, "New value (empty cancels): ")
				if err != nil || value == "" {
					return false, err
				}
			}
			switch s.Key {
			case "l":
				local = normalizeShortcutLocalPath(value)
			case "d":
				remote = value
			case "w":
				if value != "base64" && value != "raw" {
					return false, errors.New("wire must be base64 or raw")
				}
				wire = value
			case "m":
				if value != "preferred" && value != "tar" && value != "files" {
					return false, errors.New("directory mode must be preferred, tar or files")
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
	for {
		var buf bytes.Buffer
		if err := runAttachCheckpoint(d.ctx, nonClosingAttachSession{attachSession: d.terminal}, &buf, nil, "jobs-json", "", ""); err != nil {
			return err
		}
		var result struct{ Jobs []fileCheckpointSummary }
		if err := json.Unmarshal(buf.Bytes(), &result); err != nil {
			return err
		}
		p := interactive.Page{Title: "Retained serial checkpoints", Scope: "Current Host and peer", Prompt: "ChannelTerm:file:jobs> ", RowDefault: "review resume", Fields: []interactive.Field{{Label: "Name"}, {Label: "Direction"}, {Label: "Confirmed bytes"}, {Label: "Phase"}}, RowActions: []interactive.Field{{Key: "i", Label: "Receipt", Kind: interactive.ActionField}}, Actions: matrixNavigation()}
		for _, j := range result.Jobs {
			p.Rows = append(p.Rows, interactive.Row{ID: j.ID, Cells: []string{j.Name, j.Direction, fmt.Sprintf("%d/%d", j.Offset, j.Total), j.Phase}})
		}
		refresh, err := c.interact(d.ctx, p, func(s interactive.Selection) (bool, error) {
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
				yes, err := c.confirm(d.ctx, fmt.Sprintf("Resume %s (%s) after rechecking its source and target? [y/N] ", interactive.CellText(j.Name), j.ID))
				if err != nil || !yes {
					return false, err
				}
				d.startTransfer("resume", j.ID, "")
				return true, nil
			}
			return false, errors.New("checkpoint unavailable; refresh")
		})
		if err != nil || !refresh || d.transferDone != nil {
			return err
		}
	}
}
