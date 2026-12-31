# 02-release-check-target: implementation

Step C02 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C02. Release check against a target (`02-release-check-target`)

From the connect-pull guide's Dec 31 change.

**Files:** `cmd/specpin/release.go` (rewritten, from the reference), `internal/gitx/remote.go` (`ResolveTarget`, `HeadCommit`, `IsDirty`, `FilesAt`, `ShowAt`).

Decided Dec 31: the release check works like a pull request. Your side is always your latest commit (HEAD). You name the target. It compares the committed links on both sides and runs link and verify only on what differs, from both sides. specpin keeps no state per branch, and a local run sends nothing anywhere.

`specpin release check --target <branch|commit> [--yes] [--json] [--remote origin]`:

1. Needs a connected repo with a pulled copy (otherwise "Run specpin connect" or "Run specpin pull", exit 1). No login needed: it never calls the server.
2. **Your side:** HEAD's commit. Uncommitted changes are not checked; if there are any (tracked files only), it says "You have uncommitted changes. They aren't checked; commit them to include them." For uncommitted work, `specpin link` and `specpin verify` are the tools (Aashu, Dec 31).
3. **The target** (`gitx.ResolveTarget`): something that looks like a commit SHA and that git knows is that exact commit (one `git fetch` first if git doesn't have it yet). Anything else is a branch: `git fetch <remote> +refs/heads/<b>:refs/remotes/<remote>/<b>`, then its latest commit, the same thing a PR merge compares against (decided Dec 31). With no remote at all, a local branch of that name. A target starting with `-` is refused, so it can't pass an option to git.
4. Not found: "Couldn't find <target>: it isn't a branch on origin or a commit git knows." Fetch failed: "Couldn't fetch <target> from origin. Check your connection and access, then try again." Both exit 4 (couldn't check).
5. Same commit on both sides: "<branch> is at the same commit as <target>. Nothing to check." (exit 0, no prompt).
6. **Prompt**, showing both resolved commits: "Run the release check of feature/wallet (HEAD 4f2a91c) against main (9c03e7b)? [y/N]". A commit target reads "against commit 9c03e7b". Anything but y or yes prints "Not run." and exits 0. With no terminal (CI) and no `--yes`, it refuses: "release check asks before it runs. Add --yes to run it without asking, for example in CI." (exit 2).
7. **Read the links** at both commits with `git ls-tree` and `git show` (`linkfile.LoadAt`), never the working tree.
8. **Diff** by rule key and symbol (`linkfile.Diff`): added (only on your side), changed (version, text hash or state differs), only on the target.
9. **Check only those rules:** a link only on the target is reported as "only on <target>: not linked on this branch"; a link to a rule not in the pulled copy says to pull; a link behind its rule's version, or marked needs recheck or orphaned, says to recheck; then `checkRules` runs verify's checker for just those rule keys. ⚠ Point `checkRules` at verify's checker, reading the linked code at HEAD (`git show HEAD:<path>`), so uncommitted edits don't count.
10. **Output and exit:**

```
$ specpin release check --target main
Fetching main ... done
Run the release check of feature/wallet (HEAD 4f2a91c) against main (9c03e7b)? [y/N] y
Links: 1 added, 1 changed, 1 only on main
Checking 3 rules ...
  WAL-3   linked to v2, the rule is now v3. Run specpin recheck WAL-3
  WAL-9   only on main: not linked on this branch
  WAL-20  drift: refund limit in code is 50000, rule says 20000
3 problems. Nothing was sent; your PR's check will report the same.
```

| Exit | When |
|---|---|
| 0 | no problems, nothing differs, same commit, or the person answered no |
| 2 | usage: no `--target`, or no terminal and no `--yes` |
| 3 | problems found (the CLI's drift code) |
| 4 | couldn't check: target not found or not fetched, a links file can't be read |

`--json` prints `{head, target, target_kind, added, changed, only_on_target, rules_checked, findings: [{rule_key, symbol, kind, text}]}` for CI and agents. In CI: `specpin release check --target "$GITHUB_BASE_REF" --yes --json` with the full history fetched (`fetch-depth: 0`). Sending that result to the dashboard for the owner comes with the PR check (see OVERVIEW.md, "The Dec 31 change").

**Tests:** in the reference, `TestReleaseCheckAgainstBranch` (fetches, diffs, checks only the differing rules, exit 3, nothing sent), `TestReleaseCheckAgainstCommit`, `TestReleaseCheckAnswerNoRunsNothing`, `TestReleaseCheckNeedsYesWithoutTerminal` (and `--yes --json`), `TestReleaseCheckUnknownTarget`, `TestReleaseCheckSameCommit`, `TestReleaseCheckWarnsUncommitted`, `TestResolveTarget`, `TestHeadDirtyAndFilesAt`. In the repo add `TestReleaseCheckUsesVerifyAtHead` (a drifting link at HEAD is found; an uncommitted fix doesn't hide it).

**Done when:** the tests pass and the example above is what a real run prints.
