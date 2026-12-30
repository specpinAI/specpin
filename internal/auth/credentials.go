// Package auth keeps the CLI's login for each SpecPin server in one file in
// the user's config folder (never in the repo). It never touches the network.
package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	// EnvToken, when set, is used instead of the saved login (for CI).
	EnvToken = "SPECPIN_TOKEN"
	// EnvServer sets the server's base URL.
	EnvServer = "SPECPIN_SERVER"
	// DefaultServer is used when SPECPIN_SERVER is not set.
	DefaultServer = "https://dev.specpin.dev"

	fileName    = "credentials.json"
	fileVersion = 1
)

// Login is one saved login on one server.
type Login struct {
	Token     string    `json:"token"`
	TokenID   string    `json:"token_id"`
	UserEmail string    `json:"user_email"`
	UserName  string    `json:"user_name,omitempty"`
	ExpiresAt time.Time `json:"expires_at"` // at login; the server extends it while the token is used
	SavedAt   time.Time `json:"saved_at"`
}

type credentialsFile struct {
	Version int              `json:"version"`
	Servers map[string]Login `json:"servers"` // keyed by normalized server URL
}

// Store is the folder that holds credentials.json.
type Store struct {
	Dir string
}

// DefaultStore is <user config dir>/specpin:
// ~/Library/Application Support/specpin on macOS,
// $XDG_CONFIG_HOME/specpin or ~/.config/specpin on Linux,
// %AppData%\specpin on Windows.
func DefaultStore() (*Store, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("can't find your config folder to keep the login in: %v", err)
	}
	return &Store{Dir: filepath.Join(base, "specpin")}, nil
}

// Path is the credentials file's full path.
func (s *Store) Path() string { return filepath.Join(s.Dir, fileName) }

func (s *Store) read() (credentialsFile, error) {
	f := credentialsFile{Version: fileVersion, Servers: map[string]Login{}}
	data, err := os.ReadFile(s.Path())
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return f, fmt.Errorf("%s is damaged (%v). Delete it and run specpin login again", s.Path(), err)
	}
	if f.Servers == nil {
		f.Servers = map[string]Login{}
	}
	return f, nil
}

// write replaces the file through a temp file and a rename, so a crash never
// leaves half a file. os.CreateTemp makes the file with mode 0600.
func (s *Store) write(f credentialsFile) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".credentials-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	// On Windows, Chmod only sets the read-only flag; the file is private because
	// %AppData% is only readable by its user (and administrators).
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return renameRetry(tmp.Name(), s.Path())
}

// renameRetry replaces the file. On Windows a rename over a file that another
// program (often antivirus) has open for a moment fails with "Access is
// denied", so it tries a few times before giving up. Elsewhere the first try
// either works or fails for good.
func renameRetry(from, to string) error {
	var err error
	for i := 0; i < 5; i++ {
		if err = os.Rename(from, to); err == nil || runtime.GOOS != "windows" {
			break
		}
		time.Sleep(time.Duration(i+1) * 20 * time.Millisecond)
	}
	if err != nil {
		os.Remove(from)
	}
	return err
}

// Load returns the saved login for server, or nil when there is none.
func (s *Store) Load(server string) (*Login, error) {
	f, err := s.read()
	if err != nil {
		return nil, err
	}
	l, ok := f.Servers[server]
	if !ok {
		return nil, nil
	}
	return &l, nil
}

// Save stores the login for server and keeps the others.
func (s *Store) Save(server string, l Login) error {
	f, err := s.read()
	if err != nil {
		return err
	}
	f.Version = fileVersion
	f.Servers[server] = l
	return s.write(f)
}

// Remove deletes the login for server. It reports whether there was one.
func (s *Store) Remove(server string) (bool, error) {
	f, err := s.read()
	if err != nil {
		return false, err
	}
	if _, ok := f.Servers[server]; !ok {
		return false, nil
	}
	delete(f.Servers, server)
	return true, s.write(f)
}

// Source says where a token came from.
type Source int

const (
	FromNone Source = iota
	FromEnv
	FromFile
)

// Token returns the token to use for server. SPECPIN_TOKEN wins over the file.
func (s *Store) Token(server string) (string, Source, *Login, error) {
	if t := strings.TrimSpace(os.Getenv(EnvToken)); t != "" {
		return t, FromEnv, nil, nil
	}
	l, err := s.Load(server)
	if err != nil || l == nil {
		return "", FromNone, nil, err
	}
	return l.Token, FromFile, l, nil
}

// Server returns the server's base URL from SPECPIN_SERVER, or the default.
func Server() (string, error) {
	raw := strings.TrimSpace(os.Getenv(EnvServer))
	if raw == "" {
		raw = DefaultServer
	}
	srv, err := NormalizeServer(raw)
	if err != nil {
		return "", fmt.Errorf("%s=%q: %v", EnvServer, raw, err)
	}
	return srv, nil
}

// NormalizeServer accepts only a scheme and host (and port), and https
// unless the host is this computer, because the token must never travel
// unencrypted.
func NormalizeServer(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSuffix(strings.TrimSpace(raw), "/"))
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("must be a scheme and host only, like https://dev.specpin.dev")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Host)
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	if scheme != "https" && !(scheme == "http" && local) {
		return "", errors.New("must use https (http only for localhost)")
	}
	return scheme + "://" + host, nil
}
