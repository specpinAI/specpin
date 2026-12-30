# 03-projectfile: implementation

From CLI.md step C3 of the step two implementation guide. Read OVERVIEW.md for the flow, the API contract and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C3. specpin.yaml (`03-projectfile`)

**Files:** `internal/projectfile/projectfile.go` and test (new, from the reference).

One small committed file at the repo root names the project and the repo. It holds no rules, no links, no roles and no secrets. No role (the role is set per module on the dashboard and could disagree), no server line (`SPECPIN_SERVER` decides, as in step one; a `server:` key can come later), no module paths yet (a later optional `paths:` key; `version: 1` lets the binary refuse a file it doesn't understand).

```yaml
# specpin.yaml: ties this repo to its specpin project. Commit this file.
# Written by `specpin connect`. Holds no rules and no secrets.
version: 1
project: 7d2c9e4a-1b3f-4c55-9a0e-2f6b8d1c3e70
project_name: Wallet
repo: 0a91f3c2-6e4d-4b7a-8c15-d93e2b7f4a16
github_repo_id: 812345678
```

Read with `go.yaml.in/yaml/v3` (decided Dec 30: a library, not a hand-rolled parser). The original `gopkg.in/yaml.v3` repo was archived in 2025 and stopped at v3.0.1; `go.yaml.in/yaml/v3` is its maintained continuation by the YAML org, at v3.0.6 on 30 Dec 2026 (checked through the Go proxy). The reference uses it.

- Unknown keys are **warnings** with their line ("specpin.yaml line 4: unknown key "rol" (ignored)"), so an older binary can read a newer file's extra keys.
- `version:` higher than 1 is refused ("specpin.yaml line 1: is version 2; update specpin"). Missing IDs, bad UUIDs and broken YAML each name the line and say to run `specpin connect --force`.
- Written atomically (temp file in the repo root, then rename), mode 0644.

**Tests:** `TestProjectFileRoundTrip` (write then read gives the same values; `github_repo_id` left out for repos outside GitHub), `TestUnknownKeyWarns`, `TestBadFiles` (version 2, missing version, bad IDs, broken YAML, a list, empty), `TestNotConnected`.

**Done when:** the tests pass.

## What was found, and what differs

| The guide assumed | What was found, or done |
|---|---|
| Write through a temp file in the package itself; ⚠ reuse `renameRetry` on Windows | Three places now need the same write (the login, `.specpin/` and specpin.yaml), so it moved to `internal/atomicfile`, with the Windows retry. `internal/auth` and `internal/store` use it too, so `.specpin/` files gain the retry |
| Broken YAML names the line and says `connect --force` | The library puts the line in its message ("line 3: did not find ..."). The reference repeated that text without a next step; the message now gives both |

`FuzzParse` was added, because the file is committed and anyone who can push can change it (CLAUDE.md asks for a fuzz test for every parser of untrusted text).
