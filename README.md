# SpecPin

SpecPin keeps what your team agreed and what your code does in step.

A product owner, partner or architect writes the doc wherever they already write: Notion, Confluence, a Markdown file. SpecPin brings it in, numbers every requirement in it with an ID that stays stable as the doc changes, and keeps every version. Later stages link those requirements to code and tell you, in plain English, when the code stops matching.

Everything lives in `.specpin/` inside your repo folder and is **never committed**. SpecPin adds it to `.git/info/exclude`, so not a single tracked file changes.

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

## The agent command

`specpin init` writes one of these into `.specpin/config.json`:

| Agent | Command | Prompt goes in on |
|---|---|---|
| Claude Code | `claude -p --tools ""` | stdin |
| Codex | `codex exec -` | stdin (not yet verified, see [docs/decisions/0002](docs/decisions/0002-agent-commands.md)) |

Any CLI that reads a prompt on stdin and prints the reply works. Edit `agent.command` to use another. Check the flags against your installed version.

## Design choices

- **Standard library only.** One small binary, nothing to audit but this code. Files are JSON for now.
- **Outside git, tied to git.** See [docs/decisions/0001](docs/decisions/0001-docs-live-outside-the-repo.md).
- **Bring your own agent.** SpecPin never trains or hosts a model.

## Next

1. Link a doc to the code: the agent writes implementation specs and maps each requirement to code symbols.
2. Drift: compare the code at a commit with its baseline and explain every mismatch in plain English.
3. `specpin ui`: the local dashboard (Today, Drift proof, Docs, Doc map).
4. Re-import at scale: stable IDs across heavy edits, with everything downstream flagged.

## License

Apache-2.0.
