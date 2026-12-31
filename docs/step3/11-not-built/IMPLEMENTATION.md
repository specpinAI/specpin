# 11-not-built: implementation

Step C11 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C11. Not built: rules with no code (`11-not-built`)

**Files:** `cmd/specpin/release.go`, `wire/wire.go` (kind `not_built`), tests.

Change on Dec 31 evening: each PR also lists rules with no code.

1. After CI linking, an approved rule in this repo's modules (from the pulled copy) that no link at HEAD names is a `not_built` finding: rule key, version, module, text "WAL-14 has no code linked to it."
2. Priority: P3, a warning that never fails the check, even on a strict repo (decided Dec 31).
3. Locally, `release check` lists them under their own heading as warnings, without changing the exit code; in CI they go in the run.
4. **Lost its code** (decided Dec 31: a real alert only when a rule that had code loses it): a not built rule that the target's links still name is sent with `LostCode: true`. ⚠ Suggestion for how it's detected.
5. Contract rules and rules marked for another repo's role don't count (⚠ step two's role filter already decides which rules this repo pulls).

**Done when:** a repo with one rule and no code for it shows one not built finding, and exit 0.

## What was found, and what differs

- **⚠ "Lost its code" needs three commits.** A branch that is simply behind lacks links the target got meanwhile, and would raise an alert for each. A rule lost its code when it had a link where this branch started, still has one on the target, and has none here.
- **Three kinds of rules aren't listed:** contract rules, as the guide says; non-goals, which are met by having no code; and rules whose link says "not applicable", because a person approved that.
- When only the target has the link and nothing was lost, the finding about that link is enough.
- **⚠ Roles:** the server already sends only the rules for this repo's role, so there is nothing to filter here.
- Built together with C07 and C08, because the three share the comparison.
