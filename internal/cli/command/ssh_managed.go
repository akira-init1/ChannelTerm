package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

// privateSSHAttachment feeds the terminal UI directly from Application.
// It has no network listener, MCP client, or shared Session registration.
type privateSSHAttachment struct{ applicationSession }

func (a privateSSHAttachment) ReadRecent(ctx context.Context, limit int) (session.OutputChunk, error) {
	return a.application.ReadSession(ctx, a.identifier, nil, limit)
}
func (a privateSSHAttachment) ReadRecentActivity(ctx context.Context, limit int) (session.ActivityChunk, error) {
	return a.application.ReadSessionActivity(ctx, a.identifier, nil, limit)
}
func (a privateSSHAttachment) ReadActivity(ctx context.Context, cursor session.ActivityCursor, limit int) (session.ActivityChunk, error) {
	return a.application.ReadSessionActivity(ctx, a.identifier, &cursor, limit)
}
func (a privateSSHAttachment) WriteContext(ctx context.Context, request session.WriteRequest) (int, error) {
	return a.application.WriteSession(ctx, a.identifier, request)
}
func (a privateSSHAttachment) Close() error { return nil }

func runManagedSSH(parent context.Context, config sshtransport.Config, label string, private, highlight bool, terminal *os.File, size terminalinput.Size, input io.Reader, output io.Writer, interrupts <-chan os.Signal) (err error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	// During setup Ctrl+C cancels the dial or prompt. Once attached, the
	// terminal dispatcher forwards Ctrl+C to the remote shell.
	ready := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-interrupts:
			cancel()
		case <-ctx.Done():
		case <-ready:
		}
	}()
	defer func() { cancel(); <-stopped }()

	var opened app.OpenSSHResult
	var resize func(uint16, uint16) error
	factory := attachSessionFactory(newMCPAttachSession)
	onExit := cancel
	if private {
		manager := session.NewManager()
		defer manager.Close()
		application, err := app.New(app.Dependencies{Manager: manager})
		if err != nil {
			return err
		}
		opened, err = application.OpenSSH(ctx, app.OpenSSHRequest{Config: config, Label: label})
		if err != nil {
			return err
		}
		factory = func(context.Context, string, string) (attachSession, error) {
			return privateSSHAttachment{applicationSession{application, opened.Info.ID}}, nil
		}
		resize = func(cols, rows uint16) error { return application.ResizeSession(opened.Info.ID, cols, rows) }
		onExit = func() { cancel(); _ = manager.Close() }
		fmt.Fprintf(output, "Private SSH Session (%s). Ctrl+] q closes this connection.\n", opened.Info.Metadata.Endpoint)
	} else {
		control, result, err := openSharedSSH(ctx, defaultMCPListen, config, label)
		if err != nil {
			return err
		}
		defer control.Close()
		stopControl := context.AfterFunc(ctx, func() { control.Close() })
		defer stopControl()
		opened = result
		if opened.Reused {
			fmt.Fprintln(output, "Reused existing shared SSH connection; no new login.")
		}
		resize = control.resize
		fmt.Fprintf(output, "SSH Session %s (%s)\nShared Host: %s\nCtrl+] q detaches this window.\n", opened.Info.Metadata.Reference, opened.Info.Metadata.Endpoint, defaultMCPEndpoint)
	}
	close(ready)
	<-stopped
	if terminal != nil && !opened.Reused {
		done := make(chan error, 1)
		go func() {
			watchErr := terminalinput.WatchSize(ctx, terminal, size, resize)
			if ctx.Err() == nil && watchErr != nil {
				cancel()
				done <- watchErr
			} else {
				done <- nil
			}
		}()
		defer func() { onExit(); err = errors.Join(err, <-done) }()
	}
	return runAttachSessionWithInputEnd(ctx, []string{"--highlight=" + strconv.FormatBool(highlight), opened.Info.ID}, input, output, factory, interrupts, onExit)
}
