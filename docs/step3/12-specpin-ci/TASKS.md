# 12-specpin-ci: tasks

Tick each when its code and tests are in. Step C12 in CLI.md.

- [ ] C12.1 specpin ci refuses outside GitHub Actions or outside a pull_request event (exit 2) with the message that points to release check
- [ ] C12.2 Request the GitHub OIDC token with audience specpin.dev and trade it at POST /api/v1/auth/oidc; missing id-token permission exits 4 with the message; tokens stay in memory only
- [ ] C12.3 Read the PR number, head.sha and base.ref from the event file; use head.sha, not GITHUB_SHA; refuse if HEAD isn't the PR's head
- [ ] C12.4 Pull with the CI token, then run release check against the base branch's latest commit with --yes, the not covered list, the judge with drafts and body hashes
- [ ] C12.5 Send one CheckRun with RunID = run id and attempt; more than 500 findings sends nothing and exits 4 with 'Split the PR'
- [ ] C12.6 Couldn't check sends Outcome couldnt_check with the reason and exits 4; otherwise exit 0 once sent
- [ ] C12.7 Print the release check lines and 'Sent to specpin: N findings, M notes'; never print a token
- [ ] C12.8 Tests: TestCIRefusesOutsideActions, TestCINeedsIDTokenPermission, TestCIUsesPRHeadNotMergeSHA, TestCISendsOneRun, TestCIRetrySameRunID, TestCIRefusesOver500, TestCICouldntCheckIsSent, TestCINeverPrintsTokens

Done when: the "Done when" check in IMPLEMENTATION.md holds.
