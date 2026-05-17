// Package auth implements the OAuth 2.0 device-code flow that `codag setup`
// and `codag auth login` use to sign a user in via their browser, plus the
// single-flight refresh middleware that the api.Client uses to handle
// expired tokens transparently.
//
// Device flow (RFC 8628), in plain English:
//
//  1. CLI POSTs /oauth/device/code; server returns a short user_code
//     ("ABCD-1234"), an internal device_code, and a verification_uri.
//  2. CLI prints the verification_uri (with the user_code prefilled in
//     a query param) and tries to open the user's browser.
//  3. CLI polls /oauth/token with the device_code every `interval`
//     seconds. Server returns 200 once the user finishes the browser
//     login, with {access_token, refresh_token, expires_in, user, org}.
//
// Refresh flow:
//
//  1. api.Client issues a request with the access token.
//  2. If server returns 401, single-flight refresh fires: the first
//     goroutine to enter the refresh path POSTs /oauth/token with
//     grant_type=refresh_token; concurrent goroutines wait on the same
//     result. The new tokens are persisted via config.Save.
//  3. The original request retries once with the new access token.
//
// Tests: every external call goes through Endpoints, which can be
// rewritten in tests against an httptest.Server (see oauth_test.go).
package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/config"
)

// Endpoints centralizes the URLs we hit so tests can override.
type Endpoints struct {
	Server  string // e.g. https://api.codag.ai
	Console string // e.g. https://console.codag.ai
	HTTP    *http.Client
}

// DefaultEndpoints reads from config / env so callers don't have to.
func DefaultEndpoints() Endpoints {
	return Endpoints{
		Server:  config.ResolveServer(""),
		Console: config.ResolveConsole(),
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

// DeviceCode is the response from POST /oauth/device/code.
type DeviceCode struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`                    // base
	VerificationURIComplete string `json:"verification_uri_complete,omitempty"` // with user_code prefilled
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// TokenResponse is the success response from POST /oauth/token.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"` // seconds from now
	// Identity convenience fields the server may include so we can echo
	// "logged in as foo@bar / org=baz" without a separate /v1/whoami call.
	User string `json:"user,omitempty"`
	Org  string `json:"org,omitempty"`
	Role string `json:"role,omitempty"`
}

// RequestDeviceCode kicks off a device-flow handshake.
func (e Endpoints) RequestDeviceCode() (*DeviceCode, error) {
	resp, err := e.HTTP.PostForm(e.Server+"/oauth/device/code", url.Values{
		"client_id": {"codag-cli"},
		"scope":     {"capsule:read capsule:write"},
	})
	if err != nil {
		return nil, fmt.Errorf("request device code: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("device-code endpoint returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var dc DeviceCode
	if err := json.Unmarshal(body, &dc); err != nil {
		return nil, fmt.Errorf("parse device code: %w", err)
	}
	if dc.Interval <= 0 {
		dc.Interval = 5
	}
	return &dc, nil
}

// PollToken loops POST /oauth/token until the user completes the browser
// login (server returns 200) or `expires_in` seconds elapse.
//
// The IETF device-flow spec defines two non-fatal "still pending" error
// codes: `authorization_pending` (keep polling) and `slow_down`
// (increase interval by 5s and keep polling). Anything else is fatal.
func (e Endpoints) PollToken(dc *DeviceCode) (*TokenResponse, error) {
	deadline := time.Now().Add(time.Duration(dc.ExpiresIn) * time.Second)
	interval := time.Duration(dc.Interval) * time.Second
	for time.Now().Before(deadline) {
		time.Sleep(interval)
		resp, err := e.HTTP.PostForm(e.Server+"/oauth/token", url.Values{
			"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
			"device_code": {dc.DeviceCode},
			"client_id":   {"codag-cli"},
		})
		if err != nil {
			return nil, fmt.Errorf("poll token: %w", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == 200 {
			var tr TokenResponse
			if err := json.Unmarshal(body, &tr); err != nil {
				return nil, fmt.Errorf("parse token: %w", err)
			}
			return &tr, nil
		}
		// Read the error body to see if it's a "keep polling" signal.
		var errBody struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &errBody)
		switch errBody.Error {
		case "authorization_pending":
			continue
		case "slow_down":
			interval += 5 * time.Second
			continue
		case "expired_token":
			return nil, errors.New("device code expired before sign-in completed; run `codag auth login` again")
		case "access_denied":
			return nil, errors.New("sign-in was denied in the browser")
		default:
			return nil, fmt.Errorf("token endpoint returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
	}
	return nil, errors.New("device code expired before sign-in completed; run `codag auth login` again")
}

// Refresh exchanges a refresh_token for a fresh access_token. Used both
// by the explicit `codag auth refresh` command and by the api.Client's
// transparent 401 retry.
func (e Endpoints) Refresh(refreshToken string) (*TokenResponse, error) {
	if refreshToken == "" {
		return nil, errors.New("no refresh token; run `codag auth login` to sign in")
	}
	resp, err := e.HTTP.PostForm(e.Server+"/oauth/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {"codag-cli"},
	})
	if err != nil {
		return nil, fmt.Errorf("refresh token: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("refresh failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var tr TokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return nil, fmt.Errorf("parse refresh response: %w", err)
	}
	return &tr, nil
}

// Whoami calls the authenticated /v1/whoami endpoint. Used to validate a
// freshly-issued token AND to power `codag whoami`.
func (e Endpoints) Whoami(accessToken string) (map[string]any, error) {
	req, err := http.NewRequest("GET", e.Server+"/v1/whoami", nil)
	if err != nil {
		return nil, err
	}
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("whoami: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("whoami returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	out := map[string]any{}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// SaveTokens persists a TokenResponse into the on-disk config. Wraps
// config.Save so we don't lose other fields on disk.
func SaveTokens(tr *TokenResponse) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg == nil {
		cfg = &config.Config{}
	}
	cfg.AccessToken = tr.AccessToken
	if tr.RefreshToken != "" {
		cfg.RefreshToken = tr.RefreshToken
	}
	if tr.ExpiresIn > 0 {
		cfg.ExpiresAt = time.Now().Unix() + int64(tr.ExpiresIn)
	}
	return config.Save(cfg)
}

// ClearTokens wipes only the auth-related fields, preserving server URL
// and provider auth.
func ClearTokens() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg == nil {
		return nil
	}
	cfg.AccessToken = ""
	cfg.RefreshToken = ""
	cfg.ExpiresAt = 0
	return config.Save(cfg)
}

// OpenBrowser tries to launch the user's default browser. Returns no
// error if launch wasn't attempted (e.g. headless env) — callers always
// also print the URL so the user can paste it manually.
func OpenBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		return
	}
	_ = cmd.Start()
}

// PostFormCompat — kept for tests that don't want to use HTTP.PostForm
// directly. Currently unused outside; documented because it's the
// natural extension point if a test wants to inject a different transport.
func PostFormCompat(c *http.Client, u string, vals url.Values) (*http.Response, error) {
	return c.Post(u, "application/x-www-form-urlencoded", bytes.NewBufferString(vals.Encode()))
}
