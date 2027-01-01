# 01-committed-links: implementation

Step C01 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C01. Committed links (`01-committed-links`)

From the connect-pull guide's Dec 31 change.

**Files:** `internal/linkfile/` (new, from the reference), `internal/gitx/remote.go` (`EnsureSpecpinExcluded`, `EnsureAttribute`), `internal/remote/links.go` (`LinkRef.Module`), `cmd/specpin/connect.go`, `cmd/specpin/pull.go`, `cmd/specpin/serverctx.go`, the link command and `init` (⚠ both).

Decided Dec 31: links live in the repo, so they travel with the code across branches and merges. Pulled rules (`.specpin/remote/`) and the other local files stay out of git.

1. **One file per module** at `.specpin/links/<module-key>.yaml`. The key is the module name in lower case with anything other than letters and digits turned into one `-` (`Wallet API` → `wallet-api.yaml`); project-wide rules go in `project.yaml`. One file per rule was ruled out on the call: too many files.
2. **One link per line, sorted** by rule key (WAL-3 before WAL-20) and then symbol, strings JSON-quoted, so two branches that link different rules in the same module usually merge without a conflict:

```yaml
# specpin links for Wallet. Written by specpin; commit this file.
# One link per line, so git can merge most changes on its own.
version: 1
module: "Wallet"
links:
  - {rule: "WAL-3", symbol: "internal/wallet.ApproveRefund", rule_version: 2, rule_text_hash: "sha256:9f2c", state: current}
  - {rule: "WAL-20", symbol: "internal/wallet.RefundReason", rule_version: 1, rule_text_hash: "sha256:41ab", state: current}
```

   `version` lets a later binary refuse a file it doesn't understand. A broken file (for example a merge conflict left in it) names the file and says to fix it or check it out again.
3. **The exclude file:** `.git/info/exclude` holds `.specpin/*` and then `!.specpin/links/`. An old `.specpin/` line is removed, because git can't re-include a file inside an excluded folder (`gitx.EnsureSpecpinExcluded`; connect, pull and init call it). Still never `.gitignore`.
4. **`.gitattributes` from day one:** `connect` adds `.specpin/links/** linguist-generated=true` when it's missing, so GitHub folds link changes in PR diffs (a reviewer can still expand them). Its commit hint then reads `git add specpin.yaml .gitattributes`. `linkfile.Store.Save` adds the line too if someone removed it, and says so. Decided Dec 31: "you have to do it from day one". `.gitattributes` and the links files are the CLI's first tracked files besides `specpin.yaml`, so the CLAUDE.md rule changes (C03).
5. **The store:** `links = linkfile.Store{}`. Save files each link under its rule's current module from the pulled copy, so a rule that moved module moves file on the next save; a rule no longer in the copy (orphaned) stays where it was; files no longer needed are removed. Each file is written atomically.
6. ⚠ **The link command** writes through the same store. On the first run in a repo that still has step one's local link records, move them into the files once and remove the old records (keep every field the old record had: add it to `linkfile.entry` and the line format if the reference lacks it).
7. **Pull** keeps working as before; its `links.Save` now rewrites the committed files, so a pull can leave link changes to commit (a rule moved module, a link marked needs recheck). Pull's output already says how many links need a look.

**Tests:** in the reference, `TestEncodeOneLinkPerLineSorted`, `TestRoundTrip`, `TestKey`, `TestSaveOneFilePerModule`, `TestLoadAtReadsTheCommitOnly`, `TestDiff` (internal/linkfile), `TestEnsureSpecpinExcludedMigrates`, `TestEnsureAttributeOnce` (gitx), and the updated `TestConnectAddsExclude` and `TestConnectOneMatch`. In the repo add `TestLinkCommandWritesCommittedFile` and `TestOldLinksMovedOnce`.

**Done when:** a link made in a connected repo shows up in `git status` as `.specpin/links/<module>.yaml`, `.specpin/remote/` doesn't, and the tests pass.

## What was found, and what differs

- **⚠ The reference code isn't here.** The guide says `internal/linkfile`, the new `release.go` and their tests come "from the reference", but `cli-reference/` still has the version from before Dec 31. Everything was written from the text, with the test names it gives.
- **⚠ A link has far more fields than the example line.** The old records hold the status, the agent's explanation, the role, the file and lines, up to eight fingerprints and the commit the code was at. All are kept, on the same line, because CI has only this file to compare the code with. A line is therefore long; GitHub folds the file.
- **The commit is per link.** It used to be one for the whole link set. Links in one file now come from different branches. After a squash the commit can be gone from the history: blame and explanations then use the latest commit where the code has the link's fingerprint.
- **⚠ Links sit in the store as doc `project-rules`** (decision 0005), so there was no `Links` interface to replace with `linkfile.Store{}`. `linkfile.Approved`, `Replace` and `Save` do that job, as functions.
- **Approving a proposal changes only the rules it is about.** It used to replace the whole link set. With committed files that would undo links that a merge brought in meanwhile.
- **"The old records" are two things:** the link sets of `project-rules`, which are moved and removed, and links made to local docs before the repo was connected. The latter are copied, as pull already did, and stay with their local docs.
- **verify knows a link that is newer than the pulled rules** and says to pull. Before, it would have called the link orphaned.
- Extra cases handled: a module name that isn't ASCII, or is `AUX` on Windows; a `.gitignore` that hides `.specpin`; one link on two lines after a merge; `commit` in a file can't be used to pass git an option.
- An existing connected repo gets the `.gitattributes` line on its next `specpin connect`, or with its first link.

### Follow-up of 1 January 2027

- **A module called Project has `module-project.yaml`.** Its key came out as `project`, which is the file of the project-wide rules, so both were in one file under one module name. A module called "Module Project" gets a bit of its hash added, or it would now share that file.
- This is in part two (`step3-part2`), not in the PR of part one. Nothing is released between the two.
