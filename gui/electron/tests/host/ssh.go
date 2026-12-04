package main

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// startSSHFixture provides actual SSH password authentication and PTY echo on
// loopback. Its trust file and keys are disposable, never user configuration.
func startSSHFixture() (port, trust string, cleanup func(), err error) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", nil, err
	}
	signer, err := gossh.NewSignerFromKey(private)
	if err != nil {
		return "", "", nil, err
	}
	directory, err := os.MkdirTemp("", "channelterm-ssh-fixture-")
	if err != nil {
		return "", "", nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = os.RemoveAll(directory)
		return "", "", nil, err
	}
	_, port, _ = net.SplitHostPort(listener.Addr().String())
	trust = filepath.Join(directory, "known_hosts")
	key, err := gossh.MarshalPrivateKey(private, "disposable fixture")
	if err != nil {
		_ = listener.Close()
		_ = os.RemoveAll(directory)
		return "", "", nil, err
	}
	if err = os.WriteFile(filepath.Join(directory, "identity"), pem.EncodeToMemory(key), 0600); err != nil {
		_ = listener.Close()
		_ = os.RemoveAll(directory)
		return "", "", nil, err
	}
	if err = os.WriteFile(trust, []byte(knownhosts.Line([]string{listener.Addr().String()}, signer.PublicKey())+"\n"), 0600); err != nil {
		_ = listener.Close()
		_ = os.RemoveAll(directory)
		return "", "", nil, err
	}
	config := &gossh.ServerConfig{PasswordCallback: func(meta gossh.ConnMetadata, password []byte) (*gossh.Permissions, error) {
		if (meta.User() != "fixture-user" && meta.User() != "fixture-cwd") || string(password) != "fixture-password" {
			return nil, errors.New("fixture authentication rejected")
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	var mutex sync.Mutex
	var connections []net.Conn
	var workers sync.WaitGroup
	files := sftp.InMemHandler()
	files.FileCmd = memoryFileSpace{files.FileCmd.(sftp.PosixRenameFileCmder)}
	fileHandles := fixtureFileHandles{files.FileGet, files.FilePut}
	files.FileGet, files.FilePut = fileHandles, fileHandles
	accepted := make(chan struct{})
	go func() {
		defer close(accepted)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mutex.Lock()
			connections = append(connections, conn)
			mutex.Unlock()
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer conn.Close()
				server, channels, requests, err := gossh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				defer server.Close()
				go gossh.DiscardRequests(requests)
				for channel := range channels {
					if channel.ChannelType() != "session" {
						_ = channel.Reject(gossh.UnknownChannelType, "session only")
						continue
					}
					stream, requests, err := channel.Accept()
					if err != nil {
						return
					}
					workers.Add(1)
					go func() {
						defer workers.Done()
						serveSSHChannel(stream, requests, files, server.User(), directory)
					}()
				}
			}()
		}
	}()
	cleanup = func() {
		_ = listener.Close()
		<-accepted
		mutex.Lock()
		for _, conn := range connections {
			_ = conn.Close()
		}
		mutex.Unlock()
		workers.Wait()
		_ = os.RemoveAll(directory)
	}
	return port, trust, cleanup, nil
}

// serveSSHChannel allows the PTY and SFTP subsystems to make progress independently.
func serveSSHChannel(stream gossh.Channel, requests <-chan *gossh.Request, files sftp.Handlers, user, directory string) {
	defer stream.Close()
	for req := range requests {
		if req.Type == "subsystem" {
			var subsystem struct{ Name string }
			valid := gossh.Unmarshal(req.Payload, &subsystem) == nil && subsystem.Name == "sftp"
			_ = req.Reply(valid, nil)
			if valid {
				go gossh.DiscardRequests(requests)
				fileServer := sftp.NewRequestServer(slowFileStream{stream}, files)
				_ = fileServer.Serve()
				_ = fileServer.Close()
				break
			}
			continue
		}
		ok := req.Type == "pty-req" || req.Type == "shell"
		_ = req.Reply(ok, nil)
		if req.Type == "shell" {
			go func() {
				for resize := range requests {
					valid := resize.Type == "window-change" && len(resize.Payload) == 16
					if valid {
						_, _ = fmt.Fprintf(stream, "\r\nPTY SIZE %d %d\r\n", binary.BigEndian.Uint32(resize.Payload[:4]), binary.BigEndian.Uint32(resize.Payload[4:8]))
					}
					_ = resize.Reply(valid, nil)
				}
			}()
			_, _ = stream.Write([]byte("SSH fixture ready\r\n"))
			if user == "fixture-cwd" {
				serveWorkingDirectory(stream, directory)
			} else {
				_, _ = io.Copy(stream, stream)
			}
			break
		}
	}
}

// memoryFileSpace reports the capacity of the disposable in-memory peer.
// Its virtual paths have no corresponding host filesystem to query.
type memoryFileSpace struct{ sftp.PosixRenameFileCmder }

func (memoryFileSpace) StatVFS(*sftp.Request) (*sftp.StatVFS, error) {
	return &sftp.StatVFS{Bavail: 100000, Frsize: 4096, Files: 100000, Favail: 99999}, nil
}

// serveWorkingDirectory starts a real disposable shell and accepts only two
// fixed test actions. No received text is interpreted as a shell command.
func serveWorkingDirectory(stream io.ReadWriter, directory string) {
	if err := os.MkdirAll(filepath.Join(directory, "child"), 0700); err != nil {
		return
	}
	cmd := exec.Command("sh")
	query := "printf 'CURRENT:%s\\n' \"$PWD\"\n"
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd.exe", "/d", "/q")
		query = "echo CURRENT:%CD%\r\n"
	}
	cmd.Dir, cmd.Stdout, cmd.Stderr = directory, stream, stream
	input, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		_ = input.Close()
		return
	}
	scanner := bufio.NewScanner(stream)
	for scanner.Scan() {
		switch scanner.Text() {
		case "cd child":
			_, err = io.WriteString(input, "cd child\n")
		case "pwd":
			_, err = io.WriteString(input, query)
		}
		if err != nil {
			break
		}
	}
	_ = input.Close()
	_ = cmd.Wait()
}

// slowFileStream makes progress and cancellation observable without huge test
// files. It delays only this disposable SFTP server, never the PTY echo stream.
type slowFileStream struct{ io.ReadWriteCloser }

func (s slowFileStream) Write(data []byte) (int, error) {
	time.Sleep(2 * time.Millisecond)
	return s.ReadWriteCloser.Write(data)
}

// The upstream memory fixture stores TransferError permanently on the file.
// Real files retain their bytes, not a previous connection's read error. Hide
// that optional callback so reconnect/resume tests model ordinary file handles.
type fixtureFileHandles struct {
	reader sftp.FileReader
	writer sftp.FileWriter
}

func (f fixtureFileHandles) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	reader, err := f.reader.Fileread(r)
	return struct{ io.ReaderAt }{reader}, err
}

func (f fixtureFileHandles) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	writer, err := f.writer.Filewrite(r)
	return struct{ io.WriterAt }{writer}, err
}

func (f fixtureFileHandles) OpenFile(r *sftp.Request) (sftp.WriterAtReaderAt, error) {
	opener, ok := f.writer.(sftp.OpenFileWriter)
	if !ok {
		return nil, errors.New("fixture requires read/write handles")
	}
	file, err := opener.OpenFile(r)
	return struct{ sftp.WriterAtReaderAt }{file}, err
}
