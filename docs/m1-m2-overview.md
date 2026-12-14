# M1, M2 and M3, in short

## M1: tag and baseline requirements

M1 turns a doc (Markdown, or a Notion export) into a list of stable,
numbered requirements, and lets a human pin one version of that list
as the baseline everyone works against.

- Your agent reads the doc and proposes requirement IDs
  (`O-`, `FR-`, `NFR-`, `LIM-`, `NG-`), each tied to an exact quote
  from the doc.
- Plain Go code validates every reply before it's saved: no duplicate
  IDs, no invented quotes, IDs that were retired stay retired.
- Approving a version pins it to a git commit, so later you can tell
  what the doc said when the code was at that commit.
- Re-tagging an edited doc diffs against the baseline and flags
  changed, added, and removed requirements, plus requirements that
  look renumbered rather than genuinely changed.

### M1 commands

| Command | What it does |
|---|---|
| `specpin init [--agent claude\|codex]` | Set up `.specpin/` in this repo (never committed) |
| `specpin import <file> [--doc name]` | Bring in a doc (Markdown, or a Notion export) |
| `specpin tag <doc> [--print-prompt]` | Have your agent number its requirements |
| `specpin tag <doc> --from <reply.json>` | Use a reply you got from an agent yourself |
| `specpin show <doc> [--v N]` | List a version's requirements |
| `specpin approve <doc> [--commit sha\|--pick-commit]` | Make the tagged version the baseline |
| `specpin history <doc>` | One line per version, with change counts |
| `specpin diff <doc> [vA] [vB]` | Change list between two versions (default: the last two) |
| `specpin docs` | List every doc and its versions |
| `specpin doc set-parent <doc> <parent\|none>` | Set a doc's parent, for the future doc map |

## M2: link requirements to code

M2 answers the next question once a doc is baselined: which code
actually carries each requirement? It maps every requirement to the
Go functions, types, and tests that implement or verify it, with the
same agent-proposes/code-decides discipline as M1.

- Builds an index of every Go symbol in the repo, each with a
  fingerprint that survives comment and formatting changes, and
  survives a pure rename too.
- Builds a budget-aware outline of that code, ranked by relevance to
  the requirements being linked, and sends it to the agent alongside
  the requirements.
- Validates every reply: rejects a symbol that doesn't exist, a wrong
  role, bad JSON, etc.; retries once; saves nothing if it fails twice.
- A requirement's status is `implemented`, `partial`,
  `not_implemented`, or `not_applicable` (for non-goals) — decided by
  what's actually in the code, not asserted by the agent.
- A human approves the proposed links separately from approving the
  doc itself.
- Scans every prompt for anything that looks like a real secret (AWS
  key, private key, GitHub/Slack token, a password/api-key-shaped
  value) before it's sent or printed, and refuses unless overridden.
- `approve`/`link` warn (without blocking) if there are untracked
  files, since the code being approved against should be committed;
  `--commit`/`--pick-commit` let you pin to something other than HEAD.

### M2 commands

| Command | What it does |
|---|---|
| `specpin link <doc> [--path dir] [--only changed] [--allow-secrets] [--commit sha\|--pick-commit]` | Map requirements to code |
| `specpin link <doc> --print-prompt` | Print the prompt instead of running the agent |
| `specpin link <doc> --from <reply.json>` | Use a reply you got from an agent yourself |
| `specpin links <doc> [--k N]` | Show a link set's requirements, how, and symbols |
| `specpin approve <doc> --links` | Approve the latest proposed link set (already pinned to the commit `link` ran against) |
| `specpin export <doc> [--format md\|json] [--out file]` | A readable implementation spec combining requirements and their linked code |

## M3: drift — does the code still match?

M1 gives you a baseline; M2 maps it to code. M3 is the payoff: telling
you the moment code drifts away from what was agreed, in plain
English, with exit codes CI can act on.

- `specpin verify` rebuilds the code index, compares every linked
  symbol's fingerprint against what's on record, and reports one of:
  `ok` (match), `changed` (same symbol, different code), `moved`
  (renamed — found by fingerprint, not guessed), `missing` (gone, and
  ambiguous if more than one symbol shares its fingerprint), `stale`
  (the doc changed since this was linked), `unlinked` (never linked,
  or honestly `not_implemented`), `not_applicable` (a non-goal).
- For anything changed/moved/missing, it runs `git log -L` to name the
  exact commit, author, and date responsible, plus an "uncommitted
  changes" marker if the working tree itself is dirty in that range.
- `--explain` asks the agent, per requirement, whether the change
  still satisfies what was agreed — `still_matches`, `drifted`, or
  `unsure` — with a cached, plain-English answer that never contains
  code identifiers and never changes the state by itself.
- Exit code `3` means something needs attention (changed/moved/
  missing/stale); `0` means clean. `unlinked`/`not_applicable` never
  block — they're normal, not alarming.
- `specpin ack` accepts a drift as fine and updates the record (as a
  brand-new approved link set — nothing is ever edited in place);
  `specpin fix` instead flags it as something to change back in the
  code, and that note clears itself automatically the moment the code
  reverts, with no ack needed.
- `specpin relink`/`--only changed` only re-ask the agent about what
  actually needs it, carrying every untouched requirement's link
  forward.
- `specpin approve <doc>` tells you right away what a new doc version
  broke: `2 requirements need linking again: O-4 (changed), O-5
  (new).`
- `specpin hook install [--block]` wires `verify` into `git push`
  itself — warn-only by default, or blocking on real drift.

### M3 commands

| Command | What it does |
|---|---|
| `specpin verify [--doc name] [--json] [--quiet] [--explain] [--parallel N]` | Check linked code against what was agreed |
| `specpin ack <doc> <ID> [--note msg] [--dirty]` | Say a requirement's drift is fine as-is |
| `specpin relink <doc> <ID> [--allow-secrets] [--commit sha\|--pick-commit]` | Relink one requirement, carrying the rest over |
| `specpin fix <doc> <ID> [--note msg]` | Flag a requirement's drift as something to fix in the code |
| `specpin hook install [--block] [--force]` | Run `verify` before every push (warns by default) |
| `specpin hook uninstall` | Remove the pre-push hook SpecPin installed |

### What a result actually looks like

```
Auth engine (v6)
  LIM-1 changed: A password must be at least 10 characters.
      auth/auth.go:21 MinPasswordLength, changed in d9bf528 by Aashish
      today: "tighten min password length"
      drifted: The code now demands more characters than agreed.
  FR-2 unlinked: nothing links to this requirement yet. Run
      `specpin link auth-engine --only changed`.

10 match, 1 changed, 1 not linked.
```

Exit code `3` for that run — `changed` is present. `specpin verify
--json` gives the same thing as structured data (`format`,
`generated_at`, `commit`, `dirty`, `summary`, and a `docs[].
requirements[]` array with each requirement's `state`, its symbols'
`file`/`lines`/`commits`, and an `explanation` if you asked for one).
