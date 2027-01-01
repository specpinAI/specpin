// Package ci is `specpin ci`: the PR check inside GitHub Actions. There is no
// agent and no model key there, so specpin's server judges the changes. Code
// goes to it for the answer only, and nothing here logs or writes any.
package ci

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"specpin.dev/specpin/internal/api"
	"specpin.dev/specpin/wire"
)

// Env is what GitHub Actions tells a job.
type Env struct {
	Event  string // pull_request or workflow_dispatch
	RunID  string // run and attempt: the same run tried again has another one
	Number int    // of the pull request
	Head   string // the PR's head commit, not GitHub's merge commit
	Base   string // the branch it goes to
	Fork   bool   // the PR comes from another repo

	tokenURL, tokenAuth string // where the job gets its OIDC token
}

// ErrNotHere means this isn't GitHub Actions, or not for a pull request.
var ErrNotHere = errors.New("specpin ci runs in GitHub Actions on pull requests. Locally, use specpin release check --target <branch>.")

// ErrNoIDToken means the job isn't allowed to get an OIDC token.
var ErrNoIDToken = errors.New("This job can't get a GitHub OIDC token. Add `permissions: id-token: write` to the workflow.")

// ErrFork is ErrNoIDToken's reason for a pull request from a fork.
var ErrFork = errors.New("specpin ci can't check pull requests from forks yet: GitHub gives their jobs no OIDC token.")

// ReadEnv reads the job's environment, for event "pull_request" or, for a full
// scan, "workflow_dispatch".
func ReadEnv(event string) (*Env, error) {
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("GITHUB_EVENT_NAME") != event {
		return nil, ErrNotHere
	}
	e := &Env{
		Event: event, RunID: os.Getenv("GITHUB_RUN_ID") + "-" + os.Getenv("GITHUB_RUN_ATTEMPT"),
		tokenURL: os.Getenv("ACTIONS_ID_TOKEN_REQUEST_URL"), tokenAuth: os.Getenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN"),
	}
	if event != "pull_request" {
		return e, nil
	}
	b, err := os.ReadFile(os.Getenv("GITHUB_EVENT_PATH"))
	if err != nil {
		return nil, errors.New("couldn't read the pull request from GITHUB_EVENT_PATH")
	}
	type side struct {
		SHA, Ref string
		Repo     struct{ ID int64 }
	}
	var ev struct {
		PullRequest struct {
			Number     int
			Head, Base side
		} `json:"pull_request"`
	}
	pr := &ev.PullRequest
	if err := json.Unmarshal(b, &ev); err != nil || pr.Number == 0 || pr.Head.SHA == "" || pr.Base.Ref == "" {
		return nil, errors.New("GITHUB_EVENT_PATH doesn't describe a pull request")
	}
	e.Number, e.Head, e.Base, e.Fork = pr.Number, pr.Head.SHA, pr.Base.Ref, pr.Head.Repo.ID != pr.Base.Repo.ID
	return e, nil
}

// Session is a login for this job's repo. specpin's token lasts a few minutes
// and is traded anew when a check takes longer. Tokens stay in memory.
type Session struct {
	RepoID string

	env             *Env
	server, version string
	mu              sync.Mutex
	client          *api.Client
	expires         time.Time
}

// SignIn trades GitHub's token for specpin's.
func SignIn(ctx context.Context, env *Env, server, version string) (*Session, error) {
	if env.tokenURL == "" || env.tokenAuth == "" {
		if env.Fork {
			return nil, ErrFork
		}
		return nil, ErrNoIDToken
	}
	s := &Session{env: env, server: server, version: version}
	_, err := s.Client(ctx)
	return s, err
}

// Client returns a client whose token still lasts for a while.
func (s *Session) Client(ctx context.Context) (*api.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != nil && time.Until(s.expires) > 3*time.Minute {
		return s.client, nil
	}
	idToken, err := s.env.idToken(ctx)
	if err != nil {
		return nil, err
	}
	t, err := api.New(s.server, "", s.version).TradeOIDC(ctx, idToken)
	if err != nil {
		return nil, err
	}
	s.RepoID, s.expires, s.client = t.RepoID, t.ExpiresAt, api.New(s.server, t.Token, s.version)
	return s.client, nil
}

// idToken asks GitHub for the job's OIDC token.
func (e *Env) idToken(ctx context.Context) (string, error) {
	u, err := url.Parse(e.tokenURL)
	if err != nil {
		return "", ErrNoIDToken
	}
	q := u.Query()
	q.Set("audience", wire.OIDCAudience)
	u.RawQuery = q.Encode()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", ErrNoIDToken
	}
	req.Header.Set("Authorization", "Bearer "+e.tokenAuth)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", errors.New("couldn't reach GitHub for the job's OIDC token") // never err: it can hold the address
	}
	defer res.Body.Close()
	var out struct{ Value string }
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil || res.StatusCode != http.StatusOK || json.Unmarshal(b, &out) != nil || strings.TrimSpace(out.Value) == "" {
		return "", fmt.Errorf("GitHub gave no OIDC token for this job (it answered %d)", res.StatusCode)
	}
	return out.Value, nil
}
