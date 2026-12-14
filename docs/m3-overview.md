# M3: drift detection

M1 gets everyone to agree on numbered requirements. M2 maps those
requirements to the code that carries them. Neither one, on its own,
tells you when that mapping stops being true. M3 is the piece that
does: it watches the gap between "what we agreed" and "what's actually
in the code," and says something the moment that gap opens.

## What M3 covers

**The comparison engine.** `specpin verify` rebuilds an index of every
Go symbol in the repo and compares each one that's linked to a
requirement against what's on record. Every requirement lands in one
state:

- `ok` — the code matches exactly what was linked.
- `changed` — the same symbol exists, but its code is different.
- `moved` — the symbol was renamed; found because its fingerprint
  (which ignores names, comments, and formatting) still matches
  something else in the repo, never guessed.
- `missing` — gone, and if more than one symbol in the repo now shares
  its old fingerprint, it stays `missing` rather than picking one.
- `stale` — the doc's wording changed since this requirement was
  linked, so the existing link can't be trusted until it's redone.
- `unlinked` — never linked, or the agent honestly said nothing
  implements it.
- `not_applicable` — a non-goal; there's nothing to check.

**Who did it, and when.** For anything `changed`, `moved`, or
`missing`, `verify` runs `git log -L` on the exact lines involved and
names the real commit, author, and date — plus a marker if the
working tree itself is dirty in that range, right now, uncommitted.

**Plain-English judgment, on request.** `specpin verify --explain`
asks the agent, one requirement at a time, whether a change still
satisfies what was agreed: `still_matches`, `drifted`, or `unsure`.
The answer is cached, never contains a code identifier (it has to read
like the original doc, not like a diff), and — this is deliberate —
never changes a requirement's state by itself. An explanation is
advice. Only a person, acking or fixing, decides what happens next.

**Closing the loop.** `specpin ack` says a drift is fine and moves the
record forward (as a new approved link set — nothing already written
is ever edited). `specpin fix` says the opposite — the code should
change back — and that note clears itself automatically the moment the
code actually reverts, with no further action needed. `specpin relink`
fixes one requirement's link without re-asking the agent about
everything else. `specpin approve` tells you immediately what a new
doc version broke, by name, with the exact next command to run.

**In the push path.** `specpin hook install` puts `verify` in front of
`git push` itself — warn-only by default, or `--block` to actually
stop a push that introduces real drift.

## What power it gives you

**Nothing drifts silently.** Before M3, a requirement being linked to
code (M2) was a snapshot — accurate the day it was taken, with no way
to know if it was still accurate a month later. M3 makes that snapshot
self-checking: any commit that touches linked code is caught the next
time `verify` runs, automatically, without anyone having to remember
to go check.

**Drift questions stop being "whose PR was that again?"** Every
`changed`/`moved`/`missing` finding comes with the exact commit,
author, and date. The investigation work a team normally does by hand
— `git blame`, `git log`, asking around — is already done by the time
you see the report.

**Non-engineers can read the verdict.** `--explain`'s output is
written to be readable by someone who doesn't read code: "agreed"
restates the original requirement, "built" describes the new
behavior, "why" gives the reason, and none of it leaks an identifier.
A PM can look at `drifted: the accepted password length changed from
10 to 12 characters` and understand exactly what happened.

**The tool never cries wolf.** `unlinked` and `not_applicable` never
fail a build or block a push — only `changed`, `moved`, `missing`, and
`stale` do. A requirement that's simply never been linked yet, or is
an explicit non-goal, isn't treated as an emergency. That distinction
is what makes `--block` in a pre-push hook something a team can
actually leave on, instead of disabling the first week because it
blocked something harmless.

**Accepting drift is itself on the record.** Every `ack` requires
nothing extra by default — but if `--explain` already flagged something
as `drifted`, acking it requires a `--note` saying why it's fine
anyway. That note, and the fingerprint change it accepted, is written
to an append-only decision log. Nobody can silently wave away a real
drift; they can only explain why they're choosing to.

**It's fast enough to run on every push.** `verify` on a 5,000-file
repo with 200 linked requirements runs in about a tenth of a second —
measured, not assumed. That's what makes a pre-push hook a reasonable
default rather than something everyone immediately turns off for
being too slow.

**It degrades honestly, not confidently.** An ambiguous rename (two
symbols now share a fingerprint) reports `missing`, not a guess. An
agent reply that can't be validated twice in a row becomes `unsure`,
not a made-up verdict. The system would rather tell you it doesn't
know than tell you something wrong.

## Commands

| Command | What it does |
|---|---|
| `specpin verify [--doc name] [--json] [--quiet] [--explain] [--parallel N]` | Check linked code against what was agreed |
| `specpin ack <doc> <ID> [--note msg] [--dirty]` | Say a requirement's drift is fine as-is |
| `specpin relink <doc> <ID> [--allow-secrets] [--commit sha\|--pick-commit]` | Relink one requirement, carrying the rest over |
| `specpin fix <doc> <ID> [--note msg]` | Flag a requirement's drift as something to fix in the code |
| `specpin hook install [--block] [--force]` | Run `verify` before every push (warns by default) |
| `specpin hook uninstall` | Remove the pre-push hook SpecPin installed |

Exit codes: `0` nothing needs attention, `3` something does
(`changed`/`moved`/`missing`/`stale`), `1` a real error, `2` a usage
mistake — the thing a CI step or a pre-push hook actually checks.

## A real walkthrough

This happened for real against the `auth-engine` demo repo this
session. A teammate tightens a password-length constant from 10 to 12
characters and pushes:

```
$ specpin verify
Auth engine (v6)
  LIM-1 changed: A password must be at least 10 characters.
      auth/auth.go:21 MinPasswordLength, changed in d9bf528 by Aashish
      today: "tighten min password length"

10 match, 1 changed, 1 not linked.
```

Exit code `3`. With a pre-push hook installed and `--block` on, that
push would have been stopped right there. Asking what it means:

```
$ specpin verify --explain
      drifted: The code now demands more characters than the agreed
      10-character minimum, so it no longer matches what was agreed.
```

Either the team decides the stricter rule is fine —

```
$ specpin ack auth-engine LIM-1 --note "product decided 12 chars is the new minimum"
```

— and `verify` goes clean from then on, pinned to the new value. Or
they decide it isn't, and ask for it back:

```
$ specpin fix auth-engine LIM-1 --note "revert to the documented 10-character minimum"
```

— which shows up in every `verify` run as a standing reminder, until
someone either reverts the code (it clears itself) or acks it instead.
