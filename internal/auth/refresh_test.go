package auth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// newRefreshServer returns an httptest server whose /oauth/token handler
// mints AT-1, AT-2, ... on successive refresh calls, plus a counter.
func newRefreshServer(t *testing.T, delay time.Duration) (*httptest.Server, *int32) {
	t.Helper()
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth/token" {
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		n := atomic.AddInt32(&calls, 1)
		if delay > 0 {
			time.Sleep(delay)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  fmt.Sprintf("AT-%d", n),
			"refresh_token": fmt.Sprintf("RT-%d", n+1),
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func resetRefresher(t *testing.T, srv *httptest.Server) {
	t.Helper()
	prev := globalRefresher
	globalRefresher = newRefresher(Endpoints{Server: srv.URL, HTTP: srv.Client()})
	t.Cleanup(func() { globalRefresher = prev })
}

// A cached recent token must not be handed back to a caller that just had
// that exact token rejected by the server — that retry loop can never
// succeed. A different rejected token may reuse the cache.
func TestForceRefreshSkipsReuseWindowForRejectedToken(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv, calls := newRefreshServer(t, 0)
	resetRefresher(t, srv)

	tok, err := forceRefresh("RT-1", "")
	if err != nil {
		t.Fatalf("first refresh: %v", err)
	}
	if tok != "AT-1" || atomic.LoadInt32(calls) != 1 {
		t.Fatalf("first refresh = %q (%d calls), want AT-1 (1 call)", tok, *calls)
	}

	// Rejecting some OTHER token within the reuse window → cached AT-1 is fine.
	tok, err = forceRefresh("RT-1", "AT-stale")
	if err != nil {
		t.Fatalf("reuse: %v", err)
	}
	if tok != "AT-1" || atomic.LoadInt32(calls) != 1 {
		t.Fatalf("reuse = %q (%d calls), want cached AT-1 (still 1 call)", tok, *calls)
	}

	// Rejecting AT-1 itself must force a real refresh even though AT-1 is
	// fresh in the cache.
	tok, err = forceRefresh("RT-1", "AT-1")
	if err != nil {
		t.Fatalf("forced refresh: %v", err)
	}
	if tok != "AT-2" || atomic.LoadInt32(calls) != 2 {
		t.Fatalf("forced refresh = %q (%d calls), want AT-2 (2 calls)", tok, *calls)
	}
}

// A SaveTokens persistence failure must not fail concurrent waiters: the
// refresh itself succeeded and the token in memory is valid.
func TestRefreshPersistFailureDoesNotFailWaiters(t *testing.T) {
	// Point XDG_CONFIG_HOME inside a plain file so config.Save cannot
	// MkdirAll — SaveTokens fails while the refresh HTTP call succeeds.
	tmp := t.TempDir()
	blocker := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", blocker)

	srv, calls := newRefreshServer(t, 100*time.Millisecond)
	resetRefresher(t, srv)

	const n = 8
	var wg sync.WaitGroup
	toks := make([]string, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			toks[i], errs[i] = forceRefresh("RT-1", "")
		}(i)
	}
	wg.Wait()

	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Errorf("caller %d: %v", i, errs[i])
		}
		if toks[i] != "AT-1" {
			t.Errorf("caller %d token = %q, want AT-1", i, toks[i])
		}
	}
	if got := atomic.LoadInt32(calls); got != 1 {
		t.Fatalf("refresh HTTP calls = %d, want 1 (single-flight)", got)
	}
}
