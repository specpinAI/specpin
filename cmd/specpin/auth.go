package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"specpin.dev/specpin/internal/api"
	"specpin.dev/specpin/internal/auth"
	"specpin.dev/specpin/internal/browser"
	"specpin.dev/specpin/internal/projectfile"
)

// Variables so tests can replace them, like `now`.
var (
	credStore   = auth.DefaultStore
	openBrowser = browser.Open
	headless    = browser.Headless
	hostname    = os.Hostname
	sleep       = sleepCtx
)

const maxDeviceName = 64

var errLoginCancelled = errors.New("login cancelled. Nothing was saved")

// cmdLogin runs the device flow: ask for a code, show it, open the browser
// when there is one, and wait until the person approves it in the dashboard.
func cmdLogin(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	noBrowser := fs.Bool("no-browser", false, "print the link instead of opening a browser")
	name := fs.String("name", "", "name for this computer on the Devices page (default: its hostname)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return usageError("login takes no positional arguments")
	}
	server, err := auth.Server()
	if err != nil {
		return err
	}
	st, err := credStore()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// A saved login that still works stays: there is nothing to do, and
	// switching accounts starts with logout. One the server has ended
	// (expired or revoked) is replaced without asking.
	if l, err := st.Load(server); err != nil {
		return err
	} else if l != nil {
		me, err := api.New(server, l.Token, version).Me(ctx)
		switch {
		case err == nil:
			who := ""
			if me.Email != "" {
				who = " as " + me.Email
			}
			fmt.Fprintf(out, "You're already logged in%s.\nTo switch accounts, run specpin logout first.\n", who)
			return nil
		case api.HasStatus(err, 401):
			fmt.Fprintf(out, "Your saved login on %s has ended, so you'll log in again.\n", server)
		default:
			return err // offline or a server problem: logging in wouldn't work now either
		}
	}
	if os.Getenv(auth.EnvToken) != "" {
		fmt.Fprintln(out, "Note: SPECPIN_TOKEN is set, so other commands keep using it instead of this login.")
	}

	c := api.New(server, "", version)
	dev, err := c.StartDevice(ctx, api.DeviceRequest{
		ClientName: deviceName(*name),
		OS:         runtime.GOOS + "/" + runtime.GOARCH,
		Version:    version,
	})
	if err != nil {
		return err
	}
	// The server chooses these links. Only ever open a page on the same server.
	if !onServer(dev.VerificationURI, server) || !onServer(dev.VerificationURIComplete, server) {
		return fmt.Errorf("%s sent a login link for another site, so nothing was opened. Check SPECPIN_SERVER", server)
	}

	fmt.Fprintf(out, "To log in, open this link and check that the page shows the same code:\n\n  %s\n\n  Code: %s\n\n", dev.VerificationURIComplete, dev.UserCode)
	if !*noBrowser && !headless() {
		if err := openBrowser(dev.VerificationURIComplete); err != nil {
			fmt.Fprintln(out, "Couldn't open a browser here, so open the link yourself.")
		} else {
			fmt.Fprintln(out, "Opened your browser.")
		}
	}
	fmt.Fprintln(out, "Waiting for you to approve it... (Ctrl-C to cancel)")

	tok, err := pollForToken(ctx, c, dev)
	if err != nil {
		return err
	}
	if err := st.Save(server, auth.Login{
		Token:     tok.AccessToken,
		TokenID:   tok.TokenID,
		UserEmail: tok.User.Email,
		UserName:  tok.User.Name,
		ExpiresAt: tok.ExpiresAt,
		SavedAt:   now().UTC(),
	}); err != nil {
		return fmt.Errorf("logged in, but couldn't save the login in %s: %v", st.Path(), err)
	}
	fmt.Fprintf(out, "Logged in as %s on %s.\n", tok.User.Email, server)
	return nil
}

// pollForToken asks every interval until the code is approved, denied or
// expired. slow_down (or a 429) adds 5 seconds, as RFC 8628 says.
func pollForToken(ctx context.Context, c *api.Client, dev *api.DeviceResponse) (*api.TokenResponse, error) {
	interval := time.Duration(dev.Interval) * time.Second
	if interval < time.Second {
		interval = 5 * time.Second
	}
	deadline := now().Add(time.Duration(dev.ExpiresIn) * time.Second)
	failures := 0
	for {
		if err := sleep(ctx, interval); err != nil {
			return nil, errLoginCancelled
		}
		tok, err := c.PollToken(ctx, dev.DeviceCode)
		switch {
		case err == nil:
			return tok, nil
		case ctx.Err() != nil:
			return nil, errLoginCancelled
		case api.HasCode(err, api.CodeAuthorizationPending):
			failures = 0
		case api.HasCode(err, api.CodeSlowDown), api.HasStatus(err, 429):
			interval += 5 * time.Second
		case api.HasCode(err, api.CodeAccessDenied):
			return nil, errors.New("the login was denied in the browser. Nothing was saved")
		case api.HasCode(err, api.CodeExpiredToken):
			return nil, errors.New("the code expired before it was approved. Run specpin login again")
		default:
			// A dropped connection or a 5xx: try again, but not forever.
			failures++
			if failures >= 3 {
				return nil, err
			}
		}
		if now().After(deadline) {
			return nil, errors.New("the code expired before it was approved. Run specpin login again")
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func deviceName(flagName string) string {
	n := strings.TrimSpace(flagName)
	if n == "" {
		if h, err := hostname(); err == nil {
			n = strings.TrimSpace(h)
		}
	}
	if n == "" {
		n = "unknown computer"
	}
	// Keep it printable and short; the server checks the length again.
	n = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, n)
	if r := []rune(n); len(r) > maxDeviceName {
		n = string(r[:maxDeviceName])
	}
	return n
}

// onServer reports whether link is a page on server (same scheme and host).
func onServer(link, server string) bool {
	return link == server || strings.HasPrefix(link, server+"/")
}

// cmdLogout ends the saved login on the server and removes it here. It
// removes it here even when the server can't be reached.
func cmdLogout(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("logout", flag.ContinueOnError)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return usageError("logout takes no positional arguments")
	}
	server, err := auth.Server()
	if err != nil {
		return err
	}
	st, err := credStore()
	if err != nil {
		return err
	}
	l, err := st.Load(server)
	if err != nil {
		return err
	}
	if os.Getenv(auth.EnvToken) != "" {
		fmt.Fprintln(out, "Note: SPECPIN_TOKEN is set. Logout doesn't touch it; unset it, or revoke it on the Devices page.")
	}
	if l == nil {
		fmt.Fprintf(out, "You weren't logged in to %s.\n", server)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := api.New(server, l.Token, version).RevokeToken(ctx); err != nil && !api.HasStatus(err, 401) {
		fmt.Fprintf(out, "Couldn't reach %s to end the login there. It stays valid until it expires, or until you revoke it on the Devices page.\n", server)
	}
	if _, err := st.Remove(server); err != nil {
		return err
	}
	fmt.Fprintf(out, "Logged out of %s.\n", server)
	return nil
}

// cmdWhoami shows who the token belongs to, as the server sees it.
func cmdWhoami(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("whoami", flag.ContinueOnError)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return usageError("whoami takes no positional arguments")
	}
	server, err := auth.Server()
	if err != nil {
		return err
	}
	st, err := credStore()
	if err != nil {
		return err
	}
	token, src, l, err := st.Token(server)
	if err != nil {
		return err
	}
	if src == auth.FromNone {
		return fmt.Errorf("you're not logged in to %s. Run specpin login", server)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c := api.New(server, token, version)
	me, err := c.Me(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Logged in as %s (%s)\n", me.Name, me.Email)
	fmt.Fprintf(out, "Server: %s\n", server)
	switch src {
	case auth.FromEnv:
		fmt.Fprintln(out, "Using SPECPIN_TOKEN")
	case auth.FromFile:
		fmt.Fprintf(out, "Login valid until at least %s (extended while you use it)\n", l.ExpiresAt.Local().Format("2 Jan 2006"))
	}
	whoamiProject(ctx, c, out)
	return nil
}

// whoamiProject adds the project, repo and role inside a connected repo.
// What goes wrong here is one short line: whoami itself has already answered.
func whoamiProject(ctx context.Context, c *api.Client, out io.Writer) {
	root, err := repoRoot()
	if err != nil {
		return
	}
	pf, _, err := projectfile.Read(root)
	if errors.Is(err, projectfile.ErrNotConnected) {
		return
	}
	if err != nil {
		fmt.Fprintf(out, "Project: %v\n", err)
		return
	}
	name := pf.ProjectName
	if name == "" {
		name = pf.Project
	}
	st, err := c.RepoStatus(ctx, pf.Repo)
	switch {
	case err == nil:
		fmt.Fprintf(out, "Project: %s - repo %s - you are %s - rules v%d\n", st.Project.Name, st.Repo.DisplayName, st.Role, st.RulesVersion)
	case api.HasCode(err, api.CodeNotAMember):
		fmt.Fprintf(out, "Project: %s - you're not a member\n", name)
	case api.HasCode(err, api.CodeRepoNotConnected):
		fmt.Fprintf(out, "Project: %s - this repo was removed from it\n", name)
	default:
		fmt.Fprintf(out, "Project: %s - couldn't check it: %v\n", name, err)
	}
}
