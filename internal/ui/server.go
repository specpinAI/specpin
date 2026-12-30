// Package ui serves SpecPin's local dashboard: a loopback-only HTTP
// server with a static frontend (plain HTML/CSS/JS, no build step)
// and a JSON API that calls the same Go functions the CLI does.
package ui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"time"

	"specpin.dev/specpin/internal/store"
)

//go:embed static
var staticFS embed.FS

// Options controls Serve.
type Options struct {
	// Port to listen on; 0 (the default) picks a free one.
	Port int
	// NoOpen skips opening the URL in a browser.
	NoOpen bool
}

// Serve starts the local UI server on 127.0.0.1 and blocks until ctx
// is done, then shuts down cleanly. It prints the URL to visit
// (including the one-time access token) to out, and opens it in a
// browser unless opts.NoOpen.
func Serve(ctx context.Context, st *store.Store, opts Options, out io.Writer) error {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", opts.Port))
	if err != nil {
		return err
	}
	defer ln.Close()

	addr := ln.Addr().String()
	token, err := newToken()
	if err != nil {
		return err
	}
	handler := newHandler(st, token, addr)
	srv := &http.Server{Handler: handler}

	url := fmt.Sprintf("http://%s/?t=%s", addr, token)
	fmt.Fprintf(out, "SpecPin is running at %s\n", url)
	if !opts.NoOpen {
		if err := openBrowser(url); err != nil {
			fmt.Fprintf(out, "Could not open a browser automatically: %v\n", err)
		}
	}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// newToken returns a random 32-byte token, base64url-encoded (43
// characters, no padding) -- long enough that guessing it is not a
// realistic attack, short enough to put in a URL.
func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// newHandler builds the full server: security headers and the Host
// check apply to everything; the token check applies to /api/ only;
// everything else is served from the embedded static files.
func newHandler(st *store.Store, token, addr string) http.Handler {
	mux := http.NewServeMux()

	staticRoot, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err) // the embed is a build-time constant; this can't fail at runtime
	}
	mux.Handle("/", http.FileServer(http.FS(staticRoot)))

	api := newAPI(st)
	mux.Handle("/api/", requireToken(token, api))

	return securityHeaders(requireHost(addr, mux))
}

// requireHost rejects any request whose Host header is not exactly
// this server's own address, under either name it's reachable as --
// stops DNS rebinding, where a malicious page's script would
// otherwise run same-origin requests against a name that still
// resolves to 127.0.0.1.
func requireHost(addr string, next http.Handler) http.Handler {
	_, port, _ := net.SplitHostPort(addr)
	allowed := map[string]bool{
		"127.0.0.1:" + port: true,
		"localhost:" + port: true,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed[r.Host] {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireToken rejects any request (of any method -- a GET can leak
// data just as easily as a POST acts on it) that does not carry the
// server's own token in X-SpecPin-Token. A cross-site request cannot
// set a custom header, so this alone defeats CSRF for every API call,
// not just POST.
func requireToken(token string, next http.Handler) http.Handler {
	want := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("X-SpecPin-Token"))
		if len(got) != len(want) || subtle.ConstantTimeCompare(got, want) != 1 {
			http.Error(w, `{"error":"missing or invalid token"}`, http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// securityHeaders sets headers that cost nothing and rule out whole
// classes of mistake: no inline scripts or third-party resources can
// run (CSP), responses are never MIME-sniffed into something they are
// not, and nothing about this machine leaks via the Referer header to
// a link clicked from here.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// openBrowser opens url in the user's default browser.
func openBrowser(url string) error {
	var cmd string
	var args []string
	switch runtime.GOOS {
	case "darwin":
		cmd, args = "open", []string{url}
	case "windows":
		cmd, args = "rundll32", []string{"url.dll,FileProtocolHandler", url}
	default:
		cmd, args = "xdg-open", []string{url}
	}
	return exec.Command(cmd, args...).Start()
}
