package wire

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The JSON names are the contract. This test fails if one is renamed.
func TestJSONNames(t *testing.T) {
	r := RulesResponse{
		WireVersion: Version, Version: 17, Changed: true,
		Filter: Filter{Mode: FilterStrict, Modules: []string{"Wallet"}, Role: "backend", ContractRules: 1},
		Rules:  []Rule{{ID: "r1", Key: "FR-3", Version: 2, Kind: KindFunctional, Text: "t", Module: "Wallet", Roles: []string{"backend"}, TextHash: "sha256:x", ApprovedAt: time.Unix(0, 0).UTC()}},
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{`"wire_version"`, `"version"`, `"changed"`, `"filter"`, `"mode"`, `"modules"`, `"contract_rules"`, `"all_modules"`, `"untagged"`, `"rules"`, `"key"`, `"text_hash"`, `"approved_at"`, `"notices"`} {
		if !strings.Contains(string(b), name) {
			t.Errorf("missing %s in %s", name, b)
		}
	}
	for _, name := range []string{"release", "decision"} { // gone since v0.2.0
		if repo, _ := json.Marshal(RepoRef{ID: "x", DefaultBranch: "main"}); strings.Contains(string(b)+string(repo), name) {
			t.Errorf("%s is still in %s %s", name, b, repo)
		}
	}
	var back RulesResponse
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.Rules[0].Key != "FR-3" {
		t.Fatalf("round trip lost data: %+v", back)
	}
}
