# 07-verify-whoami: tasks

Tick each when its code and tests are in. Step C7 in CLI.md.

- [x] C7.1 Link store adapter: rule_version, rule_text_hash and state stored with each link, other fields kept; plug it in instead of noLinks
- [x] C7.2 A link made in a connected repo is stamped with the rule's version and hash
- [x] C7.3 verify in a connected repo: no copy says run pull (exit 1); first line shows the rules' version and age; stale warning after 7 days, never blocking
- [x] C7.4 verify checks links against the pulled rules by key, grouped by module
- [x] C7.5 verify lists needs-recheck links (old and new wording) and orphaned links in their own section, not drift, not passing, exit code unchanged
- [x] C7.6 verify on a release branch: skipped rules not required (shown once), backported required, pending shown as waiting on the owner; nothing blocks
- [x] C7.7 Local approve and rule edits in a connected repo answer 'Rules for this repo are approved on the dashboard'; a repo that isn't connected works as today
- [x] C7.8 specpin recheck KEY [--yes | --unlink]: confirm takes the new version, unlink removes; offline
- [x] C7.9 whoami prints the project, repo, role and rules version inside a connected repo
- [x] C7.10 init mentions specpin connect when a remote exists
- [x] C7.11 Tests: TestVerifyUsesPulledRules, TestVerifyConnectedNoCopy, TestVerifyReportsRecheckSeparately, TestVerifyStaleWarning, TestVerifyGroupsByModule, TestVerifyReleaseBranchAnswers, TestLinkStampsVersion, TestLinkStoreKeepsOtherFields, TestLocalApproveRefusedWhenConnected, TestWhoamiShowsProject, TestInitMentionsConnect, TestRecheckConfirmsLink, TestLocalCommandsStayOffline

Done when: the "Done when" check in IMPLEMENTATION.md holds.
