# 0005: Pulled rules are a doc in the local store

Date: 2026-12-30. Status: accepted. Where the links are kept was changed by [0006](0006-committed-links.md).

## The question

A connected repo gets its rules from the server (`specpin pull` writes `.specpin/remote/rules.json`). Linking, verify, ack, relink, export and the local UI all work on a *doc*: numbered versions of requirements, and link sets made against one of them. How do pulled rules reach that code?

## The decision

Pull also writes the rules as a doc of their own, `project-rules`: one approved version for each pull that changed a rule. Its links live in its link sets, like any doc's. `rules.json` stays the source; the doc is made from it, and a local command remakes it if a pull was cut off halfway.

While a repo has a specpin.yaml, `project-rules` is the only doc in use. Docs imported there before are kept and ignored. Without a specpin.yaml it's the other way round. The committed file decides, so an old branch without one works as it always did.

Each linked symbol records the rule version and text hash it was made against, and a state: `current`, `needs_recheck` or `orphaned`. A finding without symbols ("nothing does this yet") records the same on the link itself.

## Why not something else

- **Links in a file of their own, keyed by rule.** Simpler to describe, but drift checking, narrowing, blame, ack and the UI would each need a second way in.
- **Teaching every reader about rules.json.** The same problem from the other side.

## What follows

- A rule whose wording changed is never `stale` here. It is `needs_recheck`, which only a person clears, and which never changes verify's exit code.
- Rule keys are unique in the project, so `FR-3` alone names a rule. Commands in a connected repo don't need the doc's name.
- Local doc IDs are unique only within their doc. On the first pull, a link made earlier is taken over when the rule's text is the same, or when exactly one local doc uses that ID. The rest stay with their local docs.
