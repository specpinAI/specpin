package prcheck

import (
	"fmt"
	"regexp"
	"strings"
)

// ignore is a list of patterns with the meaning they have in a .gitignore:
// the last one that matches a file, or a folder it is in, decides.
type ignore []ignorePattern

type ignorePattern struct {
	re      *regexp.Regexp
	negated bool
	dirOnly bool
}

func newIgnore(patterns []string) (ignore, error) {
	var out ignore
	for _, raw := range patterns {
		p := strings.TrimRight(raw, " \t\r")
		if p == "" || strings.HasPrefix(p, "#") {
			continue
		}
		var ip ignorePattern
		if strings.HasPrefix(p, "!") {
			ip.negated, p = true, p[1:]
		}
		if strings.HasSuffix(p, "/") {
			ip.dirOnly, p = true, strings.TrimRight(p, "/")
		}
		// Only a pattern without a slash in it matches at any depth.
		anywhere := !strings.Contains(p, "/")
		p = strings.TrimPrefix(p, "/")
		if p == "" {
			continue
		}
		var re strings.Builder
		re.WriteString("^")
		if anywhere {
			re.WriteString("(?:.*/)?")
		}
		for i := 0; i < len(p); i++ {
			rest := p[i:]
			switch {
			case strings.HasPrefix(rest, "**/") && (i == 0 || p[i-1] == '/'):
				re.WriteString("(?:.*/)?")
				i += 2
			case rest == "**" && i > 0 && p[i-1] == '/':
				re.WriteString(".+")
				i++
			case p[i] == '*':
				re.WriteString("[^/]*")
			case p[i] == '?':
				re.WriteString("[^/]")
			case p[i] == '\\' && i+1 < len(p):
				i++
				re.WriteString(regexp.QuoteMeta(p[i : i+1]))
			case p[i] == '[' && strings.IndexByte(rest[1:], ']') > 0:
				end := i + 1 + strings.IndexByte(rest[1:], ']')
				set := p[i+1 : end]
				if strings.HasPrefix(set, "!") {
					set = "^" + set[1:]
				}
				re.WriteString("[" + strings.ReplaceAll(set, `[`, `\[`) + "]")
				i = end
			default:
				re.WriteString(regexp.QuoteMeta(p[i : i+1]))
			}
		}
		re.WriteString("$")
		r, err := regexp.Compile(re.String())
		if err != nil {
			return nil, fmt.Errorf("the ignore list on the dashboard has a pattern that can't be used: %s", raw)
		}
		ip.re = r
		out = append(out, ip)
	}
	return out, nil
}

// match reports whether file (from the repo's root, forward slashes) is
// ignored. As in git, a file in an ignored folder can't be taken back in.
func (ig ignore) match(file string) bool {
	parts := strings.Split(file, "/")
	for i := 1; i <= len(parts); i++ {
		p, isDir := strings.Join(parts[:i], "/"), i < len(parts)
		ignored := false
		for _, ip := range ig {
			if (!ip.dirOnly || isDir) && ip.re.MatchString(p) {
				ignored = !ip.negated
			}
		}
		if ignored {
			return true
		}
	}
	return false
}
