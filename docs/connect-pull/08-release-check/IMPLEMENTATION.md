# 08-release-check: implementation

From CLI.md step C8 of the step two implementation guide. Read OVERVIEW.md for the flow, the API contract and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C8. `specpin release check` (`08-release-check`)

**Files:** `cmd/specpin/release.go` (new, from the reference); `missingOnBranch` pointed at verify's checker.

Decided Dec 30, in step two: old release branches check against the current rules. A rule approved after the release was cut and missing on that branch is raised to the owner as backport or skip, remembered per repo, release and rule, so nobody is asked twice.

`specpin release check [--json]`:

1. Needs a connected repo with a pulled copy.
2. The current branch must match the repo's release pattern (from the copy, default `release/*`); otherwise "release check runs on a release branch (release/*). You're on main." (exit 2).
3. The cut point: `merge-base` of the branch with the default branch (from the server's `default_branch`, else origin/HEAD, main, master), and that commit's time.
4. Newer rules: approved (current version) after the cut time (`Copy.NewerSince`).
5. Missing: newer rules that verify finds unlinked or failing on this branch. ⚠ Replace the reference's `missingOnBranch` (which counts "no current link" as missing) with a call into verify's checker, so failing links count too.
6. None missing: "Nothing to ask: all N rules approved since then are in this branch." Otherwise send only their keys, the cut commit and time to `POST /api/v1/repos/:id/releases/:release/missing` and print each rule's state:

```
release/1.2 was cut on Nov 20 (merge-base a1b2c3d).
3 rules approved since then are missing on this branch:
  FR-20  Refund needs a reason code            asked the owner now
  FR-21  Wallet top-up limit is 50,000         asked the owner now
  FR-9   Login locks after 5 failed tries      already answered: skip
Run specpin pull later to get the answers.
```

Only rule keys and the cut commit leave the machine, never code or file names. The answers come down with the next pull (`releases` in rules.json) and verify uses them (C7 step 5).

**Tests:** `TestReleaseCheck` in the reference (on main: exit 2; on `release/1.2`: only newer, unlinked rules are sent; the output names asked, waiting and answered rules). In the repo add `TestReleaseCheckUsesVerify` (a newer rule that is linked but failing is sent too) and `TestReleaseCheckNothingMissing`.

**Done when:** the tests pass.

## What was found, and what differs

| The guide assumed | What was found, or done |
|---|---|
| ⚠ `missingOnBranch` counts "no current link" as missing; use verify's checker | It runs `drift.Verify` and counts every state except match, moved, needs recheck and not applicable. A link whose code isn't on the branch counts, which matters most here: links aren't per branch, so on an old branch the code is what's missing (`TestReleaseCheckUsesVerify`) |
| A rule that needs recheck | Not missing: code is linked to it. Only a person can say whether it still matches |
| The date reads "Nov 20" | "20 Nov 2026", like every other date in this CLI |
| No default branch, or no merge-base | The message says what to run. A shallow clone, which CI usually has, gets its own: `git fetch --unshallow` |

The release branch's name is part of the address the CLI asks, so it does leave the laptop. CLAUDE.md and the README say so.
