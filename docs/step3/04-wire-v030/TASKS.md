# 04-wire-v030: tasks

Tick each when its code and tests are in. Step C04 in CLI.md.

- [x] C04.1 Add the kind constants and Priority(kind): drift 1, not_covered 2, every other kind 3
- [x] C04.2 Add Finding, Note, CheckRun (with MaxFindings = 500), Approval, CodeRef, JudgeRequest (with Callees, Asked and Round), JudgeAnswer (with Need), OIDCTradeRequest and OIDCTradeAnswer
- [x] C04.3 RulesAnswer gains Approvals and Ignore; old answers without them still parse
- [x] C04.4 Bump the wire version to 0.3.0; tag wire/v0.3.0 from main after merge (done as wire/v0.2.0: both parts were merged before the tag, so there is no v0.3.0)
- [x] C04.5 Tests: TestPriorityByKind, TestFindingJSONRoundTrip, TestCheckRunJSONRoundTrip, TestJudgeRequestRoundTrip, TestRulesAnswerWithoutApprovalsParses

Done when: the "Done when" check in IMPLEMENTATION.md holds.
