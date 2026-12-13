# 0001: Docs live outside the repo, tied to commits

Date: 13 December 2026. Status: accepted.

## Context

In most companies the agreed docs (roadmaps, functional docs, designs, limits) are written by people who never open the repo, in Notion or Confluence. Teams rarely accept a `docs/` folder or annotations in the code. Open-source projects are the exception.

## Decision

- Everything SpecPin stores goes in `.specpin/` in the repo folder, excluded through `.git/info/exclude`. SpecPin changes no tracked file, `.gitignore` included.
- Versions are SpecPin's own, not git history. Each approved version records the commit the code was at, so any commit can be matched to the doc version that was its baseline.
- Imported text is stored by content hash and never edited. Requirements sit beside it with a verbatim quote, so every ID can be traced back to the words it came from.
- The source tool (Notion, Confluence) stays the place where business docs are written. SpecPin keeps pinned, tagged snapshots. The same doc is never edited in both places.
- Links from requirements to code will live in `.specpin/` too, as symbol references. Annotations in code stay optional.

## Consequences

- No CI check until there is somewhere shared to read `.specpin/` from. Checks run on the developer's machine.
- One person, one copy. Two developers with their own `.specpin/` can disagree, which is why team sync is a later, paid stage.
- Losing the laptop loses the history. Sync or backup is needed before teams rely on it.
