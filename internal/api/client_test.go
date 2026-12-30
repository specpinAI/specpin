package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"specpin.dev/specpin/wire"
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

func TestStepTwoCalls(t *testing.T) {
	var gotWire, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotWire, gotPath = r.Header.Get("X-Specpin-Wire"), r.URL.EscapedPath()+"?"+r.URL.RawQuery
		switch {
		case strings.HasSuffix(r.URL.Path, "/rules"):
			_, _ = w.Write([]byte(`{"success":true,"data":{"version":15,"changed":false}}`))
		case strings.HasSuffix(r.URL.Path, "/missing"):
			_, _ = w.Write([]byte(`{"success":true,"data":{"answers":[{"rule_key":"FR-20","decision":"pending"}]}}`))
		default:
			w.WriteHeader(http.StatusUpgradeRequired)
			_, _ = w.Write([]byte(`{"success":false,"code":"upgrade_required","message":"update"}`))
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "spn_x", "0.3.0")
	ctx := context.Background()
	rr, err := c.Rules(ctx, "0a91", 15)
	if err != nil || rr.Changed || rr.Version != 15 || gotWire != "1" || gotPath != "/api/v1/repos/0a91/rules?since=15" {
		t.Fatalf("Rules: %+v %v wire=%q path=%q", rr, err, gotWire, gotPath)
	}
	mr, err := c.ReleaseMissing(ctx, "0a91", "release/1.2", wire.ReleaseMissingRequest{RuleKeys: []string{"FR-20"}})
	if err != nil || len(mr.Answers) != 1 || gotPath != "/api/v1/repos/0a91/releases/release%2F1.2/missing?" {
		t.Fatalf("ReleaseMissing: %+v %v %q", mr, err, gotPath)
	}
	_, err = c.RepoStatus(ctx, "0a91")
	if !HasCode(err, CodeUpgradeRequired) || ExitCode(err) != ExitNoCheck || !strings.Contains(err.Error(), "too old") {
		t.Fatalf("426: %v exit=%d", err, ExitCode(err))
	}
}

func TestExitCodes(t *testing.T) {
	cases := map[int]int{401: 4, 403: 4, 404: 4, 426: 4, 429: 1, 500: 1, 503: 1, 400: 1}
	for status, want := range cases {
		if got := ExitCode(&Error{Status: status}); got != want {
			t.Errorf("status %d: exit %d, want %d", status, got, want)
		}
	}
	if ExitCode(&NetworkError{}) != 1 {
		t.Error("offline must exit 1")
	}
}

func TestRulesSizeCap(t *testing.T) {
	big := strings.Repeat("x", 6<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"data":{"rules":[{"text":"` + big + `"}]}}`))
	}))
	defer srv.Close()
	if _, err := New(srv.URL, "t", "v").Rules(context.Background(), "r", 0); err == nil || !strings.Contains(err.Error(), "larger than 5 MB") {
		t.Fatalf("want size error, got %v", err)
	}
}

// A Wi-Fi login page answers 200 with HTML. pull must not read that as
// "nothing changed".
func TestALoginPageIsNotAnAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>Welcome to the airport</html>"))
	}))
	defer srv.Close()
	if _, err := New(srv.URL, "t", "v").Rules(context.Background(), "r", 15); err == nil || !strings.Contains(err.Error(), "couldn't read") {
		t.Fatalf("got %v", err)
	}
}
