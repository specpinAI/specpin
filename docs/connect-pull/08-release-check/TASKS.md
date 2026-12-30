# 08-release-check: tasks

Tick each when its code and tests are in. Step C8 in CLI.md.

- [ ] C8.1 specpin release check [--json]: connected repo with a pulled copy; the branch must match the release pattern (exit 2 otherwise)
- [ ] C8.2 Cut point from the merge-base with the default branch; newer rules approved after it
- [ ] C8.3 missingOnBranch calls verify's checker so unlinked and failing rules count
- [ ] C8.4 Send only rule keys, the cut commit and time; print asked, waiting and answered per rule; answers come with the next pull
- [ ] C8.5 Tests: TestReleaseCheck, TestReleaseCheckUsesVerify, TestReleaseCheckNothingMissing

Done when: the "Done when" check in IMPLEMENTATION.md holds.
