package command

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
	"golang.org/x/term"
)

const sshReviewUsage = "Usage: channelterm review inspect|approve|deny|revoke AGENT_ID REQUEST_ID\nInspect the local executor's SSH read request. Decisions require the trusted operator terminal."

func reviewSocketPath() (string, error) {
	path, err := config.DefaultHTTPHostPath()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(path)
	if err := checkReviewDirectory(dir); err != nil {
		return "", err
	}
	return filepath.Join(dir, "ssh-read-review.sock"), nil
}

// The caller holds the designated executor reservation for this whole listener's
// lifetime. A Unix socket left by its previous process is safe to replace in the
// fixed, operator-owned directory. Never remove another kind of directory entry.
func startSSHReadReview(a *app.Application, store config.ClientStore, catalog config.ChannelCatalog) (func(), error) {
	path, err := reviewSocketPath()
	if err != nil {
		return nil, err
	}
	if err := checkReviewDirectory(filepath.Dir(catalog.Path)); err != nil {
		return nil, err
	}
	authority, err := store.SSHAuthorityDirectory()
	if err != nil {
		return nil, err
	}
	if err := checkReviewDirectory(authority); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("review socket path already contains another file")
		}
		conn, dialErr := net.DialTimeout("unix", path, time.Second)
		if dialErr == nil {
			_ = conn.Close()
			return nil, errors.New("operator review socket already has a listener")
		}
		if !errors.Is(dialErr, syscall.ECONNREFUSED) {
			return nil, fmt.Errorf("check previous review socket: %w", dialErr)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle(guiapi.SSHReadReviewPath, requireHTTPIdentity(a.HostCredentials(store), operatorScheme, "user", guiapi.SSHReadReviewHandler(a)))
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 15 * time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(listener)
	}()
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			_ = server.Close()
		}
		<-done
	}, nil
}

func runSSHReadReview(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(output, sshReviewUsage)
		return err
	}
	if len(args) != 3 || !config.ValidClientID(args[1]) || len(args[2]) > 128 || !strings.HasPrefix(args[2], "AR-") {
		return errors.New(sshReviewUsage)
	}
	var confirmation string
	switch args[0] {
	case "inspect":
	case "approve":
		confirmation = "always allow read"
	case "deny", "revoke":
		confirmation = args[0]
	default:
		return errors.New(sshReviewUsage)
	}
	if confirmation != "" && !sameReviewTerminal(input, output) {
		return errors.New("review decisions require input and output on the same trusted operator terminal")
	}
	socket, err := reviewSocketPath()
	if err != nil {
		return err
	}
	token, err := config.ReadLocalManagementToken()
	if err != nil {
		return err
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialReviewSocket(ctx, socket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	q := app.SSHReadDecision{Action: "inspect", AgentID: args[1], RequestID: args[2]}
	view, err := requestSSHReadReview(ctx, client, token, q)
	if err != nil {
		return err
	}
	r := view.Request
	// Quote all Host data (including display names) for a terminal. An SSH
	// nickname must never inject terminal control or bidirectional formatting.
	if _, err := fmt.Fprintf(output, "Request %+q  version %d  state %+q\nAgent %+q  ID %+q  issuance %+q\nExecutor %+q\nSSH Channel %+q  ID %+q\nAccount and endpoint %+q  port %d\nPinned host key %+q\nRegistration %+q\nOperation: terminal.read\nAlways allow reading this SSH device until revoked or its authorization conditions cease to hold. SSH login and all other operations retain their separate requirements.\nPending review deadline: %s\n",
		r.ID, r.Version, r.State, r.AgentName, r.AgentID, r.Generation, r.ExecutorID, r.Target.Name, r.Target.ID, r.Target.Endpoint, r.Target.SSHPort, r.Target.SSHHostKey, r.Registration, r.Deadline.UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	if confirmation == "" {
		return nil
	}
	if (args[0] == "revoke" && r.State != "approved") || (args[0] != "revoke" && r.State != "pending") {
		return errors.New("the displayed request is no longer eligible for this decision")
	}
	if _, err := fmt.Fprintf(output, "Type %q to %s this request: ", confirmation, args[0]); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(input, 128)).ReadString('\n')
	if err != nil || strings.TrimRight(line, "\r\n") != confirmation {
		return errors.New("decision not confirmed")
	}
	q.Action, q.Version, q.Generation = args[0], r.Version, r.Generation
	view, err = requestSSHReadReview(ctx, client, token, q)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(output, "Request %+q  version %d  state %+q\n", view.Request.ID, view.Request.Version, view.Request.State)
	return err
}

func sameReviewTerminal(input io.Reader, output io.Writer) bool {
	in, okIn := input.(*os.File)
	out, okOut := output.(*os.File)
	if !okIn || !okOut || !term.IsTerminal(int(in.Fd())) || !term.IsTerminal(int(out.Fd())) {
		return false
	}
	i, err := in.Stat()
	o, otherErr := out.Stat()
	return err == nil && otherErr == nil && os.SameFile(i, o)
}

func requestSSHReadReview(ctx context.Context, client *http.Client, token string, q app.SSHReadDecision) (app.SSHReadReview, error) {
	var view app.SSHReadReview
	data, err := json.Marshal(q)
	if err != nil {
		return view, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost"+guiapi.SSHReadReviewPath, bytes.NewReader(data))
	if err != nil {
		return view, err
	}
	req.Header.Set("Authorization", operatorScheme+" "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return view, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return view, fmt.Errorf("operator review rejected (HTTP %d); inspect the current request before another decision", resp.StatusCode)
	}
	d := json.NewDecoder(io.LimitReader(resp.Body, 64<<10))
	if d.Decode(&view) != nil || d.Decode(new(any)) != io.EOF || view.Request.ID != q.RequestID || view.Request.AgentID != q.AgentID || view.Request.Version < 1 || !config.ValidCredentialGeneration(view.Request.Generation) || view.Operation != "terminal.read" || view.Lifetime != "until_revoked" {
		return view, errors.New("invalid SSH review response")
	}
	return view, nil
}
