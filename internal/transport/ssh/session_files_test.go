package ssh

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
)

// TestAuthenticatedSessionFileChannels exercises a single disposable Transport connection.
// The peer accepts exactly one TCP socket. All supported requests are fixture
// operations on memory; the test never starts a command or reads a real profile.
func TestAuthenticatedSessionFileChannels(t *testing.T) {
	for _, auth := range []string{"password", "publickey"} {
		t.Run(auth, func(t *testing.T) { checkSessionFileChannels(t, auth) })
	}
}
func checkSessionFileChannels(t *testing.T, auth string) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	key := testSigner(t)
	trust := testKnownHosts(t, listener.Addr().String(), key.PublicKey())
	password := rand.Text()
	var logins, channels atomic.Int32
	config := &gossh.ServerConfig{PasswordCallback: func(m gossh.ConnMetadata, p []byte) (*gossh.Permissions, error) {
		if m.User() != "fixture" || string(p) != password {
			return nil, errors.New("fixture credential mismatch")
		}
		logins.Add(1)
		return nil, nil
	}}
	config.AddHostKey(key)
	identity, keyPath := testIdentity(t)
	if auth == "publickey" {
		config.PasswordCallback = nil
		config.PublicKeyCallback = func(m gossh.ConnMetadata, k gossh.PublicKey) (*gossh.Permissions, error) {
			if m.User() != "fixture" || !bytes.Equal(k.Marshal(), identity.PublicKey().Marshal()) {
				return nil, errors.New("fixture identity mismatch")
			}
			logins.Add(1)
			return nil, nil
		}
	}
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		socket, err := listener.Accept()
		if err != nil {
			return
		}
		listener.Close()
		defer socket.Close()
		// The outer test deadline guards this fixture; individual tasks set no socket deadline.
		peer, in, global, err := gossh.NewServerConn(socket, config)
		if err != nil {
			return
		}
		defer peer.Close()
		go gossh.DiscardRequests(global)
		var handlers sync.WaitGroup
		defer handlers.Wait()
		for open := range in {
			if open.ChannelType() != "session" {
				open.Reject(gossh.UnknownChannelType, "fixture session only")
				continue
			}
			ch, requests, err := open.Accept()
			if err != nil {
				return
			}
			channels.Add(1)
			handlers.Add(1)
			go func() {
				defer handlers.Done()
				defer ch.Close()
				for req := range requests {
					var arg struct{ Value string }
					switch req.Type {
					case "pty-req":
						req.Reply(true, nil)
					case "shell":
						req.Reply(true, nil)
						io.Copy(ch, ch)
						return
					case "subsystem":
						if gossh.Unmarshal(req.Payload, &arg) != nil || arg.Value != "sftp" {
							req.Reply(false, nil)
							return
						}
						req.Reply(true, nil)
						srv := sftp.NewRequestServer(ch, sftp.InMemHandler())
						srv.Serve()
						srv.Close()
						return
					case "exec":
						if gossh.Unmarshal(req.Payload, &arg) != nil {
							req.Reply(false, nil)
							return
						}
						switch arg.Value {
						case "scp -t -- '/fixture.bin'":
							req.Reply(true, nil)
							runSCPFixture(t, ch, "scp-upload")
						case "scp -f -- '/fixture.bin'":
							req.Reply(true, nil)
							runSCPFixture(t, ch, "scp-download")
						case "scp -f -- '/refused.bin'":
							req.Reply(true, nil)
							var ack [1]byte
							if _, err := io.ReadFull(ch, ack[:]); err != nil || ack[0] != 0 {
								return
							}
							io.WriteString(ch, "C0600 0 refused.bin\n")
							io.Copy(io.Discard, ch)
						default:
							req.Reply(false, nil)
						}
						return
					default:
						req.Reply(false, nil)
					}
				}
			}()
		}
	}()
	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	cfg := Config{User: "fixture", Host: host, Port: port, KnownHostsPath: trust, Password: func(context.Context) ([]byte, error) { return []byte(password), nil }, Timeout: 3 * time.Second}
	if auth == "publickey" {
		cfg.PrivateKeyPath = keyPath
		cfg.Password = nil
	}
	tr, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	shell := &ShellTransport{Transport: tr}
	pty, err := shell.Connect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		pty.Close()
		select {
		case <-serverDone:
		case <-time.After(10 * time.Second):
			t.Error("fixture did not join")
		}
	}()
	echo := func() {
		t.Helper()
		if _, e := io.WriteString(pty, "probe\n"); e != nil {
			t.Fatal(e)
		}
		readExactly(t, pty, "probe\n")
	}
	echo()
	body := []byte{'A', 0, 'B'}
	digest := sha256.Sum256(body)
	sub, err := shell.OpenSessionFiles(t.Context(), "sftp")
	if err != nil {
		t.Fatal(err)
	}
	writer, err := sub.Create("/fixture.bin", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := sub.Open("/fixture.bin")
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(got) != digest {
		t.Fatal("SFTP body mismatch")
	}
	sub.Close()
	echo()
	files, err := shell.OpenSessionFiles(t.Context(), "scp")
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	src := fstest.MapFS{"fixture.bin": &fstest.MapFile{Data: body, Mode: 0644}}
	n, size, err := files.UploadSCP(src, "fixture.bin", "/fixture.bin", false, true, nil, nil)
	if err != nil || n != 1 || size != int64(len(body)) {
		t.Fatalf("SCP upload: %v", err)
	}
	var received bytes.Buffer
	n, err = files.DownloadSCP("/fixture.bin", false, func(_ SCPEntry, r io.Reader) error { _, err := io.Copy(&received, r); return err }, nil)
	if err != nil || n != 1 || sha256.Sum256(received.Bytes()) != digest {
		t.Fatalf("SCP download: %v", err)
	}
	echo()
	t.Logf("cooperative peer: sockets=1 authentications=%d channels=%d SFTP/SCP payloads=%d bytes each, PTY echo passed after both protocols", logins.Load(), channels.Load(), len(body))
	refusal := errors.New("fixture destination refused local write")
	_, err = files.DownloadSCP("/refused.bin", false, func(SCPEntry, io.Reader) error { return refusal }, nil)
	if !errors.Is(err, refusal) {
		t.Fatalf("expected local write failure: %v", err)
	}
	echo()
	if logins.Load() != 1 || channels.Load() != 5 {
		t.Fatal("unexpected authentication or channel count")
	}
	t.Log("local SCP destination error returned; original PTY echo passed and no second authentication was possible")
}
