# Remove the force flag from `specpin login`

Decided by Aashu on 30 December 2026. It replaces the decision of 29 December, where `specpin login --force` replaced a login that still worked.

**Files:** `cmd/specpin/auth.go`, `cmd/specpin/main.go` (usage), `cmd/specpin/auth_test.go`, `cmd/specpin/testdata/golden/login.txt`, `README.md`, `docs/plan/v0.1.md`, `docs/login/module-2-commands/IMPLEMENTATION.md`

**Why.** The flag replaced the login on the computer but never ended the old one on the server. Logging out first does both.

| Saved login | What `specpin login` does |
|---|---|
| None | Logs in |
| Still works | Says "You're already logged in as <email>." and "To switch accounts, run specpin logout first.", exits 0 and changes nothing |
| Ended | Says so and logs in again |
| Server can't be reached | Stops and keeps the saved login |

The email is the one the server gives now, not the one that was saved. `specpin login --force` fails like any unknown flag, with exit code 2.

`specpin hook install --force` is another command's flag and stays. The usage text lists all commands, so it still shows that one.

**Done when:** `go test -race ./...` passes, also on Linux, macOS and Windows CI.
