# 01-committed-links: tasks

Tick each when its code and tests are in. Step C01 in CLI.md.

- [x] C01.1 Copy internal/linkfile from the reference: one file per module at .specpin/links/<module-key>.yaml (project.yaml for project-wide rules), one link per line sorted by rule key then symbol, version 1, atomic writes; a broken or newer file names the file
- [x] C01.2 LinkRef gains Module; links = linkfile.Store{}: Save files each link under its rule's current module from the pulled copy, keeps an orphaned link where it was, and removes files no longer needed
- [x] C01.3 gitx.EnsureSpecpinExcluded: .git/info/exclude holds .specpin/* then !.specpin/links/, an old .specpin/ line removed; connect, pull and init call it; never .gitignore
- [x] C01.4 connect adds .specpin/links/** linguist-generated=true to .gitattributes when it's missing (from day one) and its commit hint names specpin.yaml and .gitattributes; Store.Save adds the line back if someone removed it and says so
- [x] C01.5 The link command writes through the store; on the first run in a repo that has step one's local link records, move them into the files once, keeping every field, and remove the old records
- [x] C01.6 Tests: TestEncodeOneLinkPerLineSorted, TestRoundTrip, TestKey, TestSaveOneFilePerModule, TestLoadAtReadsTheCommitOnly, TestDiff, TestEnsureSpecpinExcludedMigrates, TestEnsureAttributeOnce, TestConnectAddsExclude, TestConnectOneMatch, TestLinkCommandWritesCommittedFile, TestOldLinksMovedOnce
- [x] C01.7 A module whose key comes out as "project" gets module-project.yaml, apart from the project-wide rules; cases in TestKey, and TestSaveModuleCalledProject

Done when: the "Done when" check in IMPLEMENTATION.md holds.
