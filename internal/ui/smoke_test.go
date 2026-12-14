package ui

import (
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// TestAllStaticAssetsServed walks every embedded static file (so a
// future addition, like a fonts/ directory, is covered automatically)
// and checks the real handler -- security headers, host check and all
// -- actually serves it.
func TestAllStaticAssetsServed(t *testing.T) {
	st, _, _ := seedLinkedDoc(t)
	h := newHandler(st, "tok", testAddr)

	err := fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		urlPath := "/" + strings.TrimPrefix(p, "static/")
		if urlPath == "/index.html" {
			return nil // http.FileServer 301s this to "/", checked separately below
		}
		w := doReq(t, h, http.MethodGet, urlPath, "", nil)
		if w.Code != http.StatusOK {
			t.Errorf("GET %s: got %d", urlPath, w.Code)
		}
		if w.Body.Len() == 0 {
			t.Errorf("GET %s: empty body", urlPath)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// index.html is also served bare at "/".
	w := doReq(t, h, http.MethodGet, "/", "", nil)
	if w.Code != http.StatusOK || w.Body.Len() == 0 {
		t.Fatalf("GET /: got %d, %d bytes", w.Code, w.Body.Len())
	}
}

// TestIndexHasNoExternalURLs checks that no static file references an
// external http(s) URL -- the plan's "nothing loaded from the
// internet" rule -- outside of a comment line.
func TestIndexHasNoExternalURLs(t *testing.T) {
	err := fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := staticFS.ReadFile(p)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			if !strings.Contains(line, "http://") && !strings.Contains(line, "https://") {
				continue
			}
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "<!--") {
				continue // a comment is allowed to mention a URL
			}
			// The one known exception: SVG's XML namespace is a fixed
			// string document.createElementNS compares against, never
			// fetched over the network -- not the kind of "loads
			// something from the internet" this rule is actually
			// about.
			if strings.Contains(line, "http://www.w3.org/2000/svg") {
				continue
			}
			t.Errorf("%s:%d: external URL in %q", p, i+1, line)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestNoInlineScripts checks index.html never relies on something
// U1's CSP (script-src falls back to default-src 'self', with no
// 'unsafe-inline') would silently break: an inline <script> body, an
// inline event handler attribute, or a javascript: URL.
func TestNoInlineScripts(t *testing.T) {
	b, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)

	scriptRe := regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`)
	for _, m := range scriptRe.FindAllStringSubmatch(html, -1) {
		attrs, body := m[1], m[2]
		if strings.TrimSpace(body) != "" && !strings.Contains(attrs, "src=") {
			t.Errorf("inline <script> content found (CSP's script-src blocks it): %q", body)
		}
	}

	if regexp.MustCompile(`(?i)\son[a-z]+\s*=`).MatchString(html) {
		t.Error("found an inline event handler attribute (onX=...), which CSP blocks")
	}
	if strings.Contains(strings.ToLower(html), "javascript:") {
		t.Error("found a javascript: URL, which CSP blocks")
	}
}
