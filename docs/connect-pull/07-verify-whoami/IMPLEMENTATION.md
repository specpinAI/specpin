# 07-verify-whoami: implementation

From CLI.md step C7 of the step two implementation guide. Read OVERVIEW.md for the flow, the API contract and the gate. ⚠ marks assumptions: check the repo first and write what you found here.

## C7. verify, whoami, recheck, init (`07-verify-whoami`)

**Files:** `cmd/specpin/verify.go`, the link store (⚠ both), `cmd/specpin/auth.go` (merge `whoamiProject`), `cmd/specpin/recheck.go` (new, from the reference), `cmd/specpin/init.go` (⚠).

### The link store

⚠ Find the record the CLI keeps for a link in `.specpin/`. Add three fields, stored with each link: `rule_version` (int), `rule_text_hash` (string, `sha256:<hex>`), `state` (`current`, `needs_recheck`, `orphaned`; empty reads as current). Write an adapter that satisfies `linkStore` (`Load(root) ([]remote.LinkRef, error)` and `Save(root, []remote.LinkRef) error`), mapping each record to `LinkRef{RuleKey, Symbol, RuleVersion, RuleTextHash, State}` and back without losing the record's other fields. Set `links = <adapter>` in `main.go` (or at package init) instead of `noLinks{}`.

When a link is made in a connected repo (⚠ the existing `link` command), stamp it with the rule's current version and hash from the pulled copy (`remote.Stamp`). In a repo that isn't connected nothing changes.

### verify in a connected repo

A repo is connected when specpin.yaml exists at the root. Then:

1. Load `.specpin/remote/rules.json`. None: "This repo is connected but has no rules yet. Run specpin pull." and exit 1.
2. First line: the rules' version and age, "Rules v17, pulled 2 days ago." If `checked_at` is more than 7 days old, add "Rules last checked 9 days ago. Run specpin pull." It never blocks on age (decided Dec 30, open question 10); the exit code is unchanged.
3. Check links against the pulled rules, matched by rule key, instead of the local rules. Group results by module (each rule keeps its module; project-wide rules under "Project-wide").
4. Report **needs recheck** and **orphaned** links in their own section, never as drift and never as passing, and never changing the exit code:

```
Needs recheck (the rule changed since the link was made):
  FR-3  v2 -> v3  internal/wallet.ApproveRefund
        was: Login locks after 10 failed attempts
        now: Login locks after 5 failed attempts
        Run specpin recheck FR-3 (or specpin explain FR-3 first).
Orphaned (the rule was retired):
  FR-7  internal/wallet.OldLimit   Run specpin recheck FR-7 --unlink.
```

   The old wording comes from `Copy.PreviousText(key, link.RuleVersion)`; if it isn't kept, print only the versions.
5. **On a release branch** (the current branch matches `Copy.Repo.ReleasePattern`, default `release/*`), use `Copy.Required(release, key)` for each rule: a rule skipped for this release is not required and is shown once as "skipped for release/1.2"; a backported one is required like any other; a pending one is still checked and shown as "waiting on the owner". Nothing blocks. Off a release branch every rule is required. This is the one place where pull data depends on the branch.
6. Local `approve` and rule edits (⚠ the existing local rule commands) answer "Rules for this repo are approved on the dashboard." in a connected repo and exit 2. Local linking keeps working.

In a repo that isn't connected, everything works as today from the local docs and rules. Nothing changes for someone who never logs in.

### specpin recheck

`specpin recheck <KEY> [--yes | --unlink]` (in the reference): shows the rule's current wording (and the old wording when kept), then for each link to it asks "Does it still match? [y]es / [u]nlink / [n]ot now". Yes: the link takes the new version and hash and becomes current. Unlink: the link is removed. `--yes` confirms all; `--unlink` removes all (the way to clear orphaned links). It never calls the server. Only a person's recheck clears "needs recheck" (decided Dec 30).

### whoami

Inside a connected repo it also prints "Project: Wallet - repo specpinAI/SpecpinBackend - you are owner - rules v17" from `GET /api/v1/repos/:id` (`whoamiProject` in the reference). If that call fails, one short line says so; whoami itself still succeeds.

### init

Unchanged, except that when the repo has a remote it ends with "To get your team's approved rules, run specpin connect." (⚠ the init command's file).

**Tests:** in the reference: `TestRecheckConfirmsLink` (confirm one, unlink the other, shows the new wording), `TestLocalCommandsStayOffline` (recheck makes no call). Write in the repo, against the real verify and link code:

| Test | Proves |
|---|---|
| `TestVerifyUsesPulledRules` | a connected repo checks links against rules.json; a rule only in the local rules isn't used |
| `TestVerifyConnectedNoCopy` | connected but never pulled: the message and exit 1 |
| `TestVerifyReportsRecheckSeparately` | needs-recheck and orphaned links are listed in their own section, not as drift and not as passing; exit code unchanged |
| `TestVerifyStaleWarning` | over 7 days adds the warning; exit code unchanged |
| `TestVerifyGroupsByModule` | results are grouped by module, project-wide last |
| `TestVerifyReleaseBranchAnswers` | on `release/1.2`: skip, backport and pending each change the output; on `main` all rules are required |
| `TestLinkStampsVersion` | a link made in a connected repo stores the rule's version and hash |
| `TestLinkStoreKeepsOtherFields` | load then save through the adapter leaves every other field of the link record as it was |
| `TestLocalApproveRefusedWhenConnected` | local approve answers "Rules for this repo are approved on the dashboard." |
| `TestWhoamiShowsProject` | inside a connected repo whoami prints the project line; outside, it doesn't |
| `TestInitMentionsConnect` | with a remote, init ends with the connect line |
| `TestLocalCommandsStayOffline` (extend) | init, link, verify and recheck make no network call (the fake server counts zero hits) |

**Done when:** the tests pass and verify in a connected clone uses the pulled rules.

## What was found, and what differs

| The guide assumed | What was found, or done |
|---|---|
| ⚠ The link record has room for three fields | A link is a symbol in a link set (`.specpin/docs/<doc>/links/l<K>.json`). `rule_version`, `rule_text_hash` and `state` are stored on the symbol, and on the link itself when the agent found no code. `remote.LoadLinks` and `Links.Save` (C6) read and write them |
| ⚠ verify loads rules in one place | It loads docs. In a connected repo the only doc in use is `project-rules` (`docs/decisions/0005`), so the drift check itself didn't change. `internal/drift/pulled.go` adds the marks and the release answers |
| Links are marked by pull only | verify works the marks out again in memory, so a link set approved after the last pull is judged too. It writes nothing |
| `specpin explain FR-3` | There is no such command. The recheck block shows the old and new wording itself and names only `specpin recheck` |
| "Orphaned (the rule was retired)" | "(the rule was retired, or this repo doesn't get it any more)": a rule that moved to another module is orphaned here too |
| ⚠ The local rule commands | `import`, `tag` and `approve <doc>`. All three are refused, and so is approving in the local UI. `approve --links` still works |
| ⚠ Where init adds the exclude line | `gitx.Exclude` in `cmdInit`. Unchanged |

**Decided here, because the guide left it open:**

- **How a repo links pulled rules at all.** `specpin link` works on `project-rules`, and in a connected repo the doc's name can be left out everywhere: `specpin link`, `specpin ack FR-3`, `specpin relink FR-3`. `link --only changed` asks only about rules that are new or need recheck, and keeps orphaned links, because only a person removes those.
- **A rule changed and its code drifted.** Both are shown. A recheck never hides drift, and drift never hides the recheck.
- **`specpin docs`** lists `project-rules` and says how many local docs aren't used while the repo is connected. They come back when specpin.yaml is gone.
- **`verify --doc`** is refused in a connected repo, because there is only one doc.
- **init** ends with `Next: specpin pull`, or `specpin link` once there are rules, when the repo is already connected.

The local UI shows the pulled rules like any doc. It has no screen for rechecking; that is `specpin recheck`.
