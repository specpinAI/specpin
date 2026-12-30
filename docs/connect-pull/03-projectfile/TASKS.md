# 03-projectfile: tasks

Tick each when its code and tests are in. Step C3 in CLI.md.

- [x] C3.1 Add go.yaml.in/yaml/v3 (the maintained yaml.v3) to go.mod
- [x] C3.2 Parse: unknown keys warn with their line; version above 1 refused; missing or bad IDs and broken YAML name the line and say connect --force
- [x] C3.3 Marshal with the comment header and fixed key order (github_repo_id left out outside GitHub); Write atomically, mode 0644
- [x] C3.4 Tests: TestProjectFileRoundTrip, TestUnknownKeyWarns, TestBadFiles, TestNotConnected

Done when: the "Done when" check in IMPLEMENTATION.md holds.
