# 11-not-built: tasks

Tick each when its code and tests are in. Step C11 in CLI.md.

- [x] C11.1 After CI linking, each pulled rule with no link at HEAD is a not_built finding with rule key, version, module and one line
- [x] C11.2 Add the not_built kind to the wire with priority 3; it never fails, even on a strict repo (decided Dec 31)
- [x] C11.3 Locally, list not built rules as warnings under their own heading without changing the exit code
- [x] C11.4 Set LostCode when the target's links still name a rule that HEAD no longer links
- [x] C11.5 Tests: TestNotBuiltListsUnlinkedRules, TestNotBuiltAfterCILinking, TestNotBuiltNeverFails, TestNotBuiltLostCode

Done when: the "Done when" check in IMPLEMENTATION.md holds.
