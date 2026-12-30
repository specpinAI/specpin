# 05-connect: tasks

Tick each when its code and tests are in. Step C5 in CLI.md.

- [ ] C5.1 specpin connect [--remote NAME] [--force] [--json] as in CLI.md C5: repo root, remotes with credentials stripped, login check, resolve with up to 10 normalised URLs and the root commit
- [ ] C5.2 Messages and exit codes from the errors table: not in a repo, no remote, not logged in, not connected, not a member with the caller's own email, two matches (--remote), already connected, another repo (--force), broken specpin.yaml
- [ ] C5.3 One match: write specpin.yaml, make sure .specpin/ is in .git/info/exclude, print the next steps; print the different-root-commit warning
- [ ] C5.4 main.go: exitError exits with its code; connect, pull, release and recheck in the switch and the usage text
- [ ] C5.5 Golden file for the success output
- [ ] C5.6 Tests: TestConnectOneMatch, TestConnectAddsExclude, TestConnectAlreadyConnected, TestConnectTwoMatches, TestConnectNoMatchAndNotMember, TestConnectNoRemoteAndNotRepo, TestConnectNotLoggedIn

Done when: the "Done when" check in IMPLEMENTATION.md holds.
