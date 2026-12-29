# specpin login, phase 0: CLI tasks

The common tracker for this repo's part of `specpin login`. The plan is the login implementation guide, steps C1 to C8, and its decisions are final. The server's part is built first.

**What it does:** `specpin login` prints a code and opens the browser. A person approves the code in the dashboard, and the CLI saves a token of its own. `whoami` shows who is logged in, and `logout` ends it. Every other command keeps working offline, without a login.

| # | Module | Guide steps | Tasks | Done |
|---|---|---|---|---|
| 1 | [Rules and client](module-1-rules-and-client/IMPLEMENTATION.md) | C1, C2, C3 | [4](module-1-rules-and-client/TASKS.md) | 4 |
| 2 | [Commands](module-2-commands/IMPLEMENTATION.md) | C4, C5 | [6](module-2-commands/TASKS.md) | 6 |
| 3 | [Pre-push hook](module-3-pre-push-hook/IMPLEMENTATION.md) | C6 | [2](module-3-pre-push-hook/TASKS.md) | 2 |
| 4 | [Releases and docs](module-4-releases-and-docs/IMPLEMENTATION.md) | C7, C8 | [6](module-4-releases-and-docs/TASKS.md) | 0 |
| | **Total** | | **18** | **12** |

Tick a task when its code and tests are done, and update the Done column here.

## Check before the pull request
- [ ] Every module's done check has passed
- [ ] `gofmt -l .`, `go vet ./...` and `go test -race ./...` are clean
- [ ] The end-to-end gate has run locally, with the real server, dashboard and CLI

## Waits for Aashu
- [ ] Review and merge the pull request, after the server's and the dashboard's
- [ ] The gate on the dev server: a Mac, a machine over SSH, and a Windows laptop
- [ ] The releases repo and its token, then the first tag
