package update

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"v0.1.6", "0.1.5", 1},
		{"0.2.0", "0.10.0", -1},
		{"1.0.0", "1.0.0", 0},
		{"1.0.0", "1.0.0-rc.1", 1},
		{"1.0.0-rc.2", "1.0.0", -1},
		{"1.2", "1.2.0", 0},
	}

	for _, tt := range tests {
		if got := CompareVersions(tt.a, tt.b); got != tt.want {
			t.Fatalf("CompareVersions(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestCheckReportsAvailableRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v0.1.6","html_url":"https://example.test/releases/v0.1.6"}`))
	}))
	defer srv.Close()

	checker := New(time.Second)
	checker.ReleaseURL = srv.URL

	info, err := checker.Check("0.1.5")
	if err != nil {
		t.Fatal(err)
	}
	if !info.Available {
		t.Fatal("expected update to be available")
	}
	if info.Latest != "0.1.6" {
		t.Fatalf("latest = %q, want 0.1.6", info.Latest)
	}
	if info.URL == "" {
		t.Fatal("expected release URL")
	}
}
