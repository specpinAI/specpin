# 05-connect: implementation

From CLI.md step C5 of the step two implementation guide. Read OVERVIEW.md for the flow, the API contract and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C5. `specpin connect` (`05-connect`)

**Files:** `cmd/specpin/connect.go`, `cmd/specpin/serverctx.go` (new, from the reference); `cmd/specpin/main.go` (add the case and the usage line; handle `exitError`).

`specpin connect [--remote NAME] [--force] [--json]`:

1. Find the repo root. Not in a repo: "Run this inside a git repository." (exit 1).
2. Read the fetch remotes, credentials stripped. `--remote NAME` keeps only that one (unknown name: usage error). No remote: "This repo has no remote. Push it to GitHub or add a remote first." (exit 1).
3. Not logged in: "Run specpin login first." (exit 4).
4. `POST /api/v1/repos/resolve` with up to 10 remotes (normalised URLs only, never the raw URL) and the root commit (none in a shallow clone).
5. Group the matches by repo:
   - **none:** if any remote came back `not_member`: "You're not a member of this repo's specpin project. Ask its owner to add <your email>." (exit 4; the email is the caller's own, from the saved login or `GET /me`, never the owner's: decided Dec 30, open question 8). Otherwise: "This repo isn't in a specpin project yet. The project owner adds it at https://dev.specpin.dev/projects (Repos > Add repo)." (exit 4).
   - **two different repos** (origin and upstream connected to different repos or projects): "origin and upstream belong to different specpin repos. Run specpin connect --remote <name>." (exit 2). Only then is the person asked anything; one match is just used.
   - **one:** use it. A `different_root_commit` warning prints "this looks like a different repository".
6. If specpin.yaml already names this repo: "Already connected to Wallet. Nothing to do." (exit 0). If it names another repo: "specpin.yaml points to another repo. Use --force to replace it." (exit 2). A broken specpin.yaml stops connect unless `--force`.
7. Write specpin.yaml and make sure `.specpin/` is in `.git/info/exclude`. Print:

```
Looking up origin -> github.com/specpinai/specpinbackend
Connected: project Wallet, repo specpinAI/SpecpinBackend.
You are: owner.
Wrote specpin.yaml. Commit it so teammates and CI find the project:
  git add specpin.yaml && git commit -m "Connect specpin"
Next: specpin pull
```

connect never adds a repo to a project: that's done on the dashboard (decided Dec 30). It never commits for the person. There is no `disconnect` command: deleting specpin.yaml (a normal commit) and `.specpin/remote/` undoes it (suggestion: add one later if people ask).

`--json` prints `{"connected": true, "changed": bool, "match": {...}}`.

**`main.go`:** the real `main` gets one change (the reference's `stub_main.go` shows it): when `errors.As(err, &exitError)` matches, print its message to stderr and exit with its code; usage errors stay 2 and everything else 1. Add `connect`, `pull`, `release` and `recheck` to the switch and to the usage text.

**Tests (in the reference, real git repos in temp folders, a fake server on 127.0.0.1):** `TestConnectOneMatch` (also proves a token in the remote URL never reaches the server or the output), `TestConnectAddsExclude` (`.specpin/` in `.git/info/exclude` once, even after a second run; `.gitignore` never created), `TestConnectAlreadyConnected` (same repo is a no-op; another needs `--force`), `TestConnectTwoMatches` (and `--remote upstream` works), `TestConnectNoMatchAndNotMember` (the caller's own email), `TestConnectNoRemoteAndNotRepo`, `TestConnectNotLoggedIn`. Add a golden file for the success output in the repo's golden-file style (⚠ check how other commands keep theirs).

**Done when:** the tests pass and `specpin connect` in a clone of the CLI repo against a local backend writes specpin.yaml.

## What was found, and what differs

| The guide assumed | What was found, or done |
|---|---|
| ⚠ How golden files are kept | `checkGolden` and `testdata/golden/<name>.txt`, updated with `-update`. The success output is `connect.txt` |
| `main.go` needs one change for `exitError` | Yes, next to the exit code 3 case |
| Warnings are printed with the rest | They go to stderr, so `--json` stays valid JSON |
| `--json` on one line | Indented, like every other `--json` in this CLI |
| The link to add a repo is always `https://<host>/projects` | It uses the server's own address, so it is right for a local server on `http://` too |
| `workDir` as a variable for tests | Not needed: the tests here change into a throwaway repo (`testrepo.Chdir`), as the others do. `testrepo` gained `AddRemote`, `Checkout` and `CommitAt` |

`TestConnectJSON` and `TestConnectBrokenFile` were added. Remotes that are folders on this computer are skipped and never sent.
