package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/auth"
	"github.com/codag-megalith/codag-cli/internal/config"
)

const maxResponseBody = 16 << 20

// ErrUnauthenticated is returned when the server rejects auth and
// refresh either failed or wasn't possible. Callers (notably the MCP
// dispatcher) recognize this to emit a "run `codag auth login`" hint.
var ErrUnauthenticated = errors.New("not signed in (or refresh failed); run `codag auth login`")

// ErrQuotaExceeded is returned on a 429 from /v1/onboard/warm. The
// onboard runner converts this to a clear "daily warm quota exceeded"
// per-source row in the report rather than the generic "server returned
// 429" string. The wrapped server detail (containing the remaining
// quota count) is preserved for users who need the exact number.
var ErrQuotaExceeded = errors.New("warm quota exceeded for today")

// ErrOverloaded is returned when Codag is temporarily unable to accept more
// synchronous work. This is retryable and distinct from billing/quota.
var ErrOverloaded = errors.New("codag is busy; retry later")

// ErrBillingRequired is returned when the server blocks a metered call
// because the org needs a billing action: out of included credits,
// subscription past due, etc. Callers should surface a clear upgrade path
// instead of leaking a raw 402.
var ErrBillingRequired = errors.New("billing action required")

// BillingError carries the machine-readable detail and server-suggested
// upgrade path from a 402 response.
type BillingError struct {
	Detail      string
	UpgradePath string
	Body        string
}

// RateLimitError carries the machine-readable detail and Retry-After hint from
// a 429 that is not a warm quota exhaustion.
type RateLimitError struct {
	Detail     string
	RetryAfter string
	Body       string
}

func (e *RateLimitError) Error() string {
	if e == nil {
		return ErrOverloaded.Error()
	}
	if e.RetryAfter != "" {
		return fmt.Sprintf("%s: retry after %s seconds", ErrOverloaded, e.RetryAfter)
	}
	if e.Detail != "" {
		return fmt.Sprintf("%s: %s", ErrOverloaded, e.Detail)
	}
	if e.Body != "" {
		return fmt.Sprintf("%s: %s", ErrOverloaded, e.Body)
	}
	return ErrOverloaded.Error()
}

func (e *RateLimitError) Unwrap() error {
	return ErrOverloaded
}

func (e *BillingError) Error() string {
	if e == nil {
		return ErrBillingRequired.Error()
	}
	if e.Detail != "" {
		return fmt.Sprintf("%s: %s", ErrBillingRequired, e.Detail)
	}
	if e.Body != "" {
		return fmt.Sprintf("%s: %s", ErrBillingRequired, e.Body)
	}
	return ErrBillingRequired.Error()
}

func (e *BillingError) Unwrap() error {
	return ErrBillingRequired
}

// HTTPError carries the server-returned status + body for callers that
// want to branch on specific codes. Returned for any non-2xx that
// isn't already mapped to a sentinel above.
type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("server returned %d: %s", e.Status, e.Body)
}

// Client wraps a base URL. Auth tokens are resolved per-request from
// the OAuth refresher in cli/internal/auth.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// New returns a Client with sensible defaults.
func New(baseURL string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		HTTP: &http.Client{
			Timeout: 5 * time.Minute,
		},
	}
}

type Stats struct {
	LLMCalls                 int `json:"llm_calls"`
	CacheHits                int `json:"cache_hits"`
	Unmatched                int `json:"unmatched"`
	ElapsedMS                int `json:"elapsed_ms"`
	IncidentFamilyHits       int `json:"incident_family_hits"`
	IncidentInducedTemplates int `json:"incident_induced_templates"`
}

type Template struct {
	TemplateID  string `json:"template_id"`
	RawTemplate string `json:"raw_template"`
}

type ParsedLine struct {
	Line        string `json:"line"`
	TemplateID  string `json:"template_id,omitempty"`
	RawTemplate string `json:"raw_template,omitempty"`
	CacheHit    bool   `json:"cache_hit"`
}

type ParseResponse struct {
	Templates []Template   `json:"templates"`
	Parsed    []ParsedLine `json:"parsed"`
	Stats     Stats        `json:"stats"`
}

type LineRecord struct {
	LineID    int    `json:"line_id"`
	Message   string `json:"message"`
	Level     string `json:"level,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
	Service   string `json:"service,omitempty"`
}

type CapsuleRequest struct {
	Lines    []LineRecord           `json:"lines"`
	Metadata map[string]interface{} `json:"metadata,omitempty"`
	// Engine selects the /v1/compact path. Empty/"auto" picks by plan,
	// "deterministic" forces codag-drain even for Pro orgs, "inference"
	// fails loudly (402) instead of degrading when Pro is unavailable.
	Engine string `json:"engine,omitempty"`
}

type CapsuleResponse struct {
	Capsule map[string]interface{} `json:"capsule"`
	Stats   Stats                  `json:"stats"`
}

type CompactResponse struct {
	Text            string `json:"text"`
	Stats           Stats  `json:"stats"`
	CompactEngine   string `json:"compact_engine,omitempty"`
	CompactFallback string `json:"compact_fallback,omitempty"`
	CompactError    string `json:"compact_error,omitempty"`
}

type AnonymousTokenResponse struct {
	Token     string `json:"token"`
	TokenType string `json:"token_type"`
}

// Parse calls POST /v1/parse.
func (c *Client) Parse(ctx context.Context, lines []string) (*ParseResponse, error) {
	var out ParseResponse
	body := map[string]interface{}{"lines": lines}
	if err := c.do(ctx, "POST", "/v1/parse", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Capsule calls POST /v1/capsule.
func (c *Client) Capsule(ctx context.Context, req CapsuleRequest) (*CapsuleResponse, error) {
	var out CapsuleResponse
	if err := c.do(ctx, "POST", "/v1/capsule", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Compact calls POST /v1/compact.
func (c *Client) Compact(ctx context.Context, req CapsuleRequest) (*CompactResponse, error) {
	var out CompactResponse
	if err := c.do(ctx, "POST", "/v1/compact", req, &out); err != nil {
		if errors.Is(err, ErrUnauthenticated) {
			return c.FreeCompact(ctx, req)
		}
		return nil, err
	}
	return &out, nil
}

// FreeCompact calls POST /v1/free/compact with a persisted anonymous token.
func (c *Client) FreeCompact(ctx context.Context, req CapsuleRequest) (*CompactResponse, error) {
	token, err := c.ensureAnonymousToken(ctx)
	if err != nil {
		return nil, err
	}
	var out CompactResponse
	err = c.doStaticBearer(ctx, "POST", "/v1/free/compact", req, &out, token)
	if httpErr := (&HTTPError{}); errors.As(err, &httpErr) && httpErr.Status == http.StatusUnauthorized {
		_ = clearAnonymousToken()
		token, err = c.ensureAnonymousToken(ctx)
		if err != nil {
			return nil, err
		}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

type SessionIngestRequest struct {
	SessionID string   `json:"session_id"`
	Lines     []string `json:"lines"`
	Service   string   `json:"service,omitempty"`
}

type SessionSnapshotResponse struct {
	SessionID string           `json:"session_id"`
	Compact   *CompactResponse `json:"compact,omitempty"`
}

// SessionIngest calls POST /v1/sessions/ingest.
func (c *Client) SessionIngest(ctx context.Context, sessionID string, lines []string, service string) error {
	req := SessionIngestRequest{
		SessionID: sessionID,
		Lines:     lines,
		Service:   service,
	}
	var out map[string]interface{}
	return c.do(ctx, "POST", "/v1/sessions/ingest", req, &out)
}

// SessionSnapshot calls GET /v1/sessions/{id}/snapshot.
func (c *Client) SessionSnapshot(ctx context.Context, sessionID string) (*CompactResponse, error) {
	var out CompactResponse
	path := fmt.Sprintf("/v1/sessions/%s/snapshot", sessionID)
	if err := c.do(ctx, "GET", path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) AnonymousToken(ctx context.Context) (*AnonymousTokenResponse, error) {
	var out AnonymousTokenResponse
	if err := c.do(ctx, "POST", "/v1/anonymous/token", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Health calls GET /health.
func (c *Client) Health(ctx context.Context) (map[string]interface{}, error) {
	out := map[string]interface{}{}
	if err := c.do(ctx, "GET", "/health", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

type WarmRequest struct {
	Lines  []string `json:"lines"`
	Source string   `json:"source"`
}

type WarmResponse struct {
	Source         string `json:"source"`
	TemplatesAdded int    `json:"templates_added"`
	TemplatesTotal int    `json:"templates_total"`
	LinesProcessed int    `json:"lines_processed"`
	LLMCalls       int    `json:"llm_calls"`
	CacheHits      int    `json:"cache_hits"`
	ElapsedMS      int    `json:"elapsed_ms"`
	QuotaRemaining int    `json:"quota_remaining"` // bytes of daily warm quota left today
}

// WarmCache calls POST /v1/onboard/warm. Used by `codag onboard` to bulk
// pre-populate the org's template_cache from historical user logs.
func (c *Client) WarmCache(ctx context.Context, req WarmRequest) (*WarmResponse, error) {
	var out WarmResponse
	if err := c.do(ctx, "POST", "/v1/onboard/warm", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if c.BaseURL == "" {
		return fmt.Errorf("server URL not configured (use --server, CODAG_SERVER, or `codag config set server <url>`)")
	}

	// Resolve the OAuth bearer token. /health and /oauth/* are anonymous;
	// every other endpoint requires a token. Surface the underlying refresh
	// error so users can tell "no token cached" apart from "refresh failed".
	anonOK := path == "/health" || path == "/v1/anonymous/token" || strings.HasPrefix(path, "/oauth/")
	bearer, tokErr := auth.EnsureFreshToken()
	if bearer == "" && !anonOK {
		if tokErr != nil && !errors.Is(tokErr, auth.ErrNoRefresh) {
			return fmt.Errorf("%w (%v)", ErrUnauthenticated, tokErr)
		}
		return ErrUnauthenticated
	}

	// Marshal body once — we may need to re-send it after a 401 retry.
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal body: %w", err)
		}
	}

	send := func(token string) (*http.Response, []byte, error) {
		var reader io.Reader
		if raw != nil {
			reader = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
		if err != nil {
			return nil, nil, fmt.Errorf("new request: %w", err)
		}
		if raw != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if config.TelemetryDisabled() {
			req.Header.Set("X-Codag-Retention", "off")
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return nil, nil, transportError(c.BaseURL, err)
		}
		defer resp.Body.Close()
		respBody, err := readBody(resp.Body, maxResponseBody)
		if err != nil {
			return nil, nil, fmt.Errorf("read response: %w", err)
		}
		return resp, respBody, nil
	}

	resp, respBody, err := send(bearer)
	if err != nil {
		return err
	}

	// 401 → try a single forced refresh + retry. Skip if we never had a
	// token (no refresh credential).
	if resp.StatusCode == http.StatusUnauthorized && bearer != "" {
		newTok, refreshErr := auth.ForceRefresh(bearer)
		if refreshErr != nil {
			return ErrUnauthenticated
		}
		resp, respBody, err = send(newTok)
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusUnauthorized {
			return ErrUnauthenticated
		}
	}

	if resp.StatusCode/100 != 2 {
		body := strings.TrimSpace(string(respBody))
		if resp.StatusCode == http.StatusPaymentRequired {
			return &BillingError{
				Detail:      responseDetail(body),
				UpgradePath: resp.Header.Get("X-Codag-Upgrade"),
				Body:        body,
			}
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			return rateLimitError(resp, body)
		}
		return &HTTPError{Status: resp.StatusCode, Body: body}
	}
	if out != nil {
		if err := json.Unmarshal(respBody, out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

func (c *Client) ensureAnonymousToken(ctx context.Context) (string, error) {
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}
	if cfg != nil && cfg.AnonymousToken != "" {
		return cfg.AnonymousToken, nil
	}
	resp, err := c.AnonymousToken(ctx)
	if err != nil {
		return "", err
	}
	if resp.Token == "" {
		return "", fmt.Errorf("anonymous token endpoint returned an empty token")
	}
	if cfg == nil {
		cfg = &config.Config{}
	}
	cfg.AnonymousToken = resp.Token
	if err := config.Save(cfg); err != nil {
		return "", err
	}
	return resp.Token, nil
}

func clearAnonymousToken() error {
	cfg, err := config.Load()
	if err != nil || cfg == nil {
		return err
	}
	cfg.AnonymousToken = ""
	return config.Save(cfg)
}

func (c *Client) doStaticBearer(ctx context.Context, method, path string, body any, out any, bearer string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if c.BaseURL == "" {
		return fmt.Errorf("server URL not configured (use --server, CODAG_SERVER, or `codag config set server <url>`)")
	}
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal body: %w", err)
		}
	}
	var reader io.Reader
	if raw != nil {
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return fmt.Errorf("new request: %w", err)
	}
	if raw != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if config.TelemetryDisabled() {
		req.Header.Set("X-Codag-Retention", "off")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return transportError(c.BaseURL, err)
	}
	defer resp.Body.Close()
	respBody, err := readBody(resp.Body, maxResponseBody)
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	return decodeHTTPResponse(resp, respBody, out)
}

func transportError(baseURL string, err error) error {
	baseURL = strings.TrimRight(baseURL, "/")
	// Wrap (%w) rather than stringify so context.Canceled/DeadlineExceeded
	// stay detectable via errors.Is after a cancelled request.
	hint := ""
	if isLocalServer(baseURL) {
		hint = fmt.Sprintf("\nThis CLI is pointed at a local development server. Run `codag config set server %s` to use hosted Codag, or start your local server.", config.DefaultServer)
	} else if os.Getenv("CODAG_SERVER") != "" {
		hint = fmt.Sprintf("\nCODAG_SERVER is set; unset it or point it at %s.", config.DefaultServer)
	}
	return fmt.Errorf("cannot reach Codag server at %s: %w%s", baseURL, err, hint)
}

func isLocalServer(baseURL string) bool {
	baseURL = strings.ToLower(strings.TrimSpace(baseURL))
	return strings.HasPrefix(baseURL, "http://127.0.0.1") ||
		strings.HasPrefix(baseURL, "http://localhost") ||
		strings.HasPrefix(baseURL, "http://[::1]")
}

func decodeHTTPResponse(resp *http.Response, respBody []byte, out any) error {
	if resp.StatusCode/100 != 2 {
		body := strings.TrimSpace(string(respBody))
		if resp.StatusCode == http.StatusPaymentRequired {
			return &BillingError{
				Detail:      responseDetail(body),
				UpgradePath: resp.Header.Get("X-Codag-Upgrade"),
				Body:        body,
			}
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			return rateLimitError(resp, body)
		}
		return &HTTPError{Status: resp.StatusCode, Body: body}
	}
	if out != nil {
		if err := json.Unmarshal(respBody, out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

func responseDetail(body string) string {
	var payload map[string]interface{}
	if err := json.Unmarshal([]byte(body), &payload); err == nil {
		if detail, ok := payload["detail"].(string); ok {
			return detail
		}
	}
	return body
}

func rateLimitError(resp *http.Response, body string) error {
	detail := responseDetail(body)
	if strings.Contains(strings.ToLower(detail), "quota") {
		return fmt.Errorf("%w: %s", ErrQuotaExceeded, body)
	}
	return &RateLimitError{
		Detail:     detail,
		RetryAfter: resp.Header.Get("Retry-After"),
		Body:       body,
	}
}

func readBody(r io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return body[:limit], fmt.Errorf("body exceeds %d bytes", limit)
	}
	return body, nil
}
