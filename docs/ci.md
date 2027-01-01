# The specpin check on pull requests

`specpin ci` checks every pull request against the rules your team approved, and shows the result as a check called **specpin** on the pull request. It works with GitHub and GitHub Actions.

## Turn it on

You need a repo that is connected to a project (`specpin connect`, with `specpin.yaml`, `.gitattributes` and `.specpin/links/` committed), and the SpecPin GitHub App installed on it.

1. Copy [`examples/github/specpin.yml`](../examples/github/specpin.yml) to `.github/workflows/specpin.yml` and commit it. The dashboard shows the same file under **Repos > Settings**.
2. A project owner adds the model key once, on the dashboard under **Settings > Model**. Never put it in GitHub.
3. Open a pull request.

There is no secret to add to GitHub. The job proves which repo it runs in with GitHub's own token (`id-token: write`), and gets a specpin token for that one repo, for a few minutes.

Two lines in the workflow matter: `fetch-depth: 0`, because the check compares two commits, and `id-token: write`. Don't add a branch filter: every pull request is checked against the branch it goes to.

## What it checks

The same as `specpin release check --target <branch>` on your computer. It looks only at what the pull request changes:

| | What | Can it fail the check? |
|---|---|---|
| P1 | **Drift:** code that doesn't do what an approved rule says | Yes, on a strict repo |
| P2 | **Not covered:** a new or changed function with no rule | Never |
| P3 | Broken links, links to recheck, rules without code, and the like | Never |

Tests, generated files, `testdata/` and `vendor/` are skipped. An owner can add more paths on the dashboard.

- **It warns by default.** The pull request can go ahead. An owner can make a repo **strict** on the dashboard; then drift fails the specpin check until an owner approves it or the code is fixed.
- **Whether a failed check blocks the merge is up to you:** make the check `specpin` required in GitHub's branch protection.
- **The job itself stays green.** `specpin ci` ends with 0 once the result is sent, so the pull request isn't red twice. It ends with 4 when it couldn't check at all, also when specpin's server can't be reached, and says why.

An owner approves or rejects drift on the dashboard. Approving updates the rule to the new wording, and the check turns green without another run. The approval covers the function and what it calls. When only a called function changes later, the judge looks at that first, and the approval stays if the rule isn't touched. After a rejection, fix the code and push.

## Suggested links

When a pull request adds code for a rule without linking it, the check suggests the link in one comment on the pull request. specpin never writes to your repo, so you add it:

```sh
specpin link --from-pr 14     # shows the links and asks
git add .specpin/links && git commit -m "Link the new code"
```

For a repo that has rules and code but no links yet, run [`examples/github/specpin-full-scan.yml`](../examples/github/specpin-full-scan.yml) once from the Actions tab, and then `specpin link --from-scan`.

## Your code and your key

- **In CI there is no coding agent,** so the job sends the changed functions, the functions they call, and those that may need a link to specpin's server. The server asks the model with the key from **Settings > Model**. The code is read for the answer and never kept or logged. What specpin keeps is names: rules, functions, files and one sentence each.
- **Code that looks like it has a secret in it isn't sent.** The change is listed without a judgement then.
- **On your computer nothing changes.** `specpin verify --explain` and `specpin release check` use your own coding agent, and send nothing to specpin.
- **Without a model key** the check still runs. Every change to linked code is listed, because nobody judged it, and no links are suggested.

## When something is wrong

| Message | What to do |
|---|---|
| This job can't get a GitHub OIDC token | Add `permissions: id-token: write` to the workflow |
| This repo isn't in a specpin project yet | An owner adds it on the dashboard, under Repos |
| The PR's commit isn't in this checkout | Set `fetch-depth: 0` on `actions/checkout` |
| This PR has more findings than specpin takes | 500 is the limit. Split the pull request |
| specpin couldn't judge these changes | An owner adds the model key in Settings > Model |

Pull requests from forks aren't supported yet, because GitHub gives their jobs no token. Neither are GitLab and other CI systems.
