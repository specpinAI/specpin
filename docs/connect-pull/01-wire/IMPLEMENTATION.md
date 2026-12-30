# 01-wire: implementation

From CLI.md step C1 of the step two implementation guide. Read OVERVIEW.md for the flow, the API contract and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C1. The wire module (`01-wire`)

**Files:** `wire/go.mod`, `wire/wire.go`, `wire/wire_test.go` (new, from the reference); `internal/api/types.go` (replace with the reference's aliases); `go.mod` (add the `require` and `replace` lines).

The payloads the CLI and the server exchange live once, here, in their own tiny module `specpin.dev/specpin/wire` with no dependencies, so the server imports only these structs (decided Dec 25; own module suggested and kept). Step one's login types move in (`DeviceRequest`, `DeviceResponse`, `TokenRequest`, `TokenResponse`, `User`, `Me`); `internal/api/types.go` becomes type aliases so step one's code compiles unchanged.

New in step two: `ResolveRequest`, `Remote`, `ResolveResponse`, `Match` (with `Warning` for a changed root commit), `Unmatched` (reasons `not_connected`, `not_member`, `unsupported_url`), `RepoRef` (with `DefaultBranch` and `ReleasePattern`), `ProjectRef`, `RepoStatus`, `RulesResponse` (with `Releases`), `Filter` (with `AllModules` and `Untagged`), `Rule`, `Source`, `Notice`, `ReleaseAnswers`, `RuleDecision`, `ReleaseMissingRequest`, `ReleaseMissingResponse`, the error codes, `Version = 1` and `HeaderWire = "X-Specpin-Wire"`.

Three fields go beyond the design's wire listing, because other parts of the design need them: `RepoRef.ReleasePattern` (the binary needs the repo's release pattern for `release check` and verify on a release branch), `Filter.AllModules` and `Filter.Untagged` (pull prints "isn't tied to modules yet"), and `Match.Warning` (connect prints "this looks like a different repository"). They are in OVERVIEW.md's "Changes from the design".

**How the server's build gets this module (open question 6, decided Dec 30):** as a normal Go module from the private repo, with `GOPRIVATE` and a read-only fine-grained GitHub token on the server's build machine. ⚠ The module path is `specpin.dev/specpin/wire`, so Go asks `https://specpin.dev/specpin/wire?go-get=1` where the code is. Pick one and write it in `01-wire/IMPLEMENTATION.md`:

- **A. Keep the path, add a tag on specpin.dev** (Aashu's step): serve `<meta name="go-import" content="specpin.dev/specpin git https://github.com/specpinAI/<cli repo>">` at `https://specpin.dev/specpin` and `https://specpin.dev/specpin/wire` (with `?go-get=1`). Nothing else changes.
- **B. Rename the module** to `github.com/specpinAI/<cli repo>` (and `.../wire`): no tag needed, but every import in the CLI changes once.

I suggest A: it is one small page, and `specpin.dev/specpin` is the path users will see in `go install` later. Tag the wire module separately (`wire/v0.1.0`) so the server pins it.

**Tests:** `TestJSONNames` (every JSON name in the contract is present; a round trip keeps the data). The reference has it.

**Done when:** `cd wire && go test ./...` passes, `go build ./...` at the root passes with the aliases, and the choice above is written down.

## Assumptions to check first (all ⚠ above)

1. The link record's file and fields in `.specpin/`, and the code that creates links.
2. `cmd/specpin/verify.go`'s structure: where it loads rules, how it reports, its exit codes.
3. The local `approve` and rule edit commands.
4. Where `init` writes the `.git/info/exclude` line, and its file.
5. The repo's golden-file style for command output.
6. Whether `internal/gitx` already has a git runner.
7. Which choice for the wire module's path (C1): the `go-import` tag on specpin.dev, or a GitHub path.

## What was found, and what differs

| The guide assumed | What was found |
|---|---|
| Rule kinds `functional`, `non_functional`, `limitation`, `non_goal` | The CLI and the server both use `outcome`, `functional`, `nonfunctional`, `limit` and `nongoal`. The constants follow them |
| The CLI repo is private | It is public on GitHub (30 December 2026) |

**How the server's build finds this module (C1.4): option A, and it works before the tag on specpin.dev exists.** The module keeps the path `specpin.dev/specpin/wire`. The server's `go.mod` has

```
replace specpin.dev/specpin/wire => github.com/specpinAI/specpin/wire <commit>
```

so Go fetches exactly that commit from GitHub and never asks specpin.dev. While the repo is public, that needs no token. If it becomes private, the build needs the read-only token, and nothing else changes. Once specpin.dev serves the `go-import` tag, the `replace` line can go.

**Tagging `wire/v0.1.0` (C1.5) waits for Aashu.** Until then the server pins a commit, which is just as exact.

CI also tests `wire/`, because `go test ./...` at the root doesn't go into another module.
