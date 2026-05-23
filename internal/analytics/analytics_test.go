package analytics

import "testing"

func TestSanitizePropsDropsRawError(t *testing.T) {
	props := sanitizeProps(map[string]any{
		"command":    "wrap",
		"error":      "provider stderr with user data",
		"error_code": "http_error",
	})

	if _, ok := props["error"]; ok {
		t.Fatal("raw error property should be dropped")
	}
	if got := props["command"]; got != "wrap" {
		t.Fatalf("command = %v, want wrap", got)
	}
	if got := props["error_code"]; got != "http_error" {
		t.Fatalf("error_code = %v, want http_error", got)
	}
}
