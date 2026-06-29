package setup

import (
	"testing"

	"github.com/codag-megalith/codag-cli/internal/config"
)

func TestSetProviderField(t *testing.T) {
	cfg := &config.Config{}

	if err := SetProviderField(cfg, "datadog", "api_key", "secret-value-1234"); err != nil {
		t.Fatalf("set datadog.api_key: %v", err)
	}
	if got := cfg.Providers["datadog"].APIKey; got != "secret-value-1234" {
		t.Fatalf("APIKey = %q, want %q", got, "secret-value-1234")
	}

	// Dash alias and case-insensitivity should both resolve to api_key.
	if err := SetProviderField(cfg, "Sentry", "AUTH-TOKEN", "tok"); err != nil {
		t.Fatalf("set Sentry.AUTH-TOKEN: %v", err)
	}
	if got := cfg.Providers["sentry"].AuthToken; got != "tok" {
		t.Fatalf("AuthToken = %q, want %q", got, "tok")
	}
}

func TestSetProviderFieldErrors(t *testing.T) {
	cfg := &config.Config{}

	if err := SetProviderField(cfg, "nope", "api_key", "x"); err == nil {
		t.Fatal("expected error for unknown provider")
	}
	if err := SetProviderField(cfg, "datadog", "not_a_field", "x"); err == nil {
		t.Fatal("expected error for unknown field")
	}
	// Datadog has no auth_token field.
	if err := SetProviderField(cfg, "datadog", "auth_token", "x"); err == nil {
		t.Fatal("expected error for field not on provider")
	}
}

func TestDescribeProviderField(t *testing.T) {
	cfg := &config.Config{}

	// Unset reads as a sentinel, not empty.
	if got, err := DescribeProviderField(cfg, "datadog", "api_key"); err != nil || got != "(unset)" {
		t.Fatalf("unset describe = %q, %v; want (unset)", got, err)
	}

	if err := SetProviderField(cfg, "datadog", "api_key", "abcdefghijklmnop"); err != nil {
		t.Fatalf("set: %v", err)
	}
	// Secret field is masked, never echoed in full.
	got, err := DescribeProviderField(cfg, "datadog", "api_key")
	if err != nil {
		t.Fatalf("describe: %v", err)
	}
	if got == "abcdefghijklmnop" {
		t.Fatalf("secret field returned in full: %q", got)
	}
	if got != maskKey("abcdefghijklmnop") {
		t.Fatalf("describe = %q, want masked %q", got, maskKey("abcdefghijklmnop"))
	}

	// Non-secret field (host) is shown in full.
	if err := SetProviderField(cfg, "splunk", "host", "https://h.splunkcloud.com:8089"); err != nil {
		t.Fatalf("set host: %v", err)
	}
	if got, _ := DescribeProviderField(cfg, "splunk", "host"); got != "https://h.splunkcloud.com:8089" {
		t.Fatalf("host describe = %q, want full value", got)
	}
}
