# Changelog

## Unreleased

### Connect and pull

- **`specpin connect`** ties a repo to its SpecPin project and writes `specpin.yaml`, the one file to commit.
- **`specpin pull`** gets the project's approved rules for this repo. `--dry-run` writes nothing; `--json` is for scripts.
- **In a connected repo, `verify`, `link`, `ack`, `relink`, `export` and `ui` work on the pulled rules.** The doc's name can be left out: `specpin ack FR-3`. `verify` says how old the rules are and groups by module.
- **`specpin recheck <ID>`** confirms or removes the links to a rule that changed. Until then they are "to recheck", which is neither drift nor passing.
- **`specpin release check`** asks the owner about rules a release branch doesn't have: backport or skip.
- **`whoami`** also shows the project inside a connected repo.
- **Changed:** in a connected repo, `import`, `tag` and `approve <doc>` are refused, because rules are approved on the dashboard. Nothing changes in a repo that isn't connected.
- **New exit code 4:** the server couldn't be asked, or said no. Drift stays 3.
- **First dependency:** `go.yaml.in/yaml/v3`, to read `specpin.yaml`.

### Login

- **`specpin login`, `logout` and `whoami`.** You approve a code in the dashboard; no password or key goes into the terminal.
- **The blocking pre-push hook** stops the push when `specpin` isn't on the PATH, instead of letting it through unchecked.
