# L-C1: Four tests for decided behaviour

**Files:** `cmd/specpin/auth_test.go`, `docs/plan/v0.1.md`

**What changed.** The four tests, and the fake server now remembers the name it was sent (`sawName`). **All four passed at once, so `auth.go` didn't change.**

| Test | Proves |
|---|---|
| `TestLoginNoBrowserFlag` | `--no-browser` opens nothing and prints the link |
| `TestLoginSendsDeviceName` | The hostname is sent, or what `--name` says |
| `TestLoginWithSavedLoginOfflineStops` | Without a connection, `login` stops and keeps the saved login |
| `TestLogoutLeavesEnvToken` | `SPECPIN_TOKEN` is named but never ended on the server. Only the saved login is |

**Different from the plan.** The plan says to copy the tests from the reference code, but neither copy of it has them. They are written from the plan's table.

**Done when:** `go test -race ./...` passes on Linux, macOS and Windows CI.
