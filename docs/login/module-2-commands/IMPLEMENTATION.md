# Module 2: Commands (C4, C5)

**Files:** `internal/browser/browser.go` (new), `internal/ui/server.go`, `cmd/specpin/auth.go` (new), `cmd/specpin/main.go`, `cmd/specpin/auth_test.go` (new)

| Command | What it does |
|---|---|
| `specpin login` | Shows the code and the link, opens the browser, waits for the approval, saves the login. `--no-browser`, `--name` |
| `specpin whoami` | Asks the server who the login belongs to |
| `specpin logout` | Ends the login on the server and deletes it here, also without a connection |

- Over SSH, or without a screen, it only prints the link.
- It opens only pages of the server it talks to.
- Nothing secret is ever printed.
- With a saved login that still works, `login` says so and changes nothing. To switch accounts, log out first. One that has ended is replaced without asking. (Changed on 30 December, see [remove-force](../../login-leftover/remove-force/IMPLEMENTATION.md).)

**Done when:** `go test -race ./...` passes on Linux, macOS and Windows.

## Different from the guide

- **Golden files** for the output of the three commands, as this repo does for others.
- **`TestLocalCommandsNeverCallServer` also runs `link` and `ack`,** the other two steps of the normal flow.
