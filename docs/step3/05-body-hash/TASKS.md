# 05-body-hash: tasks

Tick each when its code and tests are in. Step C05 in CLI.md.

- [x] C05.1 Reuse the drift engine's body fingerprint for body_hash (b1: prefix, SHA-256 of the normalised body); name and file aren't part of it
- [x] C05.2 Every finding about a function carries body_hash from the code at HEAD; a deleted function has none
- [x] C05.3 A comments-only or whitespace-only change keeps the hash; a rename or move with the same code keeps the hash
- [x] C05.4 Tests: TestBodyHashIgnoresCommentsAndSpacing, TestBodyHashSameAfterRename, TestBodyHashChangesWithCode, TestFindingCarriesBodyHash
- [x] C05.5 The hash that an approval covers always has what the function uses in it, also when the function itself changed

Done when: the "Done when" check in IMPLEMENTATION.md holds.
