# Module 1: Rules and client (C1, C2, C3)

**Files:** `CLAUDE.md`, `internal/auth/` (new), `internal/api/` (new)

- **Rules first.** `CLAUDE.md` said that nothing is written outside `.specpin/` and said nothing about the network or secrets. It now allows the login file, and says that only server commands use the network.
- **`internal/auth`** keeps one login per server in `<user config folder>/specpin/credentials.json`, readable only by its owner. `SPECPIN_TOKEN` wins over the file. `SPECPIN_SERVER` picks the server. Plain `http` works only for this computer.
- **`internal/api`** is a small client: 15 seconds at most, answers up to 1 MB, and errors that say what to do.

**Done when:** `go test -race ./internal/auth ./internal/api` passes.

## Checked against the code

| The guide assumed | What the code does |
|---|---|
| The server's answers have `success`, `message`, `data` and `code` | Yes. Tried with the real server |

## Different from the guide

- **`error` is not read as a second name for `code`.** The server never sends it.
- **Redirects aren't followed.** The server's API never redirects, and following one could send the token or the device code somewhere else, or unencrypted.
