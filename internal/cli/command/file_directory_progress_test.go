package command

import (
	"bytes"
	"io"
	"reflect"
	"strings"
	"testing"
)

func TestFileDirectoryModeValidation(t *testing.T) {
	for _, tt := range []struct {
		args    []string
		want    string
		invalid bool
	}{
		{nil, "tar", false},
		{[]string{"--directory-mode", "files"}, "files", false},
		{[]string{"--directory-mode", "zip"}, "", true},
		{[]string{"--directory-mode", "files", "--resumable"}, "", true},
	} {
		opts, err := parseFileOptions("file send", tt.args, io.Discard, func(io.Writer) {})
		if (err != nil) != tt.invalid || (!tt.invalid && opts.directoryMode != tt.want) {
			t.Fatalf("%v: %+v %v", tt.args, opts, err)
		}
	}
}

func TestAttachPerFileChoicesStayLocal(t *testing.T) {
	for _, choice := range []string{"s", "r"} {
		attached := &fakeAttachSession{}
		var output bytes.Buffer
		pump := filePageInput(choice+"\r", "m=files\r", "\x1b", "\x1b")
		d := newAttachInputDispatcherWithPump(t.Context(), pump, attached, func(b []byte) error { _, err := output.Write(b); return err }, nil, nil, nil)
		if !d.dispatch([]byte("\x1d3\r")) || len(attached.writtenData()) != 0 || !strings.Contains(output.String(), "files") {
			t.Fatal(output.String())
		}
	}

	wrapped := nonClosingAttachSession{attachSession: nonClosingAttachSession{attachSession: &fakeAttachSession{}, directoryMode: "files"}}
	if args := shortcutTransferArguments(wrapped, "source", "target"); !reflect.DeepEqual(args, []string{"source", "target", "--session", "attached", "--directory-mode", "files"}) {
		t.Fatal(args)
	}
}

func TestDirectoryFilesMachineSummaryNamesDigestScope(t *testing.T) {
	var output bytes.Buffer
	if err := writeDirectoryFilesVerificationSummary(&fileMachineWriter{output: &output}, "digest", "saved", 3); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"checksum_scope":"manifest"`, `"files_verified":3`, `"type":"verified"`} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("summary=%s", output.String())
		}
	}
}
