package wire

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPriorityByKind(t *testing.T) {
	want := map[string]int{KindDrift: 1, KindNotCovered: 2, KindBrokenLink: 3, KindNeedsRecheck: 3, KindOrphaned: 3, KindOnlyOnTarget: 3, KindNotPulled: 3, KindNotBuilt: 3, "something new": 3}
	for kind, p := range want {
		if got := Priority(kind); got != p {
			t.Errorf("%s: %d, want %d", kind, got, p)
		}
	}
	if len(FindingKinds) != len(want)-1 {
		t.Errorf("FindingKinds has %d kinds", len(FindingKinds))
	}
}

// filled sets every field, so that a missing or doubled JSON name shows.
func filled(t *testing.T, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Int, reflect.Int64:
		v.SetInt(7)
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		filled(t, v.Elem())
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		filled(t, v.Index(0))
	case reflect.Struct:
		if v.Type() == reflect.TypeOf(time.Time{}) {
			v.Set(reflect.ValueOf(time.Unix(1, 0).UTC()))
			return
		}
		for i := 0; i < v.NumField(); i++ {
			filled(t, v.Field(i))
		}
	default:
		t.Fatalf("no value for a %s", v.Kind())
	}
}

func roundTrip(t *testing.T, v any, names ...string) {
	t.Helper()
	p := reflect.New(reflect.TypeOf(v))
	filled(t, p.Elem())
	b, err := json.Marshal(p.Interface())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if !strings.Contains(string(b), `"`+n+`":`) {
			t.Errorf("%T lacks %s: %s", v, n, b)
		}
	}
	back := reflect.New(reflect.TypeOf(v))
	if err := json.Unmarshal(b, back.Interface()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Elem().Interface(), p.Elem().Interface()) {
		t.Errorf("%T came back as %+v from %s", v, back.Elem(), b)
	}
}

func TestFindingJSONRoundTrip(t *testing.T) {
	roundTrip(t, Finding{}, "rule_key", "rule_version", "module", "symbol", "file", "kind", "side", "body_hash", "text", "proposed_rule", "moved_to", "suggested", "lost_code")
	roundTrip(t, Note{}, "rule_key", "symbol", "new_symbol", "new_file", "text")
	roundTrip(t, Approval{}, "rule_key", "rule_version", "symbol", "body_hash")
}

func TestCheckRunJSONRoundTrip(t *testing.T) {
	roundTrip(t, CheckRun{}, "pr_number", "head_sha", "target_branch", "target_sha", "run_id", "outcome", "reason", "findings", "notes", "suggested_links", "full_scan")
	roundTrip(t, CheckAnswer{}, "run_id", "conclusion", "ignored")
	roundTrip(t, SuggestedLinks{}, "head_sha", "links")
}

func TestJudgeRequestRoundTrip(t *testing.T) {
	roundTrip(t, JudgeRequest{}, "rule_key", "rule_text", "symbol", "old_code", "new_code", "how", "commits", "identifiers", "callees", "asked", "round", "prompt_version", "want_draft")
	roundTrip(t, JudgeAnswer{}, "verdict", "need", "why", "proposed_rule")
	roundTrip(t, ShortlistRequest{}, "modules", "functions", "signature", "doc")
	roundTrip(t, ConfirmRequest{}, "pairs", "functions", "code")
	roundTrip(t, ConfirmAnswer{}, "links")
	roundTrip(t, OIDCTradeAnswer{}, "token", "repo_id", "expires_at")
}

// A server from before step three sends neither, and old binaries ignore both.
func TestRulesAnswerWithoutApprovalsParses(t *testing.T) {
	var r RulesResponse
	if err := json.Unmarshal([]byte(`{"wire_version":1,"version":3,"changed":true,"rules":[{"key":"FR-1"}]}`), &r); err != nil || len(r.Rules) != 1 || r.Approvals != nil || r.Ignore != nil {
		t.Fatalf("%+v %v", r, err)
	}
	roundTrip(t, RulesResponse{}, "approvals", "ignore")
}
