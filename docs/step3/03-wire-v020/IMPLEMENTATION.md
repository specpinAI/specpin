# 03-wire-v020: implementation

Step C03 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C03. Wire v0.2.0 and what goes away (`03-wire-v020`)

From the connect-pull guide's Dec 31 change.

**Files:** `wire/wire.go` and test, `internal/api/client.go` and test, `internal/remote/` (`release.go` deleted, `store.go`), `internal/gitx/remote.go` and test, `cmd/specpin/verify.go` (⚠), README, usage text, CLAUDE.md, changelog.

Backport, skip and the release branch pattern were dropped on Dec 31: links move forward with the code, so a merged change carries its rules, and the owner's approve or reject on the PR covers the rest.

1. **wire:** remove `RepoRef.ReleasePattern`, `RulesResponse.Releases` and the release types (`ReleaseAnswers`, `RuleDecision`, the decision constants, `ReleaseMissingRequest`, `ReleaseMissingResponse`). `Version` stays 1: an old binary just doesn't see the keys. `TestJSONNames` now also checks they're gone.
2. **Tag `wire/v0.2.0` on main** once this PR is merged to main, when Aashu says, so the backend can move to it (B01). wire/v0.1.0 stays as it is.
3. **api:** remove `ReleaseMissing`. **remote:** remove `Copy.Releases`, `Decision`, `NewerSince`, `Required` and `release.go` (an old rules.json with a `releases` key still loads). **gitx:** remove `CutPoint` and `MatchRelease` and their tests.
4. **verify:** remove the release-branch handling from connect-pull C7 (07-verify-whoami (built)) step 5 (skipped, backported, waiting on the owner) and `TestVerifyReleaseBranchAnswers`.
5. **CLAUDE.md, writing files:** "Never write outside `.specpin/`, except `.git/info/exclude`, the pre-push hook, the user config folder (login), `specpin.yaml` at the repo root (connect only) and one line in `.gitattributes` (connect, and the links store when it's missing). The links in `.specpin/links/` are committed; everything else in `.specpin/` stays out of git."
6. **README:** links are committed, one file per module, folded in PR diffs; the new `release check --target` usage and exit codes; what leaves the laptop: release check sends nothing. Usage text and changelog to match.

**Tests:** `TestJSONNames`; the removed tests are `TestReleaseCheck`, `TestReleaseNewerAndRequired`, `TestMatchRelease`, `TestCutPoint` and `TestVerifyReleaseBranchAnswers`. gofmt, go vet and `go test -race` green on Linux, macOS and Windows.

**Done when:** nothing in the repo mentions release patterns, cut points, backport or skip, and the tests pass.

## What was found, and what differs

- **The tag is Aashu's** (C03.2): `wire/v0.2.0` goes on `main` after this is merged there.
- **`gitx.DefaultBranch` went too.** Only the old release check used it.
- verify's `skipped` state, its count, `rules.release` and `waiting_on_owner` in the JSON report, and the "Skipped" label in the local UI are gone with the answers they were for.
- `TestLoadOldCopyWithReleases` keeps the promise that a rules.json from before still loads. It holds the only mention of a release pattern left in the code. The docs of the earlier steps (`docs/connect-pull/`, `docs/plan/`) say what was true then and stay as they are.
- `TestCutPoint` also covered `CurrentBranch`, which has its own test now.

- **There is one tag, `wire/v0.2.0`, on `main`.** The guide has v0.2.0 for the first part and v0.3.0 for the types of the PR check. Both parts were merged before it was set, so it has everything.
