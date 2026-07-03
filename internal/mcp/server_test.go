package mcp

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// dispatchOnce feeds one JSON-RPC frame through dispatch (synchronously —
// Serve runs the same method on a goroutine) and decodes the response.
func dispatchOnce(t *testing.T, version, request string) map[string]any {
	t.Helper()
	var out bytes.Buffer
	s := newServerIO(version, strings.NewReader(""), &out, io.Discard)
	var req jrpcRequest
	if err := json.Unmarshal([]byte(request), &req); err != nil {
		t.Fatalf("bad test request: %v", err)
	}
	s.dispatch(req)
	var resp map[string]any
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("decode response %q: %v", out.String(), err)
	}
	return resp
}

func TestInitializeReportsRealVersionAndEchoesProtocol(t *testing.T) {
	resp := dispatchOnce(t, "1.2.3",
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+ProtocolVersion+`"}}`)

	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result in response: %v", resp)
	}
	if got := result["protocolVersion"]; got != ProtocolVersion {
		t.Fatalf("protocolVersion = %v, want %s", got, ProtocolVersion)
	}
	info, _ := result["serverInfo"].(map[string]any)
	if got := info["version"]; got != "1.2.3" {
		t.Fatalf("serverInfo.version = %v, want the build version 1.2.3", got)
	}
	if got := info["name"]; got != "codag" {
		t.Fatalf("serverInfo.name = %v", got)
	}
}

func TestInitializeFallsBackToOwnProtocolForUnknownVersion(t *testing.T) {
	resp := dispatchOnce(t, "1.2.3",
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)

	result, _ := resp["result"].(map[string]any)
	if result == nil {
		t.Fatalf("no result in response: %v", resp)
	}
	if got := result["protocolVersion"]; got != ProtocolVersion {
		t.Fatalf("protocolVersion = %v, want our own %s for an unsupported request", got, ProtocolVersion)
	}
}

func TestNewServerDefaultsEmptyVersionToDev(t *testing.T) {
	s := newServerIO("", strings.NewReader(""), io.Discard, io.Discard)
	if s.version != "dev" {
		t.Fatalf("version = %q, want dev", s.version)
	}
}
