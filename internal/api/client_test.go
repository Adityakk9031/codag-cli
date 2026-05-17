package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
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
	_, err := c.Compact(api.CapsuleRequest{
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
