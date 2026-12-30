# 04-api: tasks

Tick each when its code and tests are in. Step C4 in CLI.md.

- [ ] C4.1 Send X-Specpin-Wire: 1 on every call; 426 or upgrade_required reads 'too old, update'
- [ ] C4.2 Resolve, RepoStatus, Rules(since) with a 5 MB cap for rules only, ReleaseMissing with the branch path-escaped
- [ ] C4.3 ExitCode: 4 for 401, 403, 404, 426; 1 for 429, 5xx, offline
- [ ] C4.4 Tests: TestStepTwoCalls, TestExitCodes, TestRulesSizeCap, step one's tests still pass

Done when: the "Done when" check in IMPLEMENTATION.md holds.
