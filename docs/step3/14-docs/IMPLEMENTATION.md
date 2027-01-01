# 14-docs: implementation

Step C14 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C14. Docs and the sample workflow (`14-docs`)

**Files:** `README.md`, `CLAUDE.md`, `docs/ci.md` (new), `examples/github/specpin.yml` (new), changelog.

1. `examples/github/specpin.yml`, the workflow from the design:

```yaml
name: specpin
on: pull_request
permissions:
  contents: read
  id-token: write
jobs:
  check:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      # install the specpin binary from its release here
      - run: specpin ci
```

No branch filter: every PR is checked against its own target (decided Dec 31). ⚠ Fill in the install line from how the binary is released (step one); a published `specpin/action@v1` can wrap the last two steps later.

2. `docs/ci.md`: what the check does, warn by default and fail on a strict repo, that blocking a merge is the repo admin's branch protection choice, gaps always warn, in CI the judge and linking go through specpin's server, which uses the model key a project owner pasted on the dashboard, so no model key goes in GitHub; the code is read for the check and never kept; on a laptop the developer's own agent is used, as today, fork PRs aren't supported yet, GitHub only for now.
3. README: `specpin ci` in the command list. CLAUDE.md: never log tokens or judged code.
4. Changelog: "PR check in CI (step 3)".

**Done when:** a person can add specpin to a repo's CI from docs/ci.md alone.

## What was found, and what differs

- **⚠ The install line** uses the install script of `specpin-releases`, which is how the binary is meant to be released. That repo doesn't exist yet. Until then, a job can build it: `git clone --depth 1 https://github.com/specpinAI/specpin && cd specpin && go build -o /usr/local/bin/specpin ./cmd/specpin`, after `actions/setup-go`.
- `docs/ci.md` also has the two lines of the workflow that matter, and what each message means.

### Follow-up of 1 January 2027

- **Tested on a Mac by hand:** macOS 26.0.1 on Apple silicon, Go 1.22.12, with the same steps as `ci.yml` (gofmt, vet, `go test -race` for the CLI and for `wire`).
  - Without the fix, every program that Go 1.22 links itself stops at once with `missing LC_UUID load command`: some test programs, and `specpin` too.
  - With `GOFLAGS=-ldflags=-B=gobuildid`, all packages pass and the built `specpin` runs.
- Releases are built with the newest Go, which doesn't need this. `CONTRIBUTING.md` says it for people who build with 1.22.
