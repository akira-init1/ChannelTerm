package mcp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type fixtureSpace struct{ sftp.FileCmder }

func (fixtureSpace) StatVFS(*sftp.Request) (*sftp.StatVFS, error) {
	return &sftp.StatVFS{Bavail: 100000, Frsize: 4096, Files: 100000, Favail: 99999}, nil
}

// The peer serves a bounded number of sequential logins. Its SCP command dispatcher
// recognizes the fixture operations on one memory file and never starts a shell.
type filePeer struct {
	hostFingerprint                       string
	socket                                atomic.Pointer[net.TCPConn]
	hold, reject                          atomic.Bool
	pauseNext                             atomic.Pointer[channelPause]
	refused                               atomic.Int32
	pending                               chan gossh.NewChannel
	pty                                   chan gossh.Channel
	authenticated, channels, keyExchanges atomic.Int32
	mu                                    sync.Mutex
	stored                                []byte
}

// channelPause holds one real SSH channel open until the test permits admission.
type channelPause struct {
	arrived chan struct{}
	resume  chan struct{}
}

type fixtureHostSigner struct {
	gossh.Signer
	count *atomic.Int32
}

func (s fixtureHostSigner) Sign(r io.Reader, data []byte) (*gossh.Signature, error) {
	s.count.Add(1)
	return s.Signer.Sign(r, data)
}

var fixtureBody = bytes.Repeat([]byte("ChannelTerm\x00transfer\n"), 1024)

func liveFilePeer(t *testing.T, auth string, logins int) (sshtransport.Config, *filePeer) {
	t.Helper()
	return liveFilePeerWithNextKey(t, auth, logins, nil)
}

// Both keys are trusted at the SSH layer so a different peer on the same
// listener must be detected independently by saved Channel binding.
func liveFilePeerWithNextKey(t *testing.T, auth string, logins int, next gossh.Signer) (sshtransport.Config, *filePeer) {
	return liveFilePeerWithShell(t, auth, logins, next, func(ch gossh.Channel) { _, _ = io.Copy(ch, ch) })
}

func liveFilePeerWithShell(t *testing.T, auth string, logins int, next gossh.Signer, shell func(gossh.Channel)) (sshtransport.Config, *filePeer) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	key, _ := liveFixtureIdentity(t)
	trust := filepath.Join(t.TempDir(), "known_hosts")
	hosts := []string{listener.Addr().String()}
	entries := knownhosts.Line(hosts, key.PublicKey()) + "\n"
	if next != nil {
		entries += knownhosts.Line(hosts, next.PublicKey()) + "\n"
	}
	if err := os.WriteFile(trust, []byte(entries), 0600); err != nil {
		t.Fatal(err)
	}
	password := rand.Text()
	h := sftp.InMemHandler()
	h.FileCmd = fixtureSpace{h.FileCmd}
	peerState := &filePeer{hostFingerprint: gossh.FingerprintSHA256(key.PublicKey()), pending: make(chan gossh.NewChannel, 1), pty: make(chan gossh.Channel, 1)}
	config := &gossh.ServerConfig{PasswordCallback: func(m gossh.ConnMetadata, p []byte) (*gossh.Permissions, error) {
		if m.User() != "fixture" || string(p) != password {
			return nil, errors.New("fixture credential mismatch")
		}
		return nil, nil
	}}
	if auth == "publickey" {
		config.Ciphers = []string{"aes128-ctr"}
		config.RekeyThreshold = 4096
	}
	config.AddHostKey(fixtureHostSigner{key, &peerState.keyExchanges})
	identity, keyPath := liveFixtureIdentity(t)
	if auth == "publickey" {
		config.PasswordCallback = nil
		config.PublicKeyCallback = func(m gossh.ConnMetadata, k gossh.PublicKey) (*gossh.Permissions, error) {
			if m.User() != "fixture" || !bytes.Equal(k.Marshal(), identity.PublicKey().Marshal()) {
				return nil, errors.New("fixture identity mismatch")
			}
			return nil, nil
		}
	}
	serverDone := make(chan struct{})
	serve := func(socket net.Conn) {
		defer socket.Close()
		peerState.socket.Store(socket.(*net.TCPConn))
		// The outer test deadline guards this fixture; individual tasks set no socket deadline.
		peer, in, global, err := gossh.NewServerConn(socket, config)
		if err != nil {
			return
		}
		peerState.authenticated.Add(1)
		defer peer.Close()
		go gossh.DiscardRequests(global)
		var handlers sync.WaitGroup
		defer handlers.Wait()
		for open := range in {
			if open.ChannelType() != "session" {
				open.Reject(gossh.UnknownChannelType, "fixture session only")
				continue
			}
			if pause := peerState.pauseNext.Swap(nil); pause != nil {
				close(pause.arrived)
				select {
				case <-pause.resume:
				case <-t.Context().Done():
					return
				}
			}
			if peerState.hold.Load() {
				peerState.pending <- open
				continue
			}
			if peerState.reject.Load() {
				peerState.refused.Add(1)
				_ = open.Reject(gossh.ResourceShortage, "fixture channel limit")
				continue
			}
			ch, requests, err := open.Accept()
			if err != nil {
				return
			}
			peerState.channels.Add(1)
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
						peerState.pty <- ch
						req.Reply(true, nil)
						shell(ch)
						return
					case "subsystem":
						if gossh.Unmarshal(req.Payload, &arg) != nil || arg.Value != "sftp" {
							req.Reply(false, nil)
							return
						}
						req.Reply(true, nil)
						srv := sftp.NewRequestServer(ch, h)
						srv.Serve()
						srv.Close()
						return
					case "exec":
						if gossh.Unmarshal(req.Payload, &arg) != nil {
							req.Reply(false, nil)
							return
						}
						req.Reply(true, nil)
						peerState.scp(t, ch, arg.Value)
						return
					default:
						req.Reply(false, nil)
					}
				}
			}()
		}
	}
	go func() {
		defer close(serverDone)
		defer listener.Close()
		for i := range logins {
			if i == 1 && next != nil {
				config.AddHostKey(next)
			}
			socket, err := listener.Accept()
			if err != nil {
				return
			}
			serve(socket)
		}
	}()
	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	cfg := sshtransport.Config{User: "fixture", Host: host, Port: port, KnownHostsPath: trust, Password: func(context.Context) ([]byte, error) { return []byte(password), nil }, Timeout: 3 * time.Second}
	if auth == "publickey" {
		cfg.PrivateKeyPath = keyPath
		cfg.Password = nil
	}

	t.Cleanup(func() {
		listener.Close()
		select {
		case <-serverDone:
		case <-time.After(5 * time.Second):
			t.Error("SSH fixture did not exit")
		}
	})
	return cfg, peerState
}

func liveFixtureIdentity(t *testing.T) (gossh.Signer, string) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded}), 0600); err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return signer, path
}
func (p *filePeer) scp(t *testing.T, ch gossh.Channel, command string) {
	defer ch.SendRequest("exit-status", false, gossh.Marshal(struct{ Status uint32 }{0}))
	reader := bufio.NewReader(ch)
	switch {
	case strings.Contains(command, "stat -f -c"):
		io.WriteString(ch, "100000 4096 99999 100000\n")
	case strings.Contains(command, "stat -c"):
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.stored == nil {
			io.WriteString(ch, "missing")
		} else {
			fmt.Fprintf(ch, "8180 %d\n", len(p.stored))
		}
	case command == "command -v sha256sum >/dev/null":
	case strings.HasPrefix(command, "if test -d "):
		io.WriteString(ch, "f")
	case strings.HasPrefix(command, "sha256sum < "):
		p.mu.Lock()
		defer p.mu.Unlock()
		fmt.Fprintf(ch, "%x  -\n", sha256.Sum256(p.stored))
	case strings.Contains(command, "scp -t "):
		ch.Write([]byte{0})
		if _, err := reader.ReadString('\n'); err != nil {
			return
		}
		ch.Write([]byte{0})
		data := make([]byte, len(fixtureBody)+1)
		if _, err := io.ReadFull(reader, data); err != nil || data[len(fixtureBody)] != 0 {
			t.Error("incomplete SCP upload")
			return
		}
		p.mu.Lock()
		p.stored = data[:len(fixtureBody)]
		p.mu.Unlock()
		ch.Write([]byte{0})
		io.Copy(io.Discard, reader)
	case strings.Contains(command, "scp -f "):
		if _, err := reader.ReadByte(); err != nil {
			return
		}
		fmt.Fprintf(ch, "C0600 %d target\n", len(fixtureBody))
		if _, err := reader.ReadByte(); err != nil {
			return
		}
		p.mu.Lock()
		ch.Write(p.stored)
		p.mu.Unlock()
		ch.Write([]byte{0})
		reader.ReadByte()
	default:
		t.Errorf("unexpected fixture command %q", command)
	}
}
