# 03-wire-v020: tasks

Tick each when its code and tests are in. Step C03 in CLI.md.

- [x] C03.1 wire: remove RepoRef.ReleasePattern, RulesResponse.Releases and the release types; Version stays 1; TestJSONNames checks they're gone
- [x] C03.2 Tag wire/v0.2.0 on main once this is merged to main, when Aashu says, so the backend can move to it (B01) (done: wire/v0.2.0, the one tag)
- [x] C03.3 Remove api ReleaseMissing; remote Copy.Releases, Decision, NewerSince, Required and release.go; gitx CutPoint and MatchRelease; verify's release-branch handling; and their tests (TestReleaseCheck, TestReleaseNewerAndRequired, TestMatchRelease, TestCutPoint, TestVerifyReleaseBranchAnswers)
- [x] C03.4 CLAUDE.md writing-files rule: add the .gitattributes line and the committed links in .specpin/links/; everything else in .specpin/ stays out of git
- [x] C03.5 README, usage text and changelog: links are committed one file per module and folded in PR diffs; release check --target usage and exit codes; release check sends nothing
- [x] C03.6 gofmt, go vet and go test -race green on Linux, macOS and Windows; nothing in the repo mentions release patterns, cut points, backport or skip

Done when: the "Done when" check in IMPLEMENTATION.md holds.
