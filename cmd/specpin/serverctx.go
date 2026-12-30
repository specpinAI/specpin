package main

// Shared by the commands that ask the server about a repo: connect, pull,
// release check and whoami.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"specpin.dev/specpin/internal/api"
	"specpin.dev/specpin/internal/auth"
	"specpin.dev/specpin/internal/gitx"
)

// exitError is an error that chooses its exit code: 4 when the server
// couldn't be asked or said no, so CI can tell that from drift (3).
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

func exitWith(code int, format string, a ...any) error {
	return &exitError{code: code, msg: fmt.Sprintf(format, a...)}
}

// repoRoot finds the top of the work tree, where specpin.yaml lives.
func repoRoot() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	root, err := gitx.Root(cwd)
	if errors.Is(err, gitx.ErrNotRepo) {
		return "", exitWith(api.ExitOther, "Run this inside a git repository.")
	}
	return root, err
}

// session is a logged-in client.
type session struct {
	server string
	client *api.Client
	email  string // "" with SPECPIN_TOKEN, until myEmail asks
}

func newSession() (*session, error) {
	server, err := auth.Server()
	if err != nil {
		return nil, err
	}
	st, err := credStore()
	if err != nil {
		return nil, err
	}
	token, src, l, err := st.Token(server)
	if err != nil {
		return nil, err
	}
	if src == auth.FromNone {
		return nil, exitWith(api.ExitNoCheck, "Run specpin login first.")
	}
	s := &session{server: server, client: api.New(server, token, version)}
	if l != nil {
		s.email = l.UserEmail
	}
	return s, nil
}

// myEmail is the caller's own email, for "ask its owner to add <email>".
func (s *session) myEmail(ctx context.Context) string {
	if s.email == "" {
		if me, err := s.client.Me(ctx); err == nil {
			s.email = me.Email
		}
	}
	if s.email == "" {
		return "your email"
	}
	return s.email
}

// host is the server's name as people know it, without https://.
func (s *session) host() string {
	_, h, ok := strings.Cut(s.server, "://")
	if !ok {
		return s.server
	}
	return h
}

func callCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}

func (s *session) notConnected() error {
	return exitWith(api.ExitNoCheck, "This repo isn't in a specpin project yet. The project owner adds it at %s/projects (Repos > Add repo).", s.server)
}

func (s *session) notAMember(ctx context.Context) error {
	return exitWith(api.ExitNoCheck, "You're not a member of this repo's specpin project. Ask its owner to add %s.", s.myEmail(ctx))
}

// serverError turns a server or network error into what happened, what to do
// next, and the exit code.
func (s *session) serverError(ctx context.Context, err error) error {
	var ne *api.NetworkError
	var ae *api.Error
	switch {
	case errors.As(err, &ne):
		return exitWith(api.ExitOther, "Can't reach %s.", s.host())
	case api.HasStatus(err, 401):
		return exitWith(api.ExitNoCheck, "Your login has ended. Run specpin login.")
	case api.HasCode(err, api.CodeNotAMember):
		return s.notAMember(ctx)
	case api.HasCode(err, api.CodeRepoNotConnected):
		return s.notConnected()
	case api.HasCode(err, api.CodeProjectNotFound):
		return exitWith(api.ExitNoCheck, "The project in specpin.yaml no longer exists.")
	case api.HasStatus(err, 426):
		return exitWith(api.ExitNoCheck, "This specpin (%s) is too old for the server. Update it and try again.", version)
	case api.HasStatus(err, 429):
		return exitWith(api.ExitOther, "Too many requests. Try again in a minute.")
	case errors.As(err, &ae) && ae.Status >= 500:
		return exitWith(api.ExitOther, "%s had a problem. Try again in a minute.", s.host())
	}
	return exitWith(api.ExitCode(err), "%v", err)
}

func printJSON(out io.Writer, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(b))
	return err
}
