# 0003: Linking granularity (values, and narrower fingerprints)

Date: 14 December 2026, updated 15 December 2026. Status: accepted -- design below; implemented as the plan's M6 (G1-G5).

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

## Concrete design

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
are implemented as the plan's M6 (G1-G5): `FingerprintRange` and the
`SymbolRef` schema change (G1), `link.Validate`/`Fill` support (G2),
`drift.checkSymbol` using it (G3), the CLI/UI surfacing a sub-range's own
code instead of the whole symbol's (G4), and docs/prompt updates (G5). Known,
accepted v1 limits: funcs/methods only, top-level statements only, and a
relative range can occasionally over-flag (never under-flag) when an edit
lands earlier in the same function.
