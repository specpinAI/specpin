package link

import (
	"regexp"
	"sort"
	"strings"
)

// Secret is one place in a prompt that looks like it contains a real
// secret. It carries only a line number and a description, never the
// matched text itself, so nothing that handles a Secret can leak one.
type Secret struct {
	Kind string
	Line int
}

var namedSecretPatterns = []struct {
	kind    string
	pattern *regexp.Regexp
}{
	{"an AWS access key", regexp.MustCompile(`AKIA[0-9A-Z]{16}`)},
	{"a private key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{"a GitHub token", regexp.MustCompile(`ghp_[A-Za-z0-9]{36}`)},
	{"a Slack token", regexp.MustCompile(`xox[baprs]-`)},
}

// genericSecretRe catches "password: '...'"-style assignments with a
// long enough quoted value. The value is captured so ScanSecrets can
// exempt an obvious placeholder like "<your password>" from being
// flagged.
var genericSecretRe = regexp.MustCompile(`(?i)(?:api[_-]?key|secret|password)\s*[:=]\s*['"]([^'"]{8,})['"]`)

// ScanSecrets looks for text that resembles a real secret: an AWS,
// GitHub or Slack token, a private key header, or a long quoted value
// next to a word like "password" or "secret" that isn't an obvious
// placeholder. Code from the repo goes into the link prompt, so this
// runs on every prompt before it is sent or printed.
func ScanSecrets(text string) []Secret {
	var found []Secret
	lineOf := func(offset int) int { return 1 + strings.Count(text[:offset], "\n") }

	for _, p := range namedSecretPatterns {
		for _, loc := range p.pattern.FindAllStringIndex(text, -1) {
			found = append(found, Secret{Kind: p.kind, Line: lineOf(loc[0])})
		}
	}
	for _, m := range genericSecretRe.FindAllStringSubmatchIndex(text, -1) {
		value := text[m[2]:m[3]]
		if looksLikePlaceholder(value) {
			continue
		}
		found = append(found, Secret{Kind: "what looks like an API key, secret or password", Line: lineOf(m[0])})
	}

	sort.Slice(found, func(i, j int) bool { return found[i].Line < found[j].Line })
	return found
}

// looksLikePlaceholder reports whether value is written the way people
// write a value to fill in later, not a real secret -- "<your
// password>", for one.
func looksLikePlaceholder(value string) bool {
	v := strings.TrimSpace(value)
	return strings.HasPrefix(v, "<") && strings.HasSuffix(v, ">")
}
