# 06-pull: implementation

From CLI.md step C6 of the step two implementation guide. Read OVERVIEW.md for the flow, the API contract and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C6. `specpin pull` (`06-pull`)

**Files:** `internal/remote/` (new package, from the reference: `store.go`, `diff.go`, `links.go`, `release.go`), `cmd/specpin/pull.go` (new, from the reference).

One command, no fetch (decided Dec 30): local rules are a read-only copy of what's approved, so pull replaces the full list in one atomic write. There is nothing to merge.

**The local copy** is `.specpin/remote/rules.json` (`remote.Copy`): wire version, project, repo (with release pattern and default branch), project rules version, the filter used, `pulled_at`, `checked_at`, `pulled_by`, the rules, this repo's release answers, and `previous` (the old wording of changed rules while a link still needs recheck). Written to a temp file and renamed; a crash mid-write leaves the old file. A damaged file says "Run specpin pull to replace it", and the next pull heals it.

**The command:** `specpin pull [--dry-run] [--json]`

1. Find the root; read specpin.yaml (none: "This repo isn't connected. Run specpin connect." exit 1; unknown keys warn).
2. Load the old copy, if any, and send its version as `since` (0 on the first pull, or when the copy belongs to another repo because specpin.yaml was replaced).
3. Make sure `.specpin/` is in `.git/info/exclude` (a fresh clone has neither; skipped with `--dry-run`).
4. `GET /api/v1/repos/:id/rules?since=N`. Errors map to the errors table (`serverError` in `serverctx.go`):

| Answer | Message | Exit |
|---|---|---|
| offline | Can't reach dev.specpin.dev. Your rules are v15 from 2 days ago; verify will use them. | 1 |
| 401 | Your login has ended. Run specpin login. | 4 |
| 403 `not_a_member`, with a local copy | You're no longer a member of Wallet. Ask its owner if this is a mistake. | 4 |
| 403 `not_a_member`, never pulled | You're not a member of this repo's specpin project. Ask its owner to add <your email>. | 4 |
| 404 `repo_not_connected` | This repo was removed from Wallet on the dashboard. Ask the owner, or delete specpin.yaml. | 4 |
| 404 `project_not_found` | The project in specpin.yaml no longer exists. | 4 |
| 426 | This specpin (0.3.0) is too old for the server. Update it and try again. | 4 |
| 429 | Too many requests. Try again in a minute. | 1 |
| 5xx | dev.specpin.dev had a problem. Try again in a minute. | 1 |

   **Decided Dec 30 (open question 9): when someone is removed, pull deletes nothing.** The pulled rules already on the laptop stay; the next pull is simply refused.
5. `changed: false`: move only `checked_at` and print "Rules v17, already current."
6. Otherwise build the new copy, compare with the old (`remote.Diff`: new, changed, retired; a rule that left this repo's filter counts as retired here), update link states (`remote.Mark`, below), keep the old wording of changed rules that links still point at (`remote.CarryPrevious`), save, and print.
7. Warn once (never block) if no remote here matches the repo the server names: "specpin.yaml points to specpinAI/SpecpinBackend but no remote here does. Is this a copy?" Membership, not the remote, is the gate, so pull works in a fork for members (decided Dec 30, open question 7).

First pull:

```
Project Wallet - repo specpinAI/SpecpinBackend
Rules v15 (new copy). Strict: Wallet, Notifications as backend, plus 3 contract rules.
  42 rules saved.
Next: specpin verify
```

Later pulls:

```
Rules v15 -> v17.
  new      FR-20  Refund needs a reason code
  changed  FR-3   Login locks after 5 failed attempts
  retired  FR-7
43 rules saved.
3 of your links point at changed or retired rules. Run specpin verify.
```

One line per new, changed and retired rule (key and the first 60 characters), the count saved, and how many links point at changed or retired rules. Rules that only changed module, roles or contract flag are counted in one line. When the filter changed, it prints the new one. An untagged repo prints "This repo isn't tied to modules yet, so it gets every module's rules. The project owner can tag it on the dashboard (Repos)." `--dry-run` shows the same and writes nothing. `--json` prints the same as data (`pullResult`), for scripts and agents.

**Link states after a pull (decided Dec 30, "needs recheck"):** every local link records the rule version and text hash it was made against. `remote.Mark` sets:

- rule gone from the copy (retired, or moved to a module this repo doesn't serve): **orphaned**;
- rule version above the link's: **needs_recheck**, and it stays so until a person runs `specpin recheck`; pull never clears it;
- a link with no version yet (made before the repo was connected): same text hash, it takes the version and stays **current**; different or unknown text, **needs_recheck**;
- an orphaned link whose rule comes back (module unarchived): **needs_recheck**, because nobody checked it while it was gone.

Projects start fresh (decided Dec 30, open question 16), so links use the server's rule keys (FR-3) from the first pull and there is no mapping from older local IDs.

The reference reads and writes links through a `linkStore` interface with a no-op default. C7 plugs in the real store.

**Tests (in the reference):** `TestSaveLoadAndNoCopy`, `TestPullReplacesAtomically` (a fake crash between write and rename leaves the old file and no temp files), `TestDamagedCopySaysPull`, `TestPullDiff` (and key order FR-3 < FR-8 < FR-20), `TestPullMarksNeedsRecheck`, `TestPullMarksOrphaned`, `TestFirstPullComparesTextHash`, `TestCarryPrevious`, `TestStale`, `TestPullFirstThenDiffThenUnchanged` (golden output for the diff; `since` is 0 then 15), `TestPullUnchanged` (on "already current" only `checked_at` moves), `TestPullDryRunWritesNothing`, `TestPullJSON`, `TestPullRemovedKeepsFiles`, `TestPullNeverAMember`, `TestPullErrorsTable`, `TestPullOffline`, `TestPullNotConnected`, `TestPullWarnsWhenNoRemoteMatches`, `TestPullUntaggedNotice`.

**Done when:** the tests pass and `specpin pull` in a connected clone against a local backend saves the rules.

## What was found, and what differs

| The guide assumed | What was found, or done |
|---|---|
| Links can be read and written per link, through a `linkStore` interface | Links are kept in link sets, one per doc, and a doc is what every command works on. Pull therefore also writes the rules as a doc, `project-rules`. See `docs/decisions/0005`. `remote.LoadLinks` and `Links.Save` replace the interface; there is one real store, so no interface is needed |
| Marking edits links in place | Link sets are append-only here (CLAUDE.md), so a pull that changes a link's state adds a new approved set. A proposal still waiting for approval stays the latest one (`TestPullKeepsAProposalWaiting`) |
| A link needs recheck when the rule's version is above the link's | Also when the text hash differs. After `connect --force` to another project, two different rules can both be FR-3 version 1 (`TestPullAfterTheRepoChanged`) |
| Links made before the repo was connected are matched by key | Local IDs are unique only within a doc, so a link is taken over when the text is the same, or when exactly one local doc uses the ID. Links to rules the project doesn't have stay local; they aren't called "retired" |
| Warnings are printed with the rest | To stderr, so `--json` stays valid JSON |
| "plus 1 contract rules" | "plus 1 contract rule"; nothing when there are none |
| ⚠ `renameRetry` on Windows | `internal/atomicfile` does it for rules.json too |

An answer that says "unchanged" about another version than the one asked for is an error, not "already current".
