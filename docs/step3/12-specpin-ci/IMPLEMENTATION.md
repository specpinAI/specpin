# 12-specpin-ci: implementation

Step C12 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C12. specpin ci (`12-specpin-ci`)

**Files:** `cmd/specpin/ci.go` (new), `internal/api` (OIDC trade, send checks), `internal/ci/github.go` (new: reads the GitHub Actions environment), tests.

One command that does the whole PR check in CI (design: Suggestion, approved with the design). GitHub Actions only in v1 (decided Dec 31).

1. **Refuse outside GitHub Actions on a pull request:** needs `GITHUB_ACTIONS=true` and `GITHUB_EVENT_NAME` of `pull_request`. Otherwise: "specpin ci runs in GitHub Actions on pull requests. Locally, use specpin release check --target <branch>." (exit 2).
2. **Sign in with OIDC:** request a token from `ACTIONS_ID_TOKEN_REQUEST_URL` with `&audience=specpin.dev`, using `ACTIONS_ID_TOKEN_REQUEST_TOKEN`. Missing: "This job can't get a GitHub OIDC token. Add `permissions: id-token: write` to the workflow." (exit 4). Trade it at `POST /api/v1/auth/oidc` for the 15-minute specpin token. Both tokens stay in memory only; never printed, logged or written.
3. **What to check:** from `GITHUB_EVENT_PATH` read `pull_request.number`, `pull_request.head.sha` and `pull_request.base.ref`. Use `head.sha`, not `GITHUB_SHA` (GitHub's merge commit). Refuse if HEAD isn't `head.sha` ("Check out the PR's head: actions/checkout with the default ref is fine").
4. **Pull** the rules (with approvals and the ignore list) using the CI token.
5. **Run** the release check against `origin/<base.ref>`'s latest commit, with `--yes`, plus the not covered list (C08), the judge with drafts (C09) and body hashes (C05).
6. **Send** one `CheckRun` to `POST /api/v1/repos/:id/checks`: PR number, head and target commits, target branch, `RunID` = `GITHUB_RUN_ID-GITHUB_RUN_ATTEMPT`, findings and notes. More than 500 findings: send nothing and say "This PR has N findings; specpin takes 500 at most. Split the PR." (exit 4).
7. **Couldn't check** (target not found, links file unreadable, judge errors don't count): send `Outcome: couldnt_check` with the reason, so the check run shows it, and exit 4.
8. **Exit code:** 0 once the run is sent, whatever it found (decided Dec 31). The specpin check run, written by the server, carries the result (warn, or fail on a strict repo), so the job isn't red twice.
9. **Output:** the same lines as release check, then "Sent to specpin: 3 findings, 1 note. See the specpin check on this PR." Nothing about tokens.

Fork PRs are out of v1 (decided Dec 31): GitHub gives a fork's job no OIDC token, so item 2's message applies.

**Done when:** the tests pass against a fake server, and on a real PR in SpecpinBackend the job prints 'Sent to specpin' and the specpin check appears on the PR.

## What was found, and what differs

- **⚠ `actions/checkout` with the default ref doesn't check out the PR's head** but GitHub's merge commit. Refusing whenever HEAD isn't the head would have refused every run. The check reads both sides from commits and never from the work tree, so it only needs the PR's commit to be there, which `fetch-depth: 0` does. Without it, the run says so.
- **⚠ Rules without code can be hundreds** in a young project, and they don't come from the pull request. They would push every run over 500 findings. They give way first, and a note says how many aren't listed. "Split the PR" is only said for findings that are the PR's own.
- **A newer commit was pushed meanwhile:** the server ignores the run, and the job says so and ends with 0.
- **From a fork** the message says that forks aren't supported yet, because adding the permission wouldn't help.
- The rules are pulled into memory. Nothing of `specpin.yaml` is needed, because the token already says which repo it is.
- Not yet run in a real GitHub job: that needs the server online and is in the gate.

### Follow-up of 1 January 2027

- **An unreachable server ends with 4.** Nothing was checked, and 4 says that. 1 looked like a fault of the job. The same goes for a proxy without its server (502, 503) and for a run that the server couldn't take.
- The job is red then, and there is no check on the pull request, because only the server can write one. Where the check is required, that blocks the merge until the job runs again. A strict repo still fails on "couldn't check", as built.
