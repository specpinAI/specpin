# 09-docs: implementation

From CLI.md step C9 of the step two implementation guide. Read OVERVIEW.md for the flow, the API contract and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C9. Docs (`09-docs`)

- **First, before C1:** the CLAUDE.md rule changes at the top of this file.
- README: `connect`, `pull`, `release check`, `recheck`; what `specpin.yaml` is and that it's committed; that `.specpin/` stays out of git; exit code 4 ("couldn't check": not logged in, no access, server refused) next to 3 (drift); what leaves the laptop (remote names, normalised URLs without credentials, the root commit, the repo ID and version, rule keys for release check; never code, file names, branch names or diffs; `--json` and `--dry-run` show exactly this).
- Usage text for the four commands.
- Changelog.

**Done when:** `gofmt -l .` prints nothing, `go vet ./...` is clean, and `go test -race ./...` passes on Linux, macOS and Windows; the PR to `main` is open, and nothing is merged, tagged or released without Aashu.

## The new rules for CLAUDE.md (do this first; it's C9's first task)

Two rules change, both decided Dec 30:

1. **Writing files:** "Never write outside `.specpin/`, except `.git/info/exclude`, the pre-push hook, the user config folder (login) and `specpin.yaml` at the repo root (written by `connect` only, never edited afterwards)."
2. **Dependencies:** "Standard library only, with one exception: `go.yaml.in/yaml/v3` for `specpin.yaml`." And for the `wire/` module: "`wire/` has no dependencies at all."

## Windows

The reference is vetted with `GOOS=windows`. Paths go through `filepath`; `.git/info/exclude` is found through `git rev-parse --git-common-dir`, which works the same on Windows; the temp-file-and-rename writes reuse step one's `renameRetry` if a virus scanner holds the file (⚠ use it in `remote.Save` and `projectfile.Write` on Windows, as `internal/auth` does).

## What was found, and what differs

| The guide assumed | What was found, or done |
|---|---|
| "Never branch names" leave the laptop | One does: `release check` asks about a release branch by name. The README and CLAUDE.md say so |
| `--json` and `--dry-run` show exactly what is sent | They show the answer, not the question. `connect` prints each address it sends; the README has a table of what every command sends |
| Exit code 2 is for usage errors | Also for a command that can't be used here: approving locally in a connected repo, or `release check` on another branch |
| A changelog exists | It didn't. `CHANGELOG.md` is new, and starts with login, which isn't released either |
| The PR goes to `main` | To `dev`, as Aashu asked on 30 December 2026. `dev` was made from `main`, where login had been merged and reverted, so the first commit here brings it back |

`docs/formats.md` describes `specpin.yaml`, `rules.json` and the new fields, and `docs/decisions/0005` why pulled rules are a doc.
