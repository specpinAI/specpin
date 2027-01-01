# 13-apply-ci-links-and-full-scan: tasks

Tick each when its code and tests are in. Step C13 in CLI.md.

- [x] C13.1 specpin link --from-pr <number> downloads CI's suggested links, asks once, writes them with made_by: ci, and says to commit
- [x] C13.2 specpin ci --full-scan suggests links for every function in the repo's modules and sends FullScan: true; nothing is written to the repo
- [x] C13.3 specpin link --from-scan applies the latest full scan's suggestions the same way
- [x] C13.4 examples/github/specpin-full-scan.yml runs on workflow_dispatch with id-token: write and fetch-depth: 0
- [x] C13.5 Tests: TestLinkFromPRWritesSuggestedLinks, TestLinkFromPRAsksFirst, TestFullScanSuggestsAllModules, TestLinkFromScan

Done when: the "Done when" check in IMPLEMENTATION.md holds.
