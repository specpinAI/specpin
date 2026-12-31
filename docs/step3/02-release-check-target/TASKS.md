# 02-release-check-target: tasks

Tick each when its code and tests are in. Step C02 in CLI.md.

- [x] C02.1 specpin release check --target <branch|commit> [--yes] [--json] [--remote origin]: needs a connected repo with a pulled copy; no login and no server call
- [x] C02.2 gitx.HeadCommit, IsDirty (tracked files only), FilesAt and ShowAt: your side is always HEAD; uncommitted changes aren't checked, and the run says so
- [x] C02.3 gitx.ResolveTarget: a SHA git knows is that exact commit (one fetch first if git doesn't have it); anything else is a branch fetched from the remote and its latest commit; a local branch when there's no remote; a target starting with - is refused; not found or not fetched exit 4 with CLI.md C02's messages
- [x] C02.4 Same commit on both sides: 'Nothing to check', exit 0, no prompt. Otherwise ask, showing both commits ([y/N]); anything but yes prints 'Not run.' and exits 0; no terminal and no --yes exits 2 and asks for --yes
- [x] C02.5 Read the links at both commits (linkfile.LoadAt, never the working tree), diff by rule key and symbol (added, changed, only on the target), and check only those rules: only on the target, not in the pulled copy, behind the rule's version, needs recheck, orphaned
- [x] C02.6 Point checkRules at verify's checker for just those rule keys, reading the linked code at HEAD (git show HEAD:<path>), not the working tree
- [x] C02.7 Output as in CLI.md C02 ('Links: …', 'Checking N rules', one line per problem, 'Nothing was sent; your PR's check will report the same'); exit 0 clean, 3 problems, 4 couldn't check; --json gives the result for CI
- [x] C02.8 Tests: TestReleaseCheckAgainstBranch, TestReleaseCheckAgainstCommit, TestReleaseCheckAnswerNoRunsNothing, TestReleaseCheckNeedsYesWithoutTerminal, TestReleaseCheckUnknownTarget, TestReleaseCheckSameCommit, TestReleaseCheckWarnsUncommitted, TestResolveTarget, TestHeadDirtyAndFilesAt, TestReleaseCheckUsesVerifyAtHead

Done when: the "Done when" check in IMPLEMENTATION.md holds.
