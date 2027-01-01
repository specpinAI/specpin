# Contributing

The house rules for this repo are in `CLAUDE.md`. Read it first; this
file is just the mechanics of running things.

## Running tests

```sh
go test ./...
go test -race ./...
```

CI (`.github/workflows/ci.yml`) runs on Ubuntu, macOS and Windows, on Go
1.22 and the latest stable release, with `gofmt -l .` required to print
nothing, `go vet ./...`, and `go test -race ./...`.

On macOS 26 and later, programs built with Go 1.22 need an ID that it leaves
out. Set `GOFLAGS=-ldflags=-B=gobuildid`, or use a newer Go.

## Golden files

CLI output is checked against `cmd/specpin/testdata/golden/*.txt`. After a
deliberate output change:

```sh
go test ./cmd/specpin -update
```

Read the diff before committing it — this rewrites every golden file the
tests you ran touch, not just the one you meant to change.

## Fuzzing

Every function that parses untrusted text (`Normalize`, `prepareText`,
`tag.Parse`, ...) has a fuzz test. The default `go test` run only replays
the saved corpus; to actually fuzz for a while:

```sh
go test ./internal/tag -run '^$' -fuzz '^FuzzNormalize$' -fuzztime 30s
```

A discovered failure gets written under that package's `testdata/fuzz/`
and is replayed automatically by every future `go test`, so commit it.

## Workflow

1. Pick the next unticked task in `docs/plan/v0.1.md`, in order.
2. Write its tests first, with the exact names the plan gives.
3. Implement until they pass.
4. `gofmt -l .` (must print nothing), `go vet ./...`, `go test -race ./...`.
5. Tick the task in the plan and add a line to its progress log.
6. Commit with the message `<task ID>: <what changed>`, one task per
   commit.

If a task turns out to be wrong or impossible as written, say so and
propose a change to the plan before writing code around it.
