package ssh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	gossh "golang.org/x/crypto/ssh"
)

func TestSetupKeyConcurrentRecoveryAndConflicts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identities", "ChannelTerm_ed25519")
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := SetupKey(ctx, path, "", nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	public, err := os.ReadFile(path + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("private permissions: %v, %v", info, err)
		}
	}
	if err = os.Remove(path + ".pub"); err != nil {
		t.Fatal(err)
	}
	restored, err := SetupKey(ctx, path, "", nil)
	if err != nil || !bytes.Equal(public, restored) {
		t.Fatalf("public recovery failed: %v", err)
	}
	if _, err = SetupKey(ctx, path, path, nil); err == nil {
		t.Fatal("overwrote an identity on import")
	}
	if err = os.WriteFile(path+".pub", []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = SetupKey(ctx, path, "", nil); err == nil {
		t.Fatal("accepted unrelated public half")
	}
	same, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(same, original) {
		t.Fatal("private key changed")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err = SetupKey(ctx, path, "", nil); err == nil {
		t.Fatal("replaced orphaned public key")
	}
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("generated unwanted private key")
	}
}

func TestSetupKeyImportPreservesEncryption(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "external")
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := gossh.MarshalPrivateKeyWithPassphrase(key, "fixture", []byte("fixture-passphrase"))
	if err != nil {
		t.Fatal(err)
	}
	original := pem.EncodeToMemory(block)
	if err = os.WriteFile(source, original, 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "identities", "vendor")
	pub, err := SetupKey(context.Background(), path, source, nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pub, gossh.MarshalAuthorizedKey(signer.PublicKey())) {
		t.Fatal("wrong public key")
	}
	for _, file := range []string{source, path} {
		data, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(data, original) {
			t.Fatal("changed encrypted key")
		}
	}
}
