package command

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

const sshControlPath = "/channelterm/local-ssh"

// The MCP bearer may be shared with an agent. A separate per-user credential
// authenticates both ends before local file selections or SSH prompts cross
// the loopback connection. A process merely occupying the port has neither key.
func localSSHTLS() (*tls.Config, error) {
	path, err := config.DefaultPath()
	if err != nil {
		return nil, err
	}
	secret, err := config.LoadOrCreateHTTPAuthToken(filepath.Join(filepath.Dir(path), "ssh", "local-control-key"))
	if err != nil {
		return nil, err
	}
	seed, err := base64.RawURLEncoding.DecodeString(secret)
	if err != nil {
		return nil, err
	}
	key := ed25519.NewKeyFromSeed(seed)
	clear(seed)
	const name = "channelterm.localhost"
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{name}, NotBefore: time.Unix(0, 0), NotAfter: time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC), BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, RootCAs: roots, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert, ServerName: name}, nil
}

// dialOperator upgrades one loopback HTTP connection; no credential is sent
// in the upgrade request. TLS authenticates the Host before operator input.
func dialOperator(ctx context.Context, address string, cfg *tls.Config) (net.Conn, error) {
	raw, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			raw.Close()
		}
	}()
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	raw.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err = fmt.Fprintf(raw, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: channelterm-local-ssh\r\n\r\n", sshControlPath, address); err != nil {
		return nil, err
	}
	// Reading only the status line and fixed upgrade headers bounds even a
	// non-ChannelTerm listener. The peer waits for ClientHello before TLS data.
	br := bufio.NewReader(io.LimitReader(raw, 4096))
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return nil, fmt.Errorf("address %s is in use; could not identify a compatible ChannelTerm Host: %w", address, err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("Upgrade") != "channelterm-local-ssh" {
		return nil, fmt.Errorf("address %s is in use by a listener that is not a compatible ChannelTerm Host", address)
	}
	conn := tls.Client(raw, cfg)
	if err = conn.HandshakeContext(ctx); err != nil {
		return nil, fmt.Errorf("authenticate local SSH Host: %w", err)
	}
	raw.SetDeadline(time.Time{})
	ok = true
	return conn, nil
}
