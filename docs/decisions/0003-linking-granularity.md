# 0003: Linking granularity (values, and narrower fingerprints)

Date: 14 December 2026, updated 15 December 2026 (twice). Status: accepted -- design below; implemented as the plan's M6 (G1-G6).

## Context

Real-world field testing: the user ran a fresh, blind agent against a scratch
clone of this repo, answering `specpin`'s own tag/link prompts, on a small
auth-engine fixture with three deliberately seeded drifts. Tagging and linking
worked correctly (22 stable requirement IDs; the linker correctly called out a
password-length check as `partial` and a token-lifetime check as `partial`,
and two lockout requirements as `not_implemented`, each with a clear plain-
English reason). Three gaps showed up once `specpin verify` ran against
changed code:

1. **Known drift silently passed after approval.** A `partial`/`not_implemented`
   link was checked exactly like `implemented`, so it read as a plain match
   whenever the linked symbol's own code happened not to change again.
   **Fixed** (see the `bugfix` entry in the plan's progress log, same date):
   `ReqPartial` and `ReqNotImplemented` are now their own states, both
   counting toward `NeedsAttention`, with the link's own `how` surfaced
   directly in `specpin verify`'s output and the UI.

2. **A value changed; nothing caught it.** The user changed a token
   lifetime from one hour to 30 days (editing a `time.Hour` literal inside
   `main()`) and committed. `specpin verify` did not notice, because the link
   pointed at `Login` and the `Auth` struct -- the nearest things `codeindex`
   could index -- not at the specific value that actually carries the
   requirement. `codeindex` only indexes whole declared symbols (funcs,
   types, consts, vars at package scope); there is no way today to link to a
   specific literal, assignment, or argument inside a function body.

3. **One edit flagged four unrelated requirements.** Changing the length
   check inside `Register` marked every requirement linked to `Register`
   (an outcome and two non-functional requirements that happen to share that
   function) as `changed`, even though only one of them actually related to
   the edited line. `codeindex`'s fingerprint hashes a symbol's *entire*
   declaration body, so any edit anywhere inside it drifts every requirement
   linked to it, regardless of which lines they actually care about. This is
   exactly the kind of noise that gets a pre-push hook turned off.

Two gaps correctly identified and out of scope for this bug fix, reported
missed as expected by the user (not something `verify`'s code-vs-doc
comparison is meant to catch at all): a 409 status code on registration, and
a login-timing side channel. Both require reasoning the agent didn't do at
tagging time (the requirement text itself needs to ask about them), not a
drift-detection gap.

## The shared mechanism

Findings 2 and 3 look like two different problems but have the same root
cause and plausibly the same fix: a link's `symbols` can only name a whole
declared symbol, never a narrower span inside one.

**Proposal to evaluate:** let a `store.SymbolRef` optionally carry a line
sub-range *within* its symbol (e.g. "`demo/auth.main`, lines 20-22"), and have
`codeindex` compute a fingerprint over just that sub-range's tokens (not the
whole declaration). Then:

- Finding 3 goes away directly: two requirements linked to different
  sub-ranges of the same function only drift when *their own* lines change,
  not any line in the function.
- Finding 2 is mostly solved too, since `main()` (or any function) is already
  an indexable symbol -- a sub-range link lets someone point at "the three
  lines in `main()` that configure the token lifetime" without needing a
  wholly new kind of locatable thing. It does not cover a value that is not
  inside any named declaration at all (a package-level `var` already works
  today as a whole symbol; a literal buried in an anonymous struct literal
  or inline in a call argument might still need care).

## Concrete design (as first implemented; superseded by "Round 2" below)

**Scope for v1: funcs and methods only.** A `const`/`var`/`type` declaration
is already small; the narrowing problem is specifically "a big function body
with several unrelated requirements hiding inside it." `FingerprintRange`
(below) refuses any other `Kind`.

**Scope for v1: top-level statements of the function body only.** A
sub-range selects whole statements from `fn.Body.List` -- not inside a nested
`if`/`for`/`switch` block. Pointing at something nested is a known v1
limitation (a relink against the enclosing statement is the workaround),
not solved here.

**`store.SymbolRef` gains two optional fields, purely additive:**

```go
type SymbolRef struct {
    ID          string
    Role        SymbolRole
    File        string
    Lines       [2]int
    Fingerprint string
    // SubLines, when non-nil, narrows this ref to specific statements
    // within the symbol: a 1-indexed, inclusive line range *relative to
    // the symbol's own StartLine* (line 1 is the symbol's own first
    // line), not an absolute file line number. Relative, not absolute,
    // so the range survives the symbol itself moving to a different
    // place in the file or to a different file entirely -- exactly the
    // same reason whole-symbol fingerprints hash content, not position.
    // nil means "the whole symbol," unchanged from before this existed.
    SubLines       *[2]int `json:"sub_lines,omitempty"`
    SubFingerprint string  `json:"sub_fingerprint,omitempty"`
}
```

(`SubLines` is a pointer, not a plain `[2]int`: `encoding/json`'s
`omitempty` never omits a fixed-size array -- it always reports length 2 --
so a plain `[2]int` would have serialized `"sub_lines":[0,0]` onto every
existing symbol ref, breaking the "purely additive" promise below. Found by
a golden-file test failing the moment this field was added, not by
reasoning it out in advance.)

A relative range is *not* immune to every kind of shift: inserting or
removing a statement earlier in the *same* function still shifts everything
below it, the same way inserting a line earlier in a file shifts absolute
line numbers today. `FingerprintRange` cannot detect "this range used to mean
something else now" on its own -- its only promise is that it never silently
misses a real change to the lines it's actually given: if the statements at
the (re-anchored) range no longer match what was fingerprinted, it reports
changed. That can occasionally flag a wider blast radius than the one true
edit (an unrelated insert earlier in the function nudges an unrelated
sub-range's line numbers, making it look different even though the
statements didn't change) -- an occasional false positive, never a false
negative. A relink clears it.

**`codeindex` gains one function:**

```go
// FingerprintRange returns a fingerprint for the whole statements of
// symbolID's body falling within relStart..relEnd (1-indexed, inclusive,
// relative to the symbol's own current StartLine -- so moving the
// symbol elsewhere in the file does not itself invalidate the range).
// Uses the same position/comment-stripped hashing as a whole symbol's
// fingerprint, so a reformat or a comment edit inside the range does
// not change the result, matching fingerprint()'s existing guarantee.
//
// Errors if symbolID is not a func or method, if the range falls
// outside the symbol's own body, if it selects zero statements, or if
// it cuts through a statement without fully containing it (a range
// must bracket whole top-level statements of the body, never slice
// through the middle of one) -- each a clear, specific message, never a
// guess at what was meant.
func (ix *Index) FingerprintRange(symbolID string, relStart, relEnd int) (string, error)
```

Implemented by re-parsing the symbol's own file (`Index` keeps `root` since
`Build`/`BuildAt` already have it), locating the `*ast.FuncDecl`, converting
relStart/relEnd to that file's current absolute lines via the symbol's
*current* `StartLine`, selecting the contained statements from `Body.List`,
and reusing the same `stripNode` + `printer.Fprint` + sha256 pipeline
`fingerprint()` already uses on a synthetic `*ast.BlockStmt` built from just
those statements.

**`internal/link.Validate`** accepts `sub_lines` on a symbol ref it is
otherwise about to accept, and rejects one on a symbol whose `Kind` is not
func/method, or whose range `FingerprintRange` itself rejects (reusing its
error text) -- no separate validation logic duplicating the same rules.

**`internal/link.Fill`** computes `SubFingerprint` via `FingerprintRange`
whenever the (now-validated) reply supplies `sub_lines`, the same way it
already computes the whole-symbol `Fingerprint` from `ix.Lookup` -- never
trusting an agent-supplied fingerprint for either.

**`internal/drift.checkSymbol`** compares `SubFingerprint` instead of
`Fingerprint` when `ref.SubLines != [2]int{}`, re-fingerprinting at the
symbol's *current* `StartLine` (so a symbol that merely moved, but whose
sub-range content is unchanged, still reads `ok`). A sub-ranged ref whose
range `FingerprintRange` now rejects (fewer statements than before, say)
reports `changed` rather than erroring verify -- consistent with "a
false positive, never a false negative" above.

**Linking prompt and agent-facing schema:** `sub_lines` is optional and
mentioned as such in the link prompt template -- an agent that never uses it
gets exactly today's behavior, unchanged. `docs/formats.md` documents the
relative-line convention explicitly, since it is the one easy-to-misread
detail (not absolute file lines).

**Backward compatibility:** every field is additive with an omitted/zero
default meaning "whole symbol" -- no existing link set's meaning changes.

## Consequences

The partial/not_implemented fix (finding 1) already shipped. Findings 2 and 3
are implemented as the plan's M6 (G1-G5, superseded by G6 below):
`FingerprintRange` and the `SymbolRef` schema change (G1), `link.Validate`/
`Fill` support (G2), `drift.checkSymbol` using it (G3), the CLI/UI surfacing
a sub-range's own code instead of the whole symbol's (G4), and docs/prompt
updates (G5).

## Round 2: field-testing the fix itself (G6)

Once G1-G5 shipped, the user re-ran the same kind of real-world test against
a fresh auth-engine repo with about eight drift cases, specifically to check
whether the fixes held up. The partial/not_implemented fix (finding 1) worked
exactly as intended, and 7 of 7 real drifts were caught correctly, including
the two this milestone exists for (a value-in-a-function case, and two
requirements sharing one function only drifting independently). But two
harmless edits produced false alarms, and two smaller rough edges showed up:

1. **A sub-range addressed by line number shifts when nothing relevant
   changed.** `sub_lines` (G1-G5's field) counted relative to the symbol's
   own `StartLine`, so adding a comment or a blank line *anywhere above* the
   range -- never touching the range's own content -- still shifted which
   line it pointed at, producing a false `changed`. The user named this "the
   biggest thing to fix" and the fix direction directly: anchor the range to
   its own statements, not to line numbers.

2. **One bad range failed an entire 22-requirement reply.** `link.Validate`
   treated an invalid `sub_lines` (out of bounds, or on a non-func symbol)
   exactly like any other Problem -- a blocking one, triggering the normal
   retry-then-reject-everything rule. An agent's single mistake on one
   symbol of one requirement meant nothing was saved at all.

3. **A requirement linked to a whole function still gets flagged by any edit
   to that function.** Reported as noise, but this is by design, not a bug:
   when the true behavior genuinely spans the whole function (the user's own
   examples were two outcome requirements correctly linked to the whole
   `Register`/`Login` functions), there is no narrower thing to point at.
   Nothing to fix here; `sub_stmts` is opt-in exactly because not every
   requirement should use it.

Also reconfirmed, not a specpin gap: the agent's own tagging/linking
judgment can still be wrong (an information leak via asymmetric error
responses was called "implemented" when it isn't) -- this needs better
reasoning at tag/link time, not a drift-detection fix, the same conclusion
as round 1's two "missed as expected" items.

### Fix: address by statement index, not line number

`SubLines`'s *meaning* changes from "line N relative to the symbol's own
start" to "the Nth statement in the symbol's own top-level body" -- counting
only entries in `Body.List`, so a comment, blank line, or reformat anywhere
in the function can never shift it (neither is a statement at all). The
agent-facing field is renamed `SubStmts` so nobody reads "sub_lines" and
assumes it counts lines; `SubLines` is repurposed as a separate,
Fill-computed *display* snapshot (that range's real absolute file lines),
the same role `Lines` already plays for the whole symbol -- so
`specpin export`/`specpin links` keep showing real `file:line` without
needing to rebuild a code index themselves.

This also **eliminates two whole error cases by construction**: addressing
by `Body.List[start-1:end]` can never "cut through the middle of a
statement" (there is no such thing as a partial statement index) and can
never "select zero statements" (any valid `start <= end` within bounds
selects at least one) -- G1's `FingerprintRange` had dedicated error paths
and tests for both; neither exists anymore. The one residual limit is
narrower than line-based addressing's: inserting or removing a whole
*statement* before the range still shifts it (verified directly:
`TestFingerprintRangeStillShiftsOnInsertedStatement`), but a comment, blank
line, or reformat anywhere in the function no longer can (verified directly:
`TestFingerprintRangeImmuneToCommentsAndBlankLinesAbove`, reproducing the
user's exact report and confirming the fix against a real scratch repo
before and after). Fully closing the statement-insertion gap would need
identifier- or content-based matching (recognizing "the statement that
assigns `tokenTTL`" regardless of its position) -- a bigger future change,
not done here.

### Fix: a bad range degrades instead of blocking

`link.Validate` no longer checks `sub_stmts` validity at all -- there is
nothing to report as a Problem, so nothing triggers a retry or a rejected
reply over it. `link.Fill` is the only place that ever resolves it: if
`ix.FingerprintRange` succeeds, the ref gets `SubStmts`/`SubLines`/
`SubFingerprint` filled in as before; if it fails, Fill leaves all three
unset -- the ref silently becomes an ordinary whole-symbol link, exactly as
if the agent had never added `sub_stmts` -- and returns a plain-English note
("`X`'s sub-range could not be used (...); linked to the whole symbol
instead"). `link.Result` gains `Notes []string`, printed by `specpin link`
so the degradation is visible, never a silent surprise, without ever
blocking the other 21 correct links in the same reply. Verified against a
real scratch repo: a reply with one symbol's range out of bounds and
twenty-one good requirements saved all twenty-two, with the one note shown.

## Consequences

Known, accepted v1 limits, updated: funcs/methods only; top-level statements
only; a statement-indexed range can still shift (over-flag, never
under-flag) if a whole new statement is inserted earlier in the same
function, though comments/blank lines/reformatting can no longer cause that.
A bad `sub_stmts` is never fatal to the rest of a reply.

## Round 3: a second, independent repo (G7)

The user re-tested again, this time against a from-scratch 4-file cart/
checkout Go module (not auth-engine), specifically to check the fix
generalizes rather than being tuned to one fixture. Result: same strengths,
same one remaining weakness reported -- a comment in `Apply` still produced
false alarms, "the same line-shift issue as in auth."

Checked directly, not assumed: I built an independent cart/checkout-style
module from scratch, linked two requirements to different statements of one
function (mirroring the report), and stress-tested harder than the
report's single comment line -- a doc comment, blank lines, and inline
comments scattered before, between and after *both* sub-ranges. Result:
clean, on the code already pushed for G6. A real edit on top of all those
comments was still caught, with blame pointing at the real commit. This
points to the report having run against code from just before G6 landed,
not a second bug; re-confirm after a fresh pull if it still reproduces.

Three further findings, acted on where tractable:

1. **A cross-cutting rule has no symbol to link to.** "No floating point
   anywhere" was linked to only two functions and stayed quiet when a third,
   unlinked function started using float math. Real, and not fixable within
   symbol-linking at all -- there is no single right symbol for a property
   of the *whole codebase*. Left open; a repo-wide pattern/invariant check
   would be a different mechanism entirely, not a sub-range problem.
2. **A closed `not_implemented` gap isn't noticed.** Fixed: `ReqReport`
   gains `RelinkHint`, set when a sibling requirement's linked file changed
   since the doc's link set was approved (`gitx.ChangedFiles` between the
   link set's commit and HEAD) -- the closest available signal, since a
   `not_implemented` requirement has no symbols of its own to notice drift
   with. Surfaced in `specpin verify`'s output and the UI, naming the exact
   command to run. Verified against a real scratch repo: implementing a
   previously-`not_implemented` shipping-GST requirement in the same file
   as its sibling produced the hint; relinking and approving cleared it.
3. **Small guard edits in a shared helper flag several requirements.** Not a
   new mechanism bug -- the same "whole-function noise" already accepted as
   by-design, just from an agent that didn't narrow aggressively enough.
   Nudged the link prompt (rule 8) to explicitly call out the shared-helper
   shape (several requirements, one function, each caring about a different
   check) as a case to use `sub_stmts` for.

## Round 4: a real open-source repo at scale (gin, G8)

The user tested against gin (99 files, ~26,000 lines) specifically to find
scale problems auth-engine and the cart module were too small to surface:
a broken build, uncommitted edits, a shallow clone, and the link prompt's
character budget. Handled well, confirming existing work: verify stayed
fast (0.1s), uncommitted changes, a shallow clone (commit and author still
resolved), and a deleted file (reported missing) all worked correctly.

Of the new findings, three were small and bounded, fixed directly:

1. **A parse error looked identical to a deletion.** A syntax error or a
   leftover merge-conflict marker in a linked symbol's file produced
   `missing` with no way to tell it apart from the symbol having actually
   been removed -- `codeindex.Index.Errors` already recorded the real
   reason but nothing in `drift` ever looked at it. Fixed: `SymbolReport`
   gains `ParseError`, set when a missing symbol's own file has a recorded
   parse error, shown in `specpin verify`'s output and the UI instead of a
   bare "missing". (The underlying `codeindex` error already carries its
   own `file:line:col`, so the fix also strips the otherwise-doubled
   filename rather than shipping `auth.go: auth.go:3:1: ...`.)
2. **A test-file var/const had no valid role.** `implements` rejected
   anything in a `_test.go` file; `verifies` required a
   `Test…/Fuzz…/Example…` *function* specifically. A plain fixture constant
   (gin's real example: a test-only `MaxHandlers`) satisfied neither, so it
   could not be linked at all even though it legitimately supports what a
   test proves. Fixed: `verifies` now also accepts a non-func/method
   symbol (const/var/type) declared in a test file; the naming-convention
   rule is unchanged for actual test functions.
3. **A violated non-goal had no way to be recorded.** gin ships HTTP/3
   unguarded, against a stated non-goal, but a non-goal could only be
   `not_applicable` (nothing addresses it) or `implemented` (guarded) --
   "nothing guards this, and the code does the forbidden thing anyway" had
   no home. Fixed: `not_implemented` is now allowed for a non-goal too,
   with that same ordinary meaning ("nothing guards this"), which already
   covers an active violation; `partial` remains forbidden.

Two findings are real and larger, deliberately not attempted here -- each
is a new mechanism, not a fix to the one this decision already built:

- **Verify only fingerprints what's linked.** A requirement linked to
  function F does not notice a change to a package-level const/var F reads
  (gin's real example: an abort-limit constant, a status code, a redirect
  code). The user's own proposed fix -- fingerprint what a linked symbol
  references, one level deep -- needs a new kind of analysis `codeindex`
  does not do at all today (finding a function's own package-level
  references without the weight of full `go/types`, which this project has
  deliberately avoided so far). Real, and likely the highest-value next
  piece of work, but a new design, not a quick patch.
- **The link prompt's character budget doesn't scale to a large repo.**
  gin's own outline exceeded the 60,000-character default, truncating
  mid-file; the agent could not see most function bodies or several
  sub-packages, which is also most of why two deliberately-planted wrong
  defaults went uncaught at link time and why two real drifts landed under
  the wrong requirement (the agent linked broadly to what little it could
  see). `codeindex.Outline`'s existing budget-ranking (L2) is the right
  layer to extend -- selecting by package relevance, or linking in rounds
  -- but is its own design question, not attempted here.

A smaller, related observation: a syntax error upstream of linking (not
just at verify time) would make the budget problem worse, not better, so
whichever design addresses the budget question should keep finding E's
basic needs in mind -- a file that cannot be parsed should never silently
consume prompt budget pretending to be real code either.

## Round 5: fingerprinting what a linked symbol references (G9)

The first of Round 4's two open findings, picked up directly off the
user's own diagnosis: a requirement linked to function F did not notice a
change to a package-level const/var/func F reads (gin's real example: an
abort-limit constant). The user chose this one to build first, ahead of
the link prompt's budget problem.

**Design.** `codeindex.Index.ReferencedSymbols(symbolID)`: for a func or
method, walks its body for bare identifiers and matches them by *name*
against that function's own package's top-level consts, vars and funcs --
one level deep, never looking at what those symbols themselves reference,
and never resolving a method call (both need `go/types`, deliberately
avoided throughout this project, same reasoning as the rest of 0003). No
scope or shadowing tracking: a local variable or parameter sharing a
package-level name is still reported, the same false-positive-over-
false-negative tradeoff `sub_stmts` already makes for an agent's own range
choice.

`store.SymbolRef` gains `RefFingerprints map[string]string`, computed by
`link.Fill` for any func/method ref (whole-symbol or sub-ranged) and
carried forward by `drift.Ack`, exactly where `SubFingerprint` already is.
`drift.checkSymbol` compares it only when nothing else already explains
drift (the symbol's own fingerprint, or sub-fingerprint, is unchanged) --
checking it unconditionally would be redundant noise on top of a real
text change. `SymbolReport` gains `ChangedRefs`, naming exactly which
referenced symbol drifted, so a function that looks untouched is never
reported "changed" with no visible reason.

Two surfaces needed updating beyond detection, both because the linked
symbol's own text is unchanged in this case -- showing its own lines or
history would be misleading, not just incomplete:

- `fillBlame` blames the (first, sorted) changed reference's own current
  file/lines instead of the linked symbol's unchanged ones.
- `BuildCodeComparison` and `buildExplainInput` also show the changed
  reference's own old/new code, so the Drift proof screen and `--explain`
  never show identical old/new text for a symbol that really did drift.

A real correctness bug surfaced while wiring this in, not by field-
testing but by reasoning through the existing explain-cache key: both
`Ack` and `ExplainReport`/`buildExplainInput` key a cached explanation on
the linked symbols' own old/new fingerprints. Since a reference-only
drift leaves those fingerprints identical, two *different* reference-only
changes (say, an abort limit lowered twice, to different values) would
have shared the exact same cache key -- returning a stale cached verdict
from the first change for the second. Fixed by folding each changed
reference's own old/new fingerprint into the same key material.

**Verification.** Unit tests at every layer (`codeindex.ReferencedSymbols`,
`link.Fill`, `drift.Ack`, `drift.checkSymbol`, blame, code comparison).
Then the real thing, end to end, against a hand-built scratch repo with
the binary (not go test): a package-level `abortIndex` const read by an
otherwise-untouched `Abort` function, lowered from 63 to 31 in its own
commit. `specpin verify` reported `changed` and printed
`"abortIndex changed, not Abort itself"`, blaming the real commit; the UI
(checked with headless Chrome against the running server, not just the
JSON API) showed the same note on the Today card and on the Drift proof
screen, whose code diff showed `abortIndex = 63` next to `abortIndex = 31`
rather than two identical copies of `Abort`'s own unchanged body.

**Consequences.** Still open from Round 4: the link prompt's character
budget not scaling to a large repo. Known, accepted limits of this
design, matching `sub_stmts`'s own: no cross-package resolution, no
method-call resolution, no scope/shadowing tracking (false positives
possible, false negatives are not), and no tracking of a *rename* of the
referenced symbol itself (`ReferencedSymbols` matches by name at
verify/ack time, so a renamed-but-otherwise-identical referenced const
is treated as a new, unrelated name, not a move) -- none of these were
reported by field-testing yet, so none are addressed here; they would be
if or when a real repo surfaces one.

## Round 6: the link prompt's character budget (G10)

The second of Round 4's two open findings, picked up next, right after
Round 5 landed: gin's own outline exceeded the 60,000-character default,
truncating mid-file, so the agent could not see most function bodies or
several sub-packages.

**Design.** Extends `codeindex.Outline` directly rather than building a
new mechanism (multiple agent calls per doc, "linking in rounds", was
considered and set aside -- it would handle an unbounded repo with no
ceiling, but costs more real agent calls and real complexity reconciling
replies across rounds; nothing field-tested so far has shown a repo that
actually outgrows a well-prioritized single prompt).

Three changes, all in `internal/codeindex/outline.go`:

1. The summary section is now written in *package* relevance order: each
   package is scored by its best-matching symbol, reusing the exact
   word-overlap scoring `rankForBudget` already used for individual
   symbols (`rankPackagesForBudget`, `scoreSymbol`, `wantWords` factored
   out so both the symbol- and package-level ranking share one scorer).
   Previously the summary was written in whatever order symbols
   naturally appeared in (effectively alphabetical by package path), so
   if a cut had to happen, whichever package sorted first survived --
   not whichever was actually relevant.
2. The summary is capped at half the budget and built one whole package
   block at a time, keeping a block only if it fits in what is left of
   that cap -- a cut always lands between whole blocks, never mid-line,
   which is the literal "truncated mid-file" bug. A summary smaller than
   the cap is unaffected: the body still gets whatever is left over,
   exactly as before this change, so a small repo's output is unchanged.
3. Anything actually left out -- a package from the summary, a symbol's
   full source from the body -- is counted and named in a short
   plain-English note appended after that section, so the agent is never
   silently working from a view of the repo it doesn't know is
   incomplete, and the same text is visible to a person via
   `--print-prompt`. A final whole-line-boundary clamp
   (`truncateAtLine`, new, distinct from the existing single-line
   `truncate` still used for signatures) guarantees the overall result
   never exceeds budget even in the rare case where the notes themselves
   would have pushed it over.

A real bug surfaced while building this, not by field-testing: the first
version of `rankPackagesForBudget` tracked "have I already added this
package to the order" by checking whether the package had a key in the
score map -- but a package whose first-encountered symbol scores exactly
0 never actually writes that key (`0 > 0` is false), so the same package
got appended to the order list a second time on its next symbol, with a
second, wasted (and double-counted) summary attempt. Caught by a
deliberately adversarial test fixture (two packages, one scoring 0 on
every symbol) before it ever reached a real repo. Fixed by tracking
"already added" with its own `seen` set, independent of the score map's
zero-value ambiguity.

**Verification.** Unit tests for the ranking, the clean-truncation
helper, the body-budget floor, and both omission notes, plus a tight
budget sweep (5 to 400 characters against a small fixture) asserting the
hard cap is never exceeded. Then the real thing: a synthetic 61-package,
~900-symbol repository (60 irrelevant packages, one `authpkg` with the
actual requirement's `const`/`func`) -- large enough that its full
outline is far past 60,000 characters. `specpin link doc --print-prompt`
against it: the outline came out at exactly 59,975 runes, under budget,
ending on a whole line; `authpkg`'s summary block was the *first* one in
the output despite sorting after all 60 numbered packages alphabetically
("pkg000".."pkg059" < "authpkg" lexically); a note read
"(42 package(s) omitted from the summary above -- the repository is too
large for this budget)" -- 19 packages kept plus 42 omitted correctly
summed to all 61; and `Abort`'s and `abortLimit`'s full source both made
it into the body.

**Consequences.** No design questions left open in this decision as of
G10 -- both of Round 4's findings are now addressed. If a real repo is
ever found to outgrow even a well-prioritized single prompt (not
reported by field-testing yet), linking in rounds would be the next
thing to design, as a genuinely new mechanism, not a patch to this one.

## Round 7: rebuilding gin's drift cases by hand (G11)

The user re-tested gin again, this time rebuilding its 9 planted drift
cases from the original description rather than reusing the exact same
edits, and -- with no agent CLI signed in on this machine -- writing the
tag and link replies by hand and loading them with `--from`. Crucially,
the link reply was restricted to symbols that actually appear in the
prompt, honestly simulating what a real agent could do under G10's
budget, rather than cheating with knowledge of the whole repo.

Result: caught 2 of 9 with only the links an honest agent could make from
the (still-truncated) prompt, 7 of 9 after the user hand-corrected the 11
"can't tell" requirements (up from 5 of 9 and 2 hand-fixes in the first
gin round, though the counts aren't directly comparable -- this round
rebuilt the cases rather than reusing them). The headline finding: G10
does not fix gin's own shape. gin's `main` package alone is about 132K
characters -- bigger than the entire 30K summary cap by itself -- so it
is dropped from the summary *entirely*, not partially; small packages
fill the freed space instead, which G10's own synthetic test (uniform
small packages) never exercised. The user confirmed the fix direction in
a scratch copy at a 300K budget: every symbol the spec needed became
visible, and both planted wrong defaults showed up.

Eight findings total. Four small, clear ones, fixed directly:

1. **A shallow checkout crashed `verify` outright.** When the approved
   link set's commit isn't reachable (a CI job's default shallow clone),
   both `git log -L` and the whole-file blame fallback fail, and the raw
   git error used to propagate straight out of `specpin verify`. Fixed:
   `gitx.CommitReachable` (`git cat-file -e`, deliberately not matching
   git's own stderr text, which can vary by version or locale) lets
   `Blame` and `ChangedFiles` return `ErrCommitUnreachable`; `fillBlame`
   checks it once per doc before running any of its git calls, setting
   `DocReport.BlameUnavailable` instead of failing -- every symbol's
   fingerprint and state were already correct without any history.
2. **A violated non-goal couldn't point at the code that violates it.**
   gin ships HTTP/3 (`RunQUIC`) unguarded; the prompt already told the
   agent to use `not_implemented` for exactly this case (G8), but
   `link.Validate` rejected the whole 22-item reply the moment that
   status carried any `implements` symbol. Fixed: a non-goal marked
   `not_implemented` may now carry symbols; every other status and kind
   is unchanged.
3. **A broken build read as deafening, not just broken.** 10 requirements
   linked anywhere in one unparseable file each showed their own
   `missing` line with the identical parse error repeated. Fixed:
   `specpin verify`'s output now groups every requirement sharing the
   exact same parse-error text under one line, naming the count.
4. **A false reference match, exactly the residual risk `0003` already
   named as theoretical in Round 5, turned out to be real.**
   `codeindex.ReferencedSymbols` matched `log.New` (the standard
   library's call) against gin's own unrelated `New`, purely because
   `ast.Inspect`'s generic traversal visits a selector's right-hand name
   the same way it visits a genuine bare reference. Fixed with a
   pre-pass that marks the specific `*ast.Ident` nodes to skip (a
   selector's `Sel`, a struct literal's `Key`) rather than trying to
   exclude by name, which would risk excluding a real reference that
   happens to share a name with some unrelated field or method.

Four findings are real and larger, deliberately not attempted here --
each is a new mechanism or a real scope decision, not a quick patch:

- **The prompt still drops gin's whole `main` package.** *Fixed in G12,
  Round 8 below.*
- **Drift of omission.** A new rate limiter added after the baseline,
  violating non-goal NG-2, got no flag at all -- nothing today looks for
  exported code added since the baseline that no link covers at all.
  This is a different kind of check than everything built so far (all of
  which compares *linked* code against what it was); it would need to
  diff the symbol list itself against the baseline.
- **Method calls and functions passed as values aren't followed.**
  `ReferencedSymbols` only matches a bare identifier; `recv.Method()` and
  a function passed as a value are both invisible to it, missing real
  cases (`ClientIP`, a bind helper, `Recovery`'s 500, a two-level
  validate call). The user's own proposed fix -- match `recv.Method()`
  against methods of the same package's types by name, no receiver-type
  resolution -- stays within this project's no-`go/types` constraint,
  but is a real addition to `ReferencedSymbols`, not a one-line fix.
- **A single struct-literal field as its own addressable unit.** One
  default change touched several fields in one statement
  (`gin.New`'s own defaults); `sub_stmts` cannot separate them, since
  they are one statement. Naming a single field by key, the way
  `sub_stmts` names a statement range, would be a new, smaller-grained
  addressing unit -- a real design question in its own right, not a
  variant of `sub_stmts`.

A smaller, related observation: the not_implemented relink hint still
fires on almost any commit (it is scoped to "any sibling's linked file
changed", not to files actually relevant to *that* specific requirement)
-- not fixed here, since a `not_implemented` requirement has no symbols
of its own to scope a better match against; the closest real fix would
score candidate changed files by the same word-overlap relevance
`codeindex.Outline` already uses for ranking, not by file identity.

**Consequences.** Four open findings now stand alongside the still-open
"linking in rounds" question from Round 6: the main-package summary
fallback (and the 60K default itself), drift of omission, method-call
reference resolution, and struct-field addressing. None are attempted
here; each is its own round when picked up.

## Round 8: the main-package summary fallback (G12)

The first of Round 7's four larger findings, picked up on its own, ahead
of (and deliberately separated from) the bigger batching/multi-call
redesign discussed next -- small enough to land by itself, so a mistake
here is easy to isolate from a much larger change landing at the same
time.

**Design.** `writeSummary` tries a package's whole block first, exactly
as before -- the common case is unchanged. When the whole block doesn't
fit, instead of dropping the package, it now falls back to as many of
that package's own symbol lines as fit, ranked by relevance to the same
word-overlap scoring `rankForBudget` already uses for body selection --
so the symbols a spec actually needs survive the cut, not whichever
happen to come first in the file. If not even the header fits, or the
header fits but zero lines do, the package is omitted entirely (an
empty-looking header helps no one). The two omission notes became
independent counts -- packages dropped entirely, and individual lines
dropped from a package that was otherwise shown -- rather than one
combined number, since they describe genuinely different situations to
a reader.

This deliberately changes an existing contract, named directly in
Round 7: `TestOutlineRanksPackagesByRelevanceInSummary` and its
neighbors previously assumed a package is kept whole or dropped whole,
never partial. Updated to match -- a budget that used to produce "one
package shown, one omitted" now, at the same size, can produce "one
package partially shown, nothing else" instead, which is strictly more
information, not less.

**Verification.** Unit tests directly against `writeSummary` for all
four outcomes (whole block fits; falls back to partial, relevance-
ranked lines; header alone doesn't fit; header fits but no line does),
plus an `Outline`-level test confirming both omission notes can appear
together and independently. Then the real thing: a synthetic package
~61K characters by itself (400 unrelated helpers plus the two symbols
that actually matter, modeled directly on gin's `main`), inside a repo
with several other small packages, linked for real with the built
binary. `specpin link doc --print-prompt` showed both `AbortLimit`'s and
`Abort`'s own summary lines surviving the cut (with a note naming 99
other lines and 10 whole packages omitted), and -- more importantly --
their full source still present in the body section, ranked first,
exactly as needed to actually link the requirement. Before this fix,
neither would have appeared in the summary at all.

**Consequences.** Three open findings remain from Round 7: drift of
omission, method-call reference resolution, and struct-field
addressing. The "linking in rounds" question (Round 6) is no longer
simply deferred -- it is now the subject of active design, following
direct field evidence that the 60K default cannot simply be raised far
enough for a real legacy-scale repository, and that genuinely separate,
bounded agent calls are necessary, not optional. That design is its own
decision, not a further round of this one: see
`docs/decisions/0004-scalable-linking.md`.

## Round 9: struct-literal field anchors (G15, `sub_field`)

The last of Round 7's three remaining findings, picked up after
0004's scalable-linking work (K1-K11) landed, at the user's own
direction. The real case: `gin.New` sets a dozen `Engine` fields in
one composite literal, all in one statement -- `sub_stmts` (Round 1-2,
statement-indexed) cannot separate them, since they are the same
statement. A requirement caring about just one default (the trailing-
slash redirect, say) has no way to narrow below "the whole statement,"
even though that statement sets fields several *other* requirements
might separately care about.

**Design, discussed before writing code** (this is a genuinely new
addressing mechanism, the same bar Round 1's own sub_stmts design and
0004's K11 cleared first):

- A new `sub_field` names a struct-literal field by its *key*, not by
  position -- unlike `sub_stmts`, there is no stable index to count
  into; a field is found by searching, the same way a symbol ID is
  always looked up by name rather than by guessing its position.
- Deliberately **not composed with `sub_stmts`** (no "search only
  within this statement range" option): the realistic collision risk
  (two different struct types in one short function both having a
  field with the same name) is low, and the existing "ambiguous ->
  degrade to a broader range, with a note" safety net already handles
  it when it does happen -- adding a combined search scope for a rare
  case was judged not worth the complexity, the same kind of call
  Round 1 made keeping `sub_stmts` to top-level statements only.
- `sub_field` searches the **whole function/method body**, not just
  top-level statements -- depth-limiting buys nothing here, since
  matching is by name, not by position, so a field set inside a
  nested `if` is just as valid a target as one at the top level.
- Only an explicit struct- or named-type composite literal counts
  (`Engine{...}`, `render.Delims{...}`, `struct{...}{...}`) -- a map,
  slice or array literal never does. Without this, a map entry keyed
  by a bare identifier constant (`map[string]int{Foo: 1}`) would look,
  syntactically, exactly like a struct field named `Foo`, and get
  mistaken for one. A nested literal with an elided type
  (`[]Engine{{Foo: 1}}`) is a known, named v1 limit, not solved here --
  which kind of literal it is cannot be told without the enclosing
  literal's own element type, and this project avoids `go/types`.
- Only the field's **value** is fingerprinted, never its key: a
  renamed key is a structurally different field, not a changed value,
  and is caught anyway -- `sub_field` simply fails to find the old key
  again, which the existing "doesn't resolve -> changed" rule already
  treats as drift, without needing to hash the key at all.
- **Reuses `sub_stmts`' own `sub_lines`/`sub_fingerprint` fields for
  storage**, rather than adding parallel ones: both are just "whichever
  anchor governs this ref's own comparison," and every presentation-
  layer consumer (the Drift proof screen, `--explain`'s input builder,
  the CLI's `links`/`verify` output, acking) already reads them
  generically. This meant the entire display and comparison stack
  needed zero changes -- only `codeindex` (the new resolver),
  `link.Fill` (populates it), `drift.checkSymbol`/`currentSubLines`
  (compare it, SubField checked first -- the narrower anchor), and
  `drift.Ack` (carries it forward) needed to change at all. When an
  agent gives both `sub_stmts` and `sub_field` on the same ref and both
  resolve, `sub_field`'s own resolution overwrites the shared fields --
  the narrower anchor wins; `sub_stmts` is still stored, just no longer
  consulted.

**Work.** `codeindex.selectField`/`FingerprintField`/`FieldLines`
(`internal/codeindex/subfield.go`), sharing a new `parseSymbolFuncDecl`
helper with `selectStmts` (the common "re-parse this symbol's file and
re-locate its FuncDecl" step, previously duplicated). `store.SymbolRef`
gains `SubField string`. `link.Fill` resolves it the same way it
already resolves `SubStmts`, in its own block, after `SubStmts`'s own
(so `SubField`'s success overwrites). `drift.checkSymbol` and
`currentSubLines` gain a `SubField != ""` case, checked before
`SubStmts != nil`. `drift.Ack` carries `SubField` forward on acking,
re-resolved against wherever the symbol now is -- the exact thing the
original `sub_stmts` comment warns was "caught only by actually
re-checking this path after shipping, not by any test written then";
written as a test up front here instead
(`TestAckPreservesSubField`). `internal/link/prompt.md` gained a new
point 9 describing `sub_field` to the agent, and a `sub_field` example
in the reply-shape block.

**Tests.** `codeindex`: `TestFingerprintFieldMatchesNamedField`,
`TestFingerprintFieldIgnoresUnrelatedFieldChange`,
`TestFingerprintFieldChangesWithValue`,
`TestFingerprintFieldIgnoresCommentsAndFormatting`,
`TestFingerprintFieldRejectsNonFunc`,
`TestFingerprintFieldErrorsWhenFieldNotFound`,
`TestFingerprintFieldErrorsWhenAmbiguous`,
`TestFingerprintFieldIgnoresMapLiteralKeys`,
`TestFingerprintFieldFindsLiteralAnywhereInBody`,
`TestFieldLinesPointsAtTheKeyValueLine`. `link`:
`TestValidateAcceptsSubField`, `TestValidateDoesNotCheckSubField`,
`TestFillComputesSubFieldFingerprint`,
`TestFillDegradesBadSubFieldWithoutLosingOtherSymbols`,
`TestFillSubFieldOverwritesSubStmtsWhenBothGiven`. `drift`:
`TestSubFieldOnlyFlagsItsOwnField`,
`TestSubFieldStableWhenUnrelatedFieldChanges`,
`TestSubFieldFollowsSymbolMove`, `TestSubFieldNotFoundCountsAsChanged`,
`TestBuildCodeComparisonUsesSubField`, `TestAckPreservesSubField`,
`TestExplainInputNarrowsToSubField`. `cmd/specpin`:
`TestSymbolDetailShowsSubField`, `TestLinksShowsSubField` (a new golden
file, `links_show_sub_field.txt`) -- both pass with zero changes to any
`cmd/specpin` display code, confirming the "reuse `sub_lines`" design
choice above actually holds end to end, not just in theory.

Every test passed on the first run; no existing test needed
recalibrating.

**Consequences.** Two open findings remain from Round 7: drift of
omission, and method-call reference resolution. Neither is attempted
here.

## Round 10: drift of omission and method-call references (G16, G17)

The last two of Round 7's four findings, picked up together at the
user's own direction, closing out every item that round found. Both
discussed before writing code: each is a genuinely new mechanism, the
same bar every other round in this document holds new mechanisms to.

### G16: drift of omission

The real case: a new rate limiter added after a doc's baseline,
violating a stated non-goal, got no flag at all -- nothing looked for
exported code added since baseline that no approved link, in any doc,
covers at all. A different kind of check than everything else drift
already does (all of which compare *linked* code against what it once
was); this diffs the symbol list itself against the baseline.

**Scope, discussed before coding**: whole-repository, every new
exported symbol -- not narrowed to non-goals, or to packages a doc
already touches, both considered and set aside. The user's own call,
made explicitly aware of the noise risk on a large repository (this
session's own K10/K11 work was about exactly that risk, for a
different mechanism): surface everything new, let a person triage,
rather than a scope that might hide the next real case because it
guessed wrong about where new code would land.

**Work.**
- `DocReport` gains `Omitted []OmittedSymbol`: every exported,
  non-test symbol new since this doc's own approved link set commit,
  that no doc's approved link set covers (coverage is spec-wide, via a
  new `allCoveredSymbols`, not scoped to one doc -- "does anything in
  the whole spec acknowledge this" is not a per-doc question). A
  symbol whose fingerprint matches one that already existed at
  baseline is a move or rename, not new behavior, and is excluded
  (`findOmissions`).
- **A real performance regression caught before it ever shipped**: the
  first version diffed against `codeindex.BuildAt`, which fetches
  every file's content with `git show` unconditionally, even on a
  cache hit (never built to avoid it -- K9's own decision doc names
  this exact gap as a deliberate, deferred follow-up). Against this
  project's own 5,000-file/200-requirement benchmark (D10's existing
  budget: `specpin verify` under 5 seconds), that alone added over 20
  seconds -- one git subprocess per file, dwarfing everything else
  verify does. Fixed with a new `codeindex.SymbolsAt`, used only by
  this check: it needs each symbol's bare identity (ID, Kind,
  Fingerprint, location), never its source text, so it gets every
  file's blob hash straight from `git ls-tree`
  (`gitx.ListFilesAtWithBlobHashes`, already built for K9) and checks
  the parse cache *before* ever fetching content, not after --
  `BuildAt` itself was deliberately left untouched, so its existing
  callers (code comparison, explain, acking), which do need full
  source text, keep their current contract and behavior exactly.
  Re-measured after the fix: 219ms, comfortably inside budget.
- `Summary` gains `Omitted int`; `NeedsAttention` now counts it --
  an omission is a real, actionable signal, the same class of thing a
  changed or missing requirement already is, not a cosmetic note.
  `specpin verify`'s human output lists omitted symbols per doc and
  the summary line names the count.

**Tests.** `codeindex`: `TestSymbolsAtMatchesBuildSymbols`,
`TestSymbolsAtUsesCacheWithoutFetchingContent` (K9's own poisoning
technique, proving the cache-before-fetch order actually holds),
`TestSymbolsAtHandlesExternalTestPackage`,
`TestSymbolsAtReflectsLaterContentChange`. `drift`:
`TestOmissionFlagsNewUncoveredExportedSymbol`,
`TestOmissionIgnoresCoveredSymbol`, `TestOmissionCoveredByADifferentDoc`
(coverage is spec-wide), `TestOmissionIgnoresMovedSymbol`,
`TestOmissionIgnoresUnexportedSymbol`, `TestOmissionIgnoresTestSymbol`.
`cmd/specpin`: `TestVerifyFlagsOmittedCode`,
`TestVerifyDoesNotFlagCoveredCode`, both against the real CLI, the
second exercising a full import-tag-approve-link-approve cycle to
prove linking the new symbol genuinely clears the finding, not just
that the finding can be constructed.

### G17: method-call and function-value references

`ReferencedSymbols` only ever matched a bare identifier; `recv.
Method()` and a function passed as a value were both invisible to it
-- real cases (`ClientIP`, a bind helper, a two-level validate call)
drift could not notice changing. The user's own proposed fix, recorded
in Round 7: match `recv.Method()` against methods of the same
package's types by name, no receiver-type resolution -- stays within
this project's no-`go/types` constraint throughout.

**Work.**
- `Index` gains `methodsByName`, a `"package#methodName" -> []*Symbol`
  map precomputed once in `finalize` (the same O(1)-lookup pattern as
  `byID`/`byFP`), so resolving a selector stays O(selectors in one
  body), never O(repository size) -- this session's own K10/K11 work
  found exactly that shape of unprecomputed scan dominating a run's
  cost for a different mechanism, and there was no reason to repeat it
  here.
- `ReferencedSymbols`'s AST walk now also collects every
  `*ast.SelectorExpr`'s own `Sel.Name` as a method-name candidate,
  *unless* its base is a bare identifier matching a name the file's
  own imports bring into scope (a new `importedPackageNames`, reading
  `f.Imports`) -- without this guard, a common method name
  (`String`, `Close`, `Error`, the exact kind of name Go's own stdlib
  interfaces encourage) would collide with an unrelated import, the
  same shape of false match `log.New` produced for the bare-identifier
  case (Round 1, G11) before that was excluded.
- Ambiguous matches (two different types in the same package both
  having a same-named method) report every one of them -- the same
  false-positive-over-false-negative tradeoff this mechanism already
  makes for a shadowed local variable, applied consistently.
- A method call or value *inside a deeper selector* (`o.Inner.
  Validate()`, not just `a.Method()`) still resolves: matching is by
  the right-most name only, never by how deep the receiver expression
  is.

**Tests.** `TestReferencedSymbolsIgnoresOtherPackages` (recalibrated
from a now-outdated test that bundled this case with the method-call
one, which has the opposite expectation now),
`TestReferencedSymbolsFindsMethodCall`,
`TestReferencedSymbolsFindsMethodValue`,
`TestReferencedSymbolsFindsTwoLevelMethodCall`,
`TestReferencedSymbolsReportsAllAmbiguousMethodMatches`,
`TestReferencedSymbolsMethodCallExcludesSelf`.
`TestFillPopulatesRefFingerprintsForMethodCall` (`link`),
`TestCheckSymbolFlagsChangedMethodReference` (`drift`, end to end: a
linked function's own text never changes, only a method it calls
does -- exactly the shape of gap this round closes).

Every test in both G16 and G17 passed on first run except the one
recalibrated test named above, which was expected to need updating
and was identified, not discovered by surprise. Full suite, including
`-race` and the D10 performance budget, green throughout.

**Consequences.** All four of Round 7's findings are now closed.
0003's own open-items list, carried since Round 7, is empty.

## Round 11: a third gin round finds a real sub_field/sub_stmts gap and a cosmetic explain bug (G18, G19)

A third independent field-testing round against gin, this time with
G13-G17 already in place, confirmed the overall direction (8 of 9
planted drifts caught, two for the first time: a trusted-proxy change
via G17's method-call matching, and a one-call-away binding change)
and, true to form, found two more real, reproducible issues.

### G18: RefFingerprints ignored sub_field/sub_stmts entirely

The report: changing gin's multipart-upload constant still flagged
every requirement linked to `New`'s various fields via `sub_field`,
even ones narrowed to a field that never touched it -- exactly the
problem `sub_field` (G15) exists to solve, undone by a different
mechanism.

**Root cause, confirmed in code before writing anything**: `link.Fill`
and `drift.Ack` both called `codeindex.Index.ReferencedSymbols(s.ID)`
unconditionally -- the *whole* symbol's body, with no awareness of
`SubField`/`SubStmts` at all. G15 narrowed the fingerprint comparison
to one field; it never touched the reference comparison, which kept
scanning everything regardless.

**Work.**
- `ReferencedSymbols`'s own matching logic is extracted into a private
  `referencedSymbolsIn(sym, symbolID, scanRoot ast.Node, pkgNames)`,
  parameterized by which AST node to scan instead of always `fd.Body`.
- Two new public methods reuse it: `ReferencedSymbolsInRange`
  (`selectStmts`' own statement slice, wrapped in an `*ast.BlockStmt`)
  and `ReferencedSymbolsInField` (`selectField`'s own
  `*ast.KeyValueExpr.Value`) -- the same scopes `FingerprintRange`/
  `FingerprintField` already use for the fingerprint itself.
- `selectStmts` and `selectField` both now also return the parsed
  `*ast.File` (needed for `importedPackageNames`), a small, mechanical
  signature change to their four existing callers.
- `link.Fill` and `drift.Ack` each gained a small `referencedSymbolsFor`
  helper choosing the right variant by the same SubField > SubStmts >
  whole-symbol priority the fingerprint comparison already uses.

**Tests.** `codeindex`: `TestReferencedSymbolsInFieldOnlyLooksAtThatField`,
`TestReferencedSymbolsInRangeOnlyLooksAtThoseStatements`. `link`:
`TestFillScopesRefFingerprintsToSubField` (and a corrected, no-longer-
misleading comment on the existing `TestFillPopulatesRefFingerprintsForSubRangedSymbol`,
whose single-statement fixture happened to make "scoped" and "whole
body" identical, hiding exactly this bug). `drift`:
`TestCheckSymbolScopesChangedReferenceToItsOwnSubField` (the exact
reported scenario, end to end: two requirements, two fields of the
same `New`, only one field's value reads the changed const -- only
that one requirement flags) and `TestAckPreservesSubFieldReferenceScope`
(acking must not lose the scope on carry-forward, the same oversight
`TestAckPreservesSubField`, G15, already guards for the fingerprint
itself).

### G19: explain's prompt showed one commit's message twice

The report: when two symbols linked to the same requirement both
change in one commit, `--explain`'s own prompt names that commit's
subject line twice. Root cause: `buildExplainInput` collected a
subject from every linked symbol's own blamed commits independently,
with no dedup -- two symbols blamed to the identical commit (a real,
unremarkable case: a function and a helper it calls, both edited in
one commit, `ChangedRefs`-blame pointing both at the same lines)
contributed the same subject twice.

**Work.** `seenCommits`, keyed by SHA (not subject text, so two
genuinely different commits sharing a message are never wrongly
merged), skips a commit whose subject was already collected from an
earlier symbol in the same requirement.

**Tests.** `TestBuildExplainInputDedupesCommitSubjects`: a requirement
linked to a func and the helper it calls, both touched by one commit
-- confirmed to fail with the exact duplicated output the report
described before the fix (`["bump Helper" "bump Helper"]`), and pass
after it.

Both fixes verified against the full existing suite, `-race` included,
with zero regressions and zero recalibrated tests -- neither bug was
caught by any test written for G15-G17 themselves, both fixtures
happening not to exercise the exact combination (a referenced symbol
*outside* the narrowed scope, and two symbols sharing a blamed
commit) that exposed them.

## Round 12: a fourth "harder scenarios" round -- one more raw-error crash, one more silent gap

An 18-case "harder scenarios" round (every case a real edit that
builds, not a synthetic string change) against gin, run with G18/G19
already in place, confirmed the overall direction again (8 of 11
planted drifts caught; `sub_field` anchors roughly halved false
alarms in the two cases that exercise them) and reported a long list
of findings. Most turned out, on inspection, to be either already
fixed by this session's own earlier work, a known and already-
documented limit, or a genuinely harder design question needing its
own round -- see the consequences below for the full triage. Two were
real, confirmed, narrowly-scoped bugs, fixed here.

**One reported finding turned out to be a test artifact, not a
product bug**, worth recording because it was nearly acted on
wrongly: "an untracked new exported file isn't listed as omitted
until committed." Reproduced directly against a real scratch repo --
and `codeindex.Build` (a plain filesystem walk, no git-tracking
awareness at all) picked the untracked file's symbol up immediately,
with no commit needed. The actual cause, found by printing every
symbol's own fingerprint: the reproduction's planted function and an
existing one both had the trivial body `return true`, so
`fingerprintFunc` (which blanks a function's own name, by design, so
a pure rename still fingerprints identically) gave them the
*identical* fingerprint, and `findOmissions`' "moved or renamed, not
new" check matched on fingerprint alone, with no ambiguity handling --
unlike `checkSymbol`'s own established convention of treating more
than one fingerprint match as ambiguous rather than guessing. With a
non-colliding body, omission detection worked correctly with no
commit at all. This residual risk (two unrelated, sufficiently
trivial bodies colliding) is the same accepted class of limit
content-based fingerprinting already carries everywhere else in this
project -- not solved here, not newly introduced either.

### G20: `--explain` crashed with a raw git error on an unreachable commit

The same shape of bug `fillBlame` was already fixed for (a shallow
checkout, or a rewritten baseline, that never fetched back to the
approved commit): `ExplainReport` called `codeindex.BuildAt`
unconditionally, with no `gitx.CommitReachable` guard at all, letting
git's own raw stderr ("not a tree object") reach the person running
`specpin verify --explain` directly -- a direct violation of this
project's own "no internal names, no stack traces" rule, unrelated to
drift detection itself (which never needs history and stayed correct
throughout).

**Work.** The existing "no commit recorded at all" degrade path
(`oldIx` stays `nil`, the requirement's `Explanation` becomes
`{Verdict: Unsure, Why: "..."}`) is reused: when the commit exists but
isn't reachable, `oldIx` simply stays `nil` too, with a more specific
reason, instead of ever calling `BuildAt`.

**Tests.** `TestExplainDegradesOnUnreachableCommitInsteadOfRawGitError`.

### G21: `BlameUnavailable`'s message didn't mention the omission check was also off

`checkDoc`'s own omission check (G16) gates on the identical
commit-reachability condition `fillBlame` does, for the identical
reason -- but `fillBlame`'s resulting message only ever named blame
and the relink hint. A person seeing an empty omitted-symbols list had
no way to tell "nothing new showed up" from "this check could not run
at all," the same silent-gap shape as G20 for a different consumer.

**Work.** The message now names all three unavailable things.

**Tests.** `TestOmissionCheckSkippedOnUnreachableCommitWithoutCrashing`
-- and, in building it, a new `storeAtShallow` test helper: proving
this specific behavior needed a `*store.Store` genuinely rooted at the
shallow clone, not just a different `root` string handed to one call
(the pattern `TestFillBlameSkipsBlameOnUnreachableCommitWithoutCrashing`
already used) -- `checkDoc`'s omission check, unlike `fillBlame`/
`ExplainReport`, has no explicit `root` parameter of its own; it
always uses `st.Root`, the same as `st.Requirements`/`st.LinkItems`
do, which is always the real repository root in every actual caller.

Both fixes verified against the full suite, `-race` included, zero
regressions.

**Consequences, the full triage of this round's remaining findings:**
- *Already fixed by this session's own earlier work*: "commits since
  it was linked repeats the subject" (G19; this round's own repro
  commit predates it).
- *Known, already-documented limit*: the NG-1 relink hint firing on
  almost any commit (0003 Round 7's own "smaller, related
  observation," still open, held at the user's own direction).
- *Genuinely harder, needing its own design round, not attempted
  here*: overrides outside the anchored code (X1's `init()` rewriting
  a linked var from a different file; X2's second assignment to a
  field after the struct literal; X4's interface value swapped for a
  different implementation, which needs `go/types` to even state
  precisely) -- a fundamentally different question from everything
  `sub_stmts`/`sub_field` address (which govern exactly where drift is
  compared, not what else in the package might also write to the same
  location); `--explain`'s prompt not showing a *newly* referenced
  symbol's own code (X14's renamed callee, X17's newly-added const) --
  detection already follows these one level deep (G9/G17), but
  `buildExplainInput` only ever shows a referenced symbol's code when
  it was already tracked in `RefFingerprints` at link/ack time, never
  one picked up fresh since; and a requirement already marked
  `partial` at link time reading as "drifted" on any later edit to its
  linked symbol, whether or not the edit touches the actual gap.
- *UX suggestion, not a correctness issue*: group many omitted symbols
  from one file instead of listing 40 generated functions one line
  each (X12).

## Round 13: the three real misses from Round 12, taken seriously

Round 12 filed X1, X2 and X4 -- three of the 11 planted drifts a
"harder scenarios" round still missed -- under "genuinely harder,
needing its own design round," alongside UX suggestions and known,
held issues. The user pushed back directly: a missed drift is a false
negative, the one failure mode that actually breaks this product's
promise (it reports "clean" when it is not), categorically more
important than noise or UX. Re-examined with that framing, and found
that none of the three actually needed `go/types` or an open-ended
design round -- each is a bounded, direct extension of a mechanism
this project already has.

**X4 (an interface-typed var swapped for a different implementation,
`binding.JSON` in gin) was mis-scoped the first time.** The pattern is
a package-*qualified* reference to another package's own exported
var, not a method call needing type resolution at all. G17's own
selector handling already excludes any selector whose base matches an
imported package name, treating it as "external, skip" -- but for a
package *within the same repository* (gin's own `binding` subpackage,
already fully indexed), that is exactly backwards. `pkg.Name` can now
resolve by an exact import-path + name lookup (`importedPackageNames`
now returns the alias's full path, not just a bool), landing in
`ix.byID` only if it names a real symbol -- which a stdlib or
third-party import's own call never does, since this project indexes
only the current repository, so there is no fuzzy-matching risk at
all, no `go/types` needed. `ReferencedSymbols`'s existing per-package
method name matching is untouched; this only adds bare `pkg.Name` var/
const/func resolution alongside it.

**X2 (a second assignment to the same field after `sub_field`'s own
struct literal, gin's own `secureJsonPrefix`) is the easiest of the
three** -- it never leaves the one function `sub_field` already scans.
`FingerprintField` (and `ReferencedSymbolsInField`) now also fold in
every later plain assignment to the same field name anywhere else in
the function (`engine.Field = ...`), matched by field name alone, not
by tracing which variable actually holds the literal's result (a
data-flow question this project avoids everywhere else too) -- the
same false-positive-over-false-negative tradeoff `sub_stmts` already
makes for an agent's own range choice, applied consistently.
`FieldLines` still points at the literal's own location; the drift is
still caught even though the shown line is not always where the real
edit happened.

**X1 (`init()` in a different file rewriting a linked var, gin's own
404 response body) needed one genuinely new, but narrowly-scoped,
mechanism**: a new `codeindex.Index.FingerprintInitOverrides(varID)`
scans every file in the var's own package for an `init()` function
(there is no reliable way to look one up by symbol ID -- Go allows any
number of `init()` functions per package, even per file, and they all
share the identical generated ID, so this walks files directly rather
than through the usual ID-based lookup) and folds every assignment to
the var found inside one into a combined fingerprint. Deliberately
scoped to `init()` only, not "any function that might ever write to
this var" -- that would be unbounded and noisy (an ordinary setter
called during normal operation is not drift); `init()` is Go's own
narrow, always-executed-before-anything-else special case, the same
spirit as matching by name rather than attempting real data-flow or
`go/types` everywhere else in this package. A new `store.SymbolRef`
field, `InitFingerprint`, carries it the same way `RefFingerprints`
does (`link.Fill` populates it for a `var` symbol; `drift.Ack` carries
it forward; `drift.checkSymbol` compares it whenever nothing else
already explains drift, the same ordering `ChangedRefs` already uses).

**Tests**, each including an end-to-end `drift` test reproducing the
exact reported scenario, not just a unit test of the new mechanism in
isolation: `codeindex`: `TestReferencedSymbolsFindsCrossPackageVar`,
`TestReferencedSymbolsIgnoresStdlibSelector`,
`TestFingerprintFieldCatchesLaterReassignment`,
`TestFingerprintFieldUnaffectedWhenReassignmentUnchanged`,
`TestFingerprintInitOverridesFindsAssignmentInDifferentFile`,
`TestFingerprintInitOverridesChangesWithOverrideValue`,
`TestFingerprintInitOverridesIgnoresUnrelatedInitAssignment`,
`TestFingerprintInitOverridesRejectsNonVar`. `link`:
`TestFillPopulatesInitFingerprintForVar`. `drift`:
`TestCheckSymbolFlagsChangedCrossPackageReference`,
`TestSubFieldCatchesLaterReassignment`,
`TestCheckSymbolFlagsChangedInitOverride`. Full suite, `-race`
included, zero regressions.

**Consequences.** All three of Round 12's "genuinely harder" misses
are closed. What remains open from that round is unchanged: the
explain-prompt gap for a *newly*-referenced symbol (X14/X17, still a
real, separate question -- these fixes extend *what counts as a
reference*, not *what `--explain`'s own prompt shows about one*), a
`partial` requirement reading as "drifted" on any edit, the NG-1
relink hint's noise (held), and the omitted-list grouping suggestion.

## Round 14: a fifth gin round finds X2 is only half-fixed, and a real determinism bug

A fifth "harder scenarios" round against gin, run with G22-G24 already
in place, confirmed all three: X1 and X4 now caught with the real
links gin's own agent would produce; X2 caught with `sub_field` links.
It also found two more real issues -- one a residual half of X2 itself
(G23 only ever touched `sub_field`, and the *corrected* link set in
gin's own test anchors `New` by `sub_stmts` instead), the other a
genuinely new, more serious finding: a determinism violation.

### G25: `sub_stmts`' own fingerprint didn't fold in a later reassignment either

G23 fixed `FingerprintField`/`ReferencedSymbolsInField` to fold in a
later plain assignment to the same field elsewhere in the function.
`FingerprintRange`/`ReferencedSymbolsInRange` (`sub_stmts`) never got
the equivalent treatment, so a link set anchoring `New` by statement
range instead of by field name (gin's own "corrected" link set in this
round's test, which narrows to the statement building the struct
literal rather than to one of its fields) still missed X2 entirely.

**Work.** A shared `overrideStmtsFor(fd, stmts)` finds every struct
field `stmts` itself sets (a composite literal's own key:value entry,
or a direct `x.Field = value` assignment -- `fieldNamesSetIn`), then
reuses G23's own `fieldOverrideExprs` to fold in every later
assignment to each of those field names, anywhere else in the
function. Both `FingerprintRange` and `ReferencedSymbolsInRange` now
include these, the same way their `*InField` counterparts already do.

**Tests.** `TestFingerprintRangeCatchesLaterReassignment` (`codeindex`);
`TestSubStmtsCatchesLaterReassignment` (`drift`, end to end, the exact
gin scenario: `New` anchored by `sub_stmts` to the struct-literal
statement, with a later out-of-range reassignment).

### G26: a duplicate symbol ID resolved non-deterministically

The genuinely new finding, and more serious than any single missed
drift: gin declares `binding.JSON` twice, once in `binding.go`
(`//go:build !nomsgpack`) and once in `binding_nomsgpack.go`
(`//go:build nomsgpack`) -- mutually exclusive at compile time, but
this project never evaluates build constraints at all, so both get
parsed and both produce the identical symbol ID. `Index.finalize`
sorted by ID alone (`sort.Slice`, not stable) and let whichever copy
came last in iteration order overwrite `byID` -- and because the sort
gave no tiebreak for symbols comparing equal, *which* copy ended up
last depended on Go's own unstable sort's internal behavior, which
depended on the rest of the slice: adding one unrelated file anywhere
in the repository could flip which implementation `binding.JSON`
resolved to, with no code change to `binding.go` or
`binding_nomsgpack.go` themselves. Confirmed directly: three of the
round's own new false alarms (and three more in an older test set)
were exactly this -- an unrelated new file (an `init()`, a new method,
a new var) flipping the winner, making `FingerprintInitOverrides`/
`ReferencedSymbols` (G22's own new cross-package lookup) see a
"changed" `binding.JSON` with no real edit behind it at all. This is a
direct violation of this project's own explicit rule (CLAUDE.md:
"Deterministic output... two runs on the same input give byte-
identical results") -- and a structural one: gin alone has 35 such
duplicate non-test IDs, and the same build-tag-variant pattern (most
commonly per-platform files, `_linux.go`/`_windows.go`, both declaring
the same name) is common across real Go codebases generally, not a
gin-specific corner case.

**Work, deliberately scoped to the determinism violation, not full
build-constraint evaluation**: `finalize`'s sort gained a tiebreak --
symbols sharing an ID now sort by file path, so which one wins is
always the same regardless of what else is in the index. The losing
copy is dropped entirely from `ix.Symbols` (not just from `byID`), so
nothing downstream ever sees two entries under one ID. This fixes the
*instability*; it does not make the choice *semantically correct*
(actually evaluating which copy the target build would really
include needs parsing and evaluating `//go:build` boolean expressions,
a real, meaningfully bigger feature -- not attempted here, and not
even sufficient alone for gin's own case, where *both* copies carry a
constraint, so "prefer the unconstrained file" would not have broken
the tie either). The losing copy's own edits remain invisible to
drift, same as always, but now predictably so, not at random.

**Tests.** `TestDuplicateSymbolIDResolvesDeterministically` --
confirmed to fail (two `x.Dup` symbols, not deduplicated at all)
without the fix, and to hold steady (the same file wins) after adding
an unrelated file, with it.

Both G25 and G26 verified against the full suite, `-race` included,
zero regressions.

**Consequences.** X2 is now caught by both link-anchoring styles.
Real build-constraint evaluation (so a losing copy's own edits are
never silently invisible at all, not just predictably so) remains a
genuinely bigger, separate feature, not attempted. Everything else
open from Round 13 is unchanged: the explain-prompt gap now also
covers G23/G24/G25's own new fingerprint sources specifically (duet's
own report: "G23 and G24 add what they fingerprint, but explain's NEW
CODE block and commit list don't include it," the same shape of gap
X14/X17 already named for references, now confirmed for sub_field/
sub_stmts overrides and init overrides too), a `partial` requirement
reading as "drifted" on any edit, the NG-1 relink hint's noise (held),
and the omitted-list grouping suggestion.

## Round 15: the determinism fix alone still lost the losing copy's edits, plus explain's own NEW CODE gap closed for real, plus two smaller findings

A sixth gin round (`results-x5-*-links.json`, a dedicated
`harder3-explain-run/` capturing every explain prompt/reply/verify
output) named five things, asked to be fixed "in order." Three were
genuinely new work; `sub_stmts` catching a later reassignment (the
round's third item) had already shipped as G25 above, confirmed
unchanged.

**G27. Round 14's determinism fix (G26) was correct but incomplete: a
deterministic tiebreak still discarded the losing copy's own
fingerprint entirely.** The round's own framing made the remaining gap
precise: "specpin ignores build constraints and keeps whichever copy
of a symbol an unstable sort puts last... keep both copies and flag if
either changed." G26 fixed *which* copy is predictable; it never
addressed that the other copy's own edits were still silently
invisible forever -- the exact false-negative category this project
treats as most severe, still present after Round 14's own fix.

**Work.** `finalize` now combines every duplicate-ID group's own
Fingerprint into one hash (`combineFingerprints`, `sha256` over each
copy's own Fingerprint, in the same file-path order the sort already
produces) rather than keeping only the winning copy's. A copy's own
File/Signature/Doc/StartLine/EndLine -- everything presentation-only --
still comes from the single deterministic winner; only Fingerprint is
combined. Either copy's underlying code changing now changes the
combined value, regardless of which copy a real build would keep. A
second, smaller inconsistency fixed alongside it: `buildFromFiles`
merged each file's own `src` map in ascending (goFiles) order, so a
duplicate ID's *shown source text* came from whichever file happened
to sort last -- the opposite file from the one `finalize`'s own
tiebreak treats as canonical. Merged in descending order instead, so
the shown source now always matches the shown File/line numbers.

**Tests.**
`TestDuplicateSymbolIDCombinesFingerprintAcrossBothCopies` --
confirmed, via a temporary revert, to fail with exactly the symptom
the round described (editing the *losing* copy changed nothing)
without the fix.

**G28. Explain's own gap, closed properly this time, for every
extra fingerprint source G23-G25 and G9/G17/G22 added, not just
named.** The round's second item: "fold init() assignments and later
field assignments into the NEW CODE block, and list the commits that
touched them. Same gap for a new callee's body and a const's value."
Four distinct sub-gaps, all the same shape: `checkSymbol`'s own
fingerprint comparison already folds in a location beyond the
symbol's anchored lines, but nothing before this showed that
location's text, blamed its commit, or (for a reference never before
recorded at all) knew to look for it.

**Work.** New presentation-only counterparts to each fingerprint
mechanism, built by refactoring each one's own internal matcher to
expose the statement/location it already finds, not just the
hash it folds in: `fieldOverrideAssigns` (subfield.go, the AssignStmt
itself, with `fieldOverrideExprs` now a thin wrapper over it) backs
new `FieldOverrideSource`/`FieldOverrideLines`; the same for
`RangeOverrideSource`/`RangeOverrideLines` (subrange.go, via
`fieldNamesSetIn` + the same `fieldOverrideAssigns`); and
`initOverrideAssigns` (initoverride.go, replacing
`FingerprintInitOverrides`'s own inline scan so both share one
traversal) backs `InitOverrideSource`/`InitOverrideLines`. A new
`codeindex.OverrideLocation{File, Lines}` is the common return shape
for all three Lines variants. `SymbolReport` gained `OverrideLines`,
populated unconditionally in `checkSymbol` (the same always-computed
reasoning `SubLines` already follows) by a new `currentOverrideLocations`
helper. `fillBlame` now blames every one of a symbol's own
`OverrideLines` locations too (merged with its own anchored lines,
deduped by commit SHA) when `ChangedRefs` is empty, and every one of
`ChangedRefs`' own locations (not just the first, as Round 13 left it)
when it isn't. `buildExplainInput` folds each override mechanism's own
`*Source` text into `OldCode`/`NewCode` on both sides, and -- the "new
callee" half -- for any symbol `ReferencedSymbols`/`InField`/`InRange`
(the same `referencedSymbolsFor` `drift.Ack` already uses) finds
*now* that is not a key in the link's own recorded `RefFingerprints`,
includes that symbol's current code too: `ChangedRefs` only ever
compares against what was already recorded at link/ack time, so a
reference a later edit newly adds is invisible to it even though the
editing function's own fingerprint mismatch already reports it
changed.

**Tests.** `TestFieldOverrideSourceAndLinesFindTheReassignment`,
`TestRangeOverrideSourceAndLinesFindTheReassignment`,
`TestInitOverrideSourceAndLinesFindTheAssignment` (`codeindex`);
`TestExplainInputIncludesFieldOverride`,
`TestExplainInputIncludesInitOverride`,
`TestExplainInputIncludesNewlyReferencedSymbol`,
`TestFillBlameIncludesFieldOverrideCommit` (`drift`) -- each
confirmed, via a temporary revert of `explain_report.go`/`drift.go`,
to fail with the exact reported symptom (the override statement, or
the new callee's body, simply absent from `OldCode`/`NewCode`, or its
commit absent from `Commits`) without the fix.

**G29. Explain's identifier-leak check rejected a correct answer for
echoing a word the requirement's own text already used.** The round's
fourth item: "Explain's no-identifiers rule is too strict: allow
words that appear in the requirement text itself. Each rejection
costs a full extra call." `isLeakableIdentifier` already excuses a
short, common, single-capital word ("New", "Get") since Round 12;
this is a different false positive -- a longer, genuinely compound
identifier (`ClientIP`) that is NOT a leak when the requirement's own
text already names it, since then the agent is echoing the document,
not describing the diff.

**Work.** `validateExplain` gained a `docText` parameter (the
requirement's own `ReqText` + `Quote`, exactly the words the doc
itself uses); an identifier already present there (case-insensitive)
is exempted from the leak check, the same way a short common word
already is, just for a different reason.

**Tests.**
`TestValidateExplainAllowsIdentifierAlreadyInRequirementText` (the
exemption fires); `TestValidateExplainStillRejectsIdentifierNotInRequirementText`
(the control -- the same identifier, absent from the doc's own text,
is still caught).

**G30. The omitted-symbols list buried small, likely-meaningful
findings under dozens of lines from one generated or wholesale-added
file.** The round's fifth item: "Generated files: collapse the 40
generated functions into one line." A file whose header does not
carry the standard `Code generated... DO NOT EDIT` marker (so
`isGenerated` never excludes it from indexing at all) can still, in
practice, be a bulk addition nobody wants to read symbol-by-symbol.

**Work.** `cmd/specpin/verify.go`'s `printOmitted` now groups by file:
a file contributing `omittedGroupThreshold` (3) or fewer omitted
symbols still lists each one in full, as before; more than that
collapses into one line naming the file, the symbol count, the
spanned line range, and one example ID. Presentation-only -- the
underlying `drift.Report`'s own `Omitted` JSON field is untouched, so
a UI or script consuming the full structured list loses nothing.

**Tests.** `TestVerifyGroupsManyOmittedSymbolsFromOneFile` (`cmd/specpin`,
end to end with the real CLI) -- confirmed, via a temporary revert, to
fail (all 5 symbols listed individually) without the fix.

G27-G30 all verified against the full suite, `-race` included, zero
regressions. **Consequences.** The explain-prompt gap named since
Round 12 (X14/X17, and Round 14's own extension to G23-G25's sources)
is now closed for every fingerprint mechanism this project has.
Still open: a `partial` requirement reading as "drifted" on any edit;
the NG-1 relink hint's noise (held at the user's own direction); full
build-constraint evaluation (G27's own note -- resolving which
duplicate-ID copy a given build would actually keep, not just making
the choice deterministic).

## Round 16: G26/G27's own dedup caused a real regression -- an init()-only file dropped out of the init-override scan entirely

A seventh gin round, confirming G27-G30 each worked as designed, found
one genuine regression: X1 (the 404-body `init()` override) was now
missed in *every* link set, where it had been caught since G24. The
round's own root-cause diagnosis was exact: `initOverrideAssigns`
built its candidate file list from `ix.Symbols`, filtered to
`sym.Package`. Every `init()` function in a package shares the
identical generated ID `"pkg.init"` -- intentional, since Go allows
any number of them -- so G26/G27's own duplicate-ID dedup in
`finalize` collapses every one of them down to a single surviving
`Symbol`, keeping only the copy in whichever file sorts first by
path. A file holding *nothing but* an `init()` (gin's own
`zz_defaults.go`, no other declaration) then has no symbol of its own
left in `ix.Symbols` at all once its `init()` loses that tiebreak to
some other file's -- so the old file list silently dropped it, and its
own assignment went unscanned. This is exactly the failure mode G26
was written to prevent for the *build-tag* case (a losing copy's
edits going invisible) recurring through a different mechanism
(`init()`'s own many-per-package ID collision) that the fix never
considered: a build-tag duplicate genuinely is two variants of *one*
declaration, but multiple `init()` functions are not variants of
anything -- they are distinct, simultaneously-real functions that
Go's own dedup-worthy "same ID, same declaration" assumption does not
hold for at all.

**Work.** `initOverrideAssigns`'s candidate file list is no longer
derived from `ix.Symbols` (which can silently lose a file to the
dedup above); it now comes straight from `ix.files`, filtered to
every file sharing varID's own directory. A Go package is exactly one
directory (ignoring a same-directory external test package, whose own
init() cannot write to a bare identifier in the main package anyway,
so including its file in the scan is harmless -- it can never produce
a match), so matching by directory is exact, not a heuristic weaker
than the package-path match it replaces.

**Tests.**
`TestFingerprintInitOverridesFindsAssignmentInFileWithOnlyInit`
(`codeindex`) -- two files are set up to reproduce the exact
collision (`aaa_mode.go`'s empty `init()` wins the dedup tiebreak,
`zz_defaults.go`'s `init()`, holding the actual override, loses it),
confirmed to fail (the override invisible) without the fix.

Verified against the full suite, `-race` included, zero regressions.
**Consequences.** This closes the one regression Round 15's own fixes
introduced; nothing else from that round's ranked list (a swapped
implementation's own methods not shown to explain, a linked function
missed because a caller passes it as a func value, a two-level-deep
reference, coarse anchors flagging every requirement on one struct
literal, a field moved out of a literal with its value unchanged, a
rename-with-wrapper still flagging, whole-function links on `New`/
`Default`) has been attempted yet -- each is a real, separate finding,
not yet triaged against this project's own "missed drift first"
priority.

## Round 17: the rest of the seventh round's ranked list, four more real findings closed (G32-G35)

The same seventh round's own ranked list, worked in the order given.
Items 1 (the regression) and 3 (`sub_stmts` catching a later
reassignment) were already G31 and G25 respectively; the remaining
four are new work.

**G32. Explain still couldn't judge a swapped implementation.**
Detection already flagged `binding.JSON` as changed (G22); explain
showed only its new one-line construction
(`JSON Binding = laxJSONBinding{}`), never what `laxJSONBinding`
actually does, leaving the verdict stuck on `unsure`.

**Work.** A new `codeindex.Index.ValueTypeMethods(varID)` re-parses
the var's own file, extracts the type name its current value
constructs (a composite literal, directly or through one leading `&`
-- `laxJSONBinding{}` or `&laxJSONBinding{}` -- resolved against the
same package or, via `importedPackageNames`, a qualified one), and
returns every method declared on that type. `buildExplainInput` folds
these into `OldCode`/`NewCode` (via a shared `includeValueTypeMethods`
helper) at every place a var's own code is already shown: the linked
symbol itself, each `ChangedRefs` entry, and each newly-referenced
symbol (G28). Returns nil, no error, for anything that isn't a
composite literal with an explicit named type -- a bare identifier, a
function call, an elided-type literal -- nothing to resolve, not a
failure.

**Tests.** `TestValueTypeMethodsFindsMethodsOfComposteLitType`,
`TestValueTypeMethodsResolvesPointerLiteral`,
`TestValueTypeMethodsEmptyForNonCompositeLiteral`,
`TestValueTypeMethodsRejectsNonVar` (`codeindex`);
`TestExplainInputIncludesSwappedImplementationMethods` (`drift`, the
exact `TestCheckSymbolFlagsChangedCrossPackageReference` scenario,
through explain) -- confirmed, via a temporary revert, to fail
without the fix.

**G33. Recovery 503 (D6) was missed every round: a linked function's
real behavior lived in a parameter, fed in by a different, unlinked
caller.** `CustomRecoveryWithWriter`'s own body only ever calls its
own `handler` parameter; it never names `defaultHandleRecovery`, the
function `RecoveryWithWriter` actually passes in. `ReferencedSymbols`
only ever looks forward (what a symbol's own body names); this needed
the reverse direction -- who calls IN to this symbol, and what do they
hand it.

**Work.** A new `codeindex.Index.FuncArgReferences(symbolID)` scans
every file in `symbolID`'s own directory for a call site whose callee
is `symbolID`'s own bare name, and collects every bare-identifier
argument that names a package-level func -- same-package only, every
argument position checked (not only ones provably function-typed;
this project avoids `go/types` throughout, and a bare identifier
naming a package-level func, passed into a call to `symbolID`, is
specific enough on its own). Folded directly into `ReferencedSymbols`
itself (for a plain `func` only, not a method, whose call sites are
selectors, not bare names) via a small `mergeSymbolSets` helper, so it
flows automatically into `RefFingerprints`, `ChangedRefs`, and
explain's own newly-referenced-symbol handling with no further
plumbing.

**Tests.** `TestFuncArgReferencesFindsFunctionPassedAsValue`,
`TestFuncArgReferencesIgnoresNonFuncArgs`,
`TestFuncArgReferencesRejectsMethod`,
`TestReferencedSymbolsIncludesFuncArgReferences` (`codeindex`);
`TestCheckSymbolFlagsChangedFuncArgReference` (`drift`, end to end) --
confirmed, by deleting the new file entirely, that the test suite does
not even compile without it.

**G34. Two calls down (H2b) was missed every round: a changed value
sat below a reference's own reference.** `jsonBinding.Bind`'s own body
calls `decodeJSON`; `decodeJSON` calls `validate`, where the real
change was. `ReferencedSymbols` only ever followed one level.

**Work.** A new `extendOneLevelDeeper(rootID, level1)` adds, to a
one-level reference set, each of those references' own one further
level (via the raw one-level matcher directly, never through
`ReferencedSymbols` itself, which would recursively re-expand its own
result every call and never terminate on a cyclic call graph) --
`rootID` excluded even if a depth-2 path cycles back to it. Wired into
all three of `ReferencedSymbols`/`InRange`/`InField`. Fingerprint
tracking only, deliberately: this widens what `RefFingerprints`/
`ChangedRefs` follows (so detection catches a depth-2 change), but a
presentation layer still only narrows `OldCode`/`NewCode` to
depth-1 references -- showing code several calls removed from the
actual linked symbol has diminishing relevance the deeper it goes, and
no `--explain` changes were needed for this: the generic
`changedReferences` loop over `RefFingerprints` already covers
whatever is in that map, regardless of how it got there.

**Tests.** `TestReferencedSymbolsFollowsOneMoreLevel`,
`TestReferencedSymbolsStopsAtTwoLevels` (the control: depth 3 is NOT
followed), `TestReferencedSymbolsDepthTwoExcludesCycleBackToRoot`
(`codeindex`); `TestCheckSymbolFlagsChangedDepthTwoReference` (`drift`,
end to end, confirming no `drift.go` change was needed at all).

**G35. Coarse anchors flagged every requirement on the same struct
literal.** Several requirements all anchored (via `sub_stmts`) to
gin's own `New` flagged on *any* field's own change, since `sub_stmts`
cannot separate one field from a sibling set by the same statement.
Unlike G32-G34, this one is a real design tradeoff, not a mechanical
bug -- asked of the user directly before writing any code: auto-
narrowing by matching a requirement's own text against field names
risks narrowing to the *wrong* field, silently dropping the real one,
a false negative. The user chose "auto-narrow only when unambiguous."

**Work.** `link.Fill` gained a `reqs []store.Requirement` parameter
(both call sites, `link.go` and `accept.go`, now pass `b.reqs`) so it
can see a requirement's own text at all. When a `sub_stmts` range sets
more than one struct field (`codeindex.Index.FieldNamesInRange`, a
thin exported wrapper over the existing `fieldNamesSetIn`) and no
`sub_field` was given, `bestMatchingField` checks whether exactly one
field's own camelCase words (skipping a short stopword list -- "by",
"of", "to", ... -- that would otherwise match almost any text by
coincidence) all appear in the requirement's text or quote. Exactly
one qualifying field auto-narrows (falls through to the existing
`SubField` resolution code, as if the agent had supplied it); zero or
more than one leaves the ref at its coarser `sub_stmts` anchor,
unchanged -- never a guess among several candidates.

**Tests.** `TestFillAutoNarrowsSubStmtsToSubFieldWhenUnambiguous`;
`TestFillDoesNotAutoNarrowWhenNoFieldClearlyMatches` and
`TestFillDoesNotAutoNarrowWhenBothFieldsMatch` (the two ambiguous
controls) (`link`).

G32-G35 all verified against the full suite, `-race` included, zero
regressions. **Consequences.** Of the seventh round's full ranked
list, only the explicitly-deferred "smaller noise" bucket remains
untouched: a field moved out of a literal with its effective value
unchanged still flags (fingerprinting every assignment expression
combined, not the last/effective one); a rename behind a wrapper
still reports `changed` even though explain now correctly says
`still_matches` for it; and the two whole-function links on `New`/
`Default` flag on any edit to that function, the same coarse-anchor
shape G35 just fixed for narrower links, not yet applied there.

## Round 18: the "smaller noise" bucket closed (G36-G38)

The user asked for the three remaining items directly: "fix the
remaining smaller-noise items too."

**G36. A field moved entirely out of its struct literal, same
effective value, still flagged.** `selectField` required the field to
be a literal key somewhere; a field kept only by a plain assignment
(no literal key at all) errored, and `checkSymbol` treats any error
here as `changed`, regardless of whether the effective value actually
moved. Separately, `FingerprintField`/`FingerprintRange` combined
*every* assignment's own value into one hash, so even with the field
still present in its literal, the field's own fingerprint was
sensitive to how many assignments existed, not just what the final
one said -- a field with a redundant, value-preserving override added
or removed would spuriously flip the result.

**Work.** `selectField`'s zero-literal-match case no longer errors
outright: if `fieldOverrideAssigns` finds at least one plain
assignment to the field, it returns a nil `*ast.KeyValueExpr` and no
error (every caller already tolerates this). `FingerprintField` now
hashes only the *last* assignment's own value (the literal's, if there
are no overrides, else the last override's) -- the effective value,
not a combination of every one. `FingerprintRange` keeps the selected
statements' own text always hashed in full (that is what `sub_stmts`
anchors), but its own override-folding (beyond that anchored text)
switched to the same last-wins rule via a new `lastOverrideStmtsFor`,
kept deliberately separate from the existing `overrideStmtsFor`
(reference *discovery*, via `ReferencedSymbolsInRange`, still scans
every override -- excluding an earlier one there risks missing a
genuine reference it names, a false negative this project never
trades away just to match the fingerprint's own narrower question).
`FieldLines` falls back to the last override's own location when
there is no literal key to point at.

**Tests.**
`TestFingerprintFieldIgnoresLiteralValueWhenAnUnconditionalOverrideWins`
(the old assertion, now inverted -- a prior round's test asserted the
literal's value always mattered; it does not, once an unconditional
override always wins),
`TestFingerprintFieldChangesWithLiteralValueWhenNoOverride` (the
control),
`TestFingerprintFieldFollowsAFieldMovedEntirelyOutOfItsLiteral`,
`TestFingerprintFieldErrorsWhenFieldHasNoLiteralAndNoOverride` (the
control: nothing at all sets the field),
`TestFingerprintRangeIgnoresARemovedOverrideWithTheSameEffectiveValue`
(`codeindex`);
`TestSubFieldStableWhenFieldMovesOutOfLiteralWithSameEffectiveValue`,
`TestSubFieldFlagsWhenFieldMovesOutOfLiteralWithDifferentValue` (the
control) (`drift`, end to end) -- confirmed, via a temporary revert,
to fail without the fix.

**G37. A rename behind a wrapper still reported `changed`.** A linked
function renamed into a thin wrapper, with its real logic moved
verbatim into a brand new function it now calls, kept its own ID (so
the existing `ByFingerprint`-based move detection, which only fires
when a ref's own ID disappears, never applied) but its own text
genuinely changed (to the wrapper call) -- a real content change by
the letter of the rule, but not in spirit: `--explain` already judged
it `still_matches`.

**Work.** A new `codeindex.Index.WrapperTarget(symbolID)` reports
whether `symbolID`'s own current body is exactly one statement that
calls another same-package func or method (directly, as a return
value, matched by bare name the same way `ReferencedSymbols` itself
resolves a same-package call -- ambiguous between two same-named
methods counts as no match, never a guess). `checkSymbol`'s own
fingerprint-mismatch case now checks this before settling on
`changed`: if the wrapper's target exists and that target's *current*
fingerprint equals the ref's own *baseline* fingerprint, the symbol
reports `moved` to that target instead -- the exact same shape as a
disappeared-ID move, just reached through a different path. Scoped to
a true one-statement wrapper only; any more in the body and it is
reported `changed` as usual, since its own text then carries more
than delegation.

**Tests.** `TestWrapperTargetFindsReturnedCall`,
`TestWrapperTargetFindsBareCall`, `TestWrapperTargetFindsMethodCall`,
`TestWrapperTargetRejectsMoreThanOneStatement`,
`TestWrapperTargetRejectsNonCallBody`,
`TestWrapperTargetRejectsAmbiguousMethodName` (`codeindex`);
`TestRenameBehindWrapperIsMoved`,
`TestChangedWrapperBodyIsNotMisreadAsMoved` (the control: a wrapper
whose target's current body is genuinely different, not a rename)
(`drift`, end to end) -- confirmed, by deleting `wrapper.go` entirely,
that the test suite does not even compile without it. One pre-
existing test's own fixture (`TestExplainInputIncludesNewlyReferencedSymbol`)
collided with this new mechanism by coincidence -- its `Login`
function's trivial original body (`return true`) happened to share a
fingerprint with the new `Helper` it was refactored to call, reading
as a rename when the test meant to exercise an unrelated gap. Fixed
by giving `Login`'s own original body distinct content, the same kind
of fixture-collision fix a `RateLimit`/`Register` pair needed earlier
in this project for the identical reason.

**G38. Whole-function links on `New`/`Default`-style constructors
flagged on any edit to them.** The same coarse-anchor shape G35 fixed
for `sub_stmts`, one level coarser: a requirement linked to the whole
symbol (neither `sub_stmts` nor `sub_field` given) has no way to say
it only concerns one particular statement.

**Work.** A new `codeindex.Index.StatementCallNames(symbolID)` maps
each of a function's own top-level statements that is (or returns, or
assigns from) a call to that call's own bare callee name and 1-indexed
position -- excluding any name used by more than one statement
(ambiguous, never a guess at which one). `link.Fill` gained a parallel
whole-symbol auto-narrow: when neither `sub_stmts` nor `sub_field` was
given and the requirement's own text unambiguously names exactly one
such call, the link narrows to just that one statement (via the
existing `sub_stmts` machinery), exactly as if the agent had supplied
it. `bestMatchingField` (G35) was renamed `bestMatchingName` and its
stopword list likewise, since it is now the shared matcher for both a
struct field's name and a statement's own call name, not field names
specifically.

**Tests.** `TestStatementCallNamesFindsEachKind`,
`TestStatementCallNamesExcludesAmbiguousRepeatedName`,
`TestStatementCallNamesEmptyForNoCalls` (`codeindex`);
`TestFillAutoNarrowsWholeSymbolLinkToOneStatementWhenUnambiguous`,
`TestFillDoesNotAutoNarrowWholeSymbolLinkWhenNoCallClearlyMatches`,
`TestFillDoesNotAutoNarrowWholeSymbolLinkWhenAgentGaveSubStmts` (`link`)
-- confirmed, by deleting `statementcalls.go` entirely, that the test
suite does not even compile without it.

G36-G38 all verified against the full suite, `-race` included, zero
regressions. **Consequences.** Every item from the seventh gin
round's own ranked list is now closed. What remains open: the
standing design question from Round 13 (a `partial` requirement
reading as "drifted" on any edit, whether or not the edit touches the
actual gap the agent flagged), and the two items held at the user's
own direction (the NG-1 relink hint's noise; full build-constraint
evaluation).

## Round 19: the two biggest false-alarm sources, fixed for good (G39-G40)

An eighth gin round found every prior fix held, but surfaced 105
false alarms across every link style -- the report's own analysis
named two causes responsible for roughly 80 of them, and asked for
those fixed first, "for good."

**G39. Depth-2 refs (G34) duplicated every requirement linked to a
hub function's own change.** `handleHTTPRequest` calls
`redirectTrailingSlash` and `redirectFixedPath` (level 1), both of
which call `redirectRequest` (level 2) -- but `redirectTrailingSlash`
is itself FR-1's own direct link. Every OTHER requirement linked to
`handleHTTPRequest` (FR-2, FR-3, FR-5) following depth-2 through that
bridge just duplicated a change FR-1 already correctly reported, on
every redirect-related edit. The same shape hit `Abort`/`abortIndex`
(FR-7/FR-8 duplicating FR-6's own report) and `Logger`/
`validateHeader` (FR-9 duplicating FR-11's).

**Work.** `codeindex.Index.extendOneLevelDeeper` gained an `exclude
map[string]bool` parameter: a level-1 bridge symbol whose ID is in
`exclude` is still included as an ordinary level-1 reference, but
depth-2 expansion never follows through it. Exposed via a parallel
`ReferencedSymbolsFiltered` (and `InRange`/`InField` counterparts)
alongside the existing, unfiltered `ReferencedSymbols` -- only two
real call sites in the whole codebase needed to switch (both named
`referencedSymbolsFor`, in `link/validate.go` and `drift/ack.go`),
so the public, unfiltered API stayed untouched for every other
caller. `link.Fill` builds the exclusion set from every symbol any
item in the current batch directly implements; `drift.Ack` builds it
from the whole approved link set (it already has every item, not
just one batch's); `drift.ExplainReport` builds the same set once per
doc and threads it into `buildExplainInput`'s own "newly referenced
symbol" diff (G28), so that diff never treats an excluded bridge's
own depth-2 symbol as newly referenced just because it was
deliberately left out of `RefFingerprints`, not genuinely new.

**Tests.** `TestReferencedSymbolsFilteredExcludesOwnedBridge`
(`codeindex`); `TestCheckSymbolDoesNotDuplicateChangeThroughOwnedBridge`
(`drift`, end to end, two requirements, confirming FR-1-shaped still
flags while FR-2-shaped does not) -- confirmed, via a temporary
revert, that the whole package fails to even compile without it (the
explain-input signature change ripples through every test calling
`buildExplainInput`).

**G40. Coarse-anchor auto-narrowing (G35, G38) missed most of its own
targets.** `bestMatchingName`'s "every word must match" rule, and
`splitCamelWords`'s lower-to-upper-only boundary, failed on five of
gin's own links: `secureJSONPrefix` split into `["secure",
"jsonprefix"]` (an acronym run never separated at all);
`HandleMethodNotAllowed` and `UnescapePathValues` each had one word
missing from otherwise-clear requirement text; `Default`'s own
"install the middleware" requirement named `Logger` and `Recovery`,
arguments to the `Use(...)` call, not `Use` itself.

**Work.** `splitCamelWords` now also splits before an acronym run's
own LAST letter when a new, differently-cased word follows
(`"JSONPrefix"` -> `"JSON"` | `"Prefix"`) -- detected as: current
rune upper, previous rune ALSO upper (so we are inside a run), next
rune lower (so a new word starts here). `bestMatchingName` was
rewritten from "exactly one name has every word present" to "the
name with the single highest share of its own words present, as
long as that share clears two thirds and strictly beats every other
candidate's own share" -- a tie for the top share, or nothing
clearing the minimum, both still report no match, the same never-
a-guess rule as before, just scored rather than binary.
`codeindex.Index.StatementCallNames` (G38) now also collects, for
each call statement, any of that call's own arguments that are
themselves a bare identifier or a nested call -- `Logger` and
`Recovery` become candidate names for the SAME statement `Use`
already is, not just `Use` itself.

**Tests.** `TestSplitCamelWordsSplitsAcronymRuns`,
`TestBestMatchingNameAllowsPartialMatchAboveThreshold`,
`TestBestMatchingNameAllowsFR5StyleMatch`,
`TestBestMatchingNameRejectsPartialMatchBelowThreshold` (the
control), `TestBestMatchingNamePicksTheUniqueHighestScoreOverAPartialOne`,
`TestFillAutoNarrowsSubFieldWithAcronymName` (end to end) (`link`);
`TestStatementCallNamesIncludesCallArgumentNames`,
`TestStatementCallNamesIncludesBareIdentifierArguments` (`codeindex`);
`TestFillAutoNarrowsWholeSymbolLinkByCallArgumentName` (`link`, end
to end) -- confirmed, via a temporary revert (and, for the
`codeindex` half, a full delete), that the suite fails without it.

G39-G40 verified against the full suite, `-race` included, zero
regressions. **Consequences.** The report's own estimate was that
these two causes accounted for roughly 80 of 105 false alarms;
neither fully eliminates every one on its own (the report's own
"smaller noise" items -- O-2's own `Handlers`-field narrowing, needing
either a literal-value match against quoted text or a link-prompt
change; a parse error marking every requirement in the broken file
changed rather than "unknown"; a pure rename with no wrapper (`H4`)
still flagging `FR-1`; the relink hint's own noise -- remain open,
not attempted here). Full writeup covers only the two causes the
user asked to fix first.

## Round 20: the rest of the eighth round's "smaller noise" bucket (G41-G43)

The user asked for the remaining three items directly: "fix the
remaining smaller-noise items too."

**G41. A broken build's parse error piled "changed" onto every OTHER
requirement that merely referenced something in the same file.** The
directly-affected symbols already reported correctly (`missing` with
their own `parse_error`); the problem was every reference INTO that
file, from a requirement linked elsewhere, showing a second, unrelated
"changed" with no new information -- `changedReferences`'
disappeared-ID branch could not tell "genuinely deleted" from "its
whole file just will not parse right now."

**Work.** `store.SymbolRef` gained `RefFiles map[string]string`, the
same keys as `RefFingerprints`, each mapped to that referenced
symbol's own file at the time the ref was filled or acked (`link.Fill`
and `drift.Ack` both populate it the same way they already populate
`RefFingerprints`, from the same `codeindex.Symbol` values). When a
referenced ID no longer resolves, `changedReferences` now checks
`parseErrorFor(ref.RefFiles[id], ix)` (the same helper `checkSymbol`
already uses for a directly-missing symbol) before counting it as
changed -- a parse error there means nothing reliable can be said
either way, so it is skipped, not flagged.

**G42. A pure rename, with no wrapper, still reported `changed`.**
G37 (Round 18) only recognized a rename hidden behind a thin,
one-statement wrapper. A REFERENCE renamed with an identical body,
reached only through `FuncArgReferences`' own reverse scan (so the
CHECKED symbol's own text never mentions it by name at all, isolating
this from any change to the checked symbol's own fingerprint),
disappeared from `RefFingerprints` and was unconditionally treated as
changed.

**Work.** The same `changedReferences` change as G41 also checks
`ix.ByFingerprint(oldFP)` for a disappeared reference: exactly one
current symbol sharing its old fingerprint means it moved or was
renamed with an identical body, not deleted, so it is skipped too --
the same reasoning `WrapperTarget` and a linked symbol's own
disappeared ID already use, just applied to a *reference*, not the
linked symbol itself.

**Tests (G41/G42 together, since both are the same function's own
new behavior).**
`TestChangedReferencesDoesNotFlagARenamedReferenceWithSameBody`,
`TestChangedReferencesStillFlagsADisappearedReferenceWithADifferentBody`
(the control -- a genuine deletion, nothing sharing its fingerprint,
still flags),
`TestChangedReferencesSkipsADisappearedReferenceWhoseFileFailedToParse`
(`drift`, all three end to end) -- confirmed, via a temporary revert,
that the first and third fail with the exact old symptom (`got
changed, want ok`) without the fix.

**G43. O-2's own narrowing: a requirement quoting a field's VALUE,
never its name.** `bestMatchingName` (G40) scores a field's own
*name*; "no middleware attached" (or gin's own `secureJSONPrefix`
default, `"while(1);"`, quoted without ever saying "secure" or
"prefix") names nothing a camelCase split could ever find.

**Work.** A new `codeindex.Index.FieldValue(symbolID, field)` returns
the exact current source text of a field's own effective value (the
same expression `FingerprintField` already hashes -- the last
override, if any, else the literal's own value). A new
`bestMatchingFieldByValue`, tried only as a FALLBACK once
`bestMatchingName` itself finds no unambiguous name match, checks
whether exactly one field's own value (Go string quotes stripped, at
least 3 characters) appears in the requirement's text. Deliberately
does NOT solve O-2 itself: "no middleware attached" quotes no literal
value at all (the `Handlers` field is not even set in the literal, so
it is not even a candidate `FieldNamesInRange` returns) -- the
report's own analysis already named this as needing either a
different narrowing approach entirely or a link-prompt change, not
this mechanism; `FieldValue` only helps a requirement that DOES quote
an actual value, gin's own `secureJSONPrefix` case being the
motivating one.

**Tests.** `TestFieldValueReturnsTheLiteralsOwnValue`,
`TestFieldValueReturnsTheLastOverridesValue` (`codeindex`);
`TestFillAutoNarrowsSubFieldByQuotedValue` (`link`, end to end) --
confirmed, by deleting the fix, that the whole `link` and `codeindex`
packages fail to even compile without it.

G41-G43 all verified against the full suite, `-race` included, zero
regressions. **Consequences.** Every item from the eighth gin
round's own ranked list is now addressed except O-2's own narrowing
(explicitly out of scope for `FieldValue`, confirmed by the report's
own analysis) and the relink hint's own noise (held at the user's own
direction since Round 7). What remains open: the standing Round 13
design question (a `partial` requirement reading as "drifted" on any
edit); O-2's own narrowing; the NG-1 relink hint; full build-
constraint evaluation.

## Round 21: a ninth gin round's six non-false-alarm findings (G44 first)

The same report that produced Rounds 19-20's 105 false alarms also
named six separate findings -- a real missed drift, two CLI/UX gaps,
a relink-hint pair (over- and under-firing), and explain-prompt noise.
The user asked for all six fixed, starting with the missed drift.

**G44 (H9). A new, uncovered symbol that plainly matches a stated
non-goal got no stronger signal than any other omission.** `findOmissions`
(G16) already flagged a new rate limiter as `omitted` -- new exported
code nothing in the spec acknowledges -- but never compared it against
NG-2's own text ("no per-IP rate limiting"), even though the symbol's
own name and doc comment named the exact thing the non-goal ruled out.
Nothing in this project had ever compared new code's own text against
a requirement's text at all; `RelevantPackages`/`Outline` only ever
score a *requirement* against *packages*, during linking, never the
reverse.

**Work.** A new `codeindex.SymbolRelevance(ix, sym, text)` exposes the
same idf-weighted word-overlap scorer (`scoreSymbol`) `RelevantPackages`
already uses per-package, but for one symbol against one piece of free
text. `OmittedSymbol` gained `PossibleNonGoal string`: `findOmissions`
now takes the doc's own current non-goal requirements (`nonGoalsIn`,
filtering `curReqs` by `Kind == "nongoal"`) and, for each found
omission, calls new `possibleNonGoal`, which scores it against every
non-goal and returns the one whose text scores strictly higher than
every other -- a tie, or no overlap at all (score 0), returns "" rather
than guessing, the same rule `bestMatchingName` (G40) already follows
for field names. `cmd/specpin/verify.go`'s `printOmitted` appends
`(may violate non-goal <ID>)` to an individual (non-collapsed) omitted
line when set; a collapsed group (more than `omittedGroupThreshold`
symbols from one file) is left alone, since it is already a summary,
not a per-symbol line.

Deliberately scoped to *non-goals*, not every requirement: a non-goal
is the one kind of requirement where "new code nothing links to"
*itself* can be the actionable signal (the point of a non-goal is that
nothing should implement it), where for an outcome/functional
requirement new uncovered code is just as likely unrelated work as a
missed link.

**Tests.** `TestSymbolRelevanceScoresOverlapWithFreeText` (`codeindex`);
`TestOmissionFlagsPossibleNonGoalViolation`,
`TestOmissionLeavesPossibleNonGoalEmptyWithoutOverlap` (`drift`);
`TestVerifyAnnotatesOmittedSymbolWithPossibleNonGoal` (`cmd/specpin`,
end to end) -- confirmed, via a temporary revert of the non-test
changes, that all four fail (two with a compile error, two with the
exact old "generic omission, no non-goal named" symptom) without the
fix, and pass with it.

**G45. `specpin verify`'s exit code could not tell "nothing new
happened" from "a baseline's own pre-existing gap."** gin's own
baseline already carries two `partial` and one `not_implemented`
requirement -- ordinary, already-approved gaps, not new drift -- but
`NeedsAttention` counts both toward the same non-zero exit code
`changed`/`moved`/`missing`/`stale` use. Every run, clean or
genuinely drifted, exited 3 either way, so CI could never gate on
"did anything change" at all.

**Work.** A new `Summary.DriftOnly()` counts only
`changed`/`moved`/`missing`/`stale`/`omitted`, deliberately excluding
`partial`/`not_implemented` (an already-known, on-record gap, not
something that changed). `specpin verify` gained `--fail-on`, one of
`"attention"` (default, `NeedsAttention`, unchanged from before) or
`"changed"` (`DriftOnly`) -- an explicit opt-in, not a change to the
existing default, since both known-gap statuses are still a real
finding worth surfacing by default; a CI pipeline that specifically
wants "only tell me about new drift" now has a way to ask for exactly
that instead of either accepting permanent non-zero exits or losing
the partial/not_implemented signal altogether.

**Tests.** `TestDriftOnlyIgnoresPartialAndNotImplemented`,
`TestDriftOnlyCountsRealDrift` (`drift`, direct `Summary` values, no
fixture needed);
`TestVerifyFailOnChangedIgnoresPreexistingPartialAndNotImplemented`,
`TestVerifyFailOnChangedStillFlagsRealDrift`,
`TestVerifyFailOnRejectsUnknownValue` (`cmd/specpin`, end to end) --
confirmed, via a temporary revert, that the `drift` tests fail to
compile and the two behavioral `cmd/specpin` tests fail with the exact
old symptom (exit 3 regardless, or an undefined flag) without the fix.

**G46. The relink hint fired on almost every verify, and missed the
one case it most needed to catch.** Two matched findings from the
same report, both about the same signal. Over-firing: the hint used
to fire for EVERY `not_implemented` requirement in a doc the moment
ANY sibling's linked file changed at all, with no check that the
change had anything to do with that particular requirement -- a real
field test found this fired on 13 of 18 scenarios, common enough that
a person learns to ignore it outright. Under-firing: with agent-view
links, a gap closed entirely by brand-new code nothing had ever
linked to (an `init()` rewriting a 404 body) got no hint at all,
since the old check only ever looked at files a sibling requirement
had already linked to -- new, unlinked code was invisible to it by
construction.

**Work.** The old per-doc "any linked file changed" boolean is gone.
`fillBlame` now checks each `not_implemented` requirement
individually against two new functions, either of which sets
`RelinkHint`: `relinkHintFromChangedSiblingSymbol` walks every sibling
requirement's own linked symbols, and for one in a file that changed,
re-looks it up in the current index and scores it
(`codeindex.SymbolRelevance`, G44's own scorer) against the
not_implemented requirement's text -- a real (idf-weighted) shared
word, not just "a file changed," is now required.
`relinkHintFromOmittedSymbol` does the same against every symbol in
`DocReport.Omitted` (already computed earlier in `checkDoc`, before
`fillBlame` runs) -- the fix for the under-firing case, since an
omitted symbol by definition includes code nothing links to at all.
The now-unused `linkedFiles` aggregate map (nothing read it once both
new functions walk `dr.Requirements`/`dr.Omitted` directly) was
removed along with the old boolean.

Three existing fixture requirement texts ("A thing is checked." /
"Another thing is checked.") shared no real word with their own
linked symbol (`Check`) at all under the new, stricter rule -- they
happened to pass before only because the old check never looked at
word overlap in the first place. Reworded to literally mention `Check`
in both, which doubled as fixing an unrelated M7 batching pitfall this
file hadn't hit before: once one requirement's text became more
relevant to package `x` than the other, `batchRequirements` split them
into separate batches, which this file's single fixed-reply `setup()`
cannot handle (the same pitfall G39's own test-writing hit).

**Tests.** `TestRelinkHintWhenSiblingFileChanges`,
`TestNoRelinkHintWhenNoSiblingFileChanges`,
`TestNoRelinkHintWhenUnrelatedFileChanges` (existing, reworded for the
stricter rule), plus two new:
`TestNoRelinkHintWhenChangedSiblingSymbolSharesNoWords` (the
over-firing fix -- a sibling file change with zero word overlap no
longer hints) and
`TestRelinkHintFromOmittedSymbolMatchingNotImplementedText` (the
under-firing fix -- brand-new, entirely unlinked code that matches the
gap's own text now hints) (`drift`); `TestRelinkHintSuggestsRelinkNotOnlyChanged`
(`cmd/specpin`, reworded, end to end) -- confirmed, via a temporary
revert, that the two new tests fail with the exact old symptom
(hinted when it shouldn't, didn't hint when it should).

**G47. Explain-prompt noise: duplicate blocks, unlabeled single
lines, and a middle function dropped from a call chain entirely.**
The last three findings, all in `buildExplainInput`'s own
`OldCode`/`NewCode` assembly, none of them wrong verdicts (the
report's own words: "verdicts were still right") but all three making
a longer chain harder for the agent, or a person reading the prompt,
to follow correctly.

X4: two linked symbols whose current values both construct the same
concrete type (`jsonBinding`, gin's own case) each independently
triggered `includeValueTypeMethods`, which has no memory of what any
other call already added -- the same method's source shown to the
agent twice, with nothing distinguishing the two copies.

X17: an override statement
(`FieldOverrideSource`/`RangeOverrideSource`/`InitOverrideSource`'s
own source -- a bare `x.field = value` line) was appended as-is.
Unlike a whole function body, which is self-describing via its own
`func ...` line, a bare statement floating among full function bodies
has nothing saying which symbol it belongs to.

H2b: `buildExplainInput`'s own reference loop treated "known in
`RefFingerprints`" as synonymous with "already shown" -- true for an
entry also in `ChangedRefs` (rendered explicitly, old and new), false
for one that is merely unchanged. An unchanged middle function in a
two-step call chain (`Bind` calls `decodeJSON` calls `validate`;
`validate` is the depth-2 reference that actually changed) is known
but never in `ChangedRefs`, so the old code silently dropped it from
both `OldCode` and `NewCode` -- the agent saw `Bind`'s own code and
`validate`'s new code, but never `decodeJSON`, the connective call
that makes the chain comprehensible at all.

**Work.** `buildExplainInput`'s `ChangedRefs` loop now records every
ID it renders in a new `renderedRefIDs` set. The later reference loop
(over `referencedSymbolsFor`'s result) skips an ID only if it is in
that set; an ID that is merely *known* (in `RefFingerprints` but not
rendered) is now shown once, current side only, via a new
`labelContext` wrapper naming it `"<id> (unchanged, shown for
context -- part of the call chain)"` -- the H2b fix. A new
`labelOverride` wrapper (`"<id> (overridden elsewhere in the same
function)"`) is applied at all six override-append sites (old/new
sides of `SubField`, `SubStmts`, and `init()` overrides) -- the X17
fix. `oldParts`, `newParts` and `idents` are each run through a new
`dedupeStrings` (exact-text, order-preserving) right before the final
join -- the X4 fix, general enough to catch any future duplicate
path, not just the `ValueTypeMethods` one that motivated it.

Deliberately deduped by exact text, not by symbol ID: several append
sites above never tracked which symbol produced which block, so
retrofitting per-block ID tracking everywhere would have been a much
larger change for the same result -- two genuinely different symbols
that happen to share byte-identical source is the same
false-positive-over-false-negative tradeoff this project already
accepts elsewhere (fingerprint collisions, G26's own duplicate-ID
case).

**Tests.** `TestBuildExplainInputIncludesUnchangedMiddleFunctionAsContext`,
`TestBuildExplainInputDedupesRepeatedValueTypeMethodSource`
(`references_test.go`, new); `TestExplainInputIncludesFieldOverride`
(`subfield_test.go`, existing test, two new assertions for the label)
-- confirmed, via a temporary revert, that all three fail with the
exact old symptom (middle function missing entirely, a method's
source counted twice, no label present).

G44-G47 all verified against the full suite, `-race` included, zero
regressions. **Consequences.** All six non-false-alarm findings from
the ninth gin round are now closed. G46's own relevance-scoring also
resolves the long-held NG-1 relink-hint item (Round 7's "smaller,
related observation" -- "scoped to any sibling's linked file
changed, not relevance-scored," held at the user's own direction ever
since): that is exactly what G46 added, so it moves from held to
closed. What remains open: the pre-existing `partial`-reads-as-
drifted design question (Round 13); O-2's own field-absence narrowing
(Round 20); full build-constraint evaluation (still held at the
user's own direction -- a separate, larger feature).

## Round 22: a regression -- G40's own narrowing fix now hides real drift (G48)

A re-run against gin (HARDER6) found G38/G40's own statement-narrowing
had gotten LOOSE enough to actively hide real drift: five of six
probe drifts, and one item from the old 20-case set (H1, the 405
body text), went from caught (HARDER5) to missed. The report ranked
this first, above every false-alarm count in the same run, calling it
out explicitly: "the fix now hides real drift." Asked which of two
fix strategies to use (tighten the match's own specificity, or
restrict narrowing to if/switch conditions only); the user chose the
former.

**Root cause.** `bestMatchingName`'s own word-count ratio
(`nameMatchMinRatio`, G35/G40) has no notion of how SPECIFIC a word
is -- a one-word candidate name whose entire word set is a single
generic term satisfies "two-thirds of this name's own words appear in
the text" (ratio 1.0) just as completely as a five-word name sharing
four genuinely specific ones. In gin's `handleHTTPRequest`, the
`http` in `http.StatusNotFound` (collected as a candidate name by
G40's own argument-name matching) is common enough to appear in
nearly every requirement's own text and nearly every HTTP-handling
symbol's own name -- so FR-2, FR-3 and FR-5, three requirements about
three different statements, all matched it and all narrowed to the
exact same wrong statement (the function's own catch-all 404 call),
silently dropping the 405 block, the 404 path, and the unescape
logic each one actually needed watched.

**Work.** A new `codeindex.Index.IDF(w)` exposes the same per-word
idf weight `scoreSymbol`/`SymbolRelevance` (G44) already sum across a
whole symbol's words, for one word on its own. `bestMatchingName`
gained a second requirement, on top of `nameMatchMinRatio`: at least
one matched word must clear a new `nameMatchMinWordIDF` (1 -- idf's
own mathematical floor, meaning the word appears in at least half of
the repository's own symbols). A candidate whose only matched words
all sit at that floor no longer qualifies at all, regardless of its
own ratio. `bestMatchingName` itself now takes `*codeindex.Index` (it
needed none before); both call sites in `Fill` already had one in
scope.

Chosen over the report's other proposed fix (restricting G38/G40
narrowing to if/switch conditions only) because it is additive to the
existing scoring rather than replacing it, keeps every narrow that is
genuinely specific (including gin's own `FR-3`, a plain call
statement, which the if/switch-only alternative would have stopped
narrowing at all), and reuses the same idf infrastructure G44/G46
already rely on rather than introducing a second, differently-shaped
rule.

**Tests.** `TestBestMatchingNameRejectsGenericWordOnlyMatch`
(`link`, direct) -- a one-word candidate whose only word sits at
idf's own floor no longer matches. `TestFillDoesNotNarrowToAGenericSharedWordAcrossStatements`,
`TestFillStillNarrowsToASpecificStatementAmongTheSameCandidates`
(`link`, end to end via `Fill`) -- reproduce the exact gin shape (one
function, three statements, a generic shared word padded to idf's own
floor across several unrelated symbols) and confirm the generic-only
requirement no longer narrows while the genuinely specific one still
does. The four existing direct `bestMatchingName` unit tests were
updated to build and pass a small fixture `*codeindex.Index` (the
function's own signature changed); all four still pass unmodified in
substance. Confirmed, via a temporary bypass of just the new idf
check (not the whole diff), that the regression tests fail with the
exact old symptom (narrowed when they should not) before the fix and
pass after.

Full suite and `-race` green, zero regressions, including every
existing G35/G38/G40 narrowing test. **Consequences.** The regression
is closed. Note on the HARDER6 report itself: it was built against
`23a73e5` (G41-G43), BEFORE G44-G47 existed -- its own "H9 unchanged,"
"exit code unchanged," "relink hint noise unchanged" findings predate
those fixes entirely and say nothing about whether G44-G47 actually
addressed them; they are not a re-confirmation one way or the other.
Still open, not attempted this round: O-1/O-2 still whole-function-
linked against gin (G40's own argument-name matching was expected to
narrow `O-1` to `Use(Logger(), Recovery())` and did not, per the
report; root cause untraced); FR-5's own two-thirds-floor edge case
with corrected links; the X14 rename still costing one explain call;
the duplicate `redirectRequest` block in explain output for X17/X18 (a
different duplicate than G47's own `ValueTypeMethods` case, not yet
deduped). A fresh gin run against this fix (and against G44-G47) would
settle what, if anything, of the report's "unchanged" list is still
actually open.

## Round 23: O-1's own "Use" narrowing, traced and fixed (G49)

The user asked directly to fix "O-1/O-2 not narrowing to the Use
statement," naming Round 22's own open item ("I expected G40's
call-argument matching to narrow O-1 to the Use(Logger(), Recovery())
statement. It didn't, and I didn't trace why").

**Root cause, traced.** `Default`'s own body (`debugPrintWARNINGDefault();
engine := New(); engine.Use(Logger(), Recovery()); return engine`)
gives `StatementCallNames` five candidate names:
`debugPrintWARNINGDefault` (statement 1), `New` (statement 2, the
assignment's own call), and `Use`/`Logger`/`Recovery` (all three on
statement 3 -- `Use` as the call itself, `Logger`/`Recovery` as its
own call arguments). Gin's own "default middleware" requirement names
BOTH `Logger` and `Recovery`, not just one -- both score an identical,
fully-qualifying ratio. The old `bestMatchingName` picked the best-
scoring NAME among all candidates: seeing `Logger` and `Recovery` as
two equally-scored but genuinely DIFFERENT names, it reported a tie
and refused to narrow at all, even though both names point at the
exact same statement -- an illusory ambiguity, not a real one.

**Work.** The scoring itself (`nameMatchScore`, G48's own ratio +
idf-specificity rule) is now a standalone function, shared by two
callers. `bestMatchingName` keeps its original unique-NAME-winner
contract, for `sub_field` auto-narrowing (G35), where two different
field names genuinely are two different answers. A new
`bestMatchingStatement(ix, names map[string]int, text string) (pos
int, ok bool)` is the whole-function auto-narrowing's (G38/G40) own
counterpart: it groups `StatementCallNames`' own name→position map by
POSITION, takes the best score among however many of a position's own
names qualify, and only rejects on a tie between two DIFFERENT
positions -- never between two names that happen to share one. The
`Fill` call site now calls `bestMatchingStatement` directly instead of
collecting `callNames` and looking the winning name's position back
up.

**Tests.**
`TestFillAutoNarrowsWholeSymbolLinkWhenTwoArgumentNamesShareOneStatement`
(`link`, end to end, the exact gin shape: a requirement naming both
`Logger` and `Recovery`) -- confirmed, via a temporary revert, that it
fails with the exact reported symptom (`SubStmts <nil>`, the
whole-symbol link never narrows) without the fix.

Full suite and `-race` green, zero regressions, including every
existing `bestMatchingName`/G35/G38/G40/G48 test.

**Consequences.** O-1 is fixed. O-2 is a different problem, not this
one: gin's real `New()` builds its `Engine` directly from a struct
literal and never calls `Use` at all -- there is no "Use statement"
for O-2 to narrow to. O-2's own gap ("no middleware attached" naming
no field or call by name) is the already-documented, still-open O-2
item (Round 20): it needs either a link-prompt change or a
field-absence mechanism this round does not attempt, since forcing a
narrow onto `New()` via an unrelated statement would be exactly the
kind of guess this project's own narrowing rules are built to avoid.

## Round 24: FR-5's own narrowing, traced and fixed (G50)

The user asked directly to fix "FR-5's two-thirds-floor edge case,"
the report's own guess at why FR-5 stayed whole-symbol-linked to
`New` under corrected links ("UnescapePathValues matches 2 of 3
words, exactly at the two-thirds floor"). Checked the arithmetic
first: `float64(2)/float64(3)` and the constant `2.0/3.0` are
bit-identical in Go (both IEEE-754 correctly-rounded), and the guard
is `ratio < nameMatchMinRatio` (strict less-than) -- a ratio sitting
exactly AT the floor already passes. The floor itself was never the
cause; the report's own diagnosis here, like several of its others,
was an inference, not a traced root cause.

**Root cause, traced.** Real gin's `New` (`debugPrintWARNINGNew();
engine := &Engine{ ... a dozen fields ... }; engine.RouterGroup.engine
= engine; engine.pool.New = func() {...}; return engine`) makes
exactly ONE call anywhere in its body (`debugPrintWARNINGNew`) --
building a struct literal is a `CompositeLit`, not a `CallExpr`, so
`StatementCallNames` never counts it. With only one candidate name,
`len(names) > 1` never holds, so `bestMatchingStatement` (G49) never
even attempts a match. Since nothing ever gives `New` a `sub_stmts`
anchor at all (neither the agent nor the call-name path), `sub_field`'s
OWN auto-narrow (G35, gated on `s.SubStmts != nil`) never gets a
chance to run either -- it is textually AFTER the call-name block and
only fires on a `sub_stmts` that already exists. FR-5 stayed a true
whole-symbol link with no narrowing attempted at any level, flagging
on every edit to `New` at all (every field in X2/X5/X6/X7), not
specifically "stuck at a ratio boundary."

**Work.** A new `codeindex.Index.LiteralFieldStatement(symbolID)`
returns the ONE top-level statement that sets any struct-literal
field (reusing `fieldNamesSetIn`, the same qualifying shape
`FieldNamesInRange`/`selectField` already require) -- erroring when
zero or more than one statement qualifies, never guessed among
several. `Fill`'s own auto-narrowing block was restructured: the
call-name path (G38/G40/G49) and this new literal-statement path are
now tried together, BEFORE the sub_stmts/sub_field fingerprinting
logic runs, in that order -- call names first (unchanged priority),
the literal statement only as a fallback when the call-name path has
nothing to offer. The literal-statement path commits NOTHING (not
even `sub_stmts` alone) unless the requirement's own text ALSO
resolves to one specific field within it, via a new shared
`narrowToUnambiguousField` (extracted from the `bestMatchingName`-
then-`bestMatchingFieldByValue` two-step both auto-narrow paths
already used, now written once). A bare literal-statement position,
with nothing in the text naming any of its own fields, is not itself
grounds to narrow -- unlike the call-name path, which is already
text-grounded by construction; this is exactly why O-2 ("no
middleware attached," naming no field at all) still correctly stays
whole-symbol under this same mechanism. The old, now-redundant
standalone call-name block (previously positioned AFTER the
sub_field logic, where its own result could never feed back into it)
was deleted entirely -- its result now flows through the same
fingerprinting/field-matching code every other path already uses,
instead of duplicating it.

A real interaction worth naming: G48's own idf-specificity floor
applies here too (`narrowToUnambiguousField` calls `bestMatchingName`
under the hood), and struct field names are NOT part of any
func/var's own idf-corpus tokens -- but they ARE part of their own
*type's* corpus tokens, since `typeSignature` prints the whole struct
body (field names included) as the type's own "signature" text.
`UnescapePathValues`'s own words score a real, non-floor idf purely
from `Engine`'s own type declaration, not from `New` at all. Verified
directly (not assumed) before relying on it.

**Tests.** `TestLiteralFieldStatementFindsTheSoleLiteralStatement`,
`TestLiteralFieldStatementErrorsWhenNoStatementQualifies`,
`TestLiteralFieldStatementErrorsWhenTwoStatementsQualify`
(`codeindex`, direct); `TestFillAutoNarrowsWholeSymbolLinkToFieldViaSoleLiteralStatement`
(the real FR-5 shape), `TestFillDoesNotNarrowWholeSymbolLinkWhenNoLiteralFieldMatches`
(the O-2 control -- no field named, stays whole) (`link`, end to end)
-- confirmed, via a temporary revert, that the positive end-to-end
test fails with the exact reported symptom (`SubField ""`,
`SubStmts <nil>`) without the fix.

Full suite and `-race` green, zero regressions, including every
existing `bestMatchingName`/G35/G38/G40/G48/G49 test (the idf-corpus
interaction above was the one real risk, verified rather than
assumed).

**Consequences.** FR-5 is fixed. Checked against gin's real shape
directly (`New`'s own real body, reasoned through field by field)
rather than only against a synthetic fixture, since gin is the
standing regression baseline for every future fix, not just one repo
among several. What remains open: O-2's own narrowing (unaffected by
this fix, confirmed by its own control test); the standing
`partial`-reads-as-drifted design question; the X14 rename's explain
cost; the duplicate `redirectRequest` block in X17/X18 explain
output; full build-constraint evaluation (held).

## Round 25: the last two items -- a moved requirement's own explain cost, and a changed reference's own clutter (G51)

The user asked directly to fix both remaining items from the ninth
gin round's ranked list: "X14 rename's explain cost" and "duplicate
`redirectRequest` block in X17/X18."

**X14's own explain cost.** `checkSymbol` only ever reports a
requirement `moved` in two cases (G37's rename-behind-a-wrapper, or a
pure rename via a disappeared ID resolved by `ix.ByFingerprint`), and
BOTH require the current target's own fingerprint to already equal
the ref's own baseline fingerprint exactly -- by construction, a
`moved` requirement's old and new code are always byte-for-byte
identical. `ExplainReport` asked an agent about it anyway, on every
`--explain` run, for an answer that could only ever be "yes, still
matches."

**Work.** `ExplainReport`'s own per-requirement goroutine now checks
`req.State == ReqMoved` FIRST, before touching `oldIx`, `progress`, or
calling `respond` at all, and synthesizes `Explanation{Verdict:
StillMatches, ...}` directly -- no agent call, no cache read or
write, no progress line printed (nothing is actually "being asked").
Checked, not assumed: re-read both call sites that set `SymMoved`
(`drift.go`'s own wrapper-rename and disappeared-ID-rename branches)
to confirm the fingerprint-equality invariant holds in every case
that can produce this state, not just the one the report named.

**X17/X18's own "duplicate" `redirectRequest`.** Not a literal text
duplicate (G47's own `dedupeStrings` correctly leaves it alone, since
the two blocks are genuinely different text) -- `redirectTrailingSlash`
narrowed to its one `redirectRequest(c)` call-site statement already
mentions the name as plain text; when `redirectRequest`'s OWN body is
what actually changed, its full definition is shown too, as a changed
reference. Two deliberately different, both-needed views of the same
reference (the call site, and the callee's own body), with nothing
telling them apart -- read as confusing clutter, not because either
block was wrong to include.

**Work.** New `labelChangedRef` (for `ChangedRefs`' own appended
blocks, both old and new sides) and `labelNewReference` (for a
reference made reachable only since link/ack time, G28's own case)
label every reference-sourced block with its own ID and why it is
shown -- the same pattern G47 already established for
`labelOverride`/`labelContext`, extended to the two loops that had
not received one yet.

**Tests.** `TestExplainReportSkipsTheAgentForAMovedRequirement`
(`explain_test.go`, reusing `TestRenameIsMoved`'s own fixture,
asserting `respond` is never called) --
`TestExplainInputLabelsAChangedReferenceDistinctlyFromItsOwnCallSite`
(`references_test.go`, the real `redirectTrailingSlash`/
`redirectRequest` shape) -- confirmed, via a temporary revert, that
both fail with the exact reported symptom (the agent called anyway;
no label present, `redirectRequest` appearing twice unlabeled).

Full suite and `-race` green, zero regressions.

**Consequences.** All items from the ninth gin round's own six-item
"other issues" list, and the regression it surfaced in the false-
alarm fix (G48-G50), are now closed. What remains open, unrelated to
that round: O-2's own field-absence narrowing (Round 20); the
standing `partial`-reads-as-drifted design question (Round 13); full
build-constraint evaluation (held at the user's own direction).

## Round 26: O-2's own field-absence narrowing (G52)

The last genuinely open item from the eighth gin round (Round 20):
"no middleware attached by default" names no field or call at all --
`New`'s own `Handlers` field is never given a key in its struct
literal, so nothing about the requirement's text, or the code, gives
`bestMatchingName`/`bestMatchingFieldByValue` anything to match
against. Asked the user directly which of two approaches to take: a
new auto-narrow heuristic trying to infer which field an "absence"
requirement implies (real false-negative risk -- guessing at an
unstated field from prose), or a link-prompt change letting the agent
name the field itself, the same way it already names a *present*
field's own value. The user chose the prompt change, explicitly
preferring the agent's own judgment (already trusted for every other
`sub_field`/`sub_stmts` decision) over a new matching heuristic.

**Why a pure prompt change was not quite enough on its own.** Telling
the agent it CAN name an absent field does nothing if the code side
still rejects that name outright: `selectField`'s own "zero matches"
branch errored whenever a field had neither a literal key nor a plain
override -- exactly gin's own `Handlers` case. Making the agent's
explicit claim actually succeed needed one additional, narrowly-
scoped code change: verify the agent-named field is a GENUINE field
of the literal's own struct type (even though never given a key by
THIS literal), and if so, track its absence with a stable fingerprint
instead of erroring. This is not a new matching heuristic -- nothing
is being guessed at or auto-narrowed; it only VERIFIES an explicit
claim the agent already made, the identical trust model `sub_field`/
`sub_stmts` already use everywhere else.

**Work.** New `codeindex.fieldsDeclaredOnLiteralType` (unexported)
resolves every field a qualifying composite literal's own struct type
declares, not just the ones that one literal happens to set --
either an inline anonymous struct type (read directly) or a same-
package named type (`ix.byID`, re-parsed the same way
`parseSymbolFuncDecl` does); a cross-package type is left unresolved,
never guessed at. `selectField`'s own "zero matches" branch now also
accepts a field this function confirms, alongside the existing
override check. `FingerprintField` hashes a stable sentinel
(`fingerprint(&ast.BasicLit{...})`, the SAME hashing path every other
fingerprint in this project already goes through, not a new one) for
this case instead of dereferencing a now-possibly-nil `kv` --
`FieldValue` and `FieldLines` were ALSO guarded the same way (a
pre-existing comment in `FieldValue` asserting "`kv` is nil only when
overrides is non-empty" was no longer true the moment this case
existed, and `FieldLines` indexed `overrides[len(overrides)-1]`
unconditionally, an out-of-range panic risk with zero overrides) --
caught and fixed both before any test run, the same self-caught-nil-
guard discipline this project has applied since G43's own
`FieldValue`.

`prompt.md`'s own `sub_field` rule (9) gained one sentence: an
absent field, as long as it is a genuine field of the type being
built, names the same way a present one does.

**Tests.**
`TestFingerprintFieldErrorsWhenFieldIsNotEvenDeclaredOnTheType`
(renamed/narrowed from the old "set nowhere at all" control, which is
no longer the right boundary -- a declared-but-absent field is now a
valid case, not an error),
`TestFingerprintFieldResolvesAFieldDeclaredButAbsentFromTheLiteral`,
`TestFingerprintFieldChangesWhenAnAbsentFieldIsLaterSet`,
`TestFieldLinesErrorsForAnAbsentFieldWithNoOverride`,
`TestFieldValueEmptyForAnAbsentFieldWithNoOverride` (`codeindex`,
direct); `TestFillResolvesAgentGivenSubFieldForAFieldAbsentFromTheLiteral`
(`link`, end to end); `TestSubFieldTracksAFieldAbsentFromTheLiteral`
(`drift`, the full O-2 lifecycle: ok while absent, an unrelated
field's own edit does not flag it, changed the moment the field
actually gets a value) -- confirmed, via a temporary revert, that all
three end-to-end-relevant tests fail with the exact reported symptom
(`no struct-literal field named "Handlers"`, or `changed` on an
unrelated field's own edit).

Full suite and `-race` green, zero regressions, including every
existing `sub_field` test (the renamed control test's own fixture
needed updating -- its field WAS genuinely declared on the type, so
it is no longer the right example of "must still error").

**Consequences.** O-2 is fixed, closing the last standing item from
the eighth gin round (Round 20). What remains open: the standing
`partial`-reads-as-drifted design question (Round 13); full
build-constraint evaluation (held at the user's own direction).

## Round 27: a tenth gin round's full ranked list, six findings closed (G53-G58)

A tenth field-test round against gin (build `93e2944`), the harshest
yet in tone -- "we have been stuck on the same loop for three days
now" -- came with its own ranked list of nine findings and an explicit
verdict on priority: "only items 1 and 3 lose real drift. They come
first." The user had already hand-verified a two-part scratch fix for
items 1 and 3 on a copy of the repo before this round even started.
Asked for the full plan in writing before any code changed; approved
it with "fix all one by one in a single commit" -- six fixes (G53-G58,
covering ranked items 1-3 and 5-8; item 4 was already closed by G52,
predating this build; item 9, a new relink-hint mechanism, was
explicitly scoped out as new design surface, not a fix), landed
together rather than each in its own commit, the one standing
exception to this project's usual one-task-per-commit rule.

**G53 (ranked item 1, the worst false negative): `nameMatchScore`'s
substring matching let a bare one-letter name match anything.**
`strings.Contains(lower, w)` matched a short candidate word (a
receiver or parameter name -- gin's own `c`, `w`) as a letter-substring
of almost any English prose ("mat**c**hes," "ac**c**epts"), which
G48's own idf floor did not reliably stop: a short, rare-in-the-corpus
name can still score an artificially high idf despite matching nearly
anything. Three fixes landed together under one name-matching pass,
found necessary by tracing the exact reported case: new `textWords`/
`wordMatchesText` replace substring search with real word-boundary
matching (whole word, or a prefix match only for a word at least
`wordPrefixMinLen` (4) long); a new `nameMatchMinWordLen` (3) floor
drops any candidate word shorter than this outright, the same
treatment a stopword already gets, regardless of idf; and
`nameMatchScore` now also returns the summed idf of every MATCHED word
(`idfSum`), letting `bestMatchingName`/`bestMatchingStatement` break a
genuine PARTIAL-ratio tie (gin's own `UseRawPath` vs.
`UnescapePathValues`, both 2/3 against the same requirement) in favor
of the rarer, more specific match -- but NEVER when both candidates
reach a FULL ratio-1.0 match: a real regression
(`TestFillDoesNotAutoNarrowWhenBothFieldsMatch`) showed a requirement
genuinely, completely naming two different fields in one breath
("trailing-slash redirect AND client IP forwarded both default on")
must stay ambiguous, not have idf-sum arbitrarily pick one. A fourth,
related fix dropped a candidate statement-call-name entirely before
scoring when it is composed ONLY of the enclosing symbol's own name
words (`dropOwnNameOnlyCandidates`) -- a bare `w.Redirect(...)` inside
`Redirect`'s own body will trivially appear in nearly any requirement
describing that type, carrying zero real narrowing signal.

**G54 (ranked item 2): the cross-requirement bridge exclusion could be
split across a link batch, breaking it forever.** G39's own
bridge-exclusion (`linkedDirectly`) is built fresh inside each call to
`link.Fill`, but M7's own batching (`link.Accept` calling `Fill` once
per batch) can split two requirements that should share one exclusion
set into separate `Fill` calls -- so whatever got baked into the
stored `RefFingerprints` at link time could be wrong permanently,
regardless of what is known later. Root-caused by first trying the
wrong fix (checking the final depth-2 symbol's own ID against
`linkedDirectly`, which only ever contains DIRECTLY-implemented
symbols, never what is reached two hops through one) and catching it
only because the new test still failed after that "fix." The real
fix re-derives the exclusion fresh at CHECK time from the CURRENT call
graph, never trusting what batching baked into storage: a new
`shieldedThroughOwnedBridge` walks a new exported, depth-1-ONLY
`codeindex.Index.DirectReferences` -- needed because every existing
public `ReferencedSymbols*` function had, by an earlier refactor, been
unified to always extend to depth-2, leaving no depth-1-only primitive
to reuse for this bridge-discovery step.

**G55 (ranked item 3, the other worst false negative, H10): once a
whole-symbol link auto-narrows to one statement, a brand-new statement
added anywhere ELSE in the function went completely unwatched.** Gin's
own case: `Default` auto-narrows (G49) to its one
`Use(Logger(), Recovery())` line; an unrequested admin route wired in
afterward, elsewhere in the same function, changed real behavior that
nothing outside the narrowed anchor was ever comparing. The first
design tried ("count every top-level statement except a field-override
assignment") caused a real regression
(`TestSubFieldStableWhenFieldMovesOutOfLiteralWithSameEffectiveValue`):
splitting `return &Engine{...}` into `engine := &Engine{...};
engine.Field = x; return engine` raises the raw statement count from 1
to 2 even though nothing about the function actually changed, a false
positive on an entirely benign refactor. The corrected design counts
only CALL-shaped statements (`callIn`, extracted from `namesIn`'s own
switch so both share one definition of "is this a call"), still
excluding a field-override assignment regardless of its own right
side. New `store.SymbolRef.AnchorStmtCount` records the whole
function's own call-statement count whenever `SubStmts`/`SubField`
resolves (0 reads as "not tracked," never "zero statements," so an old
link set degrades to its prior whole-symbol behavior rather than
falsely flagging new code on its first check after upgrading); new
`drift.SymbolReport.NewCodeOutsideAnchor` is set in `checkSymbol` when
the current count exceeds it -- an INCREASE only, since code removed
elsewhere is not itself new, unreviewed behavior.

**G56 (ranked item 6): `--explain`'s own "unchanged middle function"
context (G47/H2b) had no bound, and grew the prompt without limit.**
Every reference known at link/ack time but not itself changed was
shown as context, regardless of whether it actually connected the
linked symbol to the real change or simply happened to be some other,
unrelated reference. Three bounds landed together: a new
`onPathToChange` keeps a context candidate only when ITS OWN direct
references include something that actually changed (the exact
two-step-chain shape G47 needs to keep), dropping anything that leads
nowhere; a `_test.go` symbol is now skipped entirely, as context or as
a newly-referenced symbol, never real production behavior; and a new
`maxContextBlocks` (3) caps how many such blocks one explanation's
whole prompt will ever carry, with the excess noted
(`// (N further unchanged reference(s) omitted for brevity)`) rather
than silently dropped.

**G57 (ranked item 7): the relink-hint mechanism's own relevance check
had no specificity floor at all.** `SymbolRelevance > 0` fires on ANY
shared word, however generic -- the exact gap G48 already closed for
`link`'s own name-matching, never carried over to this mechanism. New
`codeindex.SymbolRelevanceSpecific` requires at least one shared word
to clear the same `nameMatchMinWordIDF`-style floor (named
`symbolRelevanceMinWordIDF` here); both `relinkHintFromChangedSiblingSymbol`
and `relinkHintFromOmittedSymbol` now call it instead of the bare
`SymbolRelevance`. The existing `TestRelinkHintWhenSiblingFileChanges`
fixture turned out to be the bug itself, by accident: in that bare
one-symbol repo, "check" sits AT idf's own mathematical floor (it
appears in every symbol there is), exactly the unspecific match this
fix stops counting -- its own fixture needed padding with unrelated
symbols to keep testing the INTENDED behavior (a genuinely specific
shared word) rather than the bug.

**G58 (ranked item 8): a pure rename alarmed `NeedsAttention` even
though it is never a behavior change.** `checkSymbol` only ever reports
`moved` when the current body's own fingerprint already matches the
baseline one exactly (G37/G51) -- by construction, old and new code
are byte-for-byte identical. Counting it toward a non-zero exit code
(and a blocking pre-push hook) is noise a person can do nothing about
beyond acking the rename. `Summary.NeedsAttention` no longer counts
`Moved`; `Summary.DriftOnly` (`--fail-on changed`, G45) still does --
a rename genuinely did happen since linking, the narrower question
`DriftOnly` answers, unlike `NeedsAttention`'s "is this worth a
non-zero exit."

**Tests.** `TestFillDoesNotNarrowOnAOneLetterArgumentName`,
`TestFillDoesNotNarrowOnAReceiverTypeNameOnlyCandidate`,
`TestFillBreaksAPartialRatioTieByIDFSum` (`link`, G53);
`TestDirectReferencesStopsAtDepthOne` (`codeindex`),
`TestCheckSymbolDoesNotDuplicateChangeThroughOwnedBridgeAcrossBatches`
(`drift`, G54, manually driving `link.Fill` twice to simulate the
batch split); `TestTopLevelCallStatementCountCountsOnlyCallStatements`,
`TestTopLevelCallStatementCountExcludesFieldOverrideAssignments`
(`codeindex`),
`TestCheckSymbolFlagsNewCallStatementAddedOutsideNarrowedAnchor` (the
real H10 reproduction, end to end: `Default` auto-narrows, then an
admin route is wired in afterward),
`TestCheckSymbolIgnoresUnrelatedEditsInsideNarrowedAnchor` (`drift`,
G55); `TestBuildExplainInputDropsUnchangedReferenceNotOnPathToChange`,
`TestBuildExplainInputSkipsTestFileReference`,
`TestBuildExplainInputCapsContextBlocksAndNotesWhatWasOmitted`
(`drift`, G56); `TestNoRelinkHintWhenSharedWordIsAtTheSpecificityFloor`
(`drift`, G57, plus the `TestRelinkHintWhenSiblingFileChanges` and
`TestRelinkHintSuggestsRelinkNotOnlyChanged` fixture fixes above);
`TestNeedsAttentionIgnoresMoved` (`drift`, G58, plus
`TestVerifyGoldenMoved`'s own updated exit-code expectation) --
confirmed, via a temporary revert of each fix in isolation, that every
one of these fails with the exact reported symptom before the fix and
passes after.

Full suite and `-race` green across all six fixes together, zero
regressions.

**Consequences.** All nine ranked items from this round are now
accounted for: six fixed (G53-G58), one already closed by an earlier
build (item 4/O-2, G52), one explicitly deferred as new design surface
rather than a fix (item 9, a new relink-hint mechanism for a case
nothing here currently covers). What remains open: the standing
`partial`-reads-as-drifted design question (Round 13); full
build-constraint evaluation (held at the user's own direction); item 9
itself, left for a future round if the user wants it built.

## Round 28: item 9 re-scoped as a real detection gap (G59), and item 10 traced to a second, more serious bug (G60)

Two of Round 27's deferred items, picked up next. Item 9 ("no hint on
agent-view X1") turned out, on inspection, not to need a new
relink-hint mechanism at all -- the literal wording ("the requirement
whose linked function reads a var that new code assigns") describes a
requirement that is already LINKED, not `not_implemented`, so
`relink_hint` (gated to `not_implemented` only) was never the right
mechanism to begin with. Item 10 ("N1 not traced yet... I didn't find
why") came back from the user with a full, independently-reproduced
trace across three builds (`93e2944`, `153c477`, and the round-7
scratch fix), naming the real root cause precisely and proposing the
fix -- the clearest field-test report this project has received yet.

**G59. A var read only as a REFERENCE never had its own `init()`
override tracked, only one that IS the directly-linked symbol.**
G24 (Round 7) added `InitFingerprint`, but only for a var that is
itself the linked ref. "Agent-view" linking -- the real shape an
actual agent produces, as opposed to a hand-built scratch fixture --
often links a requirement to the FUNCTION that reads a var instead of
to the var directly (gin's own `NotFoundHandler`, reading
`NotFoundBody`, rather than `NotFoundBody` itself). In that shape, a
later `init()` rewriting the var changed its real, effective
behavior, but `changedReferences` only ever compared the var's own
DECLARED fingerprint (`RefFingerprints`), never its override -- the
exact var-reached-via-reference case G24 never covered, invisible
both to detection and to `--explain`.

**Work.** New `codeindex.Index.ReferenceFingerprint(sym)`: a var's own
declared fingerprint, combined with its current `FingerprintInitOverrides`
when it has one (plain var's own fingerprint unchanged for everything
else) -- the exact same combination `InitFingerprint` already applies
to a directly-linked var, now exposed for anything storing a
REFERENCE's own comparable fingerprint. Wired into all three places
that matter: `link.Fill`/`drift.Ack`'s own `RefFingerprints`
population (so a stale declared-only value is never stored in the
first place), `changedReferences`'s own live comparison (so a NEW or
CHANGED override is actually detected), and `buildExplainInput`'s
`ChangedRefs` loop (both the cache-key fingerprint and, newly, folding
the override's own source text into `OldCode`/`NewCode` -- without
it, the var's own declaration is byte-identical on both sides, the
exact gap G28 closed for a directly-linked var, now closed here too).
`fillBlame`'s own `ChangedRefs` branch also now adds a changed var
reference's own `InitOverrideLines` to its blame targets, alongside
its declared location, for the same reason `OverrideLines` already
does for a directly-linked symbol.

**Tests.** `TestCheckSymbolFlagsNewInitOverrideOnAReferencedVar`,
`TestCheckSymbolIgnoresUnchangedReferencedVarWithNoOverride`,
`TestExplainInputShowsChangedInitOverrideOnAReferencedVar` (`drift`,
the exact "agent-view X1" shape: `NotFoundHandler` linked, reading
`NotFoundBody`, a later `init()` added) -- confirmed, via a temporary
revert of every production file this round touched, that the first
and third fail with the exact reported symptom (silently `ok`; no
override text on either side).

**G60. The far more serious bug item 10 actually traced: `sub_stmts`'s
own long-accepted "shifts if anything is inserted or removed before
it" limit can PERMANENTLY MASK a real later drift once `ack` blindly
trusts the shifted position.** The user's own three-build trace
proved this precisely. On `93e2944`: a debug line added to
`handleHTTPRequest`, above FR-2/FR-3/FR-5's own `sub_stmts [10,10]`
anchor (itself a separate, already-identified G48/G53 wrong-narrowing
bug), shifted every later statement's index by one; `FingerprintRange`
at the stale index hashed a different statement entirely, `changed_refs`
stayed empty, blame found no commit (the anchored line was never
touched), and `--explain` could only answer `unsure` -- a real false
alarm, not a reference cascade, not a `debugPrint` exclusion gap. On
`153c477`, G53 happens to eliminate the SYMPTOM here only because it
stops narrowing these three to a statement at all (whole-function
links now) -- the underlying bug is untouched. The user proved this
with a SEPARATE, minimal repro on `153c477` itself (`Default`/`Recovery`,
still `sub_stmts`-anchored by G49's own narrowing): inserting one
harmless line above the anchor falsely flagged `changed` with no
blame (the same symptom); acking it (accepted, since it falsely read
as changed) PERMANENTLY re-pinned the stored anchor to whatever
content now sat at that stale index; a THIRD step then genuinely
dropped `Recovery` from the real `Use(...)` call, now several lines
below the mis-anchored position -- and `specpin verify` reported
clean. A missed drift, not a false alarm, caused by the ack path
trusting a stale position without ever re-verifying its content --
exactly the failure mode this project treats as most severe.

**Work.** Fingerprint-matching alone cannot tell "this statement was
edited in place" apart from "this statement is unrelated, sitting
here only because something shifted before it" -- both make the
stored position's current content mismatch `sub_fingerprint`, with no
third signal to break the tie on content alone. Two codeindex
primitives close that gap: `TopLevelStatementCount` (every statement,
unlike `TopLevelCallStatementCount`'s call-only one -- G55's own
narrower metric is the wrong one here, since even a non-call
insertion shifts a later anchor) and `FindRangeByFingerprint` (search
every same-length window of the function's CURRENT statements for one
whose fingerprint still matches exactly). New
`store.SymbolRef.AnchorStmtTotal` records the WHOLE function's own
total statement count at fill/ack time, specifically for `sub_stmts`
(immaterial for `sub_field`, matched by key, never by position). New
`drift.resolveSubStmtsAnchor`, shared by `checkSymbol` and `Ack`,
resolves a mismatch three ways: exactly one other position with
identical content means the content merely moved (not a real drift at
all -- `state` stays `ok`, re-anchored there for `sub_lines`/blame);
no match found AND the function's own total statement count is
UNCHANGED since link/ack time means nothing shifted anywhere, so the
stored position is still correct -- an ordinary in-place edit, the
overwhelmingly common case, must keep its existing precise blame
behavior unchanged (confirmed directly: an existing test,
`TestAckPreservesSubRange`, exercises exactly this shape and still
passes); no match found AND the total also changed (or was never
tracked, an old link set) means the position itself might ALSO be
invalid, so presentation falls back to the whole function
(`sub_lines` nil) rather than confidently blaming a line a shift may
have invalidated. `Ack`'s own `sub_stmts` carry-forward applies the
identical resolution before trusting any position at all, instead of
blindly re-fingerprinting whatever now sits at the stored index; when
nothing can be verified, it drops to whole-symbol tracking (the same
safe fallback an out-of-range range already used) rather than pinning
a fingerprint to content that might be the wrong statement entirely.

**Tests.**
`TestSubStmtsSurvivesAnUnrelatedShiftThenStillCatchesRealDrift` --
the user's own three-step repro, end to end: step 1 (harmless insert
above the anchor) stays `ok`; step 2 (ack) correctly has nothing to
ack; step 3 (drop `Recovery`, on top of the still-unmoved stored
anchor) reports `changed` with blame landing on the commit that
actually dropped `Recovery`.
`TestSubStmtsTrustsStalePositionForAnOrdinaryInPlaceEdit` -- the
control: nothing shifted, an ordinary edit still blames its own
precise line, not the whole function. Confirmed, via a temporary
revert of every production file this round touched, that the first
test fails with the exact reported symptom (step 1 falsely reports
`changed`) and the control still passes either way (it covers
pre-existing, already-correct behavior).

Full suite and `-race` green across G59 and G60 together, zero
regressions, including every existing `sub_stmts`/`ack` test.

**Consequences.** Both of Round 27's deferred items are closed: item 9
was a real, mechanical detection gap (G59), not a new heuristic after
all; item 10 led to a second, independently-discovered bug (G60) more
severe than the one it was filed alongside. Three smaller findings
from the same trace are explicitly NOT addressed here, left for the
user to prioritize next: `specpin verify`'s exit code still ignores
`--explain`'s own `still_matches` verdict (the same "exit code always
reflects state, not explain's judgment" design already documented,
not something this round revisits); the relink hint still fires on
NG-1 in this exact scenario even after G57 (not yet traced); and
`--explain`'s own prompt size on a whole-function link
(`handleHTTPRequest`, post-G53) is roughly 3x a narrowed link's own
size, mostly from the newly-referenced `debugPrint`/`IsDebugging`
cluster that G56's own context cap does not bound (G56 only caps
UNCHANGED reference context, not a newly-referenced one). What
remains open otherwise: the standing `partial`-reads-as-drifted
design question (Round 13); full build-constraint evaluation (held at
the user's own direction); item 9 from Round 27's OWN original
framing (a relink hint for `not_implemented` driven by data flow, not
text overlap) remains genuinely open -- G59 closed a different,
better-grounded reading of "item 9," not that one.

## Round 29: an eighth gin round re-tests G59/G60 directly, finds two new misses, and the user's own ranked list of what's left on gin

The most thorough report this project has received: the user re-ran
every prior scenario set (the 18 "harder" cases, the old 25-case set,
the six extra drifts) against `7205ccf` (G59/G60), added 18 brand-new
statement-shift/ack cases (`shift_cases.py`, S1-S18) specifically
exercising G60's own fix, validated a two-part scratch fix on a copy
of the repo, and ran `--explain` through themselves as the agent. The
numbers: harder-set false alarms dropped from 8/5/8 to 7/7/5
(corrected/subfield/agent-view); the old 20-drift set went from 17 to
19 caught; all 6 "extra" drifts now caught with corrected/subfield
links (was 1). Two real new misses (G60 itself caused): S7 and S10.

**G61. `specpin verify` was ~40% slower (0.50s -> 0.69s on gin).**
Traced to `ReferenceFingerprint` (G59): `initOverrideAssigns`
re-scans and re-parses every file in a var's own package from
scratch on EVERY call, and `changedReferences` now calls it for
every referenced var on every single check, even when nothing about
that var had changed. **Work.** New `Index.initOverrideFP` precomputes
`FingerprintInitOverrides` once per var, in `finalize`, before any
concurrent reader (`ExplainReport`'s own parallel mode can call
`ReferenceFingerprint` from several goroutines against the same
`Index`) -- required reordering `ix.files = files` to before
`ix.finalize(...)`, since the precompute pass needs `ix.files`
already populated. **Tests.**
`TestFingerprintInitOverridesPrecomputedAtBuildTime` (white-box,
confirms the cache itself, not just correctness that would pass
identically either way) -- confirmed, via a temporary revert, it
fails without the fix. Full suite and `-race` green.

**G62. G54's own bridge-shielding never covered a DIRECT reference,
only what lies beyond one.** `shieldedThroughOwnedBridge` only ever
shielded a symbol reached ONE HOP THROUGH a bridge (G39/G54's own
shape: hub calls bridge calls target, bridge owned elsewhere), never
a symbol that is ITSELF a direct, depth-1 reference of the checked
symbol. Gin's own X1 (with G59): FR-3 links `default404Body` (a var)
whole; `handleHTTPRequest`, whole-function-linked by FR-2/FR-3/FR-5
after G53, references `default404Body` DIRECTLY (not through any
bridge) -- its own init()-override change (G59) is already FR-3's
report in full, but FR-2/FR-5 duplicated it, since G54's mechanism
never covered this shape. **Work.** New `linkedWhole map[string]bool`
(built everywhere `linkedDirectly` already is: `checkDoc`, `Ack`,
`BuildCodeComparison`), true only for a symbol some requirement links
WHOLE (neither `SubStmts` nor `SubField`). `shieldedThroughOwnedBridge`
now ALSO shields a direct reference itself when `linkedWhole[d.ID]`
-- gated on WHOLE specifically: the first version tried (shielding
ANY owned bridge, narrowed or not) broke X17/X18 for real, since FR-1
narrows `redirectRequest` to one statement, and shielding the whole
symbol from FR-2/FR-3/FR-5 left NOBODY watching the rest of it.
**Tests.**
`TestCheckSymbolShieldsAVarOwnedWholeAsADirectReference`,
`TestCheckSymbolDoesNotShieldABridgeOwnedOnlyPartially` (the
regression guard for the first, over-eager attempt) -- confirmed, via
a temporary revert, the first fails with the exact reported symptom.

**G63. The worst of the two new misses: S7 and S10, both LOSING real
drift.** G55's own "new code outside anchor" check
(`AnchorStmtCount`, a CALL-only statement count) only ever reacts to
an INCREASE. S7 (a too-many-handlers check removed from
`combineHandlers`) and S10 (`Abort()` removed from
`AbortWithStatusJSON`) are both REMOVALS sitting just before their
own anchor -- invisible to an increase-only check, and `153c477`
only "caught" them by accident (its own separate positional bug
happened to read the wrong statement). The user's own first-suggested
fix -- fingerprint everything outside the anchor, flag ANY change --
was tried directly and FAILS: it regresses the user's own S1 case (a
harmless insertion must stay clean, G60's own fix) and the long-
standing `TestAckPreservesSubRange` guarantee (an edit to a truly
unrelated statement must not drift a narrowed link), for the
identical reason -- content-fingerprinting cannot tell "something was
inserted/removed, harmlessly" apart from "something was
inserted/removed, meaningfully," and both change what is "outside."
**Work (the version that actually shipped).** Reused the user's own
VALIDATED scratch-fix mechanism (a statement COUNT, not full
content) instead: a DECREASE in the TOTAL statement count
(`AnchorStmtTotal`, already added by G60) below its own stored value
means something was removed from outside the anchor, regardless of
whether the removed statement was itself call-shaped (an `if` block,
S7/S10's own shape, is invisible to `AnchorStmtCount`'s call-only
metric no matter what). An INCREASE stays scoped to
`AnchorStmtCount` alone, unchanged from G55 -- using the total for an
increase too would ALSO flag S1's own harmless non-call insertion,
confirmed directly by trying it. `SymbolReport.NewCodeOutsideAnchor`
renamed to `OutsideAnchorChanged` (it no longer only means "new"):
pre-1.0, no external consumer found in `cmd/specpin`, renamed rather
than left inaccurate. **Tests.**
`TestCheckSymbolFlagsNonCallStatementRemovedOutsideNarrowedAnchor`
(the real S7/S10 shape, an `if` block removed, end to end),
`TestCheckSymbolIgnoresHarmlessNonCallInsertionOutsideNarrowedAnchor`
(the regression guard for the rejected content-fingerprint design) --
confirmed, via a temporary revert, the first fails with the exact
reported symptom.

**Item 2 (the narrowing-ratio fix): tried, found a real counter-
example, reverted.** The user's own proposed fix for FR-9/FR-1/
FR-4+LIM-2/FR-7 (each narrowed to only ONE of several statements a
multi-concern requirement actually names) was "require a FULL (ratio
1.0) match to narrow at all." Implemented directly, then tested
against the FULL existing suite before considering it done -- and it
regresses `TestFillDoesNotNarrowOnAReceiverTypeNameOnlyCandidate`
(G53's own test): `checkStatusRange` is the single, CORRECT,
unambiguous match for "Redirect accepts only a status code in the
3xx range," but only scores 2/3 (its own word "check" is a generic
verb that simply never appears in the prose) -- requiring ratio 1.0
rejects it too, even though there is no real ambiguity to guess
among. The distinguishing signal the user's own cases need isn't
"was the match perfect," it's "does the requirement's text cover
MORE than this one candidate names" -- a text-coverage question,
not a candidate-coverage one, and no clean mechanical criterion for
it was found this round. Reverted rather than ship something already
proven wrong against the existing regression suite; left for the
user's own direction on how to distinguish the two shapes.

**G65. `--explain`'s own `still_matches` verdict had no effect on the
exit code -- now the single biggest source of alarms.** Once G53
makes several requirements share one hub function, one harmless edit
flags ALL of them `changed`; `--explain` already, correctly, judges
each one `still_matches`, but `Summary.NeedsAttention`/`DriftOnly`
(pure counts, computed before `--explain` even runs) had no way to
see that. **Work.** New `explainedChanged(rep)` walks `rep.Docs`
directly, excluding a `ReqChanged` requirement whose
`Explanation.Verdict == StillMatches` from the Changed count; new
`Report.NeedsAttention()`/`Report.DriftOnly()` (distinct from
`Summary`'s own same-named methods by receiver type) use it in place
of `rep.Summary.Changed`, identical to the `Summary` versions when no
explanation exists at all (the ordinary case, `--explain` never run).
`cmd/specpin`'s own `verify` switched to the `Report` methods.
`state` itself is never touched -- D4/D5's "only `ack` clears a
change" rule stands exactly as before; only whether a changed-but-
still_matches requirement counts toward attention changes, the same
shape of exclusion G58 already gives `moved`. Only an ALREADY-CACHED
verdict counts (the cache key is the fingerprint pair itself, so a
further code change always invalidates it) -- nothing here triggers
a new agent call just to decide an exit code. **Tests.**
`TestReportNeedsAttentionExcludesCachedStillMatches`,
`TestReportNeedsAttentionStillFlagsADriftedExplanation` (`drift`,
direct); `TestVerifyExplainStillMatchesExcludedFromExitCode`
(`cmd/specpin`, end to end, including the cached-on-a-second-run
case) -- confirmed, via a temporary revert, the first and third fail
with the exact reported symptom.

Full suite and `-race` green across G61-G63 and G65 together, zero
regressions, including every existing `sub_stmts`/`ack`/bridge test.

**Consequences.** Three of this round's items are fixed (G61-G63),
one closed (G62, strictly a correctness fix rather than one of the
round's own numbered items, found necessary while implementing G63's
own neighbor), one genuinely deferred with a concrete counter-example
rather than guessed past (item 2, the narrowing-ratio fix), and one
more fixed (G65, pulled forward from the same report's own ranked
list since it was now the dominant alarm source). Explicitly NOT
addressed this round, left open: item 7 (`--explain` still sends
whole functions for a one-line change on a whole-function link --
the user's own "leave as is for now" answer when asked directly);
item 9/10/11 from the prior round (relink hint noise, the X14 rename,
no hint on agent-view X1) -- unchanged since Round 28. What remains
open otherwise: the standing `partial`-reads-as-drifted design
question (Round 13); full build-constraint evaluation (held); the
narrowing-ratio fix (item 2 above), pending the user's own direction.

## Round 30: an external test pack's own 76-scenario suite run against the unmodified build, and three of its nine misses fixed (G66)

The user downloaded an externally-authored validation pack
(`CLAUDE-CODE-PLAN.md` plus `claude-code-pack/`) proposing a bigger
redesign: whole-function links with narrowing OFF by default, and a
real LLM judge replacing deterministic narrowing as the precision
layer. Explicit instruction: do not build the redesign; keep the
current (narrowed) build as the baseline; run the rest of the pack's
own test harness against it as-is, and only consider the redesign
after testing on a second repo. The harness itself (`run_suite.py`/
`score.py`, real patches against gin at a pinned commit) was reused
unmodified; nothing about SpecPin changed to produce the first
result.

Against the current, unmodified build, the harness's own
verify-only phase caught 46/55 planted drifts with explicit
`sub_field`/`sub_stmts` hints (51 false alarms) -- the same 46/55 with
NO hints at all, letting the current build's own live auto-narrowing
decide (82 false alarms, matching the pack's own reference number
exactly: auto-narrow does not, on its own, split `New`'s four
co-located struct fields into independent anchors). Nine drifts were
missed either way. Tracing each one directly against the stored link
items (not the pack's own prose, which attributed the lot to G39/G54/
G62's bridge-shielding) found two distinct shapes:

- **Y3/Y4/Y5, safely fixable.** Y3: a limit check's own call
  statement, OUTSIDE an already-narrowed anchor, had its own argument
  edited in place -- same call, same position, same count. Y4/Y5: a
  call outside the anchor replaced outright by a harmless non-call
  statement -- same TOTAL count, so G63's own decrease check never
  fires either. G55's own `AnchorStmtCount` (a bare call COUNT,
  reacting only to an INCREASE) cannot see either shape: no count
  changes in either case.
- **D1/FR-4, S14/S17/S18/FR-9, NOT safely fixable without reopening an
  already-solved bug.** Each requirement's own auto-narrowed anchor
  covers only ONE of several statements its own text actually
  concerns; the statement that changed (`abortIndex` read inside an
  `assert1(...)` call sitting outside `combineHandlers`'s own
  narrowed anchor, in the real case) is OUTSIDE the anchor entirely
  and never watched, by ANY mechanism, call-shaped or not. Extending
  reference-tracking beyond the anchor to catch this would reopen
  G18's own already-fixed bug (an unrelated field's own reference
  wrongly attributed to a sibling field's requirement,
  `TestCheckSymbolScopesChangedReferenceToItsOwnSubField`) -- the same
  unresolved tension as Round 29's own reverted narrowing-ratio fix
  (item 2 above), which found a genuine counter-example
  (`TestFillDoesNotNarrowOnAReceiverTypeNameOnlyCandidate`) rather
  than a clean criterion. Presented both groups to the user
  separately; explicit instruction was to fix only the first group
  ("fix y3,4,5 for now") -- D1/FR-4 and S14/S17/S18/FR-9 remain open.

**G66. Replace G55's bare call COUNT with a content FINGERPRINT of the
SET of calls outside the anchor.** **Work.**
`codeindex.Index.TopLevelCallStatementCount` (an int) replaced by
`CallStatementsOutsideRange(symbolID, stmtStart, stmtEnd)` (a string):
collects every top-level statement outside the given 1-indexed range
that is call-shaped (`callIn`, unchanged) and not a field-override
assignment (`isFieldOverrideAssign`, unchanged), fingerprints each one
individually, sorts the fingerprints before hashing (so a harmless
REORDER of calls outside the anchor never flags -- H7's own
reorder-tolerance principle, carried forward), and returns the
SHA-256 of the sorted, joined result. `stmtStart <= 0` means "no
range to exclude" (the whole symbol -- used when only `sub_field`
resolves, which has no statement-level "inside"). `store.SymbolRef`'s
`AnchorStmtCount int` replaced by `OutsideCallsFingerprint string`;
`Fill`, `Ack` and `checkSymbol` updated to capture/compare it in place
of the old count. `AnchorStmtTotal`'s own SEPARATE decrease check
(G63) is completely unchanged -- it still, and only it, catches a
non-call statement removed from outside the anchor (S7/S10's own
shape); G66 only replaces G55's own call-only mechanism, scoped the
same way G55 always was. Scoping the new fingerprint to CALL-shaped
statements only, exactly like G55's own original count, was a
deliberate, examined choice, not an oversight: a full content
fingerprint over EVERY statement was the first design tried for THIS
exact problem in Round 28 and rejected there for regressing the
user's own S1 case and `TestAckPreservesSubRange` (G63's own
paragraph above) -- re-attempting it here, for a narrower-looking
problem, would reopen the identical regression for the identical
reason, so the new mechanism was scoped to calls from the start and
checked against both cases before, not after, landing. **Tests.**
`codeindex`: `TestCallStatementsOutsideRangeCountsOnlyCallStatements`,
`TestCallStatementsOutsideRangeExcludesTheRangeItself`,
`TestCallStatementsOutsideRangeExcludesFieldOverrideAssignments`,
`TestCallStatementsOutsideRangeChangesWhenACallsOwnContentIsEdited`
(Y3's own shape, direct), 
`TestCallStatementsOutsideRangeChangesWhenACallIsReplacedByANoOp`
(Y4/Y5's own shape, direct),
`TestCallStatementsOutsideRangeIgnoresHarmlessNonCallInsertion` (the
S1 regression guard), `TestCallStatementsOutsideRangeIgnoresReordering`
(the H7 regression guard). `drift`, end to end:
`TestCheckSymbolFlagsCallContentEditedInPlaceOutsideNarrowedAnchor`
(Y3), `TestCheckSymbolFlagsCallReplacedByNoOpOutsideNarrowedAnchor`
(Y4/Y5), `TestCheckSymbolIgnoresUnrelatedCallOutsideNarrowedAnchorWhenUnedited`
(the control) -- confirmed, via a temporary revert of `checkSymbol`'s
own new comparison, both end-to-end tests fail with the exact
reported symptom (`got ok, want changed`) and the control still
passes. Full suite and `-race` green across every package, including
every pre-existing `sub_stmts`/`ack`/G63/bridge test, unchanged.

**Consequences.** Three of the nine misses the external harness found
are now caught (Y3/Y4/Y5); four remain open (D1/FR-4, S14/S17/S18/
FR-9), explicitly not attempted this round -- fixing them for real
needs the same narrowing-scope question Round 29's item 2 already
found no clean criterion for, not a mechanical extension of this
round's own fix. The redesign the external pack itself proposed
(whole-function links by default, an LLM judge for precision) remains
entirely unbuilt, per the user's own explicit phase-1 instruction;
whether to pursue it at all is deferred until the current build is
tested against a second real repo.

## Round 31: the user rejects "good enough" -- D1/FR-4 and S14/S17/S18/FR-9 traced and fixed for real, plus a serious regression Round 30 itself introduced, found only by testing the FULL harness instead of just the targeted cases

Round 30 closed Y3/Y4/Y5 and reported D1/FR-4 and S14/S17/S18/FR-9 as
open, framed as requiring the same unresolved narrowing-scope
question Round 29's item 2 already failed to find a clean criterion
for. The user's response: that framing only holds if detection is
otherwise "working perfectly" -- it is not, so the work continues.
This round traces both remaining misses to their OWN precise root
cause (not Round 29's), finds both are safely fixable without
reopening G18 or re-attempting G64, and -- critically -- runs the
FULL 76-scenario harness afterward rather than just the newly-fixed
cases, which caught a real regression (G66's own `outside_calls_fingerprint`,
shipped last round) that only the targeted Y3/Y4/Y5 cases had ever
exercised.

**Root-causing D1 and FR-9, precisely, against the real stored link
items (not assumed from the scenario's own title).** `cat`-ing the
real gin link set directly: `FR-4` and `LIM-2` both narrow to
`combineHandlers`' own statement 3 (`make(HandlersChain, finalSize)`);
the limit check that actually reads `abortIndex` sits at statement 2
(`assert1(finalSize < int(abortIndex), "too many handlers")`), OUTSIDE
both anchors, and shares no reference-tracking with them at all --
`ReferencedSymbolsInRange` only ever looks at the anchor's own
statements. `FR-9` narrows `LoggerWithConfig` to `sub_field "Path"`
(`param.Path = path`); `param.StatusCode = c.Writer.Status()` and
`param.Latency = ...` are two further pieces of the exact same
`param` struct, assembled by separate override statements in the same
closure, never watched by anything narrowed to a different field
name. Neither case is the "multi-concern text, several statements
each matching a different word" shape Round 29's item 2 failed on --
both are purely STRUCTURAL: a statement correlated to the anchor by a
shared local variable (D1), or a sibling field on the same receiver
variable (FR-9) -- neither needs any text-matching or ratio heuristic
at all.

**G67. `ReferencedSymbolsInRange` also follows a sibling statement
correlated through a shared CALL-argument identifier.** **Work.** New
`callArgCorrelatedStmtsFor(fd, stmts)`: collects every identifier
(`identsIn`, via `ast.Inspect`, no scope or shadowing tracking -- the
same accepted over-report-never-under-report tradeoff `ReferencedSymbols`'
own doc comment already makes) appearing in a CALL-shaped statement's
(`callIn`) own arguments within `stmts`, then returns every OTHER
top-level statement anywhere in `fd` that mentions any of those same
identifiers. Wired into `referencedSymbolsInRangeCore` alongside the
existing `overrideStmtsFor`. Scoped deliberately to a call's own
ARGUMENTS, never its receiver or the whole statement: widening to
"any identifier in the anchor" would correlate far more loosely than
gin's own case needs, and the existing regression guard
(`TestReferencedSymbolsInRangeOnlyLooksAtThoseStatements`'s own
"redirect"/"maxMem" pair, no shared identifier at all) must still see
nothing. **Tests.**
`TestReferencedSymbolsInRangeFindsReferenceThroughCorrelatedSiblingCall`
(the real D1 shape, direct), `TestReferencedSymbolsInRangeIgnoresSiblingNotSharingACallArgument`
(the regression guard, `codeindex`); `TestCheckSymbolFlagsReferenceThroughCorrelatedSiblingStatement`,
`TestCheckSymbolIgnoresUnrelatedConstWhenAnchorSharesNoIdentifier`
(end to end, `drift`) -- confirmed, via a temporary revert, the
positive tests fail with the exact reported symptom.

**G68. A new `sibling_overrides_fingerprint` catches a `sub_field`
anchor's own sibling OVERRIDE statements changing.** **Work.** New
`siblingOverrideAssigns(fd, field)` (`codeindex`): finds field's own
override assignment (`fieldOverrideAssigns`, existing), takes its
receiver variable's identifier (`receiverIdentOf`, new -- the base of
a plain `ident.field` selector LHS), then returns every OTHER
"x.OtherField = value" statement anywhere in `fd` on that SAME
receiver. New `SiblingOverridesOutsideField(symbolID, field)`: the
same sorted, order-independent SHA-256 construction
`CallStatementsOutsideRange` (G66) uses, over these siblings'
own fingerprints -- catches add, remove, or in-place edit uniformly,
same reasoning as G66. New `store.SymbolRef.SiblingOverridesFingerprint`,
captured by `Fill`/`Ack` whenever `SubField != ""`, compared by
`checkSymbol` the same way `OutsideCallsFingerprint` already is.
ALSO wired into `ReferencedSymbolsInField`'s own discovery (so an
EXTERNAL reference a sibling override makes is tracked too, not just
its own content). Returns "" (not trackable) specifically when field
has no override at all -- a pure struct-literal key has no receiver
variable to correlate through, the literal itself being anonymous --
which is EXACTLY why the long-standing sibling-literal-key guarantee
(`TestSubFieldStableWhenUnrelatedFieldChanges`, G18's own
`TestCheckSymbolScopesChangedReferenceToItsOwnSubField`) never
regresses: this mechanism structurally cannot reach that shape at
all. A deliberate, documented exception to that same guarantee: two
SIBLING REQUIREMENTS each narrowed via a SEPARATE override on the SAME
receiver now both flag on either one's own edit
(`TestCheckSymbolBothSiblingOverrideFieldsFlagEachOthersEdit`) --
unlike two literal-key siblings, which must stay independent (a real,
previously-fixed misattribution bug), two override siblings are
genuinely two pieces of the SAME struct being assembled in the SAME
narrow region, the same already-accepted shape as `FR-4`+`LIM-2`
sharing one exact `sub_stmts` anchor. **Tests.** Seven `codeindex`
tests (drop/edit-in-place changing the fingerprint, a pure literal
key returning "", a different receiver's own override contributing
nothing); three `drift` end-to-end tests (S14/S17's own drop, S18's
own in-place edit, the control) plus the sibling-flagging
documentation test above -- confirmed, via a temporary revert, the
positive end-to-end tests fail with the exact reported symptom.

**G69. `shieldedThroughOwnedBridge` must never shield what ref's OWN
narrowed anchor directly names.** Found while verifying D1 against the
real repo, not in a synthetic fixture: G67 correctly populated
`FR-4`'s own `ref_fingerprints` with `abortIndex`, but `abortIndex` is
ALSO owned WHOLE by the sibling requirement `LIM-2` -- G62's own
bridge-shielding (Round 29) then wrongly suppressed `FR-4`'s report of
it, on the theory that `LIM-2` already reports it in full, the exact
duplicate-avoidance G62 exists for. That reasoning only holds for an
INCIDENTAL bridge traversal of the WHOLE function (G62's own real
case, `handleHTTPRequest` reaching `default404Body` with no narrowing
at all); it does not hold when the reference is reached specifically
through REF'S OWN NARROWED ANCHOR, which is exactly what that anchor
was linked to watch, not a side effect of reaching the rest of the
function. **Work.** `shieldedThroughOwnedBridge` now additionally
computes ref's own narrow-scoped reference set (`ReferencedSymbolsInRange`/
`InField`, the SAME lookup G67/G68 use for capture, never ref's own
stored `RefFingerprints`, which can predate a move) and deletes every
one of those IDs from the shielded set before returning. Checked
directly against every existing shielded-case test: all four link
their OWN checked ref WHOLE, never narrowed, so this refinement never
engages for any of them -- confirmed by reading each fixture, not
assumed. **Tests.** Covered by G67's own end-to-end test
(`TestCheckSymbolFlagsReferenceThroughCorrelatedSiblingStatement`
would otherwise fail under the OLD shielding behavior too, since
`abortIndex` is owned whole in that fixture's own doc as well); no
separate unit test added for the shielding refinement itself, since
isolating it synthetically would just re-derive the same fixture.

**G70. `outside_calls_fingerprint`'s own scope was wrong since G66
shipped -- found only by running the FULL harness, not just Y3/Y4/Y5.**
Re-running every scenario (not just D1/S14/S17/S18) after G67-G69
turned up three NEW false alarms -- "S12", "Y1", "Y2", "Y8" -- that
turned out to ALREADY exist right after G66's own commit (`212f4b6`),
confirmed by building that exact commit and re-running the same
cases directly: a LATENT regression from LAST round, invisible until
this round's own full-suite discipline surfaced it. Root cause: G66's
own `outside_calls_fingerprint` used `sub_stmts`'s own position when
set, or -- when ONLY `sub_field` was set, no `sub_stmts` at all --
treated 0, 0 as "exclude nothing," the WHOLE function counts as
"outside." Two distinct real gin regressions followed. "Y2": `New`'s
five `sub_field`-only requirements (`FR-1`/`FR-2`/`FR-5`/`FR-13`/
`O-2`) ALL flagged together when one harmless debug call
(`debugPrintWARNINGNew()`) was removed anywhere in the constructor --
"exclude nothing" meant every one of `New`'s own calls counted as
"outside" for every field alike. "S12": `SecureJSON` has BOTH
`sub_field "Prefix"` AND `sub_stmts [1,1]` set (`sub_field` governs
the actual fingerprint comparison, which `selectField` already
resolves position-independently by re-searching the whole body); a
harmless statement inserted before position 1 shifts what that
position even refers to, but `outside_calls_fingerprint`'s own check
uses the STALE, stored `sub_stmts` position directly -- `checkSymbol`'s
own G60 shift-resolution only runs inside the `sub_stmts`-governs
switch branch, which `sub_field` governing skips entirely, so nothing
ever re-resolves it for this check specifically, even though the
PRIMARY fingerprint comparison stays correctly unaffected by the
shift. **Work.** Capture (`Fill`/`Ack`) and compare (`checkSymbol`)
all three re-gated from `(SubStmts != nil || SubField != "")` to
`SubStmts != nil && SubField == ""` -- a PURE `sub_stmts` anchor only,
never once `sub_field` ALSO governs. Nothing of value is lost: a
`sub_field`-only anchor never had a meaningful numeric "outside" to
begin with (this was `outside_calls_fingerprint`'s own naive
0,0-means-whole-function default from G66, not a real design choice),
and G68's own `sibling_overrides_fingerprint` is the correct,
position-independent mechanism for THAT anchor's own "outside"
concern -- confirmed directly: re-running the full harness after this
fix shows `S12` clean, and `Y1`/`Y2`/`Y8` drop back to their own
ALREADY-PRE-EXISTING, unrelated `O-2`-only flags (the field-absence
narrowing gap from Round 20/G52, not anything this round touched).
**Tests.** `TestSubFieldOnlyIgnoresUnrelatedCallRemovedElsewhereInTheFunction`
(the real Y2 shape), `TestSubFieldWithSubStmtsIgnoresAHarmlessShiftBeforeTheAnchor`
(the real S12 shape) -- confirmed, via a temporary revert of BOTH the
capture-side gate/fallback and the compare-side gate (restoring G66's
own original logic exactly), both fail with the exact reported
symptom (`got changed, want ok`).

**Verification against the real repo, not just the internal suite.**
Built the fix, re-ran `setup` (a fresh link set, so Fill captures the
NEW fields rather than reusing stale pre-fix data) against the SAME
pinned gin clone, then ran the FULL 76-scenario harness three times in
sequence (after G67-G69, after adding G70, and a final confirming
run), scored each with `score.py`, and diffed every case's own
`flagged` set directly against a FRESH baseline built from the
pre-Round-30 commit (`1c9127c`) rather than trusting memory of
earlier numbers. Final diff, every change explained: `D1` gains
`FR-4`; `S14`/`S17`/`S18` gain `FR-9`; `Y3`/`Y4`/`Y5`/`Y6` gain
`FR-4`/`LIM-2`/`FR-7` (Y3-5 from Round 30, carried forward; `Y6`, a
panic MESSAGE string reworded with the check logic itself untouched,
is G66's own already-accepted content-fingerprint tradeoff -- it
cannot tell a cosmetic string edit from a semantic one, by the same
design that correctly catches Y3's real comparison-operator edit, and
was not attempted to be separated out this round); `Y1`/`Y8` LOSE
`FR-1`/`FR-2`/`FR-5`/`FR-13` (G70's own fix, false alarms removed, not
real drift). Zero true positives lost anywhere. Final score: **55/55
planted drifts caught (0 missed)**, up from 46/55 at the start of
Round 30 -- and **46 false alarms**, DOWN from the original 51
baseline (even after everything else this round and last round
added), because G70 alone removed more false alarms than G67-G69
together could have plausibly added.

**Consequences.** All nine of the external harness's own original
misses are now closed: three by Round 30 (Y3/Y4/Y5), six by this
round (D1/FR-4 via G67+G69; S14/S17/S18/FR-9 via G68; G70 as a
necessary companion fix found only by testing the full suite rather
than the targeted cases alone). The standing `partial`-reads-as-
drifted design question (Round 13), full build-constraint evaluation,
and the narrowing-ratio question (G64, Round 29) remain the only
items still open on the core detection mechanism. The external pack's
own proposed redesign (whole-function links by default, an LLM judge
for precision) remains entirely unbuilt; per the user's own
"catch every drift properly" instruction this round, the premise for
deferring it ("detection is otherwise working") no longer holds the
way it did at the start of Round 30 -- whether to revisit that
redesign, or test the current, now-fixed build against a second real
repo first, is the user's own call going forward.
