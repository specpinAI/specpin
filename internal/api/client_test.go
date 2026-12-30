package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestErrorsSayWhatToDo(t *testing.T) {
	for status, body := range map[int]string{
		401: `{"success":false,"message":"please sign in","code":"not_signed_in"}`,
		403: `{"success":false,"message":"no","code":"not_allowed_for_cli"}`,
		502: `<html>bad gateway</html>`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer spn_x" || r.Header.Get("X-App-Version") != "1.2.3" {
				t.Errorf("headers %v", r.Header)
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		_, err := New(srv.URL, "spn_x", "1.2.3").Me(context.Background())
		srv.Close()
		var e *Error
		if !errors.As(err, &e) || e.Status != status {
			t.Fatalf("%d: got %v", status, err)
		}
		want := map[int]string{401: "Run specpin login", 403: "only be done in the dashboard", 502: "had a problem"}[status]
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%d: %q lacks %q", status, err.Error(), want)
		}
	}
}

func TestNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	_, err := New(srv.URL, "", "1").Me(context.Background())
	var ne *NetworkError
	if !errors.As(err, &ne) || !strings.Contains(err.Error(), "can't reach") {
		t.Fatalf("got %v", err)
	}
}

// Neither the token nor the device code may follow a redirect.
func TestRedirectIsAnError(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("%s %s reached another site", r.Method, r.URL.Path)
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c := New(srv.URL, "spn_x", "1")
	if _, err := c.Me(context.Background()); !HasStatus(err, http.StatusTemporaryRedirect) {
		t.Errorf("me: got %v", err)
	}
	if _, err := c.PollToken(context.Background(), "dev-secret"); !HasStatus(err, http.StatusTemporaryRedirect) {
		t.Errorf("poll: got %v", err)
	}
}
