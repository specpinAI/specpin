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
		Filter:   Filter{Mode: FilterStrict, Modules: []string{"Wallet"}, Role: "backend", ContractRules: 1},
		Rules:    []Rule{{ID: "r1", Key: "FR-3", Version: 2, Kind: KindFunctional, Text: "t", Module: "Wallet", Roles: []string{"backend"}, TextHash: "sha256:x", ApprovedAt: time.Unix(0, 0).UTC()}},
		Releases: []ReleaseAnswers{{Release: "release/1.2", Answers: []RuleDecision{{RuleKey: "FR-3", Decision: DecisionSkip}}}},
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{`"wire_version"`, `"version"`, `"changed"`, `"filter"`, `"mode"`, `"modules"`, `"contract_rules"`, `"all_modules"`, `"untagged"`, `"rules"`, `"key"`, `"text_hash"`, `"approved_at"`, `"releases"`, `"rule_key"`, `"decision"`, `"notices"`} {
		if !strings.Contains(string(b), name) {
			t.Errorf("missing %s in %s", name, b)
		}
	}
	var back RulesResponse
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.Rules[0].Key != "FR-3" || back.Releases[0].Answers[0].Decision != DecisionSkip {
		t.Fatalf("round trip lost data: %+v", back)
	}
}
