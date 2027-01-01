// Package api is the CLI's small client for the SpecPin server. Standard
// library only. Only server commands use it: local commands never do.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"time"

	"specpin.dev/specpin/wire"
)

const (
	timeout         = 15 * time.Second
	maxResponseSize = 1 << 20
	// maxRulesSize is for a repo's rules only. A project's rules are well
	// under 1 MB; 5 MB leaves room.
	maxRulesSize = 5 << 20
)

// Client talks to one server, with or without a token.
type Client struct {
	Server  string // normalized base URL, e.g. https://dev.specpin.dev
	Token   string // "" for the public login endpoints
	Version string // the binary's version
	HTTP    *http.Client
}

// New returns a client with a 15 second timeout. It doesn't follow
// redirects: the API never sends one, and following it could take the token
// or the device code to another site, or over plain http.
func New(server, token, version string) *Client {
	return &Client{Server: server, Token: token, Version: version, HTTP: &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Error is an answer from the server that isn't a success.
type Error struct {
	Server  string
	Status  int
	Code    string // e.g. not_signed_in, not_allowed_for_cli, authorization_pending
	Message string // the server's own message, for logs
}

func (e *Error) Error() string {
	switch {
	case e.Status == http.StatusUnauthorized:
		return fmt.Sprintf("you're not logged in to %s, or your login has ended. Run specpin login", e.Server)
	case e.Status == http.StatusUpgradeRequired || e.Code == CodeUpgradeRequired:
		return "this specpin is too old for the server. Update it and try again"
	case e.Status == http.StatusForbidden && e.Code == CodeNotAllowedForCLI:
		return fmt.Sprintf("this can only be done in the dashboard at %s, not from the command line", e.Server)
	case e.Status == http.StatusTooManyRequests:
		return fmt.Sprintf("%s is getting too many requests from here. Wait a minute and try again", e.Server)
	case e.Status >= 500:
		return fmt.Sprintf("%s had a problem (%d). Try again in a minute", e.Server, e.Status)
	case e.Message != "":
		return fmt.Sprintf("%s said: %s", e.Server, e.Message)
	default:
		return fmt.Sprintf("%s answered %d", e.Server, e.Status)
	}
}

// HasCode reports whether err is a server answer with this code.
func HasCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

// HasStatus reports whether err is a server answer with this HTTP status.
func HasStatus(err error, status int) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == status
}

// NetworkError means the server could not be reached at all.
type NetworkError struct {
	Server string
	Err    error
}

func (e *NetworkError) Error() string {
	return fmt.Sprintf("can't reach %s. Check your connection, or set SPECPIN_SERVER if you use another server", e.Server)
}

func (e *NetworkError) Unwrap() error { return e.Err }

// envelope is the backend's response.Response shape.
type envelope struct {
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
	Code    string          `json:"code"`
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	return c.doLimit(ctx, method, path, body, out, maxResponseSize)
}

func (c *Client) doLimit(ctx context.Context, method, path string, body, out any, limit int64) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Server+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	req.Header.Set("X-Platform", "cli")
	req.Header.Set("X-App-Version", c.Version)
	req.Header.Set(wire.HeaderWire, strconv.Itoa(wire.Version))
	req.Header.Set("User-Agent", fmt.Sprintf("specpin/%s (%s/%s)", c.Version, runtime.GOOS, runtime.GOARCH))

	res, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &NetworkError{Server: c.Server, Err: err}
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return &NetworkError{Server: c.Server, Err: err}
	}
	if int64(len(raw)) > limit {
		return fmt.Errorf("%s's answer is larger than %d MB, so it wasn't read", c.Server, limit>>20)
	}
	var env envelope
	_ = json.Unmarshal(raw, &env) // a proxy's HTML error page is not JSON

	if res.StatusCode < 200 || res.StatusCode > 299 {
		return &Error{Server: c.Server, Status: res.StatusCode, Code: env.Code, Message: env.Message}
	}
	if out == nil {
		return nil
	}
	if len(env.Data) == 0 {
		// A Wi-Fi login page answers 200 too. Taking it for an empty answer
		// would read as "nothing changed".
		return fmt.Errorf("couldn't read %s's answer. If you're on a public network, log in to it first", c.Server)
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("couldn't read %s's answer: %v", c.Server, err)
	}
	return nil
}

// StartDevice asks for a device code and a user code (POST /auth/cli/device).
func (c *Client) StartDevice(ctx context.Context, r DeviceRequest) (*DeviceResponse, error) {
	var out DeviceResponse
	if err := c.do(ctx, http.MethodPost, "/auth/cli/device", r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PollToken asks once whether the code was approved (POST /auth/cli/token).
// The device code goes in the body, never the query string.
func (c *Client) PollToken(ctx context.Context, deviceCode string) (*TokenResponse, error) {
	var out TokenResponse
	if err := c.do(ctx, http.MethodPost, "/auth/cli/token", TokenRequest{DeviceCode: deviceCode}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Me returns the person the token belongs to (GET /api/v1/me).
func (c *Client) Me(ctx context.Context) (*Me, error) {
	var out Me
	if err := c.do(ctx, http.MethodGet, "/api/v1/me", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RevokeToken ends the token in use (DELETE /api/v1/cli/token).
func (c *Client) RevokeToken(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/cli/token", nil, nil)
}

// Resolve asks which project each remote belongs to, for this caller only
// (POST /api/v1/repos/resolve).
func (c *Client) Resolve(ctx context.Context, r wire.ResolveRequest) (*wire.ResolveResponse, error) {
	var out wire.ResolveResponse
	if err := c.do(ctx, http.MethodPost, "/api/v1/repos/resolve", r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RepoStatus is the cheap check whoami uses (GET /api/v1/repos/:id).
func (c *Client) RepoStatus(ctx context.Context, repoID string) (*wire.RepoStatus, error) {
	var out wire.RepoStatus
	if err := c.do(ctx, http.MethodGet, "/api/v1/repos/"+url.PathEscape(repoID), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Rules fetches this repo's approved rules if the project's version is
// above since (GET /api/v1/repos/:id/rules?since=N). since 0 always gets
// the full list.
func (c *Client) Rules(ctx context.Context, repoID string, since int64) (*wire.RulesResponse, error) {
	var out wire.RulesResponse
	path := "/api/v1/repos/" + url.PathEscape(repoID) + "/rules?since=" + strconv.FormatInt(since, 10)
	if err := c.doLimit(ctx, http.MethodGet, path, nil, &out, maxRulesSize); err != nil {
		return nil, err
	}
	return &out, nil
}

// TradeOIDC trades GitHub's token for one of specpin's, for the repo the
// workflow runs in (POST /api/v1/auth/oidc).
func (c *Client) TradeOIDC(ctx context.Context, token string) (*wire.OIDCTradeAnswer, error) {
	return post[wire.OIDCTradeAnswer](ctx, c, "/api/v1/auth/oidc", wire.OIDCTradeRequest{Token: token})
}

// Judge asks whether changed code still does what a rule says
// (POST /api/v1/judge). Only ctx limits how long it waits, because a model
// answers.
func (c *Client) Judge(ctx context.Context, r wire.JudgeRequest) (*wire.JudgeAnswer, error) {
	return post[wire.JudgeAnswer](ctx, c.patient(), "/api/v1/judge", r)
}

// Shortlist asks which functions may carry which rules
// (POST /api/v1/link/shortlist). It waits as long as ctx.
func (c *Client) Shortlist(ctx context.Context, r wire.ShortlistRequest) (*wire.ShortlistAnswer, error) {
	return post[wire.ShortlistAnswer](ctx, c.patient(), "/api/v1/link/shortlist", r)
}

// Confirm asks which of the pairs hold, with the functions' code
// (POST /api/v1/link/confirm). It waits as long as ctx.
func (c *Client) Confirm(ctx context.Context, r wire.ConfirmRequest) (*wire.ConfirmAnswer, error) {
	return post[wire.ConfirmAnswer](ctx, c.patient(), "/api/v1/link/confirm", r)
}

// SendRun sends what a CI run found (POST /api/v1/repos/:id/checks). Sending
// the same run again replaces it.
func (c *Client) SendRun(ctx context.Context, repoID string, r wire.CheckRun) (*wire.CheckAnswer, error) {
	return post[wire.CheckAnswer](ctx, c.patient(), "/api/v1/repos/"+url.PathEscape(repoID)+"/checks", r)
}

// SuggestedLinks returns the links CI suggests on a pull request
// (GET /api/v1/repos/:id/prs/:number/suggested-links).
func (c *Client) SuggestedLinks(ctx context.Context, repoID string, pr int) (*wire.SuggestedLinks, error) {
	var out wire.SuggestedLinks
	path := "/api/v1/repos/" + url.PathEscape(repoID) + "/prs/" + strconv.Itoa(pr) + "/suggested-links"
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ScanSuggestions returns the links the last full scan suggests
// (GET /api/v1/repos/:id/scan-suggestions).
func (c *Client) ScanSuggestions(ctx context.Context, repoID string) (*wire.SuggestedLinks, error) {
	var out wire.SuggestedLinks
	if err := c.doLimit(ctx, http.MethodGet, "/api/v1/repos/"+url.PathEscape(repoID)+"/scan-suggestions", nil, &out, maxRulesSize); err != nil {
		return nil, err
	}
	return &out, nil
}

func post[T any](ctx context.Context, c *Client, path string, body any) (*T, error) {
	var out T
	if err := c.do(ctx, http.MethodPost, path, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// patient is c without its own time limit, for a call that ctx limits.
func (c *Client) patient() *Client {
	slow := *c
	h := *c.HTTP
	h.Timeout = 0
	slow.HTTP = &h
	return &slow
}

// Exit codes. 4 means "couldn't check" (login, access,
// server says no), so CI can tell it from drift (3) and usage (2).
// Passing moments (offline, busy, a 5xx) stay 1: trying again may work.
const (
	ExitOK      = 0
	ExitOther   = 1
	ExitUsage   = 2
	ExitDrift   = 3
	ExitNoCheck = 4
)

// ExitCode maps a server or network error to the exit code in the errors
// table. Other errors return ExitOther.
func ExitCode(err error) int {
	var e *Error
	if errors.As(err, &e) {
		switch {
		case e.Status == http.StatusTooManyRequests || e.Status >= 500:
			return ExitOther
		case e.Status == http.StatusUnauthorized, e.Status == http.StatusForbidden,
			e.Status == http.StatusNotFound, e.Status == http.StatusUpgradeRequired:
			return ExitNoCheck
		}
		return ExitOther
	}
	return ExitOther
}
