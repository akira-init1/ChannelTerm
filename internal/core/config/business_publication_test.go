package config

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Kill a writer on either side of durable replacement. The earlier mutation
// exists only in its memory while it holds the real registry lock.
func TestBusinessPublicationProcessDeath(t *testing.T) {
	const fixture = "CHANNELTERM_TEST_GRANT_WRITER"
	const id = "CH-11111111111111111111111111111111"
	if stage := os.Getenv(fixture); stage != "" {
		s := ClientStore{Path: os.Getenv("CHANNELTERM_TEST_GRANT_STORE")}
		agent, tag := os.Getenv("CHANNELTERM_TEST_GRANT_AGENT"), os.Getenv("CHANNELTERM_TEST_GRANT_ISSUANCE")
		waitForKill := func() {
			fmt.Println("writer-ready")
			time.Sleep(30 * time.Second)
			t.Fatal("parent did not terminate writer")
		}
		err := s.updateLoginAuthority(t.Context(), agent, tag, func(a *SSHLoginAuthority) bool {
			delete(a.Business, id)
			if stage == "before" {
				waitForKill()
			}
			return true
		})
		if err != nil {
			t.Fatal(err)
		}
		waitForKill()
		return
	}
	for _, stage := range []string{"before", "after"} {
		t.Run(stage, func(t *testing.T) {
			s := ClientStore{Path: filepath.Join(t.TempDir(), "auth", "clients.json")}
			agent, token, err := s.AddAgent("fixture", "writer")
			if err != nil {
				t.Fatal(err)
			}
			p := SSHBusinessPolicy{ExecutorID: "fixture-executor", ChannelID: id, AgentID: agent.ID, Generation: CredentialGenerationTag(token), Grant: &SSHBusinessGrant{Endpoint: "fixture@board.test", Port: 22, HostKey: "SHA256:" + strings.Repeat("A", 43), Read: true}}
			if err := s.SetBusinessDelegation(t.Context(), p); err != nil {
				t.Fatal(err)
			}
			other := p
			other.ChannelID = "CH-22222222222222222222222222222222"
			if err := s.SetBusinessDelegation(t.Context(), other); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBusinessPublicationProcessDeath$")
			child.Env = append(os.Environ(), fixture+"="+stage, "CHANNELTERM_TEST_GRANT_STORE="+s.Path, "CHANNELTERM_TEST_GRANT_AGENT="+agent.ID, "CHANNELTERM_TEST_GRANT_ISSUANCE="+p.Generation)
			out, err := child.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			child.Stderr = os.Stderr
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if child.ProcessState == nil {
					_ = child.Process.Kill()
					_ = child.Wait()
				}
			}()
			line, err := bufio.NewReader(out).ReadString('\n')
			if err != nil || strings.TrimSpace(line) != "writer-ready" {
				t.Fatal("writer did not reach publication boundary", line, err)
			}
			if err := child.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			if err := child.Wait(); err == nil {
				t.Fatal("writer exited normally")
			}
			authority, err := s.LoginDelegations(ctx, agent.ID, p.Generation)
			if err != nil {
				t.Fatal(err)
			}
			granted := authority.Business[id].Grant
			if (granted != nil) != (stage == "before") || granted != nil && *granted != *p.Grant || authority.Business[other.ChannelID].Grant == nil {
				t.Fatal("crash crossed the durable publication boundary", stage, authority)
			}
		})
	}
}
