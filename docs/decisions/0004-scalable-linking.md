# 0004: Scalable linking (batching `specpin link` for repos of any size)

Date: 16 December 2026. Status: accepted -- design below; implementation tracked as the plan's new milestone (K1 onward).

## Context

`docs/decisions/0003-linking-granularity.md` tracked the link prompt's
character budget as it ran into a real 60,000-character default (G10),
then a single package bigger than the whole budget on its own (G12).
Both were fixes to *how much of the repository fits in one prompt*. The
user asked the harder question directly: no fixed budget, however large,
survives contact with an arbitrarily big repository -- a legacy codebase
can be millions of characters, and no model context window is immune to
a repo bigger than it, so "raise the number" is not a design, it is a
later version of the same problem. The product's whole premise --
working on real, including legacy, codebases -- depends on removing the
ceiling itself, not moving it.

That requires sending the agent less than the whole repository per call,
which requires more than one call. Several shapes were discussed and
rejected before landing here:

- **An agent-driven "scout" pass** (ask the agent which packages are
  relevant, then link against just those) was the first idea, but
  introduces a second, different reply schema, a cache-invalidation
  question, and -- more importantly -- a non-deterministic step upstream
  of linking: the same repository and requirements could batch
  differently across runs, conflicting directly with this project's
  "two runs on the same input, byte-identical output" rule, and with
  "the agent proposes, code decides" generally. Rejected once a
  deterministic alternative was identified.
- **Jaccard-similarity clustering** of requirements by their full
  relevant-package sets (rather than bucketing by a single top package)
  would pack batches more efficiently, but needs a similarity threshold
  with no principled value (only one derivable from field data this
  project doesn't have yet), and clustering is easy to make silently
  order-dependent, which fights determinism unless specified very
  carefully. Deliberately deferred: the bucketing step has one fixed
  signature (`requirements + their relevant packages -> batches`), so
  swapping in a cluster-based implementation later is a contained,
  low-risk change if real usage shows bucket-by-primary wastes enough
  tokens to matter. Not attempted without that evidence.

## Design

**Batching is pure, deterministic Go code -- never an agent call.** Every
package already carries doc comments on its own top-level symbols;
scoring a requirement's text against those by word overlap (the same
scorer G10 already uses to rank symbol bodies, `scoreSymbol`, extended
to aggregate per package) answers "which packages does this requirement
probably concern" instantly, for free, with no round-trip. A requirement
with no real lexical signal against any package falls into a catch-all
bucket that gets today's full-repo `Outline`, budget-capped exactly as
it is now -- the existing safety net, so a weak match never *breaks*
anything, it only forfeits the scaling benefit for that one requirement.

**Bucketing: primary package, then size-capped chunking.** Each
requirement's single top-scoring package is its bucket key. Within a
bucket, requirements are chunked into batches under a fixed maximum size
(a constant, not user-facing). A requirement whose true relevance spans
several unrelated packages still only batches with its top pick -- a
known, bounded gap, the same shape as the already-accepted "a
cross-cutting rule has no single symbol to link to" limitation from
0003's Round 3, just one level up (no single *package* either). Jaccard
clustering, described above, is the documented upgrade path if this
turns out to matter.

**Each batch gets a real, separate call, scoped by `Outline`'s new
`Packages` filter.** `codeindex.OutlineOptions` gains `Packages []string`;
when set, both the summary and body sections of `Outline` are restricted
to symbols in exactly those packages before any of G10's or G12's
existing ranking/truncation/fallback logic runs -- so a batch's prompt
reuses all of that machinery unchanged, just over a smaller symbol set.
This is also where G12's per-symbol-line fallback keeps mattering: a
batch whose own bucket is still one oversized package needs it exactly
as before, scoped batching and in-package fallback are complementary,
not redundant.

**The reply format never changes.** Every batch asks the exact same
`{"items": [...]}` question `specpin link` has always asked -- `Parse`,
`Validate`, `Fill` are reused as they are today, just invoked once per
batch instead of once per doc. No new JSON shape for an agent, or a
person standing in for one, to learn.

**Per-batch failure is independent and non-fatal to the rest of the
run.** The existing "a reply that fails twice saves nothing" rule
(already true for the whole doc today) applies per batch: a batch that
fails its one retry contributes nothing for its own requirements, while
every other batch's results are still proposed normally -- the same
principle G6 established for one bad `sub_stmts` range inside one reply,
one level up. Failed requirements are reported by ID, with
`specpin link <doc> --only <ids>` as the retry path. `--only` already
existed (D6) but only ever accepted one ID at a time via `specpin
relink`; `specpin link`'s own `--only` flag only accepted the literal
word `"changed"`. Rather than add a second retry command, `--only` was
extended to also accept a comma-separated ID list directly -- found
missing only once this decision's own end-to-end verification (K6)
tried to actually run the retry command it suggests, not just checked
that the message was printed.

**The manual workflow (`--print-prompt` / `--from`) stays single-file.**
Because batching never depends on any agent reply, every batch's prompt
is computable before any call happens -- `--print-prompt` prints all of
them at once, clearly labeled ("Batch 1 of 3 -- O-1, O-2, O-5 --
packages: auth, session"). `--from <reply.json>` takes exactly one file
containing the combined `items` list across every batch's requirements;
the tool routes each item back to its own batch by requirement ID and
validates it against that batch's own rules. One file in, regardless of
how many real calls an automated agent makes under the hood. A doc small
enough to need only one batch (true for every repo this project has
tested before gin) sees no change in shape at all.

**Progress reuses an existing pattern.** Multi-call progress reporting
reuses `ExplainReport`'s existing `progress func(doc, reqID string)`
callback shape (D4), wired to batches instead of individual
explanations, printed only when there is more than one batch so the
common, single-batch case shows no new output at all. Running batches
concurrently (the same bounded `--parallel` pattern D10 already uses
for explanations) is deliberately not built here -- batches are asked
one at a time; nothing yet has shown sequential asking is actually too
slow in practice, and concurrency is a contained addition later if it
does.

## Consequences

Real, honest costs, not hidden: a large, multi-area repository makes
more agent calls, so `specpin link` takes longer and costs more per run
on such a repo than it does today -- that is the actual price of
removing a fixed ceiling, not an engineering shortcoming to fix later.
The lexical relevance scorer is cruder than an agent's own semantic
judgment would be; its failure mode is always "falls back to the
existing full-repo path for that one requirement," never a wrong or
missed link, but batching *quality* has a real ceiling this doc accepts
without further evidence that it matters in practice.

Deliberately not attempted here, and not blocking it: Jaccard-similarity
batching (described above, cleanly swappable later); the three other
findings still open in `docs/decisions/0003-linking-granularity.md`'s
Round 7 (drift of omission, method-call reference resolution, struct-
field addressing) -- none of them are about scale, and none are
entangled with this design.

## Verification (K6)

Unit and CLI-level tests cover each piece in isolation (K1-K5). End-to-end
verification against real, built binaries found two real bugs neither
layer of unit testing had reason to catch, since both only show up once
a *real, moderately large, varied* repository is actually scored:

1. **Common English words made the relevance cutoff nearly meaningless.**
   Against a hand-built 23-package repository (3 genuinely relevant
   packages, 20 unrelated ones with deliberately varied real-world
   vocabulary), `RelevantPackages`' word-overlap scorer counted a shared
   "a" as enough overlap to call a package relevant -- 15 of 20
   genuinely unrelated packages matched every requirement, purely on
   function words. Unlike `Outline`'s own ranking (G10), which only ever
   *reorders* a list (a stray stopword match rarely changes who sorts
   first), `RelevantPackages` uses a hard `score > 0` cutoff, where even
   one spurious match is enough to wrongly include an entire package.
   Fixed: `tokenize` now drops a standard set of English stopwords
   entirely, for every caller (sharpens `Outline`'s existing ranking
   too, not only this new use). A second, related artifact -- splitting
   a possessive ("user's") on its apostrophe leaves a bare "s" token,
   which matched any other doc with a possessive or plural in it --
   needed the same fix, adding "s" and "t" (from "doesn't"-style
   contractions) to the same stopword set. Re-verified against the same
   23-package repository after the fix: all 20 unrelated packages were
   correctly excluded from every batch; the only remaining cross-batch
   overlap was two requirements that both, genuinely, use the word
   "user".
2. **The retry command this decision itself specifies didn't exist.**
   `specpin link <doc> --only <ids>` was written into this design (and
   into `reportLink`'s own output, K5) before checking that `--only`
   actually accepted more than the literal word `"changed"` -- it
   didn't; multi-ID retry only existed internally
   (`link.Options.OnlyReqs`), never wired to a CLI flag. Found by
   actually running the suggested retry command against a real failed
   batch, not by reading the code. Fixed: `specpin link`'s `--only` flag
   now also accepts a comma-separated requirement ID list.

Both fixes are covered by regression tests (`TestRelevantPackagesIgnoresStopwordOnlyOverlap`,
`TestRelevantPackagesIgnoresContractionArtifacts`,
`TestLinkOnlyAcceptsCommaSeparatedRequirementIDs`) and were confirmed
against the real repository with the rebuilt binary, not just by the
unit tests. After both fixes: `specpin link doc --print-prompt` against
the 23-package repository produced 3 correctly scoped batches; a
combined `--from` reply linking all three at once produced the same
result an automated multi-call run would; a deliberately incomplete
`--only O-1,O-2` reply correctly failed only O-1, naming the exact
retry command, which was then run for real and completed the link set.

## Round 2: a second gin run finds four more small issues, plus the real scale ceiling (K7-K9)

A second, independent round against gin (another Claude instance, "duet",
acting as the agent) confirmed M7's scaffolding works at a bigger scale --
can't-tell gaps fell from 11 to 3 of 22, drifts caught with the agent's
own links rose from 2 to 5 of 9 -- and, with hard numbers attached, found
exactly where it still doesn't: a 64,352-character batch for 2
requirements it scoped to the wrong package; a ~67,000-character
single-requirement relink; the index rebuilt from scratch, with one `git
show` per file, on every run. The resulting fix plan proposed six pieces;
this round picks up the smallest, lowest-risk four, each independent of
the others and of the two still-deferred bigger mechanisms (symbol-level
candidate ranking, struct-literal field anchors).

1. **`specpin link --stats`** (`internal/link/stats.go`): per-batch
   requirement IDs, scoped packages, prompt character count, and
   `codeindex.Outline`'s own omission counts, parsed from its existing
   plain-English notes rather than a new structured return -- so every
   fix in this round, and any later one, has a real number to check
   itself against instead of re-deriving one by hand.
2. **Two small bugs, found directly in the code before touching
   anything**, the same discipline as G11: the not-implemented relink
   hint suggested `specpin link <doc> --only changed`, which relinks
   requirements whose *text* changed and so links nothing for a
   not-implemented requirement (whose text is unchanged by definition);
   fixed to suggest `specpin relink <doc> <ID>` instead, in the CLI, the
   UI (both spots), and `docs/formats.md`. And `validateExplain`'s
   identifier-leak check was a bare case-insensitive substring match,
   so gin's own single-word function `New` rejected the ordinary
   sentence "a new engine"; fixed to only flag compound identifiers (an
   internal capital or a digit), the same false-positive-over-false-
   negative tradeoff already made for `sub_stmts` and
   `ReferencedSymbols`.
3. **Per-batch budget scaling** (`link.batchBudget`): a batch's own
   `codeindex.Outline` budget is now `min(DefaultBudget,
   perReqBudget*len(batch.reqs))` instead of always the full 60,000 --
   the real fix for a one-requirement relink (falling into
   `batchRequirements`' unscoped bucket, with nothing to narrow its
   scope) costing tens of thousands of characters it never needed.
   Verified against a real scratch repo with a genuinely large amount
   of unrelated code: a single-requirement relink dropped from what
   would have been the full default to roughly 12,000 characters.
4. **A git-blob-keyed index cache** (`internal/codeindex/cache.go`,
   `docs/formats.md`'s "Index cache" section): a per-file cache, keyed
   by the hash git itself would assign that file's content as a blob
   object (computed locally for a live working-tree file; read directly
   from `git ls-tree` for a historical commit, so `BuildAt` never has to
   run `git show` on a file whose content is already known) plus its
   import path. An unchanged file is never re-parsed, on this run or
   any later one -- and `Build` and `BuildAt` share cache entries for
   byte-identical content, so a file unchanged across many commits is
   parsed once, ever, regardless of which one asks first.

   A real bug surfaced while building this, caught by an existing test
   (`TestMoveToOtherFileIsOK`) before it ever reached a real repo: the
   first version cached a `Symbol`'s `File` and `IsTest` fields
   verbatim, but both are derived from the file's *path*, not its
   content -- a file moved to a new path with byte-identical content
   (exactly what that test exercises) shared a cache entry with its old
   location and leaked the stale path back out. Fixed by always
   overwriting those two fields with the current file's own path and
   suffix on every cache hit, never trusting the cached value for
   either; every other field (`Kind`, `Signature`, `Doc`, `Fingerprint`,
   line numbers) is purely content-derived and safe to reuse as cached.
   Caught specifically *because* this project writes tests for the
   exact scenarios field-testing has found before -- a direct payoff of
   that discipline, not a new one invented for this fix.

   Scoped deliberately narrower than the full proposal: this caches the
   *parse* step (confirmed the dominant, measured cost: `codeindex`'s
   own job), not every byte-read optimization duet's plan described
   (an `ls-files -s`-based skip for the live working tree, a
   `cat-file --batch` long-running process for many-file historical
   fetches). Those remain real, available follow-ups if real usage on a
   much larger repository shows the remaining git-subprocess cost still
   matters once parsing itself is no longer the bottleneck.

Verified end to end with the rebuilt binary against a real scratch
repo: a real cache file was written under `.specpin/cache/index/` after
a real `specpin link` run; poisoning that file with a recognizable fake
value and running `specpin relink <doc> <ID> --print-prompt` again
surfaced the fake value directly in the printed prompt -- direct proof
the cache is actually read, not merely written.

**Consequences.** Deliberately not attempted in this round: symbol-level
candidate ranking (replacing word-overlap with identifier/literal
matching and one-hop reference following) and struct-literal field
anchors (a `sub_fields` addressing unit smaller than `sub_stmts`) --
both genuinely new mechanisms, each needing its own design round before
any code, the same way this whole document was separated from G12.
Concurrent (`--parallel`) batches and Jaccard-similarity clustering
remain deferred from Round 1, for the same reasons given there.

## Round 3: a real Kubernetes-scale field test finds where the word-overlap scorer actually breaks

Before picking up either of Round 2's deferred mechanisms, the user
asked to measure first: gin (99 files) is nowhere near the scale that
motivated this whole document. A real test needed a real large repo,
not a bigger synthetic fixture.

**Setup.** A fresh, real clone of `kubernetes/kubernetes` (depth 1):
5,890 non-vendor `.go` files, 2.18M lines, building to 107,082 symbols
across 2,838 distinct packages -- about 29x gin's symbol count and
134x its file count. Twenty real, hand-written behavioral claims about
Kubernetes (scheduler plugin ordering, kubelet eviction, admission
webhooks, RBAC, kube-proxy, the deployment/garbage-collector/node-
lifecycle/HPA/cronjob/statefulset/endpoint/quota/taint controllers,
informers, `kubectl drain`, etcd3 storage, preemption, service-account
tokens, CSI staging), spanning twenty genuinely different areas of the
codebase, became `specpin import` + `specpin tag --from <a hand-
written reply>` + `specpin approve` -- a real store, a real baseline,
real `store.Requirement`s, with no agent call anywhere in the setup
(`tag --from` takes a reply file instead of running one), so the
numbers below are purely about this project's own deterministic
machinery, not agent latency or quality.

**What held.** `codeindex.Build` itself is fast and scales fine: 3.6-
5.8s cold over 5,890 files, and the K9 cache does its job (parsing is
not the bottleneck it was assumed to be when K9 was designed).

**What broke.** `specpin link k8s-core --stats` took 43-46 seconds --
cold *and* warm, almost no difference, because the dominant cost isn't
parsing at all:

| Stage | Time |
|---|---|
| `codeindex.Build` | 3.6s |
| `batchRequirements` (20 `RelevantPackages` calls, bucketing) | 5.9s |
| 19 `codeindex.Outline` calls (one per batch) | 32.4s |

`Outline`'s own per-batch symbol ranking is three quarters of the
total time, and the reason is the layer above it: `RelevantPackages`'
word-overlap cutoff, sharp enough on gin's 23 hand-built packages
(Round 1/K6), is nearly meaningless on Kubernetes' real package
structure. A single twenty-word requirement sentence scored as
"relevant" to between 297 and 2,098 of the repository's 2,838
packages -- as much as 74% of the entire codebase for one sentence.
The cause is structural, not a tuning knob: Kubernetes has hundreds of
near-identical versioned API packages (`k8s.io/api/admission/v1`,
`v1beta1`; `.../admissionregistration/v1`, `v1alpha1`, `v1beta1`; and
so on for apps, authentication, autoscaling, batch, certificates...),
each full of boilerplate doc comments sharing the same generic
Kubernetes vocabulary ("object", "resource", "spec", "status"). Word
overlap cannot tell "relevant" from "every versioned copy of the same
boilerplate," no matter how many stopwords get excluded. With the
package filter barely narrowing anything, `Outline` ends up re-ranking
most of the repository's symbols per batch -- and does so with zero
caching of each symbol's own tokenized text, so the identical
`tokenize(name + signature + doc)` work repeats from scratch on every
one of the ~39 scoring calls (20 bucketing + 19 outlining) in this one
run. Despite the enormous package scope, final prompt size stayed
bounded (12,000-20,000 characters per batch, thanks to K8's budget
scaling and `Outline`'s own truncation) -- the *content* limit holds,
but the *work* needed to reach it does not, and a real `specpin link`
run here would also mean 19 separate real agent calls, each built from
a prompt whose "relevant" scope was mostly noise.

**Consequences.** This sharpens, rather than replaces, Round 2's
deferred "symbol-level candidate ranking": the problem is not only
relevance quality (wrong packages included) but a now-measured latency
wall, and the two have different fixes. Struct-literal field anchors
remain untouched by this round; it is unrelated to scale.

The quick, low-risk piece -- memoizing each `Symbol`'s tokenized words
once instead of on every scoring call -- was picked up immediately
(K10, below). The harder piece -- replacing or sharpening word overlap
itself, so "relevant" stops meaning "any of 2,000 packages that share
generic vocabulary" -- still needs its own design round, now with a
concrete, reproducible failure case to design against instead of a
hypothetical one.

## K10: memoize each symbol's tokenized words (the quick piece of Round 3)

`scoreSymbol` retokenized the same static text (a symbol's own name,
signature and doc) from scratch on every call -- and at Kubernetes
scale, that text gets scored roughly 39 times per `specpin link
--stats` run across this one doc (once per requirement during
`batchRequirements`' bucketing, then again per batch during
`codeindex.Outline`'s own ranking, including inside a sort comparator
in `writeSummary`). None of that text ever changes within a single
`Build`, so recomputing it repeatedly was pure waste, independent of
whether word overlap itself is the right scorer (that question is
still open, see above).

**Work.** `Symbol` gained an unexported `tokens []string` field,
populated exactly once per symbol in `Index.finalize` (right where
`byID`/`byFP` already get built the same way) instead of inline inside
`scoreSymbol` on every call. Unexported, so it is never written to
disk by the K9 cache or to any JSON output -- a pure in-memory
speedup, with `scoreSymbol`'s actual scoring logic (and so every
result it feeds: package relevance, symbol ranking, budget
truncation) completely unchanged. Verified unchanged by the existing
suite (`go test -race ./...`, including `TestIndexFromCacheIdentical-
ToFreshBuild`'s byte-for-byte comparison) passing without a single
golden file or assertion needing to move.

Re-measured against the same real Kubernetes clone from Round 3,
same 20 requirements, same baseline:

| Stage | Before (Round 3) | After (K10) |
|---|---|---|
| `batchRequirements` (20 calls) | 5.9s | 0.7s |
| 19 `codeindex.Outline` calls | 32.4s | 5.7s |
| `Stats()` end to end | 43-46s | 9.7s |

About 4.5x faster end to end, with zero change to which packages or
symbols any requirement scores as relevant -- this fixes the measured
latency wall, not the relevance-quality problem Round 3 also found
(up to 74% of the repository's packages still score as "relevant" to
one sentence; that redesign remains open).

## K11: idf-weighted scoring and a cap on RelevantPackages (the harder piece of Round 3)

Plain word-overlap counting has no way to tell a specific match from a
generic one: a requirement matching "resource" (shared by hundreds of
Kubernetes' near-identical versioned API packages' doc comments)
scored exactly the same as matching "NodeStageVolume" (found in two).
Discussed and agreed before writing any code, since this changes
scoring behavior (not just performance, unlike K10) and needed its own
design round, per Round 3's own conclusion.

Two distinct problems turned out to need two distinct fixes, not one:

1. **Ranking quality.** Within any already-chosen set of symbols,
   which ones actually deserve to be shown first. A single +1 per
   matching word can't distinguish a rare, specific match from a
   generic one.
2. **Inclusion cutoff.** `RelevantPackages`' `score > 0` test lets any
   package sharing even one word onto the list, with no limit -- a
   magnitude problem a smarter *ranking* alone cannot fix, since even
   a correctly-deprioritized weak match still scores above zero and
   still gets included.

**Work.**
- `Index` gained an unexported `idf map[string]int`, computed once in
  `finalize` (the same pass that builds `tokens`, K10): for every word
  seen anywhere in the index, how many distinct symbols contain it
  (`df`), then `idf[w] = bits.Len(uint(total/max(1, df[w])))` --
  `bits.Len`, not a straight ratio, because a word in exactly one
  symbol out of 107,000 would otherwise score tens of thousands of
  points higher than one in a handful of symbols, letting one
  coincidental rare-word match swamp every other signal. The log2-ish
  scale stays monotonic (rarer still scores higher) without that
  blowup, stays integer (no float-determinism question to answer),
  and degrades to the old scorer's plain +1-per-match exactly when
  every matching word happens to be maximally common.
- `scoreSymbol` sums `idf[w]` per matching word instead of counting 1.
  Threaded through every caller that already took a `want` map
  (`bestPackageScores`, `rankPackagesForBudget`, `rankForBudget`,
  `writeSummary`'s own sort comparator) as an added `idf` parameter,
  sourced from `ix.idf` wherever an `*Index` is already in hand
  (`Outline`, `RelevantPackages`) -- mechanical threading, not a new
  mechanism.
- A new constant, `maxRelevantPackages = 30`: `RelevantPackages`
  returns only the top N by idf-weighted score (after excluding
  genuine zero-score packages -- "no signal" stays "no signal"), not
  everything that scores above zero. The cap is only meaningful
  *because* of the idf weighting above it -- without it, the top 30
  among 2,000 near-tied matches would be an arbitrary alphabetical
  slice, not the 30 most specific ones.
- The stopword list stays as-is: cheap insurance for small corpora,
  and does not conflict with idf (a true English function word still
  gets idf's floor weight of ~1 even without the list, since it
  appears in nearly every symbol, but the explicit list is a cheaper,
  more certain way to zero it out entirely and was proven necessary
  already, Round 1/K6).
- One-hop reference following and identifier-vs-doc-comment position
  weighting (both part of duet's original "symbol-level candidate
  ranking" sketch) are still not attempted -- only worth it if
  re-measuring after this shows a real remaining problem.

**Tests.** `TestRelevantPackagesWeighsRareWordsOverCommonOnes` (a
requirement matching both a word four packages share and a word only
one package has ranks the rare-word package first); `TestRelevant-
PackagesCapsAtMaxRelevantPackages` (40 packages tied on one shared
word; exactly `maxRelevantPackages` come back, the first by path,
matching the existing tie-break rule). No existing test needed
recalibrating -- the full suite passed unchanged on the first run,
including every `Outline`/`rankForBudget` test whose fixtures turned
out not to cross any tie the new weighting would flip.

Re-measured against the same Kubernetes clone, same 20 requirements:

| Metric | Before (K10) | After (K11) |
|---|---|---|
| Packages per batch | 297-2,098 (up to 74% of the repo) | 30-54 |
| `Stats()` end to end | 9.7s | 6.3s |

And a direct quality check, not just a count: `RelevantPackages` for
"The scheduler's default profile runs the NodeResourcesFit plugin
before NodeAffinity when scoring a node" now ranks `pkg/scheduler/
apis/config`, `pkg/scheduler`, `pkg/scheduler/framework`, and `pkg/
scheduler/framework/plugins/nodeaffinity` at or near the top -- all
genuinely scheduler-related -- rather than an unordered slice of
whatever shared "resource" or "node". Some noise remains among the
30 (a few packages only loosely related), which is exactly the kind
of residual the deferred one-hop/identifier-position ideas would
target if it ever turns out to matter in practice.
