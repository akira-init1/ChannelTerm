package command

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
)

// LocalSSHFilePath authenticates a local desktop rendezvous. The HTTP request
// cannot supply paths, SSH credentials, or an arbitrary socket address.
const LocalSSHFilePath = "/gui/v1/ssh/local-files"

var invitationName = regexp.MustCompile("^[A-Z2-7]{26,64}$")

type localFileInvitation struct {
	ID         string `json:"id"`
	Nonce      string `json:"nonce"`
	Session    string `json:"session_id"`
	Generation string `json:"registration_generation"`
}

type localFileInvocation struct {
	Protocol    string
	Args        []string
	Credentials json.RawMessage
}

// The same OS user's private directory is the authority for local file access.
// A remote management token alone cannot create a listening socket here.
func localFileSocket(id string) (string, error) {
	if !invitationName.MatchString(id) {
		return "", errors.New("invalid local file invitation")
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "channelterm", "ipc", id), nil
}

// NewLocalSSHFileHandler runs the existing file client in the executing Host.
// The local companion supplies arguments and secrets on its private socket and
// receives the same bounded machine records as a foreground file command.
func NewLocalSSHFileHandler(a *app.Application) http.Handler {
	slots := make(chan struct{}, 8)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || !net.ParseIP(host).IsLoopback() || len(r.Header.Values("Origin")) != 0 ||
			a == nil || app.CheckHostManagement(r.Context()) != nil || app.CheckClientAccess(r.Context(), app.ClientWrite) != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var q localFileInvitation
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		decoder.DisallowUnknownFields()
		if r.URL.RawQuery != "" || decoder.Decode(&q) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
			q.Session == "" || len(q.Session) > 512 || !invitationName.MatchString(q.Generation) || !invitationName.MatchString(q.Nonce) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		path, err := localFileSocket(q.ID)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		dial := net.Dialer{Timeout: 5 * time.Second}
		conn, err := dial.DialContext(r.Context(), "unix", path)
		if err != nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		defer conn.Close()
		stop := context.AfterFunc(r.Context(), func() { _ = conn.Close() })
		defer stop()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.WriteString(conn, q.Nonce+"\n"); err != nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		reader := bufio.NewReaderSize(conn, 128<<10)
		line, err := reader.ReadSlice('\n')
		var call localFileInvocation
		if err != nil || json.Unmarshal(line, &call) != nil || (call.Protocol != "scp" && call.Protocol != "sftp") ||
			len(call.Args) == 0 || len(call.Args) > 128 || len(call.Credentials) > 65536 {
			clear(line)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		clear(line)
		defer clear(call.Credentials)
		_ = conn.SetDeadline(time.Time{})
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go func() {
			// After the invocation the companion only reads. EOF or an extra
			// input byte terminates this particular operation.
			var b [1]byte
			_, _ = reader.Read(b[:])
			cancel()
		}()
		err = runSSHFiles(ctx, call.Protocol, call.Args, bytes.NewReader(call.Credentials), conn,
			func(ctx context.Context, request app.SSHFilesRequest) (app.SSHFilesResult, error) {
				return a.RunLocalSessionSSHFiles(ctx, q.Session, q.Generation, request)
			})
		_ = json.NewEncoder(conn).Encode(map[string]any{"type": "local_file_exit", "success": err == nil})
		w.WriteHeader(http.StatusNoContent)
	})
}

func forwardLocalSSHFiles(ctx context.Context, protocol string, args []string, input io.Reader, output io.Writer) error {
	credentials, err := io.ReadAll(io.LimitReader(input, 65537))
	defer clear(credentials)
	if err != nil || len(credentials) > 65536 || !json.Valid(credentials) {
		return errors.New("invalid local file credentials")
	}
	id, nonce := rand.Text(), rand.Text()
	path, err := localFileSocket(id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return fmt.Errorf("open local file socket: %w", err)
	}
	defer listener.Close()
	stopAccept := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stopAccept()
	_ = listener.SetDeadline(time.Now().Add(10 * time.Second))
	if err := json.NewEncoder(output).Encode(map[string]string{"type": "local_file_invitation", "id": id, "nonce": nonce}); err != nil {
		return err
	}
	conn, err := listener.AcceptUnix()
	if err != nil {
		return errors.New("executing Host did not accept local file request")
	}
	defer conn.Close()
	_ = listener.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(conn)
	hello, err := reader.ReadSlice('\n')
	if err != nil || subtle.ConstantTimeCompare(hello, []byte(nonce+"\n")) != 1 {
		return errors.New("local file Host identity mismatch")
	}
	_ = conn.SetReadDeadline(time.Time{})
	if err := json.NewEncoder(conn).Encode(localFileInvocation{protocol, args, credentials}); err != nil {
		return err
	}
	scan := bufio.NewScanner(reader)
	scan.Buffer(make([]byte, 4096), 2<<20)
	for scan.Scan() {
		var record struct {
			Type    string
			Success bool
		}
		if err := json.Unmarshal(scan.Bytes(), &record); err != nil {
			return errors.New("invalid local file response")
		}
		if record.Type == "local_file_exit" {
			if record.Success {
				return nil
			}
			return errors.New("executing Host could not confirm file operation")
		}
		if _, err := fmt.Fprintln(output, scan.Text()); err != nil {
			return err
		}
	}
	return errors.Join(errors.New("local file request ended without confirmation"), scan.Err())
}
