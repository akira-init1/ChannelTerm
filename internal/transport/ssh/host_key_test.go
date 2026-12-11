package ssh

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestChangedHostKeyRequiresApprovalForExactRecord(t *testing.T) {
	for _, mode := range []string{"accept", "hashed", "decline", "cancel", "concurrent-change", "wildcard", "aliases", "multiple", "authority", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			old, next := testSigner(t).PublicKey(), testSigner(t)
			server := startTestServer(t, "", next)
			path := server.config.KnownHostsPath
			addr := net.JoinHostPort(server.config.Host, strconv.Itoa(server.config.Port))
			name := knownhosts.Normalize(addr)
			switch mode {
			case "hashed":
				name = knownhosts.HashHostname(name)
			case "wildcard":
				name = "[*]:" + strconv.Itoa(server.config.Port)
			case "aliases":
				name += ",example.test"
			case "authority":
				name = "@cert-authority " + name
			}
			other := "# unrelated record\r\n" + knownhosts.Line([]string{"127.0.0.1:22"}, old) + "\r\n"
			record := func(k gossh.PublicKey) string {
				return name + " " + strings.TrimSpace(string(gossh.MarshalAuthorizedKey(k))) + " board\r\n"
			}
			expected := other + record(old)
			if mode == "multiple" {
				expected += record(testSigner(t).PublicKey())
			}
			if mode == "revoked" {
				expected += "@revoked " + record(next.PublicKey())
			}
			if err := os.WriteFile(path, []byte(expected), 0600); err != nil {
				t.Fatal(err)
			}
			prompts := 0
			server.config.ConfirmChangedHostKey = func(_ context.Context, key HostKey) (bool, error) {
				prompts++
				if key.Address != knownhosts.Normalize(addr) || key.PreviousFingerprint != gossh.FingerprintSHA256(old) || key.Fingerprint != gossh.FingerprintSHA256(next.PublicKey()) {
					t.Errorf("unexpected replacement prompt: %+v", key)
					return false, nil
				}
				switch mode {
				case "cancel":
					return false, context.Canceled
				case "decline":
					return false, nil
				case "concurrent-change":
					expected = other + record(testSigner(t).PublicKey())
					if err := os.WriteFile(path, []byte(expected), 0600); err != nil {
						return false, err
					}
				}
				return true, nil
			}
			transport, err := New(server.config)
			if err != nil {
				t.Fatal(err)
			}
			stream, err := transport.Connect(context.Background())
			if stream != nil {
				defer stream.Close()
			}
			success := mode == "accept" || mode == "hashed"
			if (err == nil) != success {
				t.Fatalf("connection error = %v, want success=%v", err, success)
			}
			if success {
				expected = other + record(next.PublicKey())
			}
			wantPrompts := 1
			switch mode {
			case "aliases", "wildcard", "multiple", "authority", "revoked":
				wantPrompts = 0
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != expected || prompts != wantPrompts {
				t.Fatalf("trust file or prompts differ: error=%v prompts=%d want=%d", err, prompts, wantPrompts)
			}
		})
	}
}

// TestUnknownHostPrefersRawKey verifies first-use confirmation when a server
// also offers an untrusted certificate, for both shell and file connections.
// Refusal, cancellation, missing interaction, and certificate-only peers must
// still fail without changing trust; acceptance persists only the raw key.
func TestUnknownHostPrefersRawKey(t *testing.T) {
	for _, connection := range []string{"shell", "files"} {
		for _, mode := range []string{"empty", "missing", "unrelated-authority", "reject", "cancel", "strict", "certificate-only"} {
			t.Run(connection+"/"+mode, func(t *testing.T) {
				host, authority := testSigner(t), testSigner(t)
				certificate := &gossh.Certificate{
					Key: host.PublicKey(), CertType: gossh.HostCert,
					ValidPrincipals: []string{"127.0.0.1"}, ValidBefore: gossh.CertTimeInfinity,
				}
				if err := certificate.SignCert(rand.Reader, authority); err != nil {
					t.Fatal(err)
				}
				certified, err := gossh.NewCertSigner(certificate, host)
				if err != nil {
					t.Fatal(err)
				}
				keys := []gossh.Signer{host, certified}
				if mode == "certificate-only" {
					keys = []gossh.Signer{certified}
				}
				server := startTestServer(t, "", keys...)
				original := ""
				if mode == "unrelated-authority" {
					original = "@cert-authority " + knownhosts.Line([]string{"other.example.test"}, authority.PublicKey()) + "\n"
				}
				if err := os.WriteFile(server.config.KnownHostsPath, []byte(original), 0600); err != nil {
					t.Fatal(err)
				}
				if mode == "missing" {
					if err := os.Remove(server.config.KnownHostsPath); err != nil {
						t.Fatal(err)
					}
				}
				prompts := 0
				server.config.ConfirmHostKey = func(_ context.Context, key HostKey) (bool, error) {
					prompts++
					if key.Algorithm != host.PublicKey().Type() || key.Fingerprint != gossh.FingerprintSHA256(host.PublicKey()) {
						t.Errorf("confirmation did not describe the raw host key: %+v", key)
					}
					if mode == "cancel" {
						return false, context.Canceled
					}
					return mode != "reject", nil
				}
				if mode == "strict" {
					server.config.ConfirmHostKey = nil
				}
				connect := func() error {
					transport, err := New(server.config)
					if err != nil {
						return err
					}
					if connection == "files" {
						files, err := transport.OpenFiles(context.Background(), "scp")
						if err != nil {
							return err
						}
						return files.Close()
					}
					stream, err := transport.Connect(context.Background())
					if err != nil {
						return err
					}
					return stream.Close()
				}
				err = connect()
				accepted := mode == "empty" || mode == "missing" || mode == "unrelated-authority"
				wantPrompts := 1
				if mode == "strict" || mode == "certificate-only" {
					wantPrompts = 0
				}
				if (err == nil) != accepted || prompts != wantPrompts {
					t.Fatalf("connection error=%v, prompts=%d; want accepted=%v, prompts=%d", err, prompts, accepted, wantPrompts)
				}
				if !accepted {
					var stage *StageError
					if !errors.As(err, &stage) || stage.Stage != "host-key" {
						t.Fatalf("lost host-key rejection: %v", err)
					}
					if mode == "cancel" && !errors.Is(err, context.Canceled) {
						t.Fatalf("lost cancellation: %v", err)
					}
				} else {
					address := net.JoinHostPort(server.config.Host, strconv.Itoa(server.config.Port))
					original += knownhosts.Line([]string{address}, host.PublicKey()) + "\n"
					if err := connect(); err != nil || prompts != 1 {
						t.Fatalf("reconnect did not reuse trusted raw key: prompts=%d err=%v", prompts, err)
					}
				}
				stored, readErr := os.ReadFile(server.config.KnownHostsPath)
				if readErr != nil || string(stored) != original {
					t.Fatalf("unexpected trust contents: %q, %v", stored, readErr)
				}
			})
		}
	}
}

// TestConnectPrefersKnownHostKey covers a server that offers an additional key
// preferred by the backend, while the existing trusted key remains available.
func TestConnectPrefersKnownHostKey(t *testing.T) {
	ecdsaKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecdsaSigner, err := gossh.NewSignerFromKey(ecdsaKey)
	if err != nil {
		t.Fatal(err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaSigner, err := gossh.NewSignerFromKey(rsaKey)
	if err != nil {
		t.Fatal(err)
	}
	// A known_hosts RSA key must enable RSA SHA-2 negotiation, not just the
	// legacy ssh-rsa signature algorithm which modern servers may disable.
	rsaSHA2, err := gossh.NewSignerWithAlgorithms(rsaSigner.(gossh.AlgorithmSigner), []string{gossh.KeyAlgoRSASHA256, gossh.KeyAlgoRSASHA512})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		signer gossh.Signer
		hashed bool
	}{
		{"ed25519", testSigner(t), false},
		{"hashed-ed25519", testSigner(t), true},
		{"rsa-sha2", rsaSHA2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := startTestServer(t, "", tc.signer, ecdsaSigner)
			original, err := os.ReadFile(server.config.KnownHostsPath)
			if err != nil {
				t.Fatal(err)
			}
			if tc.hashed {
				host, rest, _ := strings.Cut(string(original), " ")
				original = []byte(knownhosts.HashHostname(host) + " " + rest)
				if err := os.WriteFile(server.config.KnownHostsPath, original, 0600); err != nil {
					t.Fatal(err)
				}
			}
			prompts := 0
			server.config.ConfirmHostKey = func(context.Context, HostKey) (bool, error) {
				prompts++
				return false, nil
			}
			transport, err := New(server.config)
			if err != nil {
				t.Fatal(err)
			}
			stream, err := transport.Connect(context.Background())
			if err != nil {
				t.Fatalf("trusted key still available: %v", err)
			}
			if err := stream.Close(); err != nil {
				t.Fatal(err)
			}
			files, err := transport.OpenFiles(context.Background(), "scp")
			if err != nil {
				t.Fatalf("file connection did not select trusted key: %v", err)
			}
			if err := files.Close(); err != nil {
				t.Fatal(err)
			}
			stored, err := os.ReadFile(server.config.KnownHostsPath)
			if err != nil || string(stored) != string(original) || prompts != 0 {
				t.Fatalf("known host prompted or trust changed: prompts=%d err=%v", prompts, err)
			}
		})
	}
}

// TestHostKeyPreferenceMatchesTrustRecords exercises the backend's matching
// rules without DNS/network access, including exclusions and port isolation.
func TestHostKeyPreferenceMatchesTrustRecords(t *testing.T) {
	key := testSigner(t).PublicKey()
	unknown, err := knownhosts.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, pattern, address string
		matched                bool
	}{
		{"wildcard", "[*.example.test]:2222", "shell.example.test:2222", true},
		{"negated", "[*.example.test]:2222,![blocked.example.test]:2222", "blocked.example.test:2222", false},
		{"other-port", "[shell.example.test]:2222", "shell.example.test:22", false},
		{"other-host", "shell.example.test", "other.example.test:22", false},
		{"ipv6", "[::1]:2222", "[::1]:2222", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "known_hosts")
			if err := os.WriteFile(file, []byte(knownhosts.Line([]string{tc.pattern}, key)+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			verify, err := knownhosts.New(file)
			if err != nil {
				t.Fatal(err)
			}
			remote := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 2222}
			algorithms := preferredHostKeyAlgorithms(verify, nil, tc.address, remote)
			if !tc.matched {
				if !slices.Equal(algorithms, preferredHostKeyAlgorithms(unknown, nil, tc.address, remote)) {
					t.Fatalf("unmatched record influenced host-key preference: %v", algorithms)
				}
				return
			}
			for _, algorithm := range algorithms {
				if strings.Contains(algorithm, "-cert-") {
					continue
				}
				if algorithm != gossh.KeyAlgoED25519 {
					t.Fatalf("first raw host key algorithm = %s", algorithm)
				}
				return
			}
			t.Fatal("matching trusted key was not offered")
		})
	}
}

// TestHostKeyPreferenceStillRejectsChangedAndRevokedKeys verifies that ordering
// cannot approve replacement keys, alter trust records, or solicit credentials.
func TestHostKeyPreferenceStillRejectsChangedAndRevokedKeys(t *testing.T) {
	for _, mode := range []string{"changed", "unavailable", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			host := testSigner(t)
			if mode == "unavailable" {
				key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				host, err = gossh.NewSignerFromKey(key)
				if err != nil {
					t.Fatal(err)
				}
			}
			server := startTestServer(t, "password", host)
			original, err := os.ReadFile(server.config.KnownHostsPath)
			if err != nil {
				t.Fatal(err)
			}
			address := net.JoinHostPort(server.config.Host, strconv.Itoa(server.config.Port))
			data := []byte(knownhosts.Line([]string{address}, testSigner(t).PublicKey()) + "\n")
			if mode == "revoked" {
				data = append(append([]byte(nil), original...), append([]byte("@revoked "), original...)...)
			}
			if err := os.WriteFile(server.config.KnownHostsPath, data, 0600); err != nil {
				t.Fatal(err)
			}
			server.config.PrivateKeyPath = ""
			prompts, passwords := 0, 0
			server.config.ConfirmHostKey = func(context.Context, HostKey) (bool, error) { prompts++; return true, nil }
			server.config.Password = func(context.Context) ([]byte, error) { passwords++; return []byte("fixture-password"), nil }
			transport, err := New(server.config)
			if err != nil {
				t.Fatal(err)
			}
			stream, err := transport.Connect(context.Background())
			if stream != nil {
				_ = stream.Close()
				t.Fatal("untrusted server accepted")
			}
			var stage *StageError
			if !errors.As(err, &stage) || stage.Stage != "host-key" || prompts != 0 || passwords != 0 {
				t.Fatalf("trust rejection changed: err=%v prompts=%d passwords=%d", err, prompts, passwords)
			}
			if mode == "revoked" {
				var revoked *knownhosts.RevokedError
				if !errors.As(err, &revoked) {
					t.Fatalf("lost revocation error: %v", err)
				}
			}
			stored, readErr := os.ReadFile(server.config.KnownHostsPath)
			if readErr != nil || string(stored) != string(data) {
				t.Fatalf("rejected host changed trust file: %v", readErr)
			}
		})
	}
}

// TestHostKeyPreferencePreservesCertificates uses different CA/host key types:
// the authority record's type must not restrict the certified host algorithm.
func TestHostKeyPreferencePreservesCertificates(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := gossh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	host := testSigner(t)
	certificate := &gossh.Certificate{
		Key: host.PublicKey(), CertType: gossh.HostCert,
		ValidPrincipals: []string{"127.0.0.1"}, ValidBefore: gossh.CertTimeInfinity,
	}
	if err := certificate.SignCert(rand.Reader, authority); err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.NewCertSigner(certificate, host)
	if err != nil {
		t.Fatal(err)
	}
	server := startTestServer(t, "", signer, authority)
	address := net.JoinHostPort(server.config.Host, strconv.Itoa(server.config.Port))
	if err := os.WriteFile(server.config.KnownHostsPath, []byte("@cert-authority "+knownhosts.Line([]string{address}, authority.PublicKey())+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	transport, err := New(server.config)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := transport.Connect(context.Background())
	if err != nil {
		t.Fatalf("trusted certificate was not selected: %v", err)
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestHostKeyPreferenceDistinguishesRawKeysAndAuthorities covers servers offering
// both a certificate and its raw key, including a CA with the same key algorithm.
func TestHostKeyPreferenceDistinguishesRawKeysAndAuthorities(t *testing.T) {
	for _, trust := range []string{"raw", "hashed-raw", "authority", "hashed-authority", "wildcard-authority", "both"} {
		t.Run(trust, func(t *testing.T) {
			host, authority := testSigner(t), testSigner(t)
			certificate := &gossh.Certificate{
				Key: host.PublicKey(), CertType: gossh.HostCert,
				ValidPrincipals: []string{"127.0.0.1"}, ValidBefore: gossh.CertTimeInfinity,
			}
			if err := certificate.SignCert(rand.Reader, authority); err != nil {
				t.Fatal(err)
			}
			certified, err := gossh.NewCertSigner(certificate, host)
			if err != nil {
				t.Fatal(err)
			}
			server := startTestServer(t, "", host, certified)
			address := net.JoinHostPort(server.config.Host, strconv.Itoa(server.config.Port))
			rawAddress := address
			if trust == "hashed-raw" {
				rawAddress = knownhosts.HashHostname(knownhosts.Normalize(address))
			}
			// Unrelated authority records must not promote this host's certificate.
			records := "# fixture trust\n@cert-authority " + knownhosts.Line([]string{"other.example.test"}, authority.PublicKey()) + "\n"
			if trust == "raw" || trust == "hashed-raw" || trust == "both" {
				records += knownhosts.Line([]string{rawAddress}, host.PublicKey()) + "\n"
			}
			if strings.Contains(trust, "authority") || trust == "both" {
				authorityAddress := address
				if trust == "hashed-authority" {
					authorityAddress = knownhosts.HashHostname(knownhosts.Normalize(address))
				} else if trust == "wildcard-authority" {
					authorityAddress = "[127.*]:" + strconv.Itoa(server.config.Port)
				}
				records += "@cert-authority " + knownhosts.Line([]string{authorityAddress}, authority.PublicKey()) + " fixture authority with a multiword comment\n"
			}
			if err := os.WriteFile(server.config.KnownHostsPath, []byte(records), 0600); err != nil {
				t.Fatal(err)
			}
			server.config.ConfirmHostKey = func(context.Context, HostKey) (bool, error) {
				t.Error("known host unexpectedly prompted")
				return false, nil
			}
			transport, err := New(server.config)
			if err != nil {
				t.Fatal(err)
			}
			// Negotiation must use the loaded snapshot, just like verification.
			if err := os.Remove(server.config.KnownHostsPath); err != nil {
				t.Fatal(err)
			}
			stream, err := transport.Connect(context.Background())
			if err != nil {
				t.Fatalf("server offers a trusted identity: %v", err)
			}
			if err := stream.Close(); err != nil {
				t.Fatal(err)
			}
			files, err := transport.OpenFiles(context.Background(), "scp")
			if err != nil {
				t.Fatalf("file connection offers a trusted identity: %v", err)
			}
			if err := files.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
