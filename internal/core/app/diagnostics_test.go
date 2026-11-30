package app

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func diagnosticFiles(t *testing.T, a *Application, archive DiagnosticArchive) map[string][]byte {
	t.Helper()
	var buf []byte
	for offset := 0; ; {
		chunk, err := a.ReadDiagnostic(WithLocalOperator(t.Context()), archive.ID, offset, 37)
		if err != nil {
			t.Fatal(err)
		}
		buf = append(buf, chunk.Data...)
		offset = chunk.Next
		if chunk.EOF {
			break
		}
	}
	sum := sha256.Sum256(buf)
	if len(buf) != archive.Size || hex.EncodeToString(sum[:]) != archive.SHA256 {
		t.Fatal("archive integrity mismatch")
	}
	zr, err := zip.NewReader(bytes.NewReader(buf), int64(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		r, e := f.Open()
		if e != nil {
			t.Fatal(e)
		}
		files[f.Name], e = io.ReadAll(r)
		_ = r.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	return files
}

func TestDiagnosticSnapshotLosslessAndMetadataOptIn(t *testing.T) {
	a, s := newSerialTestApplication(t)
	a.build = BuildProvenance{Version: "test-version", Commit: "fake-commit", Time: "test-time"}
	raw := []byte("output\xff\xd3\x1b[6n\r\n")
	s.emitOutput(raw)
	_, _ = s.Write(session.WriteRequest{Actor: session.ActorUser, Data: []byte("secret-input")})
	s.PublishEvent(session.Event{Type: session.EventTerminalCommandStarted, Metadata: map[string]any{"command": "secret-command", "owner": "secret-owner", "command_id": "CMD-fake"}})
	for _, includeRaw := range []bool{false, true} {
		archive, err := a.ExportDiagnostics(WithLocalOperator(t.Context()), "SER-1", includeRaw)
		if err != nil {
			t.Fatal(err)
		}
		files := diagnosticFiles(t, a, archive)
		if !includeRaw {
			if _, ok := files["terminal.bin"]; ok {
				t.Fatal("raw bytes included by default")
			}
			if bytes.Contains(files["activity.jsonl"], []byte("data_base64")) {
				t.Fatal("input payload included by default")
			}
		} else {
			decoded, e := hex.DecodeString(strings.TrimSpace(string(files["terminal.hex"])))
			if e != nil || !bytes.Equal(decoded, raw) || !bytes.Equal(files["terminal.bin"], raw) {
				t.Fatal("raw evidence changed")
			}
			if !bytes.Contains(files["terminal.log"], []byte("<0xFF@6>")) {
				t.Fatalf("derived view: %s", files["terminal.log"])
			}
		}
		if bytes.Contains(files["events.jsonl"], []byte("secret-")) {
			t.Fatal("private metadata leaked")
		}
		var manifest map[string]any
		if e := json.Unmarshal(files["manifest.json"], &manifest); e != nil {
			t.Fatal(e)
		}
		if manifest["version"] != "test-version" || manifest["commit"] != "fake-commit" {
			t.Fatalf("provenance: %v", manifest)
		}
		if _, ok := files["rx-index.jsonl"]; ok {
			t.Fatal("snapshot invented observation times")
		}
	}
}

func TestDiagnosticsExpiryEvictionBoundsAndCancellation(t *testing.T) {
	a, _ := newSerialTestApplication(t)
	first, err := a.ExportDiagnostics(WithLocalOperator(t.Context()), "SER-1", false)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < diagnosticCountLimit; i++ {
		if _, err := a.ExportDiagnostics(WithLocalOperator(t.Context()), "SER-1", false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.ReadDiagnostic(WithLocalOperator(t.Context()), first.ID, 0, 1); !errors.Is(err, ErrDiagnosticNotFound) {
		t.Fatalf("eviction error=%v", err)
	}
	latest := a.diagnostics.entries[len(a.diagnostics.entries)-1].info
	for _, tc := range [][2]int{{-1, 1}, {0, 0}, {0, 65537}, {latest.Size + 1, 1}} {
		if _, err := a.ReadDiagnostic(WithLocalOperator(t.Context()), latest.ID, tc[0], tc[1]); err == nil {
			t.Fatalf("accepted invalid range %v", tc)
		}
	}
	a.diagnostics.entries[len(a.diagnostics.entries)-1].info.ExpiresAt = time.Now().Add(-time.Second)
	if _, err := a.ReadDiagnostic(WithLocalOperator(t.Context()), latest.ID, 0, 1); !errors.Is(err, ErrDiagnosticNotFound) {
		t.Fatal("expired archive readable")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.ExportDiagnostics(ctx, "SER-1", true); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel error=%v", err)
	}
	if _, err := a.ReadDiagnostic(WithLocalOperator(t.Context()), "../../secret", 0, 1); !errors.Is(err, ErrDiagnosticNotFound) {
		t.Fatal("path treated as archive")
	}
}

func TestDiagnosticCaptureBoundsAndGapMapping(t *testing.T) {
	c := &diagnosticCapture{}
	c.append(session.OutputChunk{Data: []byte("abc"), Next: 103})
	c.append(session.OutputChunk{Data: []byte("def"), Next: 203, Dropped: true})
	if len(c.segments) != 2 || c.segments[1].Start != 200 || c.segments[1].Offset != 3 || !c.segments[1].Dropped {
		t.Fatalf("segments=%+v", c.segments)
	}
	c.append(session.OutputChunk{Data: bytes.Repeat([]byte{0xff}, diagnosticRawLimit), Next: session.OutputCursor(diagnosticRawLimit + 203)})
	if len(c.data) != diagnosticRawLimit || !c.truncated {
		t.Fatal("capture unbounded or silent truncation")
	}
}

func TestDiagnosticEvidenceRequiresItsOriginatingPrincipal(t *testing.T) {
	a, _ := newSerialTestApplication(t)
	if _, err := a.ExportDiagnostics(t.Context(), "SER-1", true); !errors.Is(err, ErrControlRequired) {
		t.Error("anonymous snapshot accepted", err)
	}
	archive, err := a.ExportDiagnostics(WithLocalOperator(t.Context()), "SER-1", true)
	if err != nil {
		t.Fatal(err)
	}
	other := WithCredentialGeneration(WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: "CL-other", Kind: "agent"}), ClientAccess{}), "other-issuance")
	if chunk, err := a.ReadDiagnostic(other, archive.ID, 0, 32); !errors.Is(err, ErrDiagnosticNotFound) || len(chunk.Data) != 0 {
		t.Error("another credential retrieved archive bytes", len(chunk.Data), err)
	}
	request := bootTestRequest()
	request.Timeout = time.Millisecond
	if result, err := a.EnterUBoot(t.Context(), "SER-1", request); !errors.Is(err, ErrControlRequired) || result.OperationID != "" {
		t.Error("anonymous boot operation admitted", result, err)
	}
}

func TestDiagnosticDownloadChecksCredentialDelegationAndOriginalEndpoint(t *testing.T) {
	a, s := newSerialTestApplication(t)
	base := WithCredentialGeneration(WithClientAccess(WithClientIdentity(t.Context(),
		session.ClientIdentity{ID: "CL-original", Kind: "agent"}), ClientAccess{Write: true}), "original-issuance")
	_, proof := registerInstance(t, a, base)
	use, err := a.SetClientUse(base, proof, "diagnostics", s.ID(), "operation")
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := a.DelegateClientInstance(base, proof, use.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, childProof, err := a.RegisterClientInstance(base, InstanceRegistration{Name: "child", Entry: "cli", Delegation: ticket})
	if err != nil {
		t.Fatal(err)
	}
	bind := func(p InstanceProof) context.Context {
		t.Helper()
		ctx, err := a.BindClientInstance(WithInstanceProof(base, p), "mcp")
		if err != nil {
			t.Fatal(err)
		}
		status, err := a.SessionControl(ctx, s.ID())
		if err != nil {
			t.Fatal(err)
		}
		return WithControlProof(ctx, controlProof(status))
	}
	parent, child := bind(proof), bind(childProof)
	parentArchive, err := a.ExportDiagnostics(parent, s.ID(), true)
	if err != nil {
		t.Fatal(err)
	}
	childArchive, err := a.ExportDiagnostics(child, s.ID(), false)
	if err != nil {
		t.Fatal(err)
	}
	assertDenied := func(ctx context.Context, archive DiagnosticArchive, want error) {
		t.Helper()
		chunk, err := a.ReadDiagnostic(ctx, archive.ID, 0, 8)
		if !errors.Is(err, want) || len(chunk.Data) != 0 || chunk.Archive.ID != "" {
			t.Fatal("archive should be unavailable", chunk, err)
		}
	}
	assertDenied(child, parentArchive, ErrDiagnosticNotFound)
	assertDenied(base, childArchive, ErrDiagnosticNotFound)
	assertDenied(WithCredentialGeneration(base, "replacement"), parentArchive, ErrDiagnosticNotFound)
	assertDenied(WithStdioObserver(t.Context()), parentArchive, ErrDiagnosticNotFound)
	if chunk, err := a.ReadDiagnostic(child, childArchive.ID, 0, 2); err != nil || chunk.Archive != childArchive || string(chunk.Data) != "PK" {
		t.Fatal("active delegate lost its own archive", chunk, err)
	}
	key := a.connectionFor(s.ID())
	old, ok := a.manager.Remove(s.ID())
	if !ok || old.Close() != nil {
		t.Fatal("disconnecting original registration")
	}
	if chunk, err := a.ReadDiagnostic(WithClientAccess(base, ClientAccess{}), parentArchive.ID, 0, 2); err != nil || chunk.Archive != parentArchive {
		t.Fatal("original credential lost completed evidence after disconnect", chunk, err)
	}
	if chunk, err := a.ReadDiagnostic(child, childArchive.ID, 0, 2); err != nil || chunk.Archive != childArchive {
		t.Fatal("live delegate lost its original evidence after disconnect", chunk, err)
	}
	if err := a.EndClientInstance(base, childProof); err != nil {
		t.Fatal(err)
	}
	assertDenied(child, childArchive, ErrDiagnosticNotFound)
	user := controlTestClient(t, a, "CL-operator", "user")
	if err := a.SetSavedConnectionPolicy(user, key.Transport, key.Endpoint, true); err != nil {
		t.Fatal(err)
	}
	assertDenied(base, parentArchive, ErrManualOnly)
}
