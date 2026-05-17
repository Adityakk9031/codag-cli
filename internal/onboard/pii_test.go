package onboard_test

import (
	"strings"
	"testing"

	"github.com/codag-megalith/codag-cli/internal/onboard"
)

func TestScrub_Email(t *testing.T) {
	got := onboard.Scrub("user alice@example.com hit /api")
	if !strings.Contains(got, "<EMAIL>") || strings.Contains(got, "alice@example.com") {
		t.Fatalf("email not masked: %q", got)
	}
}

func TestScrub_IPv4(t *testing.T) {
	got := onboard.Scrub("client 192.168.1.50 connected")
	if !strings.Contains(got, "<IP>") || strings.Contains(got, "192.168.1.50") {
		t.Fatalf("ip not masked: %q", got)
	}
}

func TestScrub_LongHex(t *testing.T) {
	// Standalone long-hex (no bearer-style prefix) must be masked. The
	// bearer regex is more specific and wins on `token=<hex>`, so we
	// test the bareword form here.
	got := onboard.Scrub("got hash deadbeefcafebabe1234567890abcdef in build")
	if !strings.Contains(got, "<HEX>") || strings.Contains(got, "deadbeefcafebabe1234567890abcdef") {
		t.Fatalf("long hex not masked: %q", got)
	}
}

func TestScrub_BearerToken(t *testing.T) {
	got := onboard.Scrub("Authorization: Bearer abcd1234efgh5678ijkl9012")
	if !strings.Contains(got, "<REDACTED>") {
		t.Fatalf("bearer not masked: %q", got)
	}
}

func TestScrub_NoFalsePositiveOnShortHex(t *testing.T) {
	// 8-char hex is normal in logs (file IDs, short hashes). Don't mask.
	in := "loaded module abc12345"
	got := onboard.Scrub(in)
	if got != in {
		t.Fatalf("short hex was masked: %q -> %q", in, got)
	}
}

func TestScrub_Idempotent(t *testing.T) {
	once := onboard.Scrub("alice@example.com 10.0.0.1")
	twice := onboard.Scrub(once)
	if once != twice {
		t.Fatalf("scrub not idempotent: %q vs %q", once, twice)
	}
}
