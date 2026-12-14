# 0003: Linking granularity (values, and narrower fingerprints)

Date: 14 December 2026. Status: open -- findings recorded, no mechanism chosen yet.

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

Open questions this decision doc does not answer yet:

- **Stability of sub-range fingerprints across reformatting.** A whole-symbol
  fingerprint already has to tolerate comment-only changes (`D` tests this);
  a line-range fingerprint needs the same care, probably more of it, since a
  narrower range is more sensitive to how it's carved out (does an added
  blank line inside the range shift it; does the range follow a `gofmt`
  reflow).
- **How "moved" detection interacts.** Whole-symbol move detection
  (`ByFingerprint`) assumes a fingerprint uniquely identifies a relocatable
  unit; a sub-range's fingerprint inside a function that itself moved needs
  its own answer for what "moved" even means at that granularity.
- **Backward compatibility.** Existing link sets have no sub-range data;
  they must keep meaning "the whole symbol," unchanged, so this has to be
  purely additive to `store.SymbolRef`, not a breaking schema change.
- **Agent-facing complexity.** The tagging/linking prompts already ask an
  agent to name symbols by ID; asking it to also name line ranges accurately
  is a real increase in what the agent has to get right, and `internal/link`'s
  `Validate` needs new checks for a range that doesn't exist, is backwards,
  or spans a point the symbol doesn't actually cover.

## Consequences

No code changes from this doc. The partial/not_implemented fix (finding 1)
already shipped. Findings 2 and 3 need a real design pass -- probably a new
milestone's worth of tasks once a concrete mechanism is chosen, written with
tests the way every other task in `docs/plan/v0.1.md` is -- not a quick patch
alongside drift.go's existing logic.
