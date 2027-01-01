# 09-judge-in-ci: tasks

Tick each when its code and tests are in. Step C09 in CLI.md.

- [x] C09.1 Leave the laptop path exactly as built: the explain task uses the developer's own agent and sends nothing to specpin
- [x] C09.2 Add a CI-mode Asker, used only under specpin ci, that calls POST /api/v1/judge with the CI token and JudgeRequest; the binary reads no model key and calls no provider in CI
- [x] C09.3 Send the code of the functions the judged one calls directly (this repo only, found with the code map); ⚠ at most 10 functions and 40 KB, past the cap signatures only
- [x] C09.4 One ask-back: when the answer has Need, send a second request (Round 2) with everything again plus that function's code or NotFound; never a third request
- [x] C09.5 ⚠ 60 seconds for both rounds of one function; past it, report that function as a finding saying specpin couldn't judge it, and carry on
- [x] C09.6 In CI ask for a draft (WantDraft); a drift verdict's ProposedRule goes into the finding
- [x] C09.7 Keep the local verdict cache in both modes so the same function isn't judged twice
- [x] C09.8 model_not_configured or model_unavailable: skip the judge, report every difference as a finding, say once that an owner can add the key in Settings > Model; still send and exit 0
- [x] C09.9 Never log or write the code sent to the judge; errors print only the status
- [x] C09.10 Tests: TestLaptopJudgeUsesAgentUnchanged, TestCIJudgeCallsSpecpin, TestCIReadsNoModelKey, TestJudgeDraftOnlyInCI, TestJudgeCacheAvoidsSecondCall, TestNoModelKeyReportsAll, TestJudgeNeverLogsCode, TestCISendsCalleeCode, TestCalleeCap, TestAskBackOneRound, TestAskBackNotFound, TestJudgeTimeoutIsFinding
- [x] C09.11 TestJudgeTimeoutIsFinding, which C09.10 names, was missing

Done when: the "Done when" check in IMPLEMENTATION.md holds.
