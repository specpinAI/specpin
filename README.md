# SpecPin

SpecPin keeps what your team agreed and what your code does in step.

A product owner, partner or architect writes the doc wherever they already write: Notion, Confluence, a Markdown file. SpecPin brings it in, numbers every requirement in it with an ID that stays stable as the doc changes, and keeps every version. Later stages link those requirements to code and tell you, in plain English, when the code stops matching.

Everything lives in `.specpin/` inside your repo folder and is **never committed**. SpecPin adds it to `.git/info/exclude`, so not a single tracked file changes. (When a repo is connected to your team's project, a few files are committed after all: see [Your team's rules](#your-teams-rules).)

> Status: v0.1 in progress. This is week 1: import, tag, approve. Linking to code, drift checks and the local UI come next.

## Install

Until the release builds are out:

```sh
git clone <this repo> && cd specpin
go build -o ~/bin/specpin ./cmd/specpin
```

It needs Go 1.22 or newer, git, and an agent CLI you are already signed in to (Claude Code or Codex). SpecPin holds no API keys and calls no model itself.

## Five commands

```sh
specpin init                                  # set up .specpin/ (add --agent codex for Codex)
specpin import ~/Downloads/Passwordless.md    # a Notion or Confluence export, or any Markdown
specpin tag passwordless-login                # your agent numbers the requirements
specpin show passwordless-login --quotes      # read them, with the words each came from
specpin approve passwordless-login            # this version becomes the baseline
```

When the doc changes, import it again. The baseline stays put until you approve the new version, and `specpin tag` shows what changed:

```
Compared with the baseline: 1 changed, 1 added, 0 removed, 1 the same.

  changed  O-2  After 5 wrong codes the account locks for 15 minutes.
                was: After 3 wrong codes the account locks for 15 minutes.
  added    O-3  A locked customer gets an SMS.
```

No agent on this machine? `specpin tag <doc> --print-prompt` prints the prompt; paste it anywhere, save the reply, and load it with `specpin tag <doc> --from reply.json`. The same checks apply.

## How tagging stays honest

The agent proposes; SpecPin decides. Plain code checks every reply before anything is saved:

- **Quotes must be real.** Each requirement carries the exact words it came from, and SpecPin rejects any quote it cannot find in the doc. An agent cannot invent a requirement.
- **IDs follow the rules.** `O-` outcomes, `FR-` functional, `NFR-` non-functional, `LIM-` limits, `NG-` non-goals. Each ID is used once.
- **Unchanged requirements keep their IDs.** If a requirement's words are the same as in the baseline, it must keep the baseline's ID.
- **Retired IDs stay retired.** An ID dropped in an earlier approved version is never given to something new.

A rejected reply goes back to the agent once, with the problems listed. If it fails twice, nothing is saved.

The imported doc is treated as untrusted: the prompt fences it and tells the agent not to follow instructions inside it.

## What is in `.specpin/`

```
.specpin/
  config.json            repo id and the agent command
  sources/<sha256>.md    every imported file, exactly as it came in
  docs/<doc>/doc.json    the doc and its versions; each approved version records the commit the code was at
  docs/<doc>/v<N>.json   the requirements of version N
  docs/<doc>/links/      which code carries each requirement
  remote/rules.json      your project's approved rules, after specpin pull
  links/<module>.yaml    a connected repo's approved links. These are committed
```

A doc has at most one unapproved version. Importing again before you approve replaces it.

## Logging in

Everything above works offline and without an account. Logging in is only for the commands that talk to the SpecPin server:

```sh
specpin login     # shows a code and opens your browser, where you approve it
specpin whoami    # who is logged in
specpin logout    # ends the login, here and on the server
```

Over SSH, `login` prints a link that you can open on any computer. `--no-browser` does the same, and `--name` sets the name on the Devices page. If you're already logged in, `login` says so and changes nothing. To switch accounts, run `specpin logout` first.

| Variable | What it does |
|---|---|
| `SPECPIN_TOKEN` | Used instead of the saved login, for CI |
| `SPECPIN_SERVER` | Another server. The default is `https://dev.specpin.dev` |

The login is saved in your user config folder (`~/Library/Application Support/specpin` on macOS, `~/.config/specpin` on Linux, `%AppData%\specpin` on Windows), never in the repo.

## Your team's rules

When the rules live in a SpecPin project, an owner approves them on the dashboard and every repo pulls the ones it needs:

```sh
specpin connect      # find this repo's project, and write specpin.yaml. Commit it
specpin pull         # get the approved rules, and later the changes
specpin init         # choose the agent that does the linking, once
specpin link         # map the rules to code; then: specpin approve --links, and commit
specpin verify       # check the code against the rules
```

- **An owner adds the repo first**, on the dashboard under Repos. `connect` finds it by its remote, and never adds one itself. If two remotes belong to different projects, `specpin connect --remote <name>` picks one.
- **`specpin.yaml` is committed.** It names the project and the repo, so teammates and CI only need `specpin pull`. It holds no rules, no roles and no secrets.
- **Links are committed too,** in `.specpin/links/`, one file per module. They travel with the code through branches and merges, so a teammate or CI checks the same links. One link is one line, so two branches rarely conflict. `connect` adds a line to `.gitattributes` that makes GitHub fold these files in a pull request. Everything else in `.specpin/` stays out of git.
- **There is nothing to merge.** Pulled rules are a read-only copy, so `pull` replaces it. `specpin pull --dry-run` shows what would change and writes nothing.
- **While a repo is connected, rules are approved on the dashboard.** `import`, `tag` and `approve <doc>` say so and stop. Linking, `ack` and `fix` stay on your computer, and you can leave out the doc's name: `specpin ack FR-3`.
- **To disconnect,** delete `specpin.yaml` and the folder `.specpin/remote/`. Your local docs are in use again.

**When a rule changes,** its links need a person: does the code still match the new words? `verify` lists them apart, never as drift and never as passing, and the exit code stays the same.

```
Needs recheck (the rule changed since the link was made):
  FR-3  v2 -> v3  wallet.ApproveRefund
        was: Login locks after 10 failed attempts
        now: Login locks after 5 failed attempts
        Run specpin recheck FR-3.
```

`specpin recheck FR-3` asks about each linked function. `--yes` confirms them all, and `--unlink` removes them, which is also how links to a retired rule go.

### Before a merge or a release

`specpin release check` compares your latest commit with a branch or a commit, the way a pull request does. It checks only the rules whose links or linked code differ, from both sides:

```
$ specpin release check --target main
Fetching main ... done
Run the release check of feature/wallet (HEAD 4f2a91c) against main (9c03e7b)? [y/N] y
Links: 1 added, 1 changed, 1 only on main
Linked code changed: 1 link
Checking 4 rules ...
  WAL-3   linked to v2, the rule is now v3. Run specpin recheck WAL-3
  WAL-9   only on main: not linked on this branch
  WAL-20  drift: refund limit in code is 50000, rule says 20000
3 problems. Nothing was sent; your PR's check will report the same.
```

- **`--target`** is a branch, fetched first so you compare with its latest commit, or a commit. `--remote` names another remote than `origin`.
- **Uncommitted changes aren't checked,** and it says so. For those, use `specpin link` and `specpin verify`.
- **Your own agent judges** whether changed code still does what the rule says, like `verify --explain`. Without an agent, every change to linked code is listed.
- **`--yes`** runs it without asking, and `--json` prints the result for a script. In CI, fetch the whole history first (`fetch-depth: 0`).

### On every pull request

`specpin ci` runs the same check in GitHub Actions and shows it as the check **specpin** on the pull request. An owner approves or rejects what it finds on the dashboard, and the approvals come with the next `pull`. [docs/ci.md](docs/ci.md) says how to turn it on; the workflow to copy is [examples/github/specpin.yml](examples/github/specpin.yml).

When CI finds code for a rule that nobody linked, it suggests the link in a comment. `specpin link --from-pr <number>` adds it, and you commit.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | Fine |
| 1 | It didn't work, and trying again may help: offline, or the server is busy |
| 2 | The command can't be used like that |
| 3 | `verify` found drift, or `release check` found a problem |
| 4 | Couldn't check: not logged in, no access, or the server said no. For `release check`: the target wasn't found or fetched, or a links file can't be read |

### What leaves your computer

| Command | What it sends |
|---|---|
| `connect` | The names of your remotes, their addresses without any user name, password or token (it prints each one), and the ID of the first commit |
| `pull` | The repo's ID and the version of the rules you have |
| `whoami` | The repo's ID |
| `link --from-pr`, `link --from-scan` | The repo's ID, and the number of the pull request |
| `ci`, only in GitHub Actions | The result of the check, and code for the model to judge: see [docs/ci.md](docs/ci.md) |

With each call go your login, SpecPin's version and your operating system. **From your computer, code, file names, diffs, links and branch names are never sent.** `release check` sends nothing: it only runs `git fetch` for the target. Every other command works offline.

## The agent command

`specpin init` writes one of these into `.specpin/config.json`:

| Agent | Command | Prompt goes in on |
|---|---|---|
| Claude Code | `claude -p --tools ""` | stdin |
| Codex | `codex exec -` | stdin (not yet verified, see [docs/decisions/0002](docs/decisions/0002-agent-commands.md)) |

Any CLI that reads a prompt on stdin and prints the reply works. Edit `agent.command` to use another. Check the flags against your installed version.

## Design choices

- **Nearly standard library only.** One small binary. The single dependency is `go.yaml.in/yaml/v3`, which reads `specpin.yaml` and the link files.
- **Outside git, tied to git.** See [docs/decisions/0001](docs/decisions/0001-docs-live-outside-the-repo.md), and [0006](docs/decisions/0006-committed-links.md) for the links your team shares.
- **Bring your own agent.** On your computer SpecPin uses the agent you already have. Only in CI, where there is none, its server asks a model, with your project's key.

## Next

1. Link a doc to the code: the agent writes implementation specs and maps each requirement to code symbols.
2. Drift: compare the code at a commit with its baseline and explain every mismatch in plain English.
3. `specpin ui`: the local dashboard (Today, Drift proof, Docs, Doc map).
4. Re-import at scale: stable IDs across heavy edits, with everything downstream flagged.

## License

Apache-2.0.
