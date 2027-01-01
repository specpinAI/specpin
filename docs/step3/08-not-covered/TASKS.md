# 08-not-covered: tasks

Tick each when its code and tests are in. Step C08 in CLI.md.

- [ ] C08.1 List the PR's changed files from the merge base of the target and HEAD, and in them the functions that are new or whose body hash changed
- [ ] C08.2 Each such function with no committed link is a not_covered finding with symbol, file, body hash and one line of text
- [ ] C08.3 Skip test files (*_test.go, testdata/), generated files (Code generated ... DO NOT EDIT) and vendor/ by default
- [ ] C08.4 Skip files matching the repo's ignore list from pull (gitignore-style patterns)
- [ ] C08.5 Gaps print as warnings under their own heading and never change the exit code; --json lists them as not_covered findings
- [ ] C08.6 Tests: TestNotCoveredListsUnlinkedChangedFunctions, TestNotCoveredSkipsTestsAndGenerated, TestNotCoveredHonoursIgnoreList, TestGapsDontChangeExitCode

Done when: the "Done when" check in IMPLEMENTATION.md holds.
