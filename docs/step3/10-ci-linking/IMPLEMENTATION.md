# 10-ci-linking: implementation

Step C10 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C10. CI suggests links for changed code that has no link (`10-ci-linking`)

**Files:** `cmd/specpin/ci.go`, `internal/linkfile` (a `made_by` field), `internal/api` (shortlist and confirm calls), `wire/wire.go` (new types, before `wire/v0.3.0` is tagged if this is approved in time; else `v0.4.0`), tests.

Change on Dec 31 evening: CI is the linking safety net. Local linking stays as it is (the developer's own agent proposes, `specpin link` accepts); this path runs only inside `specpin ci`. Decided Dec 31: the GitHub App and CI never write to the repo. CI suggests links in one PR comment, with one command the developer runs locally to write the links file, then commits it.

1. **Find what needs a link:** the changed or new functions with no link, from C08's list (after its test, generated and ignore-list skips), grouped by module (the module of the file's links file; ⚠ for a file with no links yet, the repo's modules from pull).
2. **Shortlist:** `POST /api/v1/link/shortlist` with, per module, each function's name, file, signature and doc comment, and no bodies. The answer pairs rules with likely functions.
3. **Confirm:** `POST /api/v1/link/confirm` with the code of the shortlisted functions only. The answer is the confirmed links (rule key, version, symbol, file).
4. **Write nothing to the repo or the working tree.** Send the confirmed links with the run as `CheckRun.SuggestedLinks`; the server posts them in the PR comment (B12).
5. Until the developer commits them, those functions stay gaps and the rules they'd cover stay not built, but each such finding carries `Suggested: true` so the server folds them into one item per PR (decided Dec 31, B13).
6. The summary line: "CI suggests 3 links: TopUp → WAL-3, ... See the specpin comment on this PR."
7. Never log the code sent; it is read on specpin's server for the check and never kept. The binary calls no model itself in CI (decided Dec 31 evening). With `model_not_configured`, skip linking and say once that an owner can add the model key in Settings > Model.

Wire additions: `Link.MadeBy` (set to `ci` when the developer applies CI's suggestions, C13), `ShortlistRequest/Answer`, `ConfirmRequest/Answer`, `CheckRun.SuggestedLinks []SuggestedLink{RuleKey, RuleVersion, Module, Symbol, File}`.

**Done when:** on a PR that adds an unlinked function for an existing rule, the job prints 'CI suggests 1 link', the working tree is unchanged, and the run carries the suggestion.

## What was found, and what differs

- **⚠ `wire.Link` doesn't exist.** `made_by` is in the committed link file, and `SuggestedLink` in the wire. Both were in time for `wire/v0.3.0`.
- **⚠ A function whose module isn't clear is asked about in every module of the repo.** In a folder with links of one module, that module is taken. Every function is also held against the project-wide rules.
- **Only pairs that were asked about count.** An answer with another function or another rule is dropped. The rule's version and module come from the pulled rules, not from the answer.
- When asking for links fails, the job says so in a line and the check goes on.
- `TestCIWritesNothingToRepo` and a comparison in every CI test hold that `git status` is the same before and after. The rules stay in memory too. Only caches go to `.specpin/cache/`, which git doesn't see.
