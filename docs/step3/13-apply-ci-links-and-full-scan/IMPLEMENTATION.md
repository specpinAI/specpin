# 13-apply-ci-links-and-full-scan: implementation

Step C13 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C13. Applying CI's suggested links, and the first full scan (`13-apply-ci-links-and-full-scan`)

**Files:** `cmd/specpin/link.go` (`--from-pr`, `--from-scan`), `cmd/specpin/ci.go` (`--full-scan`), `examples/github/specpin-full-scan.yml` (new), tests.

Decided Dec 31: the GitHub App and CI never write to the repo. CI suggests links in one PR comment, with one command the developer runs locally to write the links file, then commits it.

1. **`specpin link --from-pr <number>`** (the command in the PR comment): downloads CI's suggested links for that PR (`GET /api/v1/repos/:id/prs/:number/suggested-links`, CLI token, read only), shows them, asks once ("Add 3 links from CI to .specpin/links? [y/N]"), writes them into the links files with `made_by: ci`, and tells the developer to commit. Links are never approved (decided Dec 31); once committed they count like any link.
2. **Full scan** (a repo with rules and no links gets one full scan, module by module; later PRs link only the diff). ⚠ Suggestion for how it starts: a second workflow, `specpin-full-scan.yml`, on `workflow_dispatch`, which an owner runs once from GitHub's Actions tab (the dashboard shows how, D07). `specpin ci --full-scan` runs the shortlist and confirm (C10) on every function in the repo's modules and sends the suggestions with `FullScan: true`. Nothing is written to the repo; the owner or a developer applies them locally with `specpin link --from-scan` and commits.

**Done when:** after a PR run, `specpin link --from-pr` on a laptop writes the suggested links tagged made_by: ci, and nothing else changed in the repo.

## What was found, and what differs

- **⚠ The full scan can't sign in as the guide has it.** It runs on `workflow_dispatch`, but B03 only takes tokens of `pull_request`. The server now takes both, and a token from `workflow_dispatch` can only send a full scan.
- **Which module a function belongs to isn't known without links,** so in the first scan every function is held against the rules of each module of the repo. That makes the first scan cost more.
- `--yes` adds the links without asking.
- **It refuses with uncommitted changes,** like approving links does, because a link names the commit it was made at.
- Left out, with the reason: rules that aren't pulled here, and functions that aren't in the code here. Links that exist already are passed over.
- A rule that said "nothing does this yet" loses that line when it gets its first link.
