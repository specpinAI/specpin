# specpin login: leftover fixes

What was still open after `specpin login` worked end to end. The plan is `LEFTOVER-FIXES.md`, kept outside the repos. This list is the same in SpecpinBackend, SpecpinDashboard and specpin. Each item has its folder in the repo it belongs to.

## Code

| | Item | Repo | Done when | Status |
|---|---|---|---|---|
| [x] | L-B1 The token poll has its own limit per IP address | SpecpinBackend | `TestPollHasItsOwnIPLimit` and `make test` pass | Built |
| [x] | L-B2 The IP address and the name of the computer reach the approve page | SpecpinBackend | The test passes | Was already there |
| [x] | L-D1 A failed Approve or Deny shows a message | SpecpinDashboard | The three tests and the existing ones pass | Partly there, finished |
| [ ] | [L-C1](L-C1/IMPLEMENTATION.md) Four tests for decided behaviour | specpin | `go test -race ./...` passes on Linux, macOS and Windows CI | Built. Waits for macOS CI |
| [x] | [L-C2](L-C2/IMPLEMENTATION.md) `specpin version` works | specpin | `./specpin version` prints `0.1.0-dev`, and a snapshot build prints the snapshot version | Was already there |
| [ ] | [Remove force](remove-force/IMPLEMENTATION.md) `specpin login` has no force flag | specpin | `go test -race ./...` passes, also on Linux, macOS and Windows CI | Built. Waits for macOS CI |

## Deploy

- [ ] On dev, when Aashu says so

## Tests by hand on dev (Aashu)

- [ ] L-T1 Log out, log in, and log in again, which says "already logged in". Done when: All three steps behave as written
- [ ] L-T2 A login that was revoked or has expired. Done when: All three steps behave as written
- [ ] L-T3 Log in over SSH. Done when: All three steps behave as written
- [ ] L-T4 Windows. Done when: All three steps behave as written
- [ ] L-T5 Local commands work offline. Done when: Both behave as written

## Aashu's steps

- [ ] L-A1 Merge the CLI pull request. Done when: CI is green on Linux, macOS and Windows, with the tests of L-C1 in
- [ ] L-A2 Decide on code signing. Done when: Decided
- [ ] L-A3 Decide how approved rule sets are signed. Done when: Decided. Built with step two
