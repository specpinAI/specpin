# 04-api: implementation

From CLI.md step C4 of the step two implementation guide. Read OVERVIEW.md for the flow, the API contract and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C4. API client (`04-api`)

**Files:** `internal/api/client.go` and `client_test.go` (merge from the reference).

- Every call sends `X-Specpin-Wire: 1`. A 426 or code `upgrade_required` reads "this specpin is too old for the server. Update it and try again".
- `Resolve(ctx, wire.ResolveRequest)` → `POST /api/v1/repos/resolve`.
- `RepoStatus(ctx, repoID)` → `GET /api/v1/repos/:id`.
- `Rules(ctx, repoID, since)` → `GET /api/v1/repos/:id/rules?since=N`, with the answer cap raised to **5 MB** for this call only (everything else stays at 1 MB). A bigger answer is refused, not cut off.
- `ReleaseMissing(ctx, repoID, release, req)` → `POST /api/v1/repos/:id/releases/:release/missing`, with the branch name path-escaped (`release%2F1.2`).
- Exit codes (decided Dec 30, open question 14): `ExitCode(err)` gives **4** ("couldn't check") for 401, 403, 404 and 426, and **1** for 429, 5xx and network errors (trying again may work). Drift stays 3 and usage 2. The commands turn each code into the errors table's message (C5, C6).

**Tests (in the reference):** `TestStepTwoCalls` (header, paths, escaping, 426 mapping), `TestExitCodes`, `TestRulesSizeCap`, plus step one's tests unchanged.

**Done when:** the tests pass.

## What was found, and what differs

The client's shape was as the guide assumed. The server's envelope is `{success, message, data, code}`; there is no `error` field to fall back on, so that part of the reference was left out. The redirect refusal added after step one stays.

One thing was added. A 200 answer without `data` is now an error. A public Wi-Fi's login page answers 200 with HTML, and pull would have read it as "nothing changed" and moved `checked_at`. `TestALoginPageIsNotAnAnswer` holds that.
