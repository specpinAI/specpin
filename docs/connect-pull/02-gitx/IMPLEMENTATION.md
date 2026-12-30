# 02-gitx: implementation

From CLI.md step C2 of the step two implementation guide. Read OVERVIEW.md for the flow, the API contract and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C2. Git helpers (`02-gitx`)

**Files:** `internal/gitx/remote.go` and `remote_test.go` (new, from the reference).

| Function | Does |
|---|---|
| `TopLevel(dir)` | the working tree's root, where `specpin.yaml` lives |
| `CommonDir(dir)` | the shared `.git` folder via `git rev-parse --git-common-dir`, so a linked worktree uses the main checkout's remotes and exclude file |
| `Remotes(dir)` | fetch remotes from `git remote -v`, origin first, each with credentials removed and a normalised key |
| `StripCredentials(url)` | drops `user:password@` and `token@` from `https://` and `ssh://` URLs (keeps a bare `git@` on ssh). CI checkouts carry tokens there; they must never reach a request, a file or a log line |
| `NormalizeURL(url)` | ssh, scp-style (`git@github.com:acme/x.git`) and https all become `github.com/acme/x`: lower-case host, owner and name, no `.git`, no trailing slash, no default port. Local paths and `file://` give `""` |
| `IsShallow(dir)`, `RootCommit(dir)` | the oldest root commit; `""` in a shallow clone, without failing |
| `EnsureExcluded(dir, ".specpin/")` | adds the line to `.git/info/exclude` once; never touches `.gitignore` (decided Dec 30) |
| `CurrentBranch`, `DefaultBranch` | for `release check` |
| `CutPoint(dir, release, base)` | the merge-base of the release branch with the default branch and its commit time: when the release was cut. No tags or setup |
| `MatchRelease(pattern, branch)` | `release/*` matches `release/1.2`; `*` stops at `/`; a trailing `/**` matches deeper names. The server uses the same rule |

Errors never echo a URL back, because it may still hold a credential. ⚠ If `internal/gitx` already has a helper that runs git, use it instead of the reference's `git()` and keep the "never echo the URL" rule.

**Tests (in the reference):** `TestNormalizeURL` (one table of ssh, https, `.git`, case, ports and credential forms all give the same key; other hosts and local paths), `TestStripCredentialsNeverLeaks`, `TestMatchRelease`, `TestRemotesStripAndSort`, `TestRemotesInWorktree` (remotes found from a linked worktree; the exclude line goes to the shared `.git` once and `.gitignore` is never created), `TestNotARepo`, `TestRootCommitShallow`, `TestCutPoint`, `TestSubmoduleIsItsOwnRepo` (a git submodule finds its own root and remote, so it is connected on its own, as the design says).

**Done when:** the tests pass on Linux, macOS and Windows CI.

## What was found, and what differs

| The guide assumed | What was found |
|---|---|
| ⚠ A git runner may exist | It does: `run`, `Root` and `ErrNotRepo` in `gitx.go`. The new code uses them, through `quiet`, which drops git's own message so a URL is never repeated. There is no second `TopLevel` |
| `EnsureExcluded` and `CommonDir` are needed | `gitx.Exclude` already adds a line once, and finds the shared `.git` from a linked worktree. `init` uses it with `/.specpin/`, so connect and pull use the same call and the same line. Neither new function was added |
| `filepath.Match` for the release pattern | `path.Match`: on Windows `filepath.Match` lets `*` match a `/`, and the server would then disagree |
| `merge-base` with the local default branch | The remote's copy (`origin/main`) is asked first. A local `main` is often behind or was never checked out, and the cut point would be wrong or missing |
| `git remote -v` ends in `(fetch)` | In a partial clone it ends in `(fetch) [blob:none]`. The pattern allows that |

Three tests were added for these: `TestCutPointUsesTheRemotesDefaultBranch`, `TestErrorsNeverEchoAURL`, `TestRemotesInAPartialClone`.
