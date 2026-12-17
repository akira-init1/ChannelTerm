package command

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"
)

func TestHostCommandRejectsRemoteAndAmbiguousRequests(t *testing.T) {
	for _, args := range [][]string{{"list", "--endpoint", "1111"}, {"status", "unknown"}, {"restart", "--endpoint", "http://192.0.2.1:1111/mcp"}, {"start", "--endpoint", "http://user:pass@127.0.0.1:1111/mcp"}, {"stop", "--json"}, {"doctor", "--endpoint", "0"}} {
		if err := runHostCommand(context.Background(), args, nil, io.Discard); err == nil {
			t.Fatalf("accepted %q", args)
		}
	}
}

func TestHostReports(t *testing.T) {
	var out bytes.Buffer
	v := hostView{Record: newHostRecord(defaultMCPListen, defaultMCPPath), Runtime: &hostRuntimeInfo{Source: "cli", IdleTimeout: 300}}
	if err := printHostReports(&out, []hostView{v}, true); err != nil {
		t.Fatal(err)
	}
	var reports []hostReport
	if err := json.Unmarshal(out.Bytes(), &reports); err != nil || len(reports) != 1 || reports[0].Runtime.Source != "cli" || reports[0].Sessions == nil || reports[0].Endpoint != defaultMCPEndpoint {
		t.Fatalf("report: %s (%v)", out.String(), err)
	}
	out.Reset()
	if err := printHostReports(&out, nil, true); err != nil || out.String() != "[]\n" {
		t.Fatal(out.String(), err)
	}
}
