# 10-ci-linking: tasks

Tick each when its code and tests are in. Step C10 in CLI.md.

- [ ] C10.1 List changed or new functions with no link (C08's list and skips), grouped by module
- [ ] C10.2 POST /api/v1/link/shortlist with name, file, signature and doc comment per function, no bodies
- [ ] C10.3 POST /api/v1/link/confirm with the code of shortlisted functions only; take the confirmed links
- [ ] C10.4 Write nothing to the repo or the working tree; send the confirmed links as CheckRun.SuggestedLinks
- [ ] C10.5 Mark the gaps and not built findings a suggestion covers with Suggested: true
- [ ] C10.6 Print 'CI suggests N links' and point to the specpin comment on the PR
- [ ] C10.7 Wire: Link.MadeBy, shortlist and confirm types, CheckRun.SuggestedLinks
- [ ] C10.8 With model_not_configured, skip linking and say once that an owner can add the model key in Settings > Model
- [ ] C10.9 Tests: TestCISuggestsLinksForUnlinkedChanges, TestShortlistSendsNoBodies, TestConfirmSendsOnlyShortlisted, TestCIWritesNothingToRepo, TestSuggestedFindingsMarked, TestCINeverLogsCode, TestLinkingSkippedWithoutModelKey

Done when: the "Done when" check in IMPLEMENTATION.md holds.
