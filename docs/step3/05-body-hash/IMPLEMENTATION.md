# 05-body-hash: implementation

Step C05 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C05. Body hash of a linked function (`05-body-hash`)

**Files:** ⚠ `internal/drift` (the existing body fingerprint), `cmd/specpin/release.go`, tests.

Every finding about a function carries `body_hash`, computed on the machine that runs the check (on the CI runner in CI). It is how a later change to an approved function is spotted and checked again, and how a repeat finding on a later PR is matched to the open one (both decided Dec 31).

- Reuse the body fingerprint the drift engine already has (the gin retests matched moved functions by it, X13 and H5). ⚠ Find it in `internal/drift`; if it is per statement, hash the normalised body: the function's source at HEAD with comments and blank lines removed and whitespace collapsed, SHA-256, hex, prefixed `b1:` so the format can change later.
- The function's name and file are **not** part of the hash, so a rename or a move with the same code keeps its hash (C07 relies on this).
- Comments-only changes keep the hash (the gin N2 case stays clean).
- The hash is the only thing about the code that leaves the machine in a finding. The code itself is never put in a finding.

**Done when:** the tests pass and two runs on the same commit give the same hashes.

## What was found, and what differs

- **⚠ The drift engine's fingerprint is per declaration,** not per statement: SHA-256 of the printed syntax tree without comments, positions and the function's own name. That is the normalised body the guide asks for, so `body_hash` is that fingerprint with `b1:` in front.
- **⚠ A function can drift without changing.** When a constant it uses goes from 20,000 to 50,000, the function is the same, and so would its hash be. An approval of 50,000 would then also cover 90,000. So when what the function uses is what changed, those hashes go into `body_hash` too.
- `release check --json` has findings in the wire format now.

### Follow-up of 1 January 2027

- **The hash had a hole.** What the function uses was only in it when the function itself was unchanged. But mostly the function itself changes and is approved. A function it calls could change afterwards, and the approval still counted, with nobody looking.
- **A drift finding now carries two parts:** `b1:` and the function's own hash, then `+` and a hash of everything it uses (`drift.ApprovalHash`). The first part says whether the function itself is still what was approved. Other kinds of findings have only the first part, because nobody approves them.
- It depends on the code only. Linking another function doesn't change it.
