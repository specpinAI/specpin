# 02-gitx: tasks

Tick each when its code and tests are in. Step C2 in CLI.md.

- [x] C2.1 TopLevel, CommonDir (worktrees use the main checkout's remotes and exclude file)
- [x] C2.2 Remotes: fetch remotes, origin first, credentials stripped, normalised key
- [x] C2.3 StripCredentials and NormalizeURL (ssh, scp-style, https; lower case; no .git, trailing slash or default port; local paths give nothing); errors never echo a URL
- [x] C2.4 IsShallow and RootCommit (none in a shallow clone, without failing)
- [x] C2.5 EnsureExcluded writes .specpin/ to .git/info/exclude once and never touches .gitignore
- [x] C2.6 CurrentBranch, DefaultBranch, CutPoint (merge-base and its time), MatchRelease
- [x] C2.7 Tests: TestNormalizeURL, TestStripCredentialsNeverLeaks, TestMatchRelease, TestRemotesStripAndSort, TestRemotesInWorktree, TestNotARepo, TestRootCommitShallow, TestCutPoint, TestSubmoduleIsItsOwnRepo, on Linux, macOS and Windows

Done when: the "Done when" check in IMPLEMENTATION.md holds.
