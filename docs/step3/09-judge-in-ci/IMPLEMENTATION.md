# 09-judge-in-ci: implementation

Step C09 of CLI.md in the Step 3 implementation guide. Read OVERVIEW.md for the flow and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C09. The judge in CI goes through specpin's server (`09-judge-in-ci`)

**Files:** ⚠ `internal/drift/explain.go` and the `explain` task's Asker (`internal/agent/asker.go`): a CI-mode Asker; `internal/api` (a `Judge` call), tests. The laptop's agent path and the model layer (`model/`, `internal/secret`) are not touched.

Decided Dec 31 evening (Aashu): on a laptop the binary keeps using the developer's own coding agent (Claude Code, Codex or another) through the agent command path, exactly as built. In CI there is no agent: `specpin ci` (the same binary, in CI mode) sends the model work to specpin's server, which calls the model with the key a project owner pasted on the dashboard (stored encrypted), or later with specpin's own model. No model key goes in GitHub.

1. **On a laptop nothing changes:** `verify --explain` and `release check` judge through the developer's own agent, as built. Nothing goes to specpin.
2. **In CI mode** (set only by `specpin ci`, C12): the `explain` task's Asker calls `POST /api/v1/judge` with the CI token (C12), sending `JudgeRequest` (rule key and text, the symbol, the old and new code of that one function, the prompt version) with `WantDraft` true. The answer is `JudgeAnswer`. The binary reads no model key and calls no provider in CI.
3. **Drafted wording** (decided Dec 31: specpin drafts the new rule wording from the code change, shown on the approve screen): for a drift verdict the answer carries `ProposedRule`, which goes into the finding. It is rule text, never code.
4. The local verdict cache (`.specpin/cache/explain`) works the same in both modes, so the same function isn't judged twice in one run.
5. **Called code up front** (decided Dec 31): with each judged function, send the code of the functions it calls directly, from this repo, found with the code map (not the standard library or vendored code). ⚠ Suggestion: at most 10 functions and 40 KB; past the cap, the rest go as signatures only.
6. **One ask-back** (decided Dec 31): when the answer has `Need` instead of a verdict, find that function with the code map and send a second request (`Round: 2`) with everything again plus `Asked` (its code, or `NotFound`). Never a third request. ⚠ Suggestion: 60 seconds for both rounds of one function; past it, that function is reported as a finding saying specpin couldn't judge it, and the run carries on.
7. **No model key on the dashboard** (`model_not_configured`) or the model can't be reached (`model_unavailable`): the judge is skipped, every difference shows as a finding, and the summary says once: "specpin couldn't judge these changes. A project owner can add the model key in Settings > Model on the dashboard." CI still sends the run and exits 0.
8. Never log or write the code sent. Errors print the status only.

**Done when:** `specpin verify --explain` on a laptop still uses the developer's agent, and in CI on SpecpinBackend (with no model key in GitHub) a drift finding carries a verdict and a drafted rule wording from dev.specpin.dev, and a function whose meaning sits in a helper is judged with that helper's code.

## What was found, and what differs

- **⚠ There is no `internal/agent/asker.go` or Asker,** and no `model/` or `internal/secret` in this repo. `Explain` takes a function that sends a prompt. The release check now takes a `drift.Judge`: `AgentJudge` is the developer's agent with the same prompt and checks as before, and `ci.Server.Judge` is the server.
- **The server gets the parts, not the prompt.** It has the prompt itself. `wire.ExplainPromptVersion` says that both sides have the same text.
- **⚠ The code map finds functions of this repo by name:** functions in the same or an imported package, and methods in the same package. A method of another package isn't found; the judge can ask for it.
- **⚠ Four changes are judged at once in CI,** or thirty changed functions would take up to half an hour. On a laptop still one.
- **⚠ specpin's token lasts 15 minutes,** and a long check can take more. The job then gets a new one from GitHub and trades it again.
- **Code that looks like it has a secret in it isn't sent** (the scan `specpin link` already has). A callee like that goes as its signature. The guide doesn't mention this.
- **After three failed calls in a row** the model counts as away for this run. After "no model key", nothing is asked any more.
- The code of functions called for the first time is already part of the new code. When that gets longer than 40 KB, only the function itself is sent, and the rest as callees.
- An unsure judge is a finding, as the guide says for a second question back.

### Follow-up of 1 January 2027

- **`TestJudgeTimeoutIsFinding` is there now.** C09.10 was ticked without it. One function's judge doesn't answer in time: that one is a finding, the other is judged, and the run is sent. `ci.JudgeTimeout` is exported for it, so the test doesn't wait two minutes.
