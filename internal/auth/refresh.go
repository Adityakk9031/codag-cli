package auth

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/codag-megalith/codag-cli/internal/config"
)

// ErrNoRefresh signals that no refresh credential is available — caller
// should surface a "run `codag auth login`" message instead of retrying.
var ErrNoRefresh = errors.New("no refresh token; sign in via `codag auth login`")

// refresher wraps Endpoints.Refresh with single-flight semantics. The
// MCP server runs N concurrent tool calls; if all of them hit a 401
// simultaneously they would each fire a refresh and the server would
// see N concurrent refresh requests for the same token. A
// `sync.Mutex`-guarded lookup-then-refresh ensures only one HTTP call
// flies, all others wait on its result and reuse the new token.
type refresher struct {
	endpoints Endpoints

	mu       sync.Mutex      // protects the fields below
	pending  *sync.WaitGroup // non-nil iff a refresh is in flight
	lastTok  string          // most recent successful access token
	lastErr  error           // most recent refresh error
	lastTime time.Time       // when the most recent refresh completed
}

// global refresher — refreshes are process-wide and the cost of one
// extra struct beats getting auth wrong under concurrency. tests can
// reset via newRefresher.
var globalRefresher = newRefresher(DefaultEndpoints())

func newRefresher(e Endpoints) *refresher { return &refresher{endpoints: e} }

// SetEndpoints rewires the global refresher (for tests + for callers
// that want to point at a non-default API server at runtime).
func SetEndpoints(e Endpoints) {
	globalRefresher.mu.Lock()
	defer globalRefresher.mu.Unlock()
	globalRefresher.endpoints = e
}

// EnsureFreshToken returns a usable access token, refreshing if the
// current one is expired or unset. Cheap when nothing's expired:
// returns the cached token without any network I/O.
//
// Callers (api.Client.do) invoke this both proactively (before sending,
// when ExpiresAt is in the past) and reactively (on a 401 response).
// The single-flight ensures a thundering-herd of MCP tool calls
// collapses to one refresh request.
func EnsureFreshToken() (string, error) {
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}
	if cfg == nil || cfg.AccessToken == "" {
		return "", ErrNoRefresh
	}
	now := time.Now().Unix()
	// Treat anything within 30 seconds of expiry as expired — avoids a
	// race where we send a request that lands after expiry.
	if cfg.ExpiresAt == 0 || cfg.ExpiresAt-30 > now {
		return cfg.AccessToken, nil
	}
	return forceRefresh(cfg.RefreshToken, "")
}

// ForceRefresh ignores the cached token and demands a fresh one. Used
// by api.Client when the server returns 401 for a token that *was*
// non-expired locally (e.g. clock skew, or server-side revocation).
// rejected is the bearer the server just refused — a recently-cached
// token is only reused when it differs from it, otherwise the retry
// would re-send the exact token that 401'd.
func ForceRefresh(rejected string) (string, error) {
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}
	if cfg == nil || cfg.RefreshToken == "" {
		return "", ErrNoRefresh
	}
	return forceRefresh(cfg.RefreshToken, rejected)
}

func forceRefresh(refreshTok, rejected string) (string, error) {
	r := globalRefresher
	r.mu.Lock()
	// If a refresh just completed (within 5s), reuse its result rather
	// than firing another one — unless that result is the very token the
	// server just rejected.
	if r.lastTok != "" && r.lastTok != rejected && time.Since(r.lastTime) < 5*time.Second && r.lastErr == nil {
		tok := r.lastTok
		r.mu.Unlock()
		return tok, nil
	}
	// If a refresh is in flight, wait for it.
	if r.pending != nil {
		wg := r.pending
		r.mu.Unlock()
		wg.Wait()
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.lastErr != nil {
			return "", r.lastErr
		}
		return r.lastTok, nil
	}
	// We're the leader — fire the refresh.
	wg := &sync.WaitGroup{}
	wg.Add(1)
	r.pending = wg
	endpoints := r.endpoints
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		r.pending = nil
		r.lastTime = time.Now()
		wg.Done()
		r.mu.Unlock()
	}()

	tr, err := endpoints.Refresh(refreshTok)
	if err != nil {
		r.mu.Lock()
		r.lastErr = err
		r.lastTok = ""
		r.mu.Unlock()
		return "", err
	}

	if err := SaveTokens(tr); err != nil {
		// The refresh itself succeeded — the token works for this process
		// and for any waiters, so don't record it as a refresh failure
		// (that would fail N-1 concurrent callers over a disk hiccup).
		// Warn so the user knows future invocations may need to re-login.
		fmt.Fprintf(os.Stderr, "warning: could not persist refreshed codag token: %v\n", err)
	}
	r.mu.Lock()
	r.lastErr = nil
	r.lastTok = tr.AccessToken
	r.mu.Unlock()
	return tr.AccessToken, nil
}
