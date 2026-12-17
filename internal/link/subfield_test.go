package link

import (
	"os"
	"path/filepath"
	"testing"

	"specpin.dev/specpin/internal/codeindex"
	"specpin.dev/specpin/internal/store"
)

// subFieldIndex builds an index with a New func building one struct
// literal with two fields in a single statement -- sub_stmts cannot
// separate them (they're the same statement); sub_field can, by key.
func subFieldIndex(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"type Engine struct {\n\tRedirectTrailingSlash bool\n\tForwardedByClientIP  bool\n}\n\n" +
			"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t\tForwardedByClientIP:  true,\n\t}\n}\n\n" +
			"const N = 5\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix, err := codeindex.Build(root, codeindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestValidateAcceptsSubField(t *testing.T) {
	ix := subFieldIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "Defaults trailing-slash redirect on.", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubField: "RedirectTrailingSlash"},
		}},
		{Req: "NG-1", Status: store.NotApplicable, How: "Out of scope."},
	}
	if ps := Validate(items, testReqs(), ix); len(ps) != 0 {
		t.Fatalf("want a clean pass, got %v", ps)
	}
}

// TestValidateDoesNotCheckSubField mirrors TestValidateDoesNotCheckSubStmts:
// a bad field name is Fill's job to degrade, never a Validate Problem.
func TestValidateDoesNotCheckSubField(t *testing.T) {
	ix := subFieldIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.N", Role: store.Implements, SubField: "NoSuchField"}, // sub_field on a non-func
		}},
	}
	ps := Validate(items, []store.Requirement{{ID: "O-1", Kind: "outcome", Text: "t", Quote: "t"}}, ix)
	if len(ps) != 0 {
		t.Fatalf("want no problems (a bad sub_field degrades in Fill instead): got %v", ps)
	}
}

func TestFillComputesSubFieldFingerprint(t *testing.T) {
	ix := subFieldIndex(t)
	wantFP, err := ix.FingerprintField("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}
	wantLines, err := ix.FieldLines("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubField: "RedirectTrailingSlash", SubFingerprint: "the-agent-made-this-up"},
		}},
	}
	filled, notes := Fill(items, nil, ix)
	if len(notes) != 0 {
		t.Fatalf("a valid field should not produce a degradation note: %v", notes)
	}
	got := filled[0].Symbols[0]
	if got.SubField != "RedirectTrailingSlash" {
		t.Fatalf("got SubField %q, want RedirectTrailingSlash", got.SubField)
	}
	if got.SubFingerprint != wantFP {
		t.Fatalf("got SubFingerprint %q, want the index's own %q (and never the agent-supplied value)", got.SubFingerprint, wantFP)
	}
	if got.SubLines == nil || *got.SubLines != wantLines {
		t.Fatalf("got SubLines %+v, want the resolved %+v", got.SubLines, wantLines)
	}
}

// TestFillResolvesAgentGivenSubFieldForAFieldAbsentFromTheLiteral is
// the real gin case (O-2, G52): the agent names a field a requirement
// describes as absent ("no middleware attached by default" implying
// New's own Handlers field), even though New's own literal never
// gives it a key at all. Resolves to a real sentinel fingerprint, not
// a degradation note, as long as the field is a genuine field of the
// literal's own struct type.
func TestFillResolvesAgentGivenSubFieldForAFieldAbsentFromTheLiteral(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"type Engine struct {\n\tRedirectTrailingSlash bool\n\tHandlers []func()\n}\n\n" +
			"func New() *Engine {\n\treturn &Engine{\n\t\tRedirectTrailingSlash: true,\n\t}\n}\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix, err := codeindex.Build(root, codeindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	wantFP, err := ix.FingerprintField("x.New", "Handlers")
	if err != nil {
		t.Fatal(err)
	}

	items := []store.LinkItem{
		{Req: "O-2", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubField: "Handlers", SubFingerprint: "the-agent-made-this-up"},
		}},
	}
	filled, notes := Fill(items, nil, ix)
	if len(notes) != 0 {
		t.Fatalf("an absent-but-declared field should not produce a degradation note: %v", notes)
	}
	got := filled[0].Symbols[0]
	if got.SubField != "Handlers" {
		t.Fatalf("got SubField %q, want Handlers", got.SubField)
	}
	if got.SubFingerprint != wantFP {
		t.Fatalf("got SubFingerprint %q, want the index's own sentinel %q", got.SubFingerprint, wantFP)
	}
}

// TestFillDegradesBadSubFieldWithoutLosingOtherSymbols mirrors
// TestFillDegradesBadSubStmtsWithoutLosingOtherSymbols: one bad field
// name on one symbol of one requirement must not cost every other
// correct link in the same reply.
func TestFillDegradesBadSubFieldWithoutLosingOtherSymbols(t *testing.T) {
	ix := subFieldIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.N", Role: store.Implements, SubField: "NoSuchField"}, // bad: N is a const, not a func
		}},
		{Req: "NG-1", Status: store.Implemented, How: "y", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubField: "RedirectTrailingSlash"}, // good
		}},
	}
	filled, notes := Fill(items, nil, ix)
	if len(notes) != 1 {
		t.Fatalf("want exactly one degradation note, got %v", notes)
	}
	bad := filled[0].Symbols[0]
	if bad.SubField != "" || bad.SubFingerprint != "" || bad.SubLines != nil {
		t.Fatalf("the bad ref should fall back to whole-symbol tracking, got %+v", bad)
	}
	if bad.ID != "x.N" || bad.Fingerprint == "" {
		t.Fatalf("the bad ref should still be filled as a plain whole-symbol link, got %+v", bad)
	}
	good := filled[1].Symbols[0]
	if good.SubField != "RedirectTrailingSlash" || good.SubFingerprint == "" {
		t.Fatalf("the other, valid requirement's field should be unaffected: got %+v", good)
	}
}

// TestFillSubFieldOverwritesSubStmtsWhenBothGiven: when an agent gives
// both on the same ref, SubField's own resolution governs
// SubFingerprint/SubLines -- the narrower anchor wins. SubStmts is
// still stored (informational), just not what drift later compares.
func TestFillSubFieldOverwritesSubStmtsWhenBothGiven(t *testing.T) {
	ix := subFieldIndex(t)
	fieldFP, err := ix.FingerprintField("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}
	stmtFP, err := ix.FingerprintRange("x.New", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if fieldFP == stmtFP {
		t.Fatal("test fixture's field and statement fingerprints must differ for this test to mean anything")
	}

	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubStmts: &[2]int{1, 1}, SubField: "RedirectTrailingSlash"},
		}},
	}
	filled, notes := Fill(items, nil, ix)
	if len(notes) != 0 {
		t.Fatalf("both should resolve cleanly: %v", notes)
	}
	got := filled[0].Symbols[0]
	if got.SubStmts == nil || *got.SubStmts != [2]int{1, 1} {
		t.Fatalf("SubStmts should still be stored, got %+v", got.SubStmts)
	}
	if got.SubField != "RedirectTrailingSlash" {
		t.Fatalf("got SubField %q, want RedirectTrailingSlash", got.SubField)
	}
	if got.SubFingerprint != fieldFP {
		t.Fatalf("got SubFingerprint %q, want the field's own %q to govern (not the statement's %q)", got.SubFingerprint, fieldFP, stmtFP)
	}
}

// TestFillAutoNarrowsSubStmtsToSubFieldWhenUnambiguous is the real
// gin finding: several requirements all anchored (via sub_stmts) to
// the very same struct-literal statement flagged on ANY field's own
// change, since sub_stmts cannot separate RedirectTrailingSlash from
// ForwardedByClientIP -- both set in the one statement an agent gave.
// When the requirement's own text unambiguously names one of them,
// Fill now narrows to sub_field itself, without the agent ever
// supplying it.
func TestFillAutoNarrowsSubStmtsToSubFieldWhenUnambiguous(t *testing.T) {
	ix := subFieldIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubStmts: &[2]int{1, 1}},
		}},
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Trailing-slash redirect defaults on.", Quote: "Trailing-slash redirect defaults on."},
	}
	filled, notes := Fill(items, reqs, ix)
	if len(notes) != 0 {
		t.Fatalf("auto-narrowing should not itself produce a note: %v", notes)
	}
	got := filled[0].Symbols[0]
	if got.SubField != "RedirectTrailingSlash" {
		t.Fatalf("want auto-narrowed to RedirectTrailingSlash, got SubField %q", got.SubField)
	}
	wantFP, err := ix.FingerprintField("x.New", "RedirectTrailingSlash")
	if err != nil {
		t.Fatal(err)
	}
	if got.SubFingerprint != wantFP {
		t.Fatalf("got SubFingerprint %q, want the field's own %q", got.SubFingerprint, wantFP)
	}
}

// TestFillDoesNotAutoNarrowWhenNoFieldClearlyMatches is the control:
// when the requirement's own text names neither field clearly, Fill
// must stay at the coarser sub_stmts anchor rather than guess -- a
// wrong narrow would silently stop tracking the real field, the one
// false-negative class this project treats as most severe.
func TestFillDoesNotAutoNarrowWhenNoFieldClearlyMatches(t *testing.T) {
	ix := subFieldIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubStmts: &[2]int{1, 1}},
		}},
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Engine defaults are set.", Quote: "Engine defaults are set."},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubField != "" {
		t.Fatalf("want no auto-narrow (neither field is clearly named), got SubField %q", got.SubField)
	}
	if got.SubStmts == nil || *got.SubStmts != [2]int{1, 1} {
		t.Fatalf("want the original sub_stmts anchor preserved, got %+v", got.SubStmts)
	}
}

// TestFillDoesNotAutoNarrowWhenBothFieldsMatch checks the other
// ambiguous case: a requirement whose text happens to name BOTH
// fields must also stay at sub_stmts -- bestMatchingName only ever
// acts on exactly one unambiguous match, never picks one of several.
func TestFillDoesNotAutoNarrowWhenBothFieldsMatch(t *testing.T) {
	ix := subFieldIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubStmts: &[2]int{1, 1}},
		}},
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "Trailing-slash redirect and client IP forwarded both default on.", Quote: "Trailing-slash redirect and client IP forwarded both default on."},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubField != "" {
		t.Fatalf("want no auto-narrow (both fields match), got SubField %q", got.SubField)
	}
}

// TestSplitCamelWordsSplitsAcronymRuns is the real gin case a field-
// testing round found: "secureJSONPrefix" must split into "secure",
// "json" and "prefix" -- not "secure" and "jsonprefix" (an ordinary
// lower-to-upper-only splitter's result), a word no ordinary
// requirement text ever contains.
func TestSplitCamelWordsSplitsAcronymRuns(t *testing.T) {
	got := splitCamelWords("secureJSONPrefix")
	want := []string{"secure", "json", "prefix"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

// nameMatchFixture builds an index with several distinct symbols so
// idf has real variance across them (nameMatchMinWordIDF, G48) --
// most individual words below are unique to one symbol's own name,
// giving them idf well above the floor a single-symbol index would
// otherwise force on every word.
func nameMatchFixture(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"func HandleMethodNotAllowed() {}\n\n" +
			"func UnescapePathValues() {}\n\n" +
			"func RedirectTrailingSlash() {}\n\n" +
			"func Unrelated() {}\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix, err := codeindex.Build(root, codeindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

// TestBestMatchingNameAllowsPartialMatchAboveThreshold is the real
// gin case: "HandleMethodNotAllowed" (4 words) with a requirement
// naming "method" and "not allowed" but never "handle" -- 3 of 4
// words is specific enough to count, under the two-thirds threshold
// that replaced the old "every word must match" rule.
func TestBestMatchingNameAllowsPartialMatchAboveThreshold(t *testing.T) {
	ix := nameMatchFixture(t)
	name, ok := bestMatchingName(ix, []string{"HandleMethodNotAllowed"}, "Disallowed methods respond with 405 method not allowed.")
	if !ok || name != "HandleMethodNotAllowed" {
		t.Fatalf("want a partial match on HandleMethodNotAllowed, got (%q, %v)", name, ok)
	}
}

// TestBestMatchingNameAllowsFR5StyleMatch is the real gin case:
// "UnescapePathValues" (3 words) with a requirement naming "unescape"
// and "path" but never "values" -- 2 of 3 words clears the two-thirds
// threshold.
func TestBestMatchingNameAllowsFR5StyleMatch(t *testing.T) {
	ix := nameMatchFixture(t)
	name, ok := bestMatchingName(ix, []string{"UnescapePathValues"}, "Path segments are unescaped by default.")
	if !ok || name != "UnescapePathValues" {
		t.Fatalf("want a partial match (unescape, path present; values absent): got (%q, %v)", name, ok)
	}
}

// TestBestMatchingNameRejectsPartialMatchBelowThreshold is the
// control: only 1 of 3 words (path) is present, below the two-thirds
// threshold -- the partial-match rule is not a free pass for any
// overlap at all.
func TestBestMatchingNameRejectsPartialMatchBelowThreshold(t *testing.T) {
	ix := nameMatchFixture(t)
	_, ok := bestMatchingName(ix, []string{"UnescapePathValues"}, "The server listens on a path.")
	if ok {
		t.Fatal("want no match: only 1 of 3 words (path) is present, below the two-thirds threshold")
	}
}

// TestBestMatchingNamePicksTheUniqueHighestScoreOverAPartialOne
// checks that a full (ratio 1.0) match wins over another candidate's
// own merely-partial match, rather than either tripping an ambiguous
// tie -- the two must be genuinely scored, not just both accepted or
// rejected as a group.
func TestBestMatchingNamePicksTheUniqueHighestScoreOverAPartialOne(t *testing.T) {
	ix := nameMatchFixture(t)
	name, ok := bestMatchingName(
		ix,
		[]string{"HandleMethodNotAllowed", "RedirectTrailingSlash"},
		"Disallowed methods respond with 405 method not allowed.",
	)
	if !ok || name != "HandleMethodNotAllowed" {
		t.Fatalf("want HandleMethodNotAllowed's own partial match to win (RedirectTrailingSlash scores zero), got (%q, %v)", name, ok)
	}
}

// TestBestMatchingNameRejectsGenericWordOnlyMatch is G48's own
// motivating case: a one-word candidate name whose only word is
// generic enough to appear in at least half the repository's own
// symbols (idf at its own floor) must not qualify just because it is
// the name's ENTIRE word set (ratio 1.0) -- the real gin bug, where
// "http" alone (from http.StatusNotFound) let three unrelated
// requirements all narrow to the same wrong statement.
func TestBestMatchingNameRejectsGenericWordOnlyMatch(t *testing.T) {
	root := t.TempDir()
	// "http" appears in every symbol's own signature-ish text here (by
	// construction, each function's doc repeats it), so it sits at
	// idf's own floor -- indistinguishable from "appears everywhere."
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"// http request one.\nfunc http1() {}\n\n" +
			"// http request two.\nfunc http2() {}\n\n" +
			"// http request three.\nfunc http3() {}\n\n" +
			"// http request four.\nfunc http4() {}\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix, err := codeindex.Build(root, codeindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, ok := bestMatchingName(ix, []string{"http"}, "Requests are served over http.")
	if ok {
		t.Fatal("want no match: \"http\" alone is generic (idf at its own floor), not a real key term")
	}
}

// subFieldAcronymIndex builds an index with a New func setting a
// field whose own name is an acronym run (SecureJSONPrefix), the real
// gin shape.
func subFieldAcronymIndex(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"type Engine struct {\n\tSecureJSONPrefix string\n\tRedirectTrailingSlash bool\n}\n\n" +
			"func New() *Engine {\n\treturn &Engine{\n\t\tSecureJSONPrefix: \"while(1);\",\n\t\tRedirectTrailingSlash: true,\n\t}\n}\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix, err := codeindex.Build(root, codeindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

// TestFillAutoNarrowsSubFieldWithAcronymName is the real gin case
// (FR-13) end to end through Fill: a requirement naming "the JSON
// prefix" must narrow to SecureJSONPrefix, which the old
// lower-to-upper-only splitter could never match at all.
func TestFillAutoNarrowsSubFieldWithAcronymName(t *testing.T) {
	ix := subFieldAcronymIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubStmts: &[2]int{1, 1}},
		}},
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: "The JSON prefix defaults to a secure value.", Quote: "The JSON prefix defaults to a secure value."},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubField != "SecureJSONPrefix" {
		t.Fatalf("want auto-narrowed to SecureJSONPrefix, got SubField %q", got.SubField)
	}
}

// TestFillAutoNarrowsSubFieldByQuotedValue is the real gin shape
// `bestMatchingFieldByValue` exists for: a requirement quoting the
// field's own default value ("while(1);") without ever naming the
// field (SecureJSONPrefix) or any of its own camelCase words at all
// -- bestMatchingName alone would never find it.
func TestFillAutoNarrowsSubFieldByQuotedValue(t *testing.T) {
	ix := subFieldAcronymIndex(t)
	items := []store.LinkItem{
		{Req: "O-1", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubStmts: &[2]int{1, 1}},
		}},
	}
	reqs := []store.Requirement{
		{ID: "O-1", Kind: "outcome", Text: `The response defaults to "while(1);".`, Quote: `The response defaults to "while(1);".`},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubField != "SecureJSONPrefix" {
		t.Fatalf("want auto-narrowed to SecureJSONPrefix by its own quoted value, got SubField %q", got.SubField)
	}
}

// rawPathFixtureG53 builds an index mimicking the real gin case
// behind the FR-5 regression (G53, HARDER7): UseRawPath and
// UnescapePathValues both score an identical 2/3 ratio against the
// same requirement under whole-word matching ("raw"/"path" vs.
// "unescape"/"path") -- a genuine ratio tie, resolved only by the
// SUM of each match's own idf. "raw" is padded common (two other
// symbols' own doc comments mention it, lowering its idf to the
// floor) while "unescape" stays rare, so UnescapePathValues' own
// idf-sum comes out higher, matching gin's own real numbers.
func rawPathFixtureG53(t *testing.T) *codeindex.Index {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod": "module x\n\ngo 1.22\n",
		"f.go": "package x\n\n" +
			"type Engine struct {\n" +
			"\tUseRawPath bool\n" +
			"\tUnescapePathValues bool\n" +
			"}\n\n" +
			"// rawInput handles a raw byte buffer.\n" +
			"func rawInput() {}\n\n" +
			"// rawOutput writes a raw byte buffer too.\n" +
			"func rawOutput() {}\n\n" +
			"func New() *Engine {\n" +
			"\treturn &Engine{\n" +
			"\t\tUseRawPath:         false,\n" +
			"\t\tUnescapePathValues: true,\n" +
			"\t}\n}\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix, err := codeindex.Build(root, codeindex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

// TestFillBreaksAPartialRatioTieByIDFSum is the real gin case (G53,
// FR-5, HARDER7): UseRawPath and UnescapePathValues both score 2/3
// under whole-word matching -- a genuine partial-ratio tie that only
// the SUM of each match's own idf resolves, in favor of
// UnescapePathValues ("unescape" is rarer than the padded-common
// "raw").
func TestFillBreaksAPartialRatioTieByIDFSum(t *testing.T) {
	ix := rawPathFixtureG53(t)
	items := []store.LinkItem{
		{Req: "FR-5", Status: store.Implemented, How: "x", Symbols: []store.SymbolRef{
			{ID: "x.New", Role: store.Implements, SubStmts: &[2]int{1, 1}},
		}},
	}
	reqs := []store.Requirement{
		{ID: "FR-5", Kind: "outcome", Text: "By default, a raw path is unescaped before matching routes.", Quote: "By default, a raw path is unescaped before matching routes."},
	}
	filled, _ := Fill(items, reqs, ix)
	got := filled[0].Symbols[0]
	if got.SubField != "UnescapePathValues" {
		t.Fatalf("want the partial-ratio tie broken toward UnescapePathValues (higher idf-sum), got SubField %q", got.SubField)
	}
}
