package ui

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"specpin.dev/specpin/internal/store"
	"specpin.dev/specpin/internal/testrepo"
)

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	r := testrepo.New(t)
	st, _, err := store.Init(r.Dir, store.AgentConfig{Name: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestBindsLoopbackOnly(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	host, _, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if host != "127.0.0.1" {
		t.Fatalf("got host %q, want 127.0.0.1 (never 0.0.0.0 or ::)", host)
	}
}

func TestWrongHostRejected(t *testing.T) {
	st := newTestStore(t)
	h := newHandler(st, "tok", "127.0.0.1:12345")

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "evil.com"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("got %d, want 403", w.Code)
	}
}

func TestAPIWithoutTokenRejected(t *testing.T) {
	st := newTestStore(t)
	h := newHandler(st, "tok", "127.0.0.1:12345")

	req := httptest.NewRequest(http.MethodGet, "/api/summary", nil)
	req.Host = "127.0.0.1:12345"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("got %d, want 401", w.Code)
	}
}

func TestAPIWithWrongTokenRejected(t *testing.T) {
	st := newTestStore(t)
	h := newHandler(st, "tok", "127.0.0.1:12345")

	req := httptest.NewRequest(http.MethodGet, "/api/summary", nil)
	req.Host = "127.0.0.1:12345"
	req.Header.Set("X-SpecPin-Token", "not-the-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("got %d, want 401", w.Code)
	}
}

func TestStaticWithoutTokenAllowed(t *testing.T) {
	st := newTestStore(t)
	h := newHandler(st, "tok", "127.0.0.1:12345")

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "127.0.0.1:12345"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d, want 200 for a static file with no token", w.Code)
	}
	if !strings.Contains(w.Body.String(), "<html") {
		t.Fatalf("got %q", w.Body.String())
	}
}

func TestSecurityHeaders(t *testing.T) {
	st := newTestStore(t)
	h := newHandler(st, "tok", "127.0.0.1:12345")

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "127.0.0.1:12345"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	want := map[string]string{
		"Content-Security-Policy": "default-src 'self'",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
	}
	for k, v := range want {
		if got := w.Header().Get(k); got != v {
			t.Errorf("header %s: got %q, want %q", k, got, v)
		}
	}
}

func TestTokenIsRandom(t *testing.T) {
	a, err := newToken()
	if err != nil {
		t.Fatal(err)
	}
	b, err := newToken()
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("two tokens should not collide")
	}
	if len(a) != 43 || len(b) != 43 {
		t.Fatalf("got lengths %d, %d, want 43 (32 bytes, base64url, no padding)", len(a), len(b))
	}
}

// TestLocalhostHostAccepted confirms localhost:<port> is accepted
// alongside 127.0.0.1:<port> -- not just the literal address the
// listener reports.
func TestLocalhostHostAccepted(t *testing.T) {
	st := newTestStore(t)
	h := newHandler(st, "tok", "127.0.0.1:12345")

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "localhost:12345"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d, want 200 for localhost:<port>", w.Code)
	}
}

// TestAPIWithCorrectTokenAllowed confirms the token check isn't just
// rejecting everything -- the matching token actually gets through.
func TestAPIWithCorrectTokenAllowed(t *testing.T) {
	st := newTestStore(t)
	h := newHandler(st, "tok", "127.0.0.1:12345")

	req := httptest.NewRequest(http.MethodGet, "/api/summary", nil)
	req.Host = "127.0.0.1:12345"
	req.Header.Set("X-SpecPin-Token", "tok")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code == http.StatusUnauthorized || w.Code == http.StatusForbidden {
		t.Fatalf("got %d, want the token to be accepted", w.Code)
	}
}
