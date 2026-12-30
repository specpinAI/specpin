package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"specpin.dev/specpin/internal/auth"
)

// fakeServer plays the backend's device flow. replies are what successive
// polls of /auth/cli/token get: a code, or "ok" for the token.
type fakeServer struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	replies  []string
	polls    int
	revoked  []string
	meStatus int
	verify   string // overrides the verification link when set
	sawCode  string
	sawName  string // client_name of the last login
	devices  int    // logins started
	noEmail  bool   // /api/v1/me gives no email
}

func newFake(t *testing.T, replies ...string) *fakeServer {
	f := &fakeServer{t: t, replies: replies, meStatus: 200}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	t.Setenv(auth.EnvServer, f.srv.URL)
	t.Setenv(auth.EnvToken, "")
	return f
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("X-Platform") != "cli" {
		f.t.Errorf("%s %s: X-Platform %q", r.Method, r.URL.Path, r.Header.Get("X-Platform"))
	}
	switch r.Method + " " + r.URL.Path {
	case "POST /auth/cli/device":
		var body struct {
			ClientName string `json:"client_name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.sawName = body.ClientName
		f.devices++
		link := f.srv.URL + "/cli/activate"
		complete := link + "?code=ABCD-EFGH"
		if f.verify != "" {
			complete = f.verify
		}
		writeJSON(w, 200, map[string]any{"success": true, "data": map[string]any{
			"device_code": "dev-secret", "user_code": "ABCD-EFGH",
			"verification_uri": link, "verification_uri_complete": complete,
			"interval": 5, "expires_in": 600,
		}})
	case "POST /auth/cli/token":
		if r.URL.RawQuery != "" {
			f.t.Errorf("device code must not be in the query: %q", r.URL.RawQuery)
		}
		var body struct {
			DeviceCode string `json:"device_code"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.sawCode = body.DeviceCode
		reply := "expired_token"
		if f.polls < len(f.replies) {
			reply = f.replies[f.polls]
		}
		f.polls++
		if reply == "ok" {
			writeJSON(w, 200, map[string]any{"success": true, "data": map[string]any{
				"access_token": "spn_secret", "token_type": "Bearer", "token_id": "tok-1",
				"expires_at": "2027-01-28T00:00:00Z",
				"user":       map[string]any{"id": "u1", "email": "aashu@example.com", "name": "Aashu"},
			}})
			return
		}
		writeJSON(w, 400, map[string]any{"success": false, "message": reply, "code": reply})
	case "GET /api/v1/me":
		if r.Header.Get("Authorization") == "" || f.meStatus != 200 {
			writeJSON(w, 401, map[string]any{"success": false, "message": "please sign in", "code": "not_signed_in"})
			return
		}
		email := "aashu@example.com"
		if f.noEmail {
			email = ""
		}
		writeJSON(w, 200, map[string]any{"success": true, "data": map[string]any{
			"id": "u1", "email": email, "name": "Aashu", "avatar_url": nil, "provider": "google",
		}})
	case "DELETE /api/v1/cli/token":
		f.revoked = append(f.revoked, r.Header.Get("Authorization"))
		writeJSON(w, 200, map[string]any{"success": true, "message": "logged out"})
	default:
		f.t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		w.WriteHeader(404)
	}
}

// setup points the credentials at a temp folder, never opens a browser and
// records the waits instead of sleeping.
func setup(t *testing.T) (*auth.Store, *[]time.Duration, *[]string) {
	st := &auth.Store{Dir: filepath.Join(t.TempDir(), "specpin")}
	var waits []time.Duration
	var opened []string
	oldStore, oldOpen, oldHeadless, oldSleep, oldHost := credStore, openBrowser, headless, sleep, hostname
	credStore = func() (*auth.Store, error) { return st, nil }
	openBrowser = func(u string) error { opened = append(opened, u); return nil }
	headless = func() bool { return false }
	sleep = func(ctx context.Context, d time.Duration) error { waits = append(waits, d); return ctx.Err() }
	hostname = func() (string, error) { return "aashu-mbp", nil }
	t.Cleanup(func() {
		credStore, openBrowser, headless, sleep, hostname = oldStore, oldOpen, oldHeadless, oldSleep, oldHost
	})
	return st, &waits, &opened
}

func TestLoginPendingThenSuccess(t *testing.T) {
	f := newFake(t, "authorization_pending", "authorization_pending", "ok")
	st, waits, opened := setup(t)
	var out bytes.Buffer
	if err := run([]string{"login"}, &out, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if f.polls != 3 || f.sawCode != "dev-secret" || len(*waits) != 3 {
		t.Fatalf("polls %d, waits %v", f.polls, *waits)
	}
	if len(*opened) != 1 || !strings.HasSuffix((*opened)[0], "/cli/activate?code=ABCD-EFGH") {
		t.Fatalf("opened %v", *opened)
	}
	l, _ := st.Load(f.srv.URL)
	if l == nil || l.Token != "spn_secret" || l.TokenID != "tok-1" || l.UserEmail != "aashu@example.com" {
		t.Fatalf("saved %+v", l)
	}
	for _, want := range []string{"Code: ABCD-EFGH", "Logged in as aashu@example.com"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "spn_secret") || strings.Contains(out.String(), "dev-secret") {
		t.Error("a secret was printed")
	}
}

func TestLoginSlowDownAddsFiveSeconds(t *testing.T) {
	newFake(t, "slow_down", "slow_down", "ok")
	_, waits, _ := setup(t)
	var out bytes.Buffer
	if err := run([]string{"login"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{5 * time.Second, 10 * time.Second, 15 * time.Second}
	if len(*waits) != 3 || (*waits)[0] != want[0] || (*waits)[1] != want[1] || (*waits)[2] != want[2] {
		t.Fatalf("waits %v, want %v", *waits, want)
	}
}

func TestLoginDeniedAndExpiredSaveNothing(t *testing.T) {
	for reply, want := range map[string]string{"access_denied": "denied", "expired_token": "expired"} {
		t.Run(reply, func(t *testing.T) {
			f := newFake(t, "authorization_pending", reply)
			st, _, _ := setup(t)
			var out bytes.Buffer
			err := run([]string{"login"}, &out, &out)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("got %v", err)
			}
			if l, _ := st.Load(f.srv.URL); l != nil {
				t.Fatal("saved a login")
			}
		})
	}
}

func TestLoginNoBrowserOverSSH(t *testing.T) {
	newFake(t, "ok")
	_, _, opened := setup(t)
	headless = func() bool { return true }
	var out bytes.Buffer
	if err := run([]string{"login"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if len(*opened) != 0 || !strings.Contains(out.String(), "/cli/activate?code=ABCD-EFGH") {
		t.Fatalf("opened %v\n%s", *opened, out.String())
	}
}

func TestLoginRefusesLinkToAnotherSite(t *testing.T) {
	f := newFake(t, "ok")
	f.verify = "https://evil.example/cli/activate?code=ABCD-EFGH"
	_, _, opened := setup(t)
	var out bytes.Buffer
	if err := run([]string{"login"}, &out, &out); err == nil || len(*opened) != 0 {
		t.Fatalf("got %v, opened %v", err, *opened)
	}
}

func TestLoginWhenAlreadyLoggedInSaysSo(t *testing.T) {
	f := newFake(t, "ok")
	st, _, opened := setup(t)
	if err := st.Save(f.srv.URL, auth.Login{Token: "spn_old", UserEmail: "before@example.com"}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	const how = "\nTo switch accounts, run specpin logout first.\n"
	// The email is what the server says now, not what was saved.
	if out := mustRun(t, "login"); out != "You're already logged in as aashu@example.com."+how {
		t.Errorf("got\n%s", out)
	}
	f.noEmail = true
	if out := mustRun(t, "login"); out != "You're already logged in."+how {
		t.Errorf("without an email: got\n%s", out)
	}
	if f.devices != 0 || f.polls != 0 || len(f.revoked) != 0 || len(*opened) != 0 {
		t.Errorf("started %d logins, polled %d times, revoked %d, opened %v", f.devices, f.polls, len(f.revoked), *opened)
	}
	if after, err := os.ReadFile(st.Path()); err != nil || !bytes.Equal(before, after) {
		t.Errorf("the saved login changed (%v)", err)
	}
}

func TestLoginForceFlagIsGone(t *testing.T) {
	f := newFake(t, "ok")
	setup(t)
	var out bytes.Buffer
	err := run([]string{"login", "--force"}, &out, &out)
	var u usageError
	if !errors.As(err, &u) || !strings.Contains(err.Error(), "flag provided but not defined: -force") {
		t.Errorf("got %v", err)
	}
	if f.devices != 0 {
		t.Error("started a login")
	}
}

func TestLoginCtrlCSavesNothing(t *testing.T) {
	f := newFake(t, "authorization_pending")
	st, _, _ := setup(t)
	sleep = func(ctx context.Context, d time.Duration) error { return context.Canceled }
	var out bytes.Buffer
	if err := run([]string{"login"}, &out, &out); err != errLoginCancelled {
		t.Fatalf("got %v", err)
	}
	if l, _ := st.Load(f.srv.URL); l != nil {
		t.Fatal("saved a login")
	}
}

func TestWhoami(t *testing.T) {
	f := newFake(t)
	st, _, _ := setup(t)
	var out bytes.Buffer
	if err := run([]string{"whoami"}, &out, &out); err == nil || !strings.Contains(err.Error(), "specpin login") {
		t.Fatalf("not logged in: got %v", err)
	}
	_ = st.Save(f.srv.URL, auth.Login{Token: "spn_a", ExpiresAt: time.Date(2027, 1, 28, 12, 0, 0, 0, time.UTC)})
	out.Reset()
	if err := run([]string{"whoami"}, &out, &out); err != nil || !strings.Contains(out.String(), "aashu@example.com") {
		t.Fatalf("got %v\n%s", err, out.String())
	}
	f.meStatus = 401 // revoked on the Devices page
	if err := run([]string{"whoami"}, &out, &out); err == nil || !strings.Contains(err.Error(), "Run specpin login") {
		t.Fatalf("revoked: got %v", err)
	}
}

func TestWhoamiUsesEnvToken(t *testing.T) {
	newFake(t)
	setup(t)
	t.Setenv(auth.EnvToken, "spn_ci")
	var out bytes.Buffer
	if err := run([]string{"whoami"}, &out, &out); err != nil || !strings.Contains(out.String(), "Using SPECPIN_TOKEN") {
		t.Fatalf("got %v\n%s", err, out.String())
	}
}

func TestLogoutRevokesAndRemoves(t *testing.T) {
	f := newFake(t)
	st, _, _ := setup(t)
	_ = st.Save(f.srv.URL, auth.Login{Token: "spn_a"})
	var out bytes.Buffer
	if err := run([]string{"logout"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if len(f.revoked) != 1 || f.revoked[0] != "Bearer spn_a" {
		t.Fatalf("revoked %v", f.revoked)
	}
	if l, _ := st.Load(f.srv.URL); l != nil {
		t.Fatal("still saved")
	}
}

func TestLogoutOfflineStillRemoves(t *testing.T) {
	f := newFake(t)
	st, _, _ := setup(t)
	_ = st.Save(f.srv.URL, auth.Login{Token: "spn_a"})
	f.srv.Close() // offline
	var out bytes.Buffer
	if err := run([]string{"logout"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if l, _ := st.Load(f.srv.URL); l != nil || !strings.Contains(out.String(), "Couldn't reach") {
		t.Fatalf("got %+v\n%s", l, out.String())
	}
}

func TestLoginReplacesEndedLoginWithoutForce(t *testing.T) {
	f := newFake(t, "ok")
	st, _, _ := setup(t)
	_ = st.Save(f.srv.URL, auth.Login{Token: "spn_old", UserEmail: "aashu@example.com"})
	f.meStatus = 401 // expired or revoked on the server
	var out bytes.Buffer
	if err := run([]string{"login"}, &out, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if l, _ := st.Load(f.srv.URL); l == nil || l.Token != "spn_secret" {
		t.Fatalf("saved %+v", l)
	}
	if !strings.Contains(out.String(), "has ended") {
		t.Errorf("output lacks the reason:\n%s", out.String())
	}
}

func TestLoginNoBrowserFlag(t *testing.T) {
	newFake(t, "ok")
	_, _, opened := setup(t) // not headless: a laptop
	out := mustRun(t, "login", "--no-browser")
	if len(*opened) != 0 || !strings.Contains(out, "/cli/activate?code=ABCD-EFGH") || strings.Contains(out, "Opened your browser") {
		t.Fatalf("opened %v\n%s", *opened, out)
	}
}

func TestLoginSendsDeviceName(t *testing.T) {
	f := newFake(t, "ok", "ok")
	setup(t)
	mustRun(t, "login")
	if f.sawName != "aashu-mbp" {
		t.Errorf("by default: sent %q, want the hostname", f.sawName)
	}
	mustRun(t, "logout")
	mustRun(t, "login", "--name", "build server")
	if f.sawName != "build server" {
		t.Errorf("with --name: sent %q", f.sawName)
	}
}

func TestLoginWithSavedLoginOfflineStops(t *testing.T) {
	f := newFake(t, "ok")
	st, _, opened := setup(t)
	if err := st.Save(f.srv.URL, auth.Login{Token: "spn_old", UserEmail: "aashu@example.com"}); err != nil {
		t.Fatal(err)
	}
	f.srv.Close() // offline
	var out bytes.Buffer
	if err := run([]string{"login"}, &out, &out); err == nil || !strings.Contains(err.Error(), "can't reach") {
		t.Fatalf("got %v", err)
	}
	if l, err := st.Load(f.srv.URL); err != nil || l == nil || l.Token != "spn_old" {
		t.Errorf("the saved login is gone: %+v %v", l, err)
	}
	if len(*opened) != 0 || out.Len() != 0 {
		t.Errorf("opened %v, printed %q", *opened, out.String())
	}
}

func TestLogoutLeavesEnvToken(t *testing.T) {
	f := newFake(t)
	st, _, _ := setup(t)
	t.Setenv(auth.EnvToken, "spn_ci")

	// Nothing saved: there is nothing to end.
	out := mustRun(t, "logout")
	if len(f.revoked) != 0 || !strings.Contains(out, "SPECPIN_TOKEN is set") {
		t.Fatalf("revoked %d\n%s", len(f.revoked), out)
	}

	if err := st.Save(f.srv.URL, auth.Login{Token: "spn_a"}); err != nil {
		t.Fatal(err)
	}
	out = mustRun(t, "logout")
	if len(f.revoked) != 1 || f.revoked[0] != "Bearer spn_a" {
		t.Errorf("revoked %v, want only the saved login", f.revoked)
	}
	if !strings.Contains(out, "SPECPIN_TOKEN is set") || strings.Contains(out, "spn_") {
		t.Errorf("got\n%s", out)
	}
	if l, _ := st.Load(f.srv.URL); l != nil {
		t.Error("the saved login is still there")
	}
}

// What people read, in the order they would see it.
func TestLoginOutputGolden(t *testing.T) {
	f := newFake(t, "authorization_pending", "ok")
	st, _, _ := setup(t)
	var out bytes.Buffer
	for _, args := range [][]string{{"login"}, {"login"}, {"whoami"}, {"logout"}, {"logout"}, {"whoami"}} {
		out.WriteString("$ specpin " + strings.Join(args, " ") + "\n")
		if err := run(args, &out, &out); err != nil {
			out.WriteString("specpin: " + err.Error() + "\n")
		}
	}
	checkGolden(t, "login", out.String(), f.srv.URL, st.Dir)
}

// The flow of a developer who never logs in: no request, no look at the
// saved login, and everything works.
func TestLocalCommandsNeverCallServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a local command asked the server: %s %s", r.Method, r.URL.Path)
	}))
	defer srv.Close()
	t.Setenv(auth.EnvServer, srv.URL)
	t.Setenv(auth.EnvToken, "")
	setup(t)
	credStore = func() (*auth.Store, error) {
		t.Error("a local command looked for a login")
		return nil, errors.New("no login")
	}

	repo := setupApprovedDocForLink(t) // init, import, tag, approve
	from := func(name, reply string) string {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(reply), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	doc := from("doc.md", "# Doc\n\n- A code is 6 digits and can be verified.\n- It works once.\n")
	mustRun(t, "import", doc)
	mustRun(t, "tag", "doc", "--from", from("tag.json", `{"requirements":[
		{"id":"O-1","kind":"outcome","text":"A code is 6 digits and can be verified.","quote":"A code is 6 digits and can be verified."},
		{"id":"O-2","kind":"outcome","text":"A code works once.","quote":"It works once."}]}`))
	mustRun(t, "approve", "doc")
	mustRun(t, "link", "doc", "--from", from("link.json", `{"items":[
		{"req":"O-1","status":"implemented","how":"Checks that a code is 6 digits long.","symbols":[{"id":"x/otp.Verify","role":"implements"}]},
		{"req":"O-2","status":"not_implemented","how":"Nothing remembers used codes yet."}]}`))
	mustRun(t, "approve", "doc", "--links")
	if _, err := runVerify(t, "--fail-on", "changed"); err != nil {
		t.Fatal(err)
	}
	repo.Write("otp/expiry.go", "package otp\n\nfunc Verify(code string) bool {\n\treturn len(code) == 8\n}\n")
	repo.Commit("widen the code")
	if _, err := runVerify(t); !errors.Is(err, errNeedsAttention) {
		t.Fatalf("got %v", err)
	}
	mustRun(t, "ack", "doc", "O-1")
	for _, args := range [][]string{{"docs"}, {"history", "doc"}, {"diff", "doc"}, {"show", "doc"}, {"links", "doc"}, {"export", "doc"}, {"version"}, {"help"}} {
		mustRun(t, args...)
	}
}
