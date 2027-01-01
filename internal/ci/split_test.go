package ci

import (
	"fmt"
	"testing"

	"specpin.dev/specpin/wire"
)

// One request is four questions of the server at most, or it can't answer in
// time.
func TestSplitKeepsRequestsSmall(t *testing.T) {
	module := func(name string, n int) wire.ModuleFunctions {
		return wire.ModuleFunctions{Module: name, Functions: make([]wire.Function, n)}
	}
	for _, tc := range []struct {
		modules []wire.ModuleFunctions
		want    string
	}{
		{nil, "[]"},
		{[]wire.ModuleFunctions{module("a", 0), module("b", 3)}, "[[b:3]]"},
		{[]wire.ModuleFunctions{module("a", 450)}, "[[a:100 a:100 a:100 a:100] [a:50]]"},
		{[]wire.ModuleFunctions{module("a", 150), module("b", 1), module("c", 1), module("d", 1)}, "[[a:100 a:50 b:1 c:1] [d:1]]"},
	} {
		got := [][]string{}
		for _, r := range split(tc.modules) {
			var parts []string
			for _, m := range r.Modules {
				parts = append(parts, fmt.Sprintf("%s:%d", m.Module, len(m.Functions)))
			}
			got = append(got, parts)
		}
		if fmt.Sprint(got) != tc.want {
			t.Errorf("got %v, want %s", got, tc.want)
		}
	}
}
