# 06-pull: tasks

Tick each when its code and tests are in. Step C6 in CLI.md.

- [ ] C6.1 internal/remote: rules.json Load and atomic Save (a damaged file says pull), Diff (new, changed, retired, moved), Mark (needs_recheck, orphaned, first-pull text hash), CarryPrevious, Stale
- [ ] C6.2 specpin pull [--dry-run] [--json]: read specpin.yaml (none: 'This repo isn't connected. Run specpin connect.', exit 1), send since (0 on first pull), make sure the exclude line is there, replace the copy in one atomic write
- [ ] C6.3 Errors table: offline with local version and age (1), login ended, not a member (with and without a local copy), repo removed, project gone, too old (4), busy and 5xx (1)
- [ ] C6.4 Removal deletes nothing: the pulled rules stay (decided Dec 30)
- [ ] C6.5 changed false only moves checked_at; prints 'already current'
- [ ] C6.6 Output: first pull with project, repo and filter; later pulls one line per new, changed and retired rule, the count saved, links to check; the untagged notice; the filter when it changed
- [ ] C6.7 Warn once, never block, when no remote matches the repo (pull works in forks for members)
- [ ] C6.8 Tests: TestSaveLoadAndNoCopy, TestPullReplacesAtomically, TestDamagedCopySaysPull, TestPullDiff, TestPullMarksNeedsRecheck, TestPullMarksOrphaned, TestFirstPullComparesTextHash, TestCarryPrevious, TestStale, TestPullFirstThenDiffThenUnchanged, TestPullUnchanged, TestPullDryRunWritesNothing, TestPullJSON, TestPullRemovedKeepsFiles, TestPullNeverAMember, TestPullErrorsTable, TestPullOffline, TestPullNotConnected, TestPullWarnsWhenNoRemoteMatches, TestPullUntaggedNotice

Done when: the "Done when" check in IMPLEMENTATION.md holds.
