# connect-pull: parent task list (specpin-cli)

Step two of specpin: connect and pull. Built from the approved design "specpin connect and pull: design (step two)" and the implementation guide (OVERVIEW.md and CLI.md). Tick a submodule only when every task in its own TASKS.md is ticked.

## Submodules

- [ ] `01-wire/` (C1): 5 of 6 tasks, see `01-wire/TASKS.md`
- [x] `02-gitx/` (C2): 7 of 7 tasks, see `02-gitx/TASKS.md`
- [x] `03-projectfile/` (C3): 4 of 4 tasks, see `03-projectfile/TASKS.md`
- [x] `04-api/` (C4): 4 of 4 tasks, see `04-api/TASKS.md`
- [x] `05-connect/` (C5): 6 of 6 tasks, see `05-connect/TASKS.md`
- [x] `06-pull/` (C6): 8 of 8 tasks, see `06-pull/TASKS.md`
- [x] `07-verify-whoami/` (C7): 11 of 11 tasks, see `07-verify-whoami/TASKS.md`
- [x] `08-release-check/` (C8): 5 of 5 tasks, see `08-release-check/TASKS.md`
- [x] `09-docs/` (C9): 5 of 5 tasks, see `09-docs/TASKS.md`

## Before calling step two done

- [ ] P1. Every submodule's TASKS.md is done (09-docs's first task done first) (all but C1.5, the wire tag, which waits for Aashu)
- [x] P2. gofmt -l . prints nothing, go vet ./... clean, go test -race ./... green on Linux, macOS and Windows (Linux and Windows on GitHub; macOS only on Aashu's Mac, because GitHub gave the job no macOS machine)
- [x] P3. The PR to dev is open; nothing merged, tagged or released without Aashu
- [x] P4. The wire module's path is settled (C1) and the backend imports it
- [ ] P5. Gate steps 1 to 8 in OVERVIEW.md pass, plus the release-branch check (passed on 30 December 2026 on this Mac, with the real backend, dashboard and CLI, a fake GitHub and no email; on dev.specpin.dev it waits for the deployment)
