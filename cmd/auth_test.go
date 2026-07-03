package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codag-megalith/codag-cli/internal/config"
)

func TestAuthStatusJSONSignedOut(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	out := captureStdout(t, func() error { return printAuthStatus(true) })
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, out)
	}
	if got["signed_in"] != false {
		t.Fatalf("signed_in = %v, want false", got["signed_in"])
	}
	if got["server"] == "" || got["server"] == nil {
		t.Fatalf("server missing from JSON: %v", got)
	}
}

func TestAuthStatusJSONSignedIn(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/whoami" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"email":    "dev@example.test",
			"org_name": "acme",
			"role":     "owner",
		})
	}))
	defer srv.Close()
	t.Setenv("CODAG_SERVER", srv.URL)

	if err := config.Save(&config.Config{
		AccessToken: "AT-status-test-token",
		ExpiresAt:   time.Now().Add(time.Hour).Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() error { return printAuthStatus(true) })
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, out)
	}
	if got["signed_in"] != true {
		t.Fatalf("signed_in = %v, want true", got["signed_in"])
	}
	if got["user"] != "dev@example.test" || got["org"] != "acme" || got["role"] != "owner" {
		t.Fatalf("identity fields = user:%v org:%v role:%v", got["user"], got["org"], got["role"])
	}
	if got["server_check"] != "ok" {
		t.Fatalf("server_check = %v, want ok", got["server_check"])
	}
	if tok, _ := got["access_token"].(string); strings.Contains(tok, "AT-status-test-token") {
		t.Fatalf("access_token %q is not masked", tok)
	}
}

func TestAuthStatusTextSignedOut(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	out := captureStdout(t, func() error { return printAuthStatus(false) })
	if !strings.Contains(out, "not signed in") || !strings.Contains(out, "codag auth login") {
		t.Fatalf("signed-out text = %q, want hint to log in", out)
	}
}
