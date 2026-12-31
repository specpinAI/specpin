# 0006: A connected repo's links are committed

Date: 2026-12-31. Status: accepted. Changes part of [0001](0001-docs-live-outside-the-repo.md) and [0005](0005-pulled-rules-are-a-doc.md).

## The question

Links used to be kept only on the machine they were made on. A teammate had to link everything again, CI had nothing to check, and a release branch needed the owner to say which newer rules it should have. How do links get to the others, and to the right branch?

## The decision

In a connected repo the approved links are committed files, one per module: `.specpin/links/<module>.yaml`. A link then moves with the code it is about, through branches and merges. Everything else in `.specpin/` stays out of git.

- **One link is one line, sorted,** so two branches that link different rules mostly merge without a conflict. One file per rule would be too many files.
- **A line holds everything a link has,** fingerprints included, because CI has nothing else to compare the code with. It names the commit the code was at, since the links in one file come from different commits.
- **Proposals stay local.** Only approving writes the files, and only for the rules the proposal is about. Links to other rules may have come in with a merge since.
- **`.gitattributes` gets one line,** so GitHub folds the files in a pull request.
- **Links from before are moved into the files once,** by the first command that runs.

A repo that isn't connected works as before, with nothing committed.

## What follows

- `project-rules` (0005) has no approved link sets of its own any more. `linkfile.Approved` gives any doc's approved links, wherever they are kept.
- After a squash or a rebase, the commit a link names can be missing from the history. The latest commit where the linked code has the link's fingerprint shows the same code, so blame and explanations use that.
- A link can be newer than the rules pulled here, when it came in with someone else's commit. verify says so and asks for a pull.
- Release branches need nothing special, so backport, skip and the release branch pattern go away.
