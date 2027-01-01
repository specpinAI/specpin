# Changelog

## Unreleased

### PR check in CI (step 3)

- **`specpin ci`** checks a pull request in GitHub Actions and sends the result to the dashboard, which shows it as the check "specpin". It signs in with GitHub's own token, so there is no secret to add. See `docs/ci.md`.
- **Approvals come with `specpin pull`.** A change an owner approved on the dashboard isn't drift any more, for that rule version and that code. When a function it calls changes later, the judge checks whether the approval still holds.
- **`specpin link --from-pr <number>`** adds the links CI suggests on a pull request, and `--from-scan` those of a scan of the whole repo.
- **`release check` finds more:** changed functions without a rule and rules without code, both as warnings. A linked function that was only renamed is a note, and one that is gone is a broken link, not drift.
- **`release check --json`** has the findings in the format the server gets.

### Links are committed, and a release check like a pull request

- **A connected repo's links are committed**, in `.specpin/links/`, one file per module and one line per link. They travel with the code through branches and merges, and a teammate or CI has them after a clone. Links you already have are moved there by the first command you run; commit them.
- **`specpin connect` adds one line to `.gitattributes`**, so GitHub folds the link files in a pull request.
- **Changed: `specpin release check --target <branch|commit>`** compares your latest commit with the target and checks only the rules whose links or linked code differ. It asks first (`--yes` doesn't), exits 3 when it finds a problem, and sends nothing.
- **Removed:** the questions to the owner about release branches, with their answers and the release branch pattern. Links move with the code now, so nothing has to be asked.

### Connect and pull

- **`specpin connect`** ties a repo to its SpecPin project and writes `specpin.yaml`, the one file to commit.
- **`specpin pull`** gets the project's approved rules for this repo. `--dry-run` writes nothing; `--json` is for scripts.
- **In a connected repo, `verify`, `link`, `ack`, `relink`, `export` and `ui` work on the pulled rules.** The doc's name can be left out: `specpin ack FR-3`. `verify` says how old the rules are and groups by module.
- **`specpin recheck <ID>`** confirms or removes the links to a rule that changed. Until then they are "to recheck", which is neither drift nor passing.
- **`whoami`** also shows the project inside a connected repo.
- **Changed:** in a connected repo, `import`, `tag` and `approve <doc>` are refused, because rules are approved on the dashboard. Nothing changes in a repo that isn't connected.
- **New exit code 4:** the server couldn't be asked, or said no. Drift stays 3.
- **First dependency:** `go.yaml.in/yaml/v3`, to read `specpin.yaml`.

### Login

- **`specpin login`, `logout` and `whoami`.** You approve a code in the dashboard; no password or key goes into the terminal.
- **The blocking pre-push hook** stops the push when `specpin` isn't on the PATH, instead of letting it through unchecked.
