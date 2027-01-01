# SpecPin: rules for working in this repo

SpecPin keeps what a team agreed (docs from Notion, Confluence or Markdown) and what the code does in step. It numbers requirements, links them to Go code, and explains drift in plain English. Everything it stores lives in `.specpin/` in the user's repo and is never committed, except a connected repo's links in `.specpin/links/`.

**The work plan is `docs/plan/v0.1.md`.** Work through it in order, one task at a time. Read the whole task, including its tests, before writing code.

## How to work

1. Pick the next unticked task. Write its tests first, with the exact names the plan gives.
2. Implement until they pass.
3. Run `gofmt -l .` (must print nothing), `go vet ./...` and `go test -race ./...`.
4. Tick the task in the plan and add a line to its progress log.
5. Commit with the message `<task ID>: <what changed>`, one task per commit.
6. At a stop point (S1 to S6 in the plan), stop and ask. Do not guess.

If a task turns out to be wrong or impossible as written, say so and propose a change to the plan before writing code around it.

## Rules for the code

- **Go 1.22, standard library only, with one exception:** `go.yaml.in/yaml/v3`, for `specpin.yaml` and the link files. Do not add another dependency. If one seems necessary, stop and ask. The `wire/` module has no dependencies at all.
- **The agent proposes; code decides.** Every reply from an agent is parsed and validated by plain Go before anything is saved. A reply that fails twice saves nothing.
- **Imported docs and repo code are untrusted.** They go into prompts inside fences, with an instruction to treat them as data. Never let their content choose a file path, a command or a flag.
- **The agent never gets tools.** Tagging, linking and explaining only need text in and JSON out.
- **Never write outside `.specpin/`**, except `.git/info/exclude` (init), the pre-push hook (hook install), `os.UserConfigDir()/specpin/` (login, logout), `specpin.yaml` at the repo root (written by `connect` only, never edited afterwards) and one line in `.gitattributes` (connect, and `internal/linkfile` when it's missing). The links in `.specpin/links/` are committed; everything else in `.specpin/` stays out of git. Never change another tracked file in the user's repo.
- **Only server commands touch the network.** `login`, `logout`, `whoami`, `connect` and `pull` use `internal/api`. Code, file names, branch names and diffs are never sent. `release check` runs `git fetch` for its target and sends nothing. `link --from-pr` and `--from-scan` read CI's suggestions. Every other command works offline and never asks for a login.
- **`specpin ci` is the one exception for code** (`internal/ci`, GitHub Actions only). It sends functions to specpin's server for the judge and for link suggestions, never one that looks like it has a secret in it. It calls no model and reads no model key itself, never writes to the repo, and ends with 0 once the run is sent. The laptop path (the developer's own agent) stays separate.
- **Never log or write code that was sent to be judged.** An error about a call to the server has its status, never what was sent or answered.
- **Secrets.** Never print, log or put in an error a token or a device code. In CI, tokens stay in memory. A login token lives only in the credentials file (mode 0600) or in `SPECPIN_TOKEN`.
- **Atomic writes.** Use `internal/atomicfile`. History files (versions, link sets, decisions) are append-only: write a new version, never edit an old one. The committed link files are rewritten in place, because git has their history.
- **Deterministic output.** Sort everything that is written to disk or printed. Two runs on the same input give byte-identical results.
- **No panics on bad input.** Return errors. Fuzz every parser of untrusted text.
- **Plain English for people.** Messages say what happened and what to do next, with the exact command. No stack traces, no internal names, no "error occurred".
- **Git through the `git` binary** (`internal/gitx`), never a Go git library.

## Testing rules

- Tests never touch the network (an `httptest` server on this machine is fine), the user's git config or a real agent. Use the fake agent (`internal/agent/agenttest`) and test repos (`internal/testrepo`).
- CLI output is checked with golden files in `cmd/specpin/testdata/golden/`. Update them with `go test ./cmd/specpin -update`, and read the diff before committing.
- Tests must pass on Linux, macOS and Windows: no `sh`, forward slashes in stored paths, `filepath` for real paths.
- Fix the clock with the `now` variable in `cmd/specpin`; pass `time.Time` into library functions instead of calling `time.Now()` there.

## Layout

```
cmd/specpin/          the CLI (thin: parse flags, call internal packages, print)
internal/store/       .specpin/ files: sources, docs, versions, requirements, link sets, decisions
internal/tag/         tagging prompt, reply parsing, validation, diff
internal/link/        linking prompt and validation            (M2)
internal/codeindex/   Go symbols and fingerprints              (M2)
internal/drift/       verify, explanations, ack                (M3)
internal/ui/          local web UI and JSON API                (M4)
internal/agent/       runs the user's agent CLI
internal/gitx/        the git calls
internal/atomicfile/  replacing a file in one step
internal/projectfile/ specpin.yaml
internal/linkfile/    the committed links of a connected repo
internal/prcheck/     the release check: what differs between two commits, checked
internal/remote/      pulled rules, and the state of the links to them
internal/api/         the server's API (server commands only)
internal/ci/          `specpin ci`: GitHub Actions' environment, signing in, the judge on the server
internal/auth/        where the login is kept
wire/                 the JSON shared with the server, a module of its own
docs/plan/v0.1.md     the plan
docs/decisions/       one file per decision that would be hard to change later
docs/formats.md       every file format and JSON shape            (from L1)
```
