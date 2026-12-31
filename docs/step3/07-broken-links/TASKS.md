# 07-broken-links: tasks

Tick each when its code and tests are in. Step C07 in CLI.md.

- [ ] C07.1 Linked symbol missing at HEAD, and a function with the same body hash exists: a Note 'renamed to X, same code', not a finding, no judge call, not counted
- [ ] C07.2 The X14 wrapper case (old name only calls a new function with the old body hash): the same Note, not a finding
- [ ] C07.3 Same name found in another file with a different body: broken_link with moved_to; nothing found: broken_link saying the function isn't in the code any more
- [ ] C07.4 A broken link is never reported as drift and never sent to the judge
- [ ] C07.5 Add a plain rename (no wrapper) case to the gin harness; re-run O3, X13, X14 and H4 and write the results in the submodule
- [ ] C07.6 Tests: TestDeletedFunctionIsBrokenLink, TestDeletedFileIsBrokenLinkNotDrift, TestPlainRenameIsANote, TestWrapperRenameIsANote, TestRenameWithChangedCodeIsBrokenLink, TestMovedSameNameDifferentBody

Done when: the "Done when" check in IMPLEMENTATION.md holds.
