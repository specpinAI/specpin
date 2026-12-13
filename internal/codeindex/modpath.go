package codeindex

import (
	"bufio"
	"io"
	"strings"
)

// parseModulePath reads the module line out of go.mod content. It is a
// handwritten reader, not x/mod: the module line is the only thing this
// package needs, and x/mod is a dependency the project's rules forbid
// adding without asking first.
func parseModulePath(r io.Reader) (string, error) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if c := strings.Index(line, "//"); c >= 0 {
			line = strings.TrimSpace(line[:c])
		}
		rest, ok := strings.CutPrefix(line, "module")
		if !ok {
			continue
		}
		rest = strings.TrimSpace(rest)
		if rest == "" {
			continue
		}
		// A quoted path ("a b") is legal in go.mod; an unquoted one is the
		// common case. Either way, take the first whitespace-delimited
		// token once any surrounding quotes are trimmed.
		rest = strings.Trim(rest, `"`)
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		return fields[0], nil
	}
	return "", sc.Err()
}
