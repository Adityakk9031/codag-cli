package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/auth"
	"github.com/codag-megalith/codag-cli/internal/config"
)

// TestEndToEnd_DeviceFlowAndAutoRefresh covers the complete sign-in
// path: device-code request, polling, token persistence, /v1/whoami
// validation, and the 401 → force-refresh → retry behavior in the api
// client. Uses httptest so no real network is touched.
func TestEndToEnd_DeviceFlowAndAutoRefresh(t *testing.T) {
	// Isolated config dir per test run.
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	var compactCalls int32

	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/device/code", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"device_code":               "DC-1",
			"user_code":                 "ABCD-1234",
			"verification_uri":          "http://example.test/cli-auth",
			"verification_uri_complete": "http://example.test/cli-auth?code=ABCD-1234",
			"interval":                  1,
			"expires_in":                60,
		})
	})

	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		grant := r.FormValue("grant_type")
		if grant == "urn:ietf:params:oauth:grant-type:device_code" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "AT-initial",
				"refresh_token": "RT-1",
				"token_type":    "Bearer",
				"expires_in":    3600,
				"user":          "test@codag.ai",
				"org":           "codag-team",
				"role":          "owner",
			})
			return
		}
		// refresh_token grant
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "AT-refreshed",
			"refresh_token": "RT-2",
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	})

	mux.HandleFunc("/v1/whoami", func(w http.ResponseWriter, r *http.Request) {
		if !validBearer(r, "AT-initial", "AT-refreshed") {
			http.Error(w, `{"error":"unauthorized"}`, 401)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"email":    "test@codag.ai",
			"org_name": "codag-team",
			"role":     "owner",
		})
	})

	// /v1/compact: first call returns 401 (simulating server-side
	// revocation of AT-initial); subsequent calls accept AT-refreshed.
	mux.HandleFunc("/v1/compact", func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&compactCalls, 1)
		if n == 1 || !validBearer(r, "AT-refreshed") {
			http.Error(w, `{"error":"unauthorized"}`, 401)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"text":  "[OK] mock capsule",
			"stats": map[string]any{},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()
	t.Setenv("CODAG_SERVER", srv.URL)
	auth.SetEndpoints(auth.Endpoints{Server: srv.URL, HTTP: srv.Client()})

	// 1. Device-flow login.
	endpoints := auth.Endpoints{Server: srv.URL, HTTP: srv.Client()}
	dc, err := endpoints.RequestDeviceCode()
	if err != nil {
		t.Fatalf("RequestDeviceCode: %v", err)
	}
	if dc.UserCode != "ABCD-1234" {
		t.Errorf("user_code mismatch: %q", dc.UserCode)
	}

	tr, err := endpoints.PollToken(dc)
	if err != nil {
		t.Fatalf("PollToken: %v", err)
	}
	if tr.AccessToken != "AT-initial" {
		t.Errorf("access_token mismatch: %q", tr.AccessToken)
	}
	if err := auth.SaveTokens(tr); err != nil {
		t.Fatalf("SaveTokens: %v", err)
	}

	// 2. Whoami should succeed with the freshly-saved token.
	cfg, _ := config.Load()
	if cfg.AccessToken != "AT-initial" {
		t.Fatalf("after save, AccessToken on disk = %q want AT-initial", cfg.AccessToken)
	}
	info, err := endpoints.Whoami(cfg.AccessToken)
	if err != nil {
		t.Fatalf("Whoami: %v", err)
	}
	if info["email"] != "test@codag.ai" {
		t.Errorf("whoami.email = %v", info["email"])
	}

	// 3. The api.Client should:
	//    - try /v1/compact with AT-initial → 401
	//    - force-refresh → save AT-refreshed
	//    - retry → succeed
	c := api.New(srv.URL)
	resp, err := c.Compact(context.Background(), api.CapsuleRequest{
		Lines: []api.LineRecord{{LineID: 0, Message: "x", Level: "error"}},
	})
	if err != nil {
		t.Fatalf("Compact (with auto-refresh): %v", err)
	}
	if resp.Text != "[OK] mock capsule" {
		t.Errorf("Compact text mismatch: %q", resp.Text)
	}

	// 4. The on-disk config should now hold the refreshed token.
	cfg2, _ := config.Load()
	if cfg2.AccessToken != "AT-refreshed" {
		t.Fatalf("after auto-refresh, AccessToken on disk = %q want AT-refreshed", cfg2.AccessToken)
	}
	if cfg2.RefreshToken != "RT-2" {
		t.Fatalf("after auto-refresh, RefreshToken on disk = %q want RT-2", cfg2.RefreshToken)
	}

	// Cleanup sanity: make sure we wrote to a file under the temp dir
	// (i.e. the XDG override worked and we didn't pollute ~/.config).
	expected := filepath.Join(tmp, "codag", "config.json")
	if _, err := os.Stat(expected); err != nil {
		t.Errorf("expected config at %s, stat err: %v", expected, err)
	}
}

func TestVerificationURLBuildsQuerySafely(t *testing.T) {
	got := auth.VerificationURL(&auth.DeviceCode{
		VerificationURI: "https://console.example.test/cli-auth?existing=1",
		UserCode:        "ABCD 1234",
	})
	want := "https://console.example.test/cli-auth?code=ABCD+1234&existing=1"
	if got != want {
		t.Fatalf("VerificationURL = %q, want %q", got, want)
	}
}

func TestRequestDeviceCodeIncludesAnonymousToken(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := config.Save(&config.Config{AnonymousToken: "cda_login-link"}); err != nil {
		t.Fatalf("save config: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth/device/code" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		_ = r.ParseForm()
		if got := r.FormValue("anonymous_token"); got != "cda_login-link" {
			t.Fatalf("anonymous_token = %q, want cda_login-link", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"device_code":      "DC-1",
			"user_code":        "ABCD-1234",
			"verification_uri": "http://example.test/cli-auth",
			"interval":         1,
			"expires_in":       60,
		})
	}))
	defer srv.Close()

	endpoints := auth.Endpoints{Server: srv.URL, HTTP: srv.Client()}
	if _, err := endpoints.RequestDeviceCode(); err != nil {
		t.Fatalf("RequestDeviceCode: %v", err)
	}
}

// validBearer returns true if the request's Authorization header is
// `Bearer <one of the listed tokens>`.
func validBearer(r *http.Request, allowed ...string) bool {
	got := r.Header.Get("Authorization")
	for _, tok := range allowed {
		if got == "Bearer "+tok {
			return true
		}
	}
	return false
}
