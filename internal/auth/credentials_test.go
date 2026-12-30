package auth

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestSaveLoadRemoveKeyedByServer(t *testing.T) {
	st := &Store{Dir: filepath.Join(t.TempDir(), "specpin")}
	dev, local := "https://dev.specpin.dev", "http://localhost:8080"
	if l, err := st.Load(dev); l != nil || err != nil {
		t.Fatalf("empty store: got %v, %v", l, err)
	}
	exp := time.Date(2027, 1, 28, 0, 0, 0, 0, time.UTC)
	if err := st.Save(dev, Login{Token: "spn_a", TokenID: "t1", UserEmail: "a@x.dev", ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(local, Login{Token: "spn_b", UserEmail: "b@x.dev"}); err != nil {
		t.Fatal(err)
	}
	l, err := st.Load(dev)
	if err != nil || l == nil || l.Token != "spn_a" || !l.ExpiresAt.Equal(exp) {
		t.Fatalf("got %+v, %v", l, err)
	}
	if ok, err := st.Remove(dev); !ok || err != nil {
		t.Fatalf("remove: %v %v", ok, err)
	}
	if l, _ := st.Load(dev); l != nil {
		t.Fatal("dev login still there")
	}
	if l, _ := st.Load(local); l == nil || l.Token != "spn_b" {
		t.Fatal("removing dev removed local too")
	}
}

func TestFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix modes; %AppData% is already per user")
	}
	st := &Store{Dir: filepath.Join(t.TempDir(), "specpin")}
	if err := st.Save("https://dev.specpin.dev", Login{Token: "spn_a"}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(st.Path())
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v, %v; want 0600", fi.Mode().Perm(), err)
	}
	di, _ := os.Stat(st.Dir)
	if di.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v; want 0700", di.Mode().Perm())
	}
	left, _ := filepath.Glob(filepath.Join(st.Dir, ".credentials-*"))
	if len(left) != 0 {
		t.Fatalf("temp files left behind: %v", left)
	}
}

func TestEnvTokenWins(t *testing.T) {
	st := &Store{Dir: t.TempDir()}
	_ = st.Save("https://dev.specpin.dev", Login{Token: "spn_file"})
	t.Setenv(EnvToken, "spn_env")
	tok, src, _, err := st.Token("https://dev.specpin.dev")
	if err != nil || tok != "spn_env" || src != FromEnv {
		t.Fatalf("got %q %v %v", tok, src, err)
	}
	t.Setenv(EnvToken, "")
	tok, src, _, _ = st.Token("https://dev.specpin.dev")
	if tok != "spn_file" || src != FromFile {
		t.Fatalf("got %q %v", tok, src)
	}
}

func TestDamagedFileSaysWhatToDo(t *testing.T) {
	st := &Store{Dir: t.TempDir()}
	_ = os.WriteFile(st.Path(), []byte("{nope"), 0o600)
	if _, err := st.Load("https://dev.specpin.dev"); err == nil {
		t.Fatal("want an error for a damaged file")
	}
}

func TestNormalizeServer(t *testing.T) {
	for in, want := range map[string]string{
		"https://dev.specpin.dev":     "https://dev.specpin.dev",
		"https://Dev.Specpin.dev/":    "https://dev.specpin.dev",
		"http://localhost:8080":       "http://localhost:8080",
		"http://127.0.0.1:8080":       "http://127.0.0.1:8080",
		"http://dev.specpin.dev":      "", // token would travel unencrypted
		"https://dev.specpin.dev/x":   "",
		"https://u:p@dev.specpin.dev": "",
		"dev.specpin.dev":             "",
		"ftp://dev.specpin.dev":       "",
	} {
		got, err := NormalizeServer(in)
		if (err != nil) != (want == "") || got != want {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
}
