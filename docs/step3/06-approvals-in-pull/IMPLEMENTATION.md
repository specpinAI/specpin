# 06-approvals-in-pull: implementation

Step C06 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C06. Approvals come down with pull (`06-approvals-in-pull`)

**Files:** `internal/remote` (store approvals and the ignore list), `cmd/specpin/pull.go`, the verify and release check reporting (⚠ `internal/drift`), tests.

`specpin pull` stores `answer.Approvals` and `answer.Ignore` beside the rules, in `.specpin/remote/approvals.json` and inside `rules.json`'s meta (temp file + rename, as rules are written today). Nothing is written to the committed links: specpin never writes to the repo for an approval (decided Dec 31).

How verify and release check use an approval:

1. A drift result for a link is **approved** when an approval exists with the same rule key, the same symbol and the same body hash (C05) as the function now, and the approval's rule version is the rule's current version. It prints as `WAL-20  approved on the dashboard` and doesn't count as a problem (exit 0 if nothing else).
2. **The approved link counts as matching the new version** (design, approve section): a link whose rule version is behind the rule's current version is not marked needs recheck when an approval for the current version covers this symbol with the same body hash. Other links to the same rule are marked needs recheck as with any rule change.
3. If the function's body hash differs from the approval's, the approval doesn't apply: the link is checked as usual and the judge decides (decided Dec 31: a changed approved function is checked again, and the judge passes a harmless change).

`pull` prints the count: `3 approvals from the dashboard.` when there are any.

**Done when:** the tests pass, and after an approval on the dashboard a local `specpin pull` then `specpin release check --target dev --yes` prints the finding as approved and exits 0.

## What was found, and what differs

- **`approvals.json` is written before `rules.json`.** If a pull is cut off between the two, the rules are still the old ones, so the next pull brings everything again.
- **⚠ pull has to look at the code when there is an approval.** A link behind its rule's version is marked needs recheck by pull, in the committed file. To leave the approved one alone, pull compares body hashes, so it reads the code. Without approvals it doesn't.
- **verify has one more state, `approved`,** with a count in the summary. It is never sent to the agent.
- **The approval is a note in the release check**, `FR-1  approved on the dashboard`, and `--json` has `notes`.
- `specpin recheck` and `specpin link --only changed` still take an approved link that is behind as one to look at. Both are run by a person on purpose.
