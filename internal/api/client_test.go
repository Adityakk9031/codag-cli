package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
)

func TestClientMapsPaymentRequiredToBillingError(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := config.Save(&config.Config{
		AccessToken: "AT-test",
		ExpiresAt:   time.Now().Add(time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/compact" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("X-Codag-Upgrade", "/dashboard/billing")
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"detail":"quota_exceeded"}`))
	}))
	defer srv.Close()

	c := api.New(srv.URL)
	_, err := c.Compact(context.Background(), api.CapsuleRequest{
		Lines: []api.LineRecord{{LineID: 0, Message: "x"}},
	})
	if !errors.Is(err, api.ErrBillingRequired) {
		t.Fatalf("error = %v, want ErrBillingRequired", err)
	}
	var bill *api.BillingError
	if !errors.As(err, &bill) {
		t.Fatalf("error = %T, want BillingError", err)
	}
	if bill.Detail != "quota_exceeded" {
		t.Fatalf("detail = %q, want quota_exceeded", bill.Detail)
	}
	if bill.UpgradePath != "/dashboard/billing" {
		t.Fatalf("upgrade path = %q", bill.UpgradePath)
	}
}

func TestCompactSendsEngineOnlyWhenSet(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := config.Save(&config.Config{
		AccessToken: "AT-test",
		ExpiresAt:   time.Now().Add(time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}

	var lastBody atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		lastBody.Store(body)
		_, _ = w.Write([]byte(`{"text":"x","stats":{"cache_hits":0,"llm_calls":0,"unmatched":0,"elapsed_ms":1}}`))
	}))
	defer srv.Close()

	c := api.New(srv.URL)
	lines := []api.LineRecord{{LineID: 0, Message: "x"}}

	if _, err := c.Compact(context.Background(), api.CapsuleRequest{Lines: lines, Engine: "deterministic"}); err != nil {
		t.Fatalf("compact with engine: %v", err)
	}
	body := lastBody.Load().(map[string]any)
	if got, _ := body["engine"].(string); got != "deterministic" {
		t.Fatalf("engine = %q, want deterministic", got)
	}

	if _, err := c.Compact(context.Background(), api.CapsuleRequest{Lines: lines}); err != nil {
		t.Fatalf("compact without engine: %v", err)
	}
	body = lastBody.Load().(map[string]any)
	if _, present := body["engine"]; present {
		t.Fatalf("engine key present on default request: %v", body)
	}
}

func TestClientMapsOverload429ToRateLimitError(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := config.Save(&config.Config{
		AccessToken: "AT-test",
		ExpiresAt:   time.Now().Add(time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"detail":"mvp_sync_overloaded"}`))
	}))
	defer srv.Close()

	c := api.New(srv.URL)
	_, err := c.Compact(context.Background(), api.CapsuleRequest{
		Lines: []api.LineRecord{{LineID: 0, Message: "x"}},
	})
	if !errors.Is(err, api.ErrOverloaded) {
		t.Fatalf("error = %v, want ErrOverloaded", err)
	}
	if errors.Is(err, api.ErrQuotaExceeded) {
		t.Fatalf("overload must not be classified as quota: %v", err)
	}
	var rate *api.RateLimitError
	if !errors.As(err, &rate) {
		t.Fatalf("error = %T, want RateLimitError", err)
	}
	if rate.Detail != "mvp_sync_overloaded" || rate.RetryAfter != "5" {
		t.Fatalf("rate detail=%q retry=%q", rate.Detail, rate.RetryAfter)
	}
}

func TestClientKeepsWarmQuota429AsQuotaExceeded(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := config.Save(&config.Config{
		AccessToken: "AT-test",
		ExpiresAt:   time.Now().Add(time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"detail":"warm quota exceeded: org has 0 MB remaining"}`))
	}))
	defer srv.Close()

	c := api.New(srv.URL)
	_, err := c.WarmCache(context.Background(), api.WarmRequest{Lines: []string{"x"}, Source: "test"})
	if !errors.Is(err, api.ErrQuotaExceeded) {
		t.Fatalf("error = %v, want ErrQuotaExceeded", err)
	}
	if errors.Is(err, api.ErrOverloaded) {
		t.Fatalf("warm quota must not be classified as overload: %v", err)
	}
}

type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("dial tcp 127.0.0.1:8765: connect: connection refused")
}

func TestLocalServerConnectionErrorSuggestsHostedAPI(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	c := api.New("http://127.0.0.1:8765")
	c.HTTP = &http.Client{Transport: failingTransport{}}

	_, err := c.AnonymousToken(context.Background())
	if err == nil {
		t.Fatal("AnonymousToken error = nil")
	}
	msg := err.Error()
	for _, want := range []string{
		"cannot reach Codag server at http://127.0.0.1:8765",
		"codag config set server https://api.codag.ai",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q missing %q", msg, want)
		}
	}
}

func TestNonLocalServerConnectionErrorMentionsCodagServerEnv(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("CODAG_SERVER", "https://staging.example.test")

	c := api.New("https://staging.example.test")
	c.HTTP = &http.Client{Transport: failingTransport{}}

	_, err := c.AnonymousToken(context.Background())
	if err == nil {
		t.Fatal("AnonymousToken error = nil")
	}
	msg := err.Error()
	for _, want := range []string{
		"cannot reach Codag server at https://staging.example.test",
		"CODAG_SERVER is set",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q missing %q", msg, want)
		}
	}
}

func TestCompactFallsBackToFreeAnonymousPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	var tokenMints int32
	var freeCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/anonymous/token":
			atomic.AddInt32(&tokenMints, 1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "cda_test-token",
				"token_type": "Bearer",
			})
		case "/v1/free/compact":
			atomic.AddInt32(&freeCalls, 1)
			if got := r.Header.Get("Authorization"); got != "Bearer cda_test-token" {
				t.Fatalf("Authorization = %q, want anonymous bearer", got)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"text":  "[x1] error <*>",
				"stats": map[string]any{"elapsed_ms": 4},
			})
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := api.New(srv.URL)
	resp, err := c.Compact(context.Background(), api.CapsuleRequest{
		Lines: []api.LineRecord{{LineID: 0, Message: "error 42"}},
	})
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if resp.Text != "[x1] error <*>" {
		t.Fatalf("Text = %q", resp.Text)
	}
	if tokenMints != 1 || freeCalls != 1 {
		t.Fatalf("tokenMints=%d freeCalls=%d, want 1/1", tokenMints, freeCalls)
	}

	resp, err = c.Compact(context.Background(), api.CapsuleRequest{
		Lines: []api.LineRecord{{LineID: 0, Message: "error 43"}},
	})
	if err != nil {
		t.Fatalf("second Compact: %v", err)
	}
	if tokenMints != 1 || freeCalls != 2 {
		t.Fatalf("token should be reused; tokenMints=%d freeCalls=%d", tokenMints, freeCalls)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AnonymousToken != "cda_test-token" {
		t.Fatalf("AnonymousToken = %q", cfg.AnonymousToken)
	}
}

func TestClientHonorsContextCancellation(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := config.Save(&config.Config{
		AccessToken: "AT-test",
		ExpiresAt:   time.Now().Add(time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}

	// Handler blocks until released — simulates a slow compaction. Released
	// via defer (LIFO: before srv.Close) so Close never waits on it.
	unblock := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-unblock
	}))
	defer srv.Close()
	defer close(unblock)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	c := api.New(srv.URL)
	start := time.Now()
	_, err := c.Compact(ctx, api.CapsuleRequest{
		Lines: []api.LineRecord{{LineID: 0, Message: "x"}},
	})
	if err == nil {
		t.Fatal("Compact with expired ctx = nil error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded in chain", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("Compact returned after %v; ctx cancellation not honored", elapsed)
	}
}

func TestFreeCompactSendsRetentionOptOutHeader(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := config.Save(&config.Config{
		AnonymousToken:  "cda_existing",
		TelemetryOptOut: true,
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/free/compact" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("X-Codag-Retention"); got != "off" {
			t.Fatalf("X-Codag-Retention = %q, want off", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"text":  "[x1] error",
			"stats": map[string]any{},
		})
	}))
	defer srv.Close()

	c := api.New(srv.URL)
	if _, err := c.FreeCompact(context.Background(), api.CapsuleRequest{
		Lines: []api.LineRecord{{LineID: 0, Message: "error"}},
	}); err != nil {
		t.Fatalf("FreeCompact: %v", err)
	}
}
