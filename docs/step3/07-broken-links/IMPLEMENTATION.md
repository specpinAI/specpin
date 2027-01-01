# 07-broken-links: implementation

Step C07 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C07. Broken links and renames (`07-broken-links`)

**Files:** ⚠ `internal/drift` (how verify finds a linked symbol, the X14 'moved' handling from G37 and G51), `cmd/specpin/release.go`, tests in the gin harness and the repo.

Decided Dec 31: broken links aren't drift. Today (gin retests, Dec 16 to 18) a linked file deleted shows as drift (O3), and a rename that keeps the old name as a wrapper shows as "moved" with no judge call but still counts as flagged (X14). A plain rename of the linked function was never tested.

When verify can't find a linked symbol at HEAD:

1. Look for a function anywhere in the repo at HEAD with **the same body hash** (C05). Found: it's a rename or move with the same code. **Not a finding** (decided Dec 31). Add a Note: `WAL-20  renamed to TopUpWallet in internal/wallet/topup.go, same code. Update the link with specpin link.` No judge call, not counted, exit unaffected.
2. The old name now only calls a new function whose body hash matches the old one (the X14 wrapper case): the same note, not a finding.
3. Otherwise look for a function with **the same name** elsewhere (moved file). Found with a different body: `broken_link` with `moved_to` set to the new file; the text says where it went.
4. Nothing found: `broken_link`, "TopUp isn't in the code any more (internal/wallet/topup.go)."
5. A broken link is never reported as drift, and never sent to the judge.

A helper called inside the linked function renamed (H4): the linked function's own code changed, so it is checked as usual and the judge passes it if harmless. No special case.

Add a plain-rename case to the gin harness (rename `BasicAuthForRealm` to `BasicAuthWithRealm` with no wrapper) and re-run O3, X13, X14 and H4.

**Done when:** O3 reports broken_link (not drift), X13 is clean, X14 and the plain rename print a note and exit 0, H4 is judged as usual.

## What was found, and what differs

- **⚠ In verify, a deleted linked file is "missing",** not drift. Its own output and exit code stay as they are. The release check and CI say `broken_link`, and never ask the judge about it.
- **A rename can hide a change.** The function keeps its body, but a constant it uses may have changed with it. So a renamed function is still checked under its new name, and is only a note when nothing it uses changed either.
- **Several functions with the same body** say nothing about which one it became. That is a broken link then, as before.
- `moved_to` is only filled in when exactly one function elsewhere has that name (with its type, for a method).
- **The gin cases,** run against gin v1.11.0 with three linked functions. The old harness isn't in the repo, so these five were written again:

  | Case | Result |
  |---|---|
  | O3, linked file deleted | `broken_link`: "CustomRecoveryWithWriter isn't in the code any more (recovery.go)". Judge not asked |
  | X13, moved to another file | Nothing. Same package, so the same function |
  | X14, renamed behind a wrapper | A note, no finding. Judge not asked |
  | `BasicAuthForRealm` renamed to `BasicAuthWithRealm` | A note, no drift. `BasicAuth`, which calls it, changed and is listed as a gap |
  | H4, a helper it calls renamed | Judged as usual |
