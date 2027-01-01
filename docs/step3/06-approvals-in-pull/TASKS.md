# 06-approvals-in-pull: tasks

Tick each when its code and tests are in. Step C06 in CLI.md.

- [ ] C06.1 pull writes answer.Approvals to .specpin/remote/approvals.json and answer.Ignore with the rules (temp file + rename); nothing goes into .specpin/links
- [ ] C06.2 verify and release check report a drift as 'approved on the dashboard' when an approval matches rule key, symbol, body hash and the rule's current version; it isn't a problem
- [ ] C06.3 A link behind its rule's version isn't marked needs recheck when an approval for the current version covers that symbol with the same body hash; other links to that rule still are
- [ ] C06.4 An approval whose body hash differs from the function now doesn't apply; the link is checked and judged as usual
- [ ] C06.5 pull prints 'N approvals from the dashboard.' when there are any
- [ ] C06.6 Tests: TestPullStoresApprovals, TestApprovedDriftIsNotAProblem, TestApprovedLinkSkipsRecheck, TestApprovalIgnoredWhenBodyChanged, TestPullNeverWritesLinks

Done when: the "Done when" check in IMPLEMENTATION.md holds.
