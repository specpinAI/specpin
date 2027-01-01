# 08-not-covered: implementation

Step C08 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C08. Not covered: changed code with no rule (`08-not-covered`)

**Files:** `cmd/specpin/release.go`, ⚠ the function index in `internal/drift`, `internal/gitx` (changed files between the target and HEAD), tests.

Decided Dec 31: a gap is a warning, reported to the dashboard, never a failure, even on a strict repo.

1. List the files the PR changed: `git diff --name-only <merge-base(target, HEAD)>..HEAD` (the same files GitHub's Files changed tab shows).
2. In those files, list the functions whose body hash differs from the target's (or that are new).
3. Each such function that no committed link names (on HEAD's side) is a `not_covered` finding: `Symbol`, `File`, `BodyHash`, text "TopUpLimit changed and no rule is linked to it."
4. **Skipped by default** (decided Dec 31): test files (`*_test.go`, files under `testdata/`), generated files (first lines contain `Code generated` and `DO NOT EDIT`), `vendor/`. ⚠ Suggestion for the default list; other languages come with their own patterns when the drift engine supports them.
5. The repo's ignore list comes down with pull (`Ignore`, C06) as gitignore-style patterns; a file matching it is skipped too.
6. Locally, gaps print under their own heading and don't change the exit code: `2 functions changed with no rule linked (warnings): TopUpLimit, ...`. ⚠ Suggestion.
7. In `--json` they are findings with kind `not_covered`.

**Done when:** a PR that changes one linked and one unlinked function reports the unlinked one as not covered, and exit 0 when the linked one is fine.

## What was found, and what differs

- **⚠ Compared with the merge base, not the target's latest commit.** If the target changed a function after this branch started, the two differ although this pull request didn't touch it. GitHub's "Files changed" compares the same way.
- **⚠ What is skipped by default:** the code index never reads generated files, `testdata/`, `vendor/`, `node_modules/` or folders starting with `.` or `_`. Tests are read, and left out here.
- A function that only got another name or file isn't new.
- Only functions and methods count, not types, constants or variables.
- The patterns of the ignore list are checked against git itself in a test. No library was needed.
- **The summary names at most ten functions** and says how many more there are. `--json` has all.
- The module of a gap is that of the other links in the file, or in the folder. When they disagree it is left empty.
