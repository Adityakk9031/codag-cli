package cmd

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"testing"

	"github.com/codag-megalith/codag-cli/internal/api"
)

func TestAddTelemetryErrorDoesNotIncludeRawMessage(t *testing.T) {
	props := map[string]any{}
	addTelemetryError(props, fmt.Errorf("provider stderr contained secret-value"))

	if _, ok := props["error"]; ok {
		t.Fatal("raw error text should not be included")
	}
	if got := props["error_code"]; got != "unknown" {
		t.Fatalf("error_code = %v, want unknown", got)
	}
}

func TestAddTelemetryErrorCapturesHTTPStatusOnly(t *testing.T) {
	props := map[string]any{}
	addTelemetryError(props, &api.HTTPError{
		Status: http.StatusInternalServerError,
		Body:   "server body with user data",
	})

	if _, ok := props["error"]; ok {
		t.Fatal("raw HTTP body should not be included")
	}
	if got := props["error_code"]; got != "http_error" {
		t.Fatalf("error_code = %v, want http_error", got)
	}
	if got := props["http_status"]; got != http.StatusInternalServerError {
		t.Fatalf("http_status = %v, want %d", got, http.StatusInternalServerError)
	}
}

func TestAddTelemetryErrorClassifiesKnownSentinels(t *testing.T) {
	props := map[string]any{}
	addTelemetryError(props, fmt.Errorf("wrapped: %w", api.ErrQuotaExceeded))

	if got := props["error_code"]; got != "quota_exceeded" {
		t.Fatalf("error_code = %v, want quota_exceeded", got)
	}

	props = map[string]any{}
	addTelemetryError(props, fmt.Errorf("wrapped: %w", api.ErrOverloaded))

	if got := props["error_code"]; got != "overloaded" {
		t.Fatalf("error_code = %v, want overloaded", got)
	}
}

func TestAddTelemetryErrorCapturesChildExitCode(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=TestTelemetryExitHelper")
	cmd.Env = append(os.Environ(), "CODAG_TELEMETRY_TEST_EXIT=1")
	err := cmd.Run()

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected ExitError, got %T", err)
	}

	props := map[string]any{}
	addTelemetryError(props, fmt.Errorf("child failed: %w", err))

	if got := props["error_code"]; got != "child_exit" {
		t.Fatalf("error_code = %v, want child_exit", got)
	}
	if got := props["exit_code"]; got != 7 {
		t.Fatalf("exit_code = %v, want 7", got)
	}
}

func TestTelemetryExitHelper(t *testing.T) {
	if os.Getenv("CODAG_TELEMETRY_TEST_EXIT") != "1" {
		return
	}
	os.Exit(7)
}

func TestMaskTokenHandlesShortValues(t *testing.T) {
	for _, tok := range []string{"", "short", "1234567890"} {
		if got := maskToken(tok); got != "****" {
			t.Fatalf("maskToken(%q) = %q, want ****", tok, got)
		}
	}
	if got := maskToken("1234567890abcdef"); got != "123456…cdef" {
		t.Fatalf("maskToken long value = %q", got)
	}
}
