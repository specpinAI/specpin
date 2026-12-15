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
one level up. Failed requirements are reported by ID, with the existing
`specpin link <doc> --only <ids>` (D6) as the retry path -- no new retry
mechanism needed.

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

**Progress and concurrency reuse existing patterns.** Multi-call
progress reporting reuses `ExplainReport`'s existing `progress
func(doc, reqID string)` callback shape (D4), wired to batches instead
of individual explanations. Concurrent batches reuse D10's bounded
`--parallel` pattern (capped the same way `MaxExplainParallel` already
is), rather than inventing a new concurrency control.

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
