# File and data formats

Every format SpecPin reads or writes, in one place. It all lives under
`.specpin/`, out of git (see
[docs/decisions/0001](decisions/0001-docs-live-outside-the-repo.md)). A
connected repo commits two things: `specpin.yaml` and its
[link files](#committed-link-files).

## Symbol ID

`<import path>.<Name>` for a top-level func, type, const or var.
`<import path>.<Type>.<Method>` for a method (pointer receivers are
written without the leading `*`).

A file in an external test package (`package foo_test`, as opposed to an
internal `_test.go` file still in `package foo`) uses `<import path>_test`
as its import path.

Examples:

```
example.com/app/otp.codeTTL
example.com/app/otp.Service.Verify
example.com/app/otp_test.TestExpiry
```

Built by `internal/codeindex` (L1).

Two declarations can produce the identical ID: build-tag-gated files
meant to be mutually exclusive at compile time (gin's own
`binding.JSON`, once in `binding.go` with `//go:build !nomsgpack` and
again in `binding_nomsgpack.go` with `//go:build nomsgpack`) -- build
constraints are never evaluated, so both get parsed. Only one copy's
File/Signature/Doc/Source is kept for presentation, chosen
deterministically (sorted by file path, so which copy's metadata is
shown never depends on what else is in the repository -- a real
determinism violation found by field-testing before this), but not
necessarily the one that would actually compile under any given
build. Its Fingerprint, though, is *combined* across every copy
sharing the ID (hashed together, in the same file-path order): either
copy's own code changing changes the stored fingerprint, so drift is
never blind to whichever copy a real build would not have kept --
hashing only the kept copy would have made the other one's own edits
invisible forever, a real false negative a field-test round found.
Real build-constraint evaluation would resolve which copy is
"correct" for a given build properly; not attempted.

## Fingerprint

`sha256` (hex) of the declaration printed with `go/printer`, after:

- stripping every `token.Pos` in the subtree (so layout -- blank lines,
  indentation -- never affects it);
- clearing every `Doc` and `Comment` field in the subtree (so editing a
  doc comment or a trailing comment never affects it).

Printing an isolated declaration (rather than the whole file) already
excludes ordinary comments living inside a function body, since those
are only ever attached via the file's separate comment list, never to
the node itself.

Any change to the actual code changes the fingerprint. Comments and
formatting never do.

For a `const` or `var` group, each `ValueSpec` (one "line" of the group)
gets its own fingerprint, not the whole group's. A spec with no type of
its own (the common `iota` continuation-line pattern) borrows the most
recent explicit type from earlier in the same group, so the fingerprint
reflects the effective type even when it isn't written out.

## Index cache

`.specpin/cache/index/<key>.json`, one file per indexed Go file's
parsed result (`codeindex.Index.Symbols`/`Source` for just that file),
so an unchanged file is never re-parsed on a later run --
`codeindex.Build` (the live working tree) and `codeindex.BuildAt` (a
historical commit) share these entries for byte-identical content,
regardless of which one produced them first.

`key` is `sha256(blobHash + "\x00" + importPath + "\x00" +
indexCacheVersion)`. `blobHash` is the hash git itself would assign
the file's content as a blob object (`sha1("blob " + len + "\x00" +
content)`, git's own stable object format) -- computed locally for a
live working-tree file, and read directly from `git ls-tree` for a
historical commit, so neither path needs the other to confirm a hit.
`importPath` is part of the key because the same bytes under a
different import path need different symbol IDs. `indexCacheVersion`
is bumped whenever `Symbol`'s shape or the parser's own logic changes
meaningfully, so an entry from an older version of this tool is never
reused.

```json
{
  "symbols": [
    {"id": "example.com/app/otp.Verify", "kind": "func", "package": "example.com/app/otp", "file": "otp/verify.go", "start_line": 5, "end_line": 7, "is_test": false, "signature": "func Verify(code string) bool", "fingerprint": "9c1e…"}
  ],
  "src": {"example.com/app/otp.Verify": "func Verify(code string) bool {\n\treturn len(code) == 6\n}"}
}
```

A cached entry's `file` and `is_test` are always overwritten with the
*current* file's own path and `_test.go` suffix before use, never
trusted as cached -- both are path-derived, not content-derived, so a
file moved or renamed to an identical-content file elsewhere (the
same blob hash, a different path) must never leak the old path. Every
other field is purely a function of the file's content, safe to reuse
exactly as cached. A missing, unreadable or corrupted entry is never
an error: losing this cache costs time, never correctness, the same
rule every other cache in this tool already follows.

## Link set file

`.specpin/docs/<doc>/links/l<K>.json`:

```json
{
  "doc_version": 2,
  "items": [
    {
      "req": "O-2",
      "status": "implemented",
      "how": "codeTTL sets how long a code stays valid; Verify rejects codes older than it.",
      "symbols": [
        {"id": "example.com/app/otp.codeTTL", "role": "implements", "file": "otp/expiry.go", "lines": [14, 14], "fingerprint": "9c1e…"},
        {"id": "example.com/app/otp_test.TestExpiry", "role": "verifies", "file": "otp/expiry_test.go", "lines": [8, 30], "fingerprint": "41aa…"}
      ]
    },
    {
      "req": "O-3",
      "status": "implemented",
      "how": "Sets the token lifetime in main().",
      "symbols": [
        {"id": "example.com/app.main", "role": "implements", "file": "main.go", "lines": [40, 60], "fingerprint": "7bd2…", "sub_stmts": [3, 3], "sub_lines": [42, 42], "sub_fingerprint": "e014…"}
      ]
    },
    {
      "req": "O-4",
      "status": "implemented",
      "how": "Defaults the trailing-slash redirect on.",
      "symbols": [
        {"id": "example.com/app.New", "role": "implements", "file": "app.go", "lines": [10, 16], "fingerprint": "5f1a…", "sub_field": "RedirectTrailingSlash", "sub_lines": [12, 12], "sub_fingerprint": "ab30…"}
      ]
    },
    {
      "req": "O-5",
      "status": "implemented",
      "how": "A 404 response has a fixed body.",
      "symbols": [
        {"id": "example.com/app.NotFoundBody", "role": "implements", "file": "handlers.go", "lines": [8, 8], "fingerprint": "61cd…", "init_fingerprint": "9b40…"}
      ]
    },
    {"req": "NG-1", "status": "not_applicable", "how": "Out of scope for this release.", "symbols": []}
  ]
}
```

`status` is one of `implemented`, `partial`, `not_implemented`,
`not_applicable`. `role` is `implements` for code, `verifies` for tests --
`verifies` also accepts a plain `const`/`var`/`type` declared in a
`_test.go` file (test fixture data, not a runnable test itself), not only
a `Test…`/`Fuzz…`/`Example…` function.

A non-goal (`"kind": "nongoal"`) may be `not_applicable` (nothing needs to
guard it), `implemented` (code actively guards the boundary), or
`not_implemented` (nothing guards it -- including an active violation:
code that does exactly the forbidden thing). It may not be `partial`.
A non-goal's `not_implemented` is also the one case, for any kind of
requirement, where `not_implemented` may still list `implements`
symbols: the exact code that violates the boundary, so it is visible
rather than only described in `how`. For every other kind, and for
`not_applicable` on any kind, `symbols` must still be empty.

`sub_stmts` is optional, only meaningful on a `func` or `method` symbol,
and narrows the link to specific statements inside a larger function --
useful when only a few statements of a big function actually carry the
requirement (O-3 above: `main` is lines 40-60, but only its 3rd
statement sets the token lifetime). It is a 1-indexed, inclusive
`[start, end]` pair counting *statements*, never lines: statement 1 is
the symbol's first top-level statement (never one nested inside an
`if`/`for`/`switch`, a known limit). This is the one field on a symbol
ref an agent actually chooses -- counting statements rather than lines
means a comment, blank line, or reformat anywhere in the function never
shifts which statements `sub_stmts` names (an earlier line-number-based
design did shift, letting a harmless edit produce a false "changed");
inserting or removing a whole statement before the range still shifts
its own stored *position* -- `anchor_stmt_total`'s own doc comment
below (G60) covers how `specpin verify`/`ack` now tell that shift
apart from a real change, rather than simply accepting it as a residual
limit. An agent's `sub_stmts` that
turns out invalid (out of range, or on a symbol that is not a func or
method) is not rejected: it is simply dropped, falling back to linking
the whole symbol, so one bad range on one symbol never costs the rest
of a reply.

(G55, replaced by G66; scope corrected by G70) Whenever `sub_stmts`
resolves and `sub_field` does NOT (a PURE statement anchor),
`outside_calls_fingerprint` also records a fingerprint of the SET of
the WHOLE symbol's own top-level CALL statements OUTSIDE the narrowed
anchor (`codeindex.Index.CallStatementsOutsideRange`) at fill/ack time
-- "" when `sub_stmts` itself never resolves, or for a link set from
before this field existed; both read as "not tracked," never as "no
calls outside the anchor," so an old link set degrades to its prior
(whole-symbol) behavior rather than falsely reporting new code on its
first check after upgrading. G70's own paragraph below explains why
`sub_field` ever ALSO being set excludes this entirely now, rather
than using `sub_stmts`'s own position (a numeric range) or, absent
one, treating the WHOLE function as "outside" -- both real gin
regressions (S12, Y2) a tenth-round harness run caught. Lets
`specpin verify` notice a top-level call
statement added, removed, OR edited in place anywhere in the symbol's
own body OUTSIDE the narrowed anchor: once a whole-symbol link
auto-narrows to one statement (gin's own `Default`, narrowed to its
`Use(Logger(), Recovery())` line), the narrowed statement itself never
changing left a later, unrelated statement added anywhere else in the
same function (an unrequested admin route wired in afterward)
completely unwatched -- G55's original bare count already caught that
addition, but gin's tenth round found two shapes a bare count cannot
see at all: a limit check's own comparison operator edited in place
(same call, same count) and a call swapped outright for a harmless
non-call statement (the count only ever reacted to an INCREASE, never
a same-count edit or a decrease). G66 replaced the count with a
content fingerprint of the set to catch all three uniformly, built by
sorting each call statement's own fingerprint before hashing so a
harmless REORDER of calls outside the anchor never flags. Scoped to
CALL-shaped statements only (an `ExprStmt`, `ReturnStmt` or
`AssignStmt` whose own right side is a call), excluding a plain
field-override assignment regardless of its own right side -- a full
fingerprint over EVERY statement was tried first and rejected twice
(once for the bare count's own original design, once again when G66
first considered it): splitting one statement into several (`return
&Engine{...}` into `engine := &Engine{...}; engine.Field = x; return
engine`) changes the set/count even though nothing about the function
actually changed, and a harmless non-call statement inserted above an
already-narrowed anchor must also stay invisible here (see the G63
paragraph below) -- both real false positives on an otherwise benign
edit.

(G63) `anchor_stmt_total` is also used for a second, separate check:
a DECREASE in the total (not `outside_calls_fingerprint`'s call-only
set) means a statement was REMOVED from outside a `sub_stmts` anchor,
regardless of whether that statement was itself call-shaped -- a real
field-testing miss (gin's tenth round): a too-many-handlers check
removed from one function, and a call removed from another, both sat
just before their own anchors and went completely unseen, since
`outside_calls_fingerprint`'s own call-only metric only ever reacts to
a CALL changing (an `if` block is not call-shaped at all, so its own
removal never showed up there). A harmless non-call statement
INSERTED above an already-narrowed anchor still has to stay scoped out
of both checks: using the total for an increase too, or widening the
fingerprint to every statement, would also flag that harmless
insertion (the exact shift `anchor_stmt_total`'s own G60 re-anchoring
already correctly treats as no real change) -- tried and rejected
directly, confirmed by a real regression against that exact case
before landing on this split.

(G60) Whenever `sub_stmts` specifically resolves, `anchor_stmt_total`
also records the whole function's own TOTAL top-level statement count
(`codeindex.Index.TopLevelStatementCount` -- every statement, unlike
`outside_calls_fingerprint`'s call-only one) at fill/ack time -- 0 for `sub_field`
alone (immune to this by construction: it is matched by key, never by
position) or a link set from before this field existed, both reading
as "not tracked." `sub_stmts` addresses a statement by its own
1-indexed position, a long-accepted residual limit: inserting or
removing a whole statement anywhere before the range shifts every
later index, which a bare position comparison cannot tell apart from
the range's own content actually changing. `specpin verify` now
checks for that shift before concluding the range changed at all:
searching every same-length window of the function's CURRENT
statements for one whose fingerprint still exactly matches
`sub_fingerprint`. Exactly one match means the content merely moved,
not changed (stays `ok`, re-anchored to the new position for
`sub_lines`/blame); zero or more than one match means it is genuinely
`changed` -- but the STORED position is only trusted for `sub_lines`/
blame in that case when `anchor_stmt_total` shows nothing in the
function shifted at all (an ordinary in-place edit, the common case);
when the total also changed (or was never tracked), `sub_lines` falls
back to nil, letting blame cover the whole function rather than
confidently naming a position an earlier shift may have invalidated.
A real field-testing find (gin's own tenth round, "N1"): a harmless
debug line inserted above an already-narrowed anchor used to flag a
false drift with no blame at all, and -- far more seriously -- once
`ack` blindly re-anchored to whatever content now sat at the stale
index without re-verifying it, a LATER, genuinely real edit at the
anchor's TRUE (now-shifted) position went completely unwatched
forever, silently anchored to an unrelated statement instead. `ack`
now applies this exact same search before carrying `sub_stmts`
forward, rather than trusting the stored position blindly; when
nothing can be verified at all, it drops to whole-symbol tracking
(`sub_stmts` absent from the new link) instead of pinning a
fingerprint to content that might not be the right statement.

(G67) `ref_fingerprints`' own discovery for a `sub_stmts` anchor
(`codeindex.Index.ReferencedSymbolsInRange`) also follows a sibling
statement OUTSIDE the anchor that shares a local identifier with one
of the anchor's own CALL arguments -- gin's own tenth round, "D1":
`combineHandlers`' own anchor (`make(HandlersChain, finalSize)`) never
itself mentions the package-level const `abortIndex`; only a limit
check just before it (`assert1(finalSize < int(abortIndex), ...)`)
does, correlated through the shared local variable `finalSize`.
Deliberately scoped to a call's own arguments, not its receiver or
the whole statement, and requiring an actual shared identifier, not
mere proximity: two unrelated statements in the same function sharing
no identifier at all (`TestReferencedSymbolsInRangeOnlyLooksAtThoseStatements`'s
own "redirect"/"maxMem" pair) must still never leak a reference across
them -- the whole reason `ref_fingerprints` was scoped to the anchor's
own statements in the first place.

(G68) `ref_fingerprints`' own discovery for a `sub_field` anchor
(`codeindex.Index.ReferencedSymbolsInField`) also follows every OTHER
"x.OtherField = value" override statement sharing the SAME receiver
variable as `sub_field`'s own override, if it is set that way at all
-- gin's own tenth round, "FR-9": `LoggerWithConfig`'s own closure
builds one `param` struct across many override statements; `sub_field`
narrows to one of them ("Path") while `param.StatusCode = ...` and
`param.Latency = ...` are two further pieces of the exact same struct,
set elsewhere in the same function. A SEPARATE, new
`sibling_overrides_fingerprint` (`codeindex.Index.SiblingOverridesOutsideField`,
the same sorted, order-independent SHA-256 construction
`outside_calls_fingerprint` uses, scoped to override assignments on
that one receiver instead of calls outside a range) catches the
CONTENT of those siblings changing too -- added, removed, or edited in
place (gin's own "S14"/"S17", a status-code override dropped outright;
"S18", a latency override's own value edited in place), none of which
touch `sub_field`'s own statement at all. Both are "" specifically
when the field is set only by a struct literal's own key, never an
override: a literal key has no receiver variable to correlate
through at all (the literal itself is anonymous), so the long-standing
sibling-literal-key guarantee
(`TestSubFieldStableWhenUnrelatedFieldChanges`,
`TestCheckSymbolScopesChangedReferenceToItsOwnSubField`) never even
reaches this code path. Two sibling requirements each narrowed via a
SEPARATE override on the SAME receiver (unlike two sibling literal
keys) are a deliberate, accepted exception to that guarantee: editing
either one now flags both, the same way two requirements sharing one
exact `sub_stmts` anchor already both flag together -- they are
genuinely two pieces of the same struct being assembled in the same
narrow region, not two independently separable literal keys.

(G69) A reference `shieldedThroughOwnedBridge` would otherwise shield
because some OTHER requirement owns it WHOLE is never shielded when
THIS ref's own narrowed anchor (`sub_stmts` or `sub_field`) directly
names it too, via the SAME lookup G67/G68 above use -- gin's own "D1"
again: `abortIndex` is owned whole by `LIM-2`, and would have been
wrongly shielded from `FR-4` (which reaches it only through
`combineHandlers`' own anchor, G67's own correlation) even though it
is exactly what `FR-4`'s own narrowed anchor was linked to watch, not
an incidental bridge traversal of the whole function (what shielding
exists to prevent). Every existing shielded case links its OWN
checked ref WHOLE, never narrowed, so this refinement never engages
for any of them.

(G70) `outside_calls_fingerprint` is captured and compared ONLY for a
PURE `sub_stmts` anchor, never once `sub_field` ALSO governs -- a
correction to G66's own original scope, which used `sub_stmts`'s own
position when present (0, 0, meaning "exclude nothing," when absent
entirely). Both choices caused a real gin regression once a harness
run finally tested every scenario, not just the ones a prior round's
own fix directly targeted: `sub_field` is matched by KEY, immune to
position by construction, but `outside_calls_fingerprint`'s own
function takes a NUMERIC statement range -- a harmless statement
inserted before `sub_stmts`'s own position (gin's own "S12") shifts
what that position even refers to, and nothing re-resolves it the way
G60 does for `sub_stmts`'s own fingerprint comparison (that
resolution only runs when `sub_stmts` itself governs the comparison,
which `sub_field` governing skips entirely). A `sub_field`-only ref
(no `sub_stmts` at all) hit a worse version of the same confusion:
"exclude nothing" meant the WHOLE function counted as "outside," so
removing one harmless debug call anywhere in a constructor flagged
EVERY field-narrowed requirement linked to it at once (gin's own
"Y2", five requirements at once). `sibling_overrides_fingerprint`
(G68) is the correct, position-independent mechanism for a `sub_field`
anchor's own "outside" concern; nothing is lost by excluding it here.

`sub_field` is optional too, also only meaningful on a `func` or
`method` symbol, and narrows the link to one named field of a struct
literal anywhere in the symbol's own body -- matched by its exact key,
not by position, so several fields set in the very same statement
(the real gap `sub_stmts` leaves: one statement building one struct
literal can set a dozen fields at once, each mattering to a different
requirement) can still be told apart. Only an explicit struct- or
named-type composite literal counts (`Engine{...}`, never a map,
slice or array, and never a nested literal with its type elided --
both known limits). An agent's `sub_field` that does not resolve (not
found anywhere in the body, or found in more than one literal --
ambiguous) is dropped the same way a bad `sub_stmts` is, falling back
to whatever broader range still applies. When both `sub_stmts` and
`sub_field` are given on the same ref and both resolve, `sub_field`'s
own resolution governs `sub_lines`/`sub_fingerprint` below -- the
narrower anchor wins; `sub_stmts` is still stored, just no longer
consulted for comparison. `sub_field`'s own fingerprint is the field's
*effective* value: the last plain assignment to that same field name
anywhere else in the function (`engine.Field = ...`), in source order,
if any, else the struct literal's own value -- only the last one
counts, not every assignment combined, so an earlier override's own
value changing, when a later, unconditional one always overwrites it
anyway, is not itself flagged (a seventh field-testing round's own
fix: combining every assignment meant a field moving between a
different number of overrides, at the same effective value, could
spuriously flip the result). The field does not even need its own key
in any struct literal at all: when it is set only by a plain
assignment (moved entirely out of its literal), that assignment's own
value becomes the sole effective value instead of erroring -- a real
field-testing case found a field moved this way, same value, still
flagged as changed.

(G52) The field does not even need a key ANYWHERE at all, nor a plain
assignment, as long as it is a genuine field of the literal's own
struct type (its own declaration -- an inline anonymous struct's
fields, or a same-package named type's, re-parsed; a cross-package
type is left unresolved, never guessed at). The agent's own `how`
can name an absent field this way -- "no middleware attached by
default" implying gin's own `Handlers`, never given a key in `New`'s
own literal at all -- and its fingerprint is a stable sentinel rather
than an error, so drift can still tell an absent field staying absent
from one later given any real value (gin's own real drift: this
requirement should flag the moment default middleware actually gets
added). This resolution is never auto-narrowed into, only ever given
directly by the agent: `FieldNamesInRange`'s own auto-narrow candidate
list (just below) only ever offers fields a range actually sets, since
an absent field is, by definition, never literally present to be a
candidate there.

`sub_field` does not have to come from the agent at all: when a
`sub_stmts` range sets more than one struct field, `link.Fill` scores
each field's own name against the requirement's text and quote
(`bestMatchingName`) and narrows to whichever field scores highest,
as long as that score clears a minimum and strictly beats every other
field's own score -- never a guess among near-ties. A real field-
testing find: several requirements all anchored to the very same
struct-literal statement flagged on any field's own change, since
`sub_stmts` alone cannot tell which field a requirement actually
names.

When no field's own name matches at all, `bestMatchingFieldByValue`
tries a second, independent signal: a requirement can quote a field's
own current VALUE (gin's own `"while(1);"`) without ever naming the
field itself. Only a field whose own value (`codeindex.Index.FieldValue`,
Go string quotes stripped) is at least 3 characters long and appears,
case-insensitive, in the requirement's text qualifies -- the same
never-a-guess rule: zero or more than one qualifying field both leave
the ref at `sub_stmts`, unnarrowed.

The score itself is the share of a name's own camelCase words
(`splitCamelWords`, skipping common connector words like "by" or "of")
that appear somewhere in the requirement's text, case-insensitive --
not "every word must match": a requirement naming "method" and "not
allowed" but never "handle" still specifically means
`HandleMethodNotAllowed` (3 of 4 words), a real field-testing find;
the minimum share is two thirds, so one word out of five is never
enough on its own. (G48) At least one matched word must also be
rarer than `codeindex.Index.IDF`'s own mathematical floor (meaning it
appears in at least half of the whole repository's own symbols) --
otherwise a one-word name whose only word happens to be generic
("http," from an `http.StatusNotFound`-style argument) could satisfy
the two-thirds share entirely on its own, with no real specificity at
all. A real field-testing regression: three unrelated requirements
all narrowed to the exact same wrong statement in a real repository's
request handler this way, each silently losing the real behavior (a
status-code branch, a path-unescaping call) it actually concerned.
An acronym run splits before its own last letter
when a new, differently-cased word follows (`secureJSONPrefix` ->
"secure" | "JSON" | "Prefix", not "secure" | "JSONPrefix" -- a word no
ordinary requirement text would ever contain), another real field-
testing find.

`sub_stmts` does not have to come from the agent either, one level up:
when NEITHER `sub_stmts` nor `sub_field` is given at all and the
linked function's own body makes more than one call,
`bestMatchingStatement` narrows the whole-symbol link down to one
statement -- by that statement's own call name (gin's own `Default`,
calling both `New()` and `engine.Use(...)`), or by one of that call's
own ARGUMENT names when the requirement names those instead
(`engine.Use(Logger(), Recovery())`, a "default middleware"
requirement naming `Logger`, not `Use` -- a real field-testing find).
A name used by more than one *statement* in the same function is
excluded as ambiguous before scoring even starts
(`StatementCallNames`'s own job); a real field-testing find: a
whole-function link on a constructor like `New` or `Default` flagged
on any edit to it at all, not just the one statement the requirement
actually concerns.

(G49) Scoring is by the statement's own POSITION, not by the matched
NAME: `engine.Use(Logger(), Recovery())` collects two argument names,
Logger and Recovery, both naming that SAME one statement. A
requirement mentioning both is not an ambiguous answer -- scoring by
name alone used to see two equally-scored, genuinely different
candidates and reject the narrow outright, a real field-testing miss
(gin's own "default middleware" requirement names both the Logger and
Recovery middleware, so `Default` stayed a whole-symbol link,
flagging on any edit at all). `bestMatchingStatement` takes the best
score among however many of a position's own names qualify, and only
rejects when two DIFFERENT positions genuinely tie.

(G50) When the function makes no call worth narrowing by at all --
`StatementCallNames` finds at most one name, so `bestMatchingStatement`
never even attempts a match -- a second, independent path tries
`codeindex.Index.LiteralFieldStatement`: the ONE top-level statement
that sets any struct-literal field, erroring (never narrowed) if zero
or more than one statement qualifies. Gin's own `New` is the real
shape: its only call is an irrelevant debug print, but its one
assignment statement sets a dozen `Engine` fields in a single
composite literal. Finding that one statement is not itself enough to
narrow, though -- unlike the call-name path, which is already grounded
in a text match, a bare literal-statement position says nothing about
which requirement it concerns. `sub_stmts` and `sub_field` are
committed together, only once the requirement's own text also
resolves to one specific field within it (the exact same
`bestMatchingName`/`bestMatchingFieldByValue` rule `sub_field`'s own
auto-narrow already uses) -- a field-name match this way, or nothing
narrows at all. A real field-testing miss: gin's own `New` had no
narrow-worthy call, so a requirement naming one of its own fields
(`UnescapePathValues`) never even got a chance to auto-narrow, the
whole-symbol link flagging on any edit to `New` at all.

A linked function's own fingerprint mismatch can also mean something
other than "changed": when its current body is exactly one statement
that calls another function, and that other function's *current*
fingerprint equals what the linked function's own fingerprint *used to
be*, the symbol reads as `moved` to that other function instead --
`codeindex.Index.WrapperTarget`. A real field-testing case: a function
renamed into a thin wrapper, with its real logic moved verbatim into a
brand new function the wrapper now calls, is a rename, not a content
change -- `--explain` already judges this `still_matches`; detection's
own state needed to agree. Matched by bare call name only (same-
package, no cross-package or `go/types` resolution), and only when the
wrapper's body is exactly that one statement -- any more, and its own
text carries more than just delegation, so it is reported `changed`
as usual.

`sub_lines` is whichever of `sub_stmts` or `sub_field` actually
governs, resolved to real file lines (`[42, 42]` above) -- computed
once, same as `lines` is, whenever the ref is filled or acked, purely
so a person or a tool can show real file:line without rebuilding a
code index itself. `sub_fingerprint` is that same governing anchor's
own fingerprint, computed the same comment/formatting-tolerant way as
`fingerprint` -- over just the statements `sub_stmts` selects, or just
the one field's value `sub_field` selects, never the key, since a
renamed key is simply a different field, not a changed value (reported
as changed by `sub_field` failing to resolve again, not by comparing a
hash). Drift only flags a sub-ranged or sub-fielded symbol when this
one fingerprint changes, not when anything else in the function does.

`ref_fingerprints` is a map from a referenced symbol's own ID to its
fingerprint, present whenever a linked `func` or `method` symbol --
or, when `sub_stmts` or `sub_field` narrows the link, just that
narrowed statement range or field's own value, never the rest of the
symbol's body (a real gap found by a third field-testing round: an
unrelated field's own reference used to get attached to every field
of the same symbol regardless of which one actually named it) --
directly names a package-level `const`, `var` or `func` of its own
package or, by an exact `pkg.Name` import-path match (never a guess:
a stdlib or third-party import is never indexed at all, so it can
never match by accident), another package's own exported one in the
*same repository* -- or calls (or passes around as a value) a method
of either package's types (`codeindex.Index.ReferencedSymbols`/
`ReferencedSymbolsInRange`/`ReferencedSymbolsInField`), plus every one
of those own func/method references' own one further level
(`extendOneLevelDeeper`, fingerprint tracking only -- a sixth field-
testing round's real case, a changed value two calls below a linked
symbol, was invisible when only one level was followed; capped at
exactly depth 2 from the linked symbol, not a full transitive
closure), plus, for a plain `func` (not a method), every named
function a same-package caller passes it as a value
(`FuncArgReferences` -- the reverse direction: the linked function's
own body never names a function some caller merely hands it, so this
follows the connection backwards from the callee to whoever supplies
it). That depth-2 expansion never follows through a level-1 bridge
symbol some OTHER requirement in the same doc already links directly
(`codeindex.Index.ReferencedSymbolsFiltered` and its `InRange`/
`InField` counterparts; `link.Fill` and `drift.Ack` build the
exclusion set from every symbol any item in the batch/doc directly
implements) -- an eighth field-testing round's real case: a hub
function (gin's own `handleHTTPRequest`) calling two helpers that
both call a third, itself directly linked by a different requirement,
duplicated that requirement's own change onto every OTHER requirement
linked to the hub, on every edit to the third function. The bridge
itself still counts as an ordinary level-1 reference; only expansion
through it to depth 2 stops. The cross-package case never resolves a method call through an
interface, only a direct `pkg.Name` var/const/func reference -- a
fourth field-testing round's real case, an interface-typed var in a
different package swapped for a different implementation, needed only
the var's own value to be tracked, not its dynamic method dispatch. A
method is matched by name only, never by resolving the receiver's
actual type (both need `go/types`, deliberately avoided); when two
different types in the same package both have a same-named method,
every one of them is recorded, never a guess at which was meant.
Computed whenever the ref is filled or acked, same as
`sub_fingerprint`. Lets drift notice a
change to a value a linked function reads, not just to the function's
own text (a real gap found against a real repo at scale: a requirement
linked to a function did not notice a change to a package-level
constant it read, or to a method it called). There is no scope or
shadowing tracking -- a local variable or parameter that happens to
share a package-level name is still recorded as a reference, an
occasional false positive, never a false negative, the same tradeoff
`sub_stmts` makes for an agent's own range choice. nil
for a `const`/`var`/`type` ref, or a `func`/`method` that happens to
reference nothing. A selected member's name (the right-hand side of
`x.Name`) and a struct literal's field key are never treated as a
reference, even sharing a name with a real package-level symbol --
without that exclusion, a real repo's `log.New` (the standard
library call) matched its own unrelated `New` purely by name.

(G59) For a referenced `var`, the value stored here
(`codeindex.Index.ReferenceFingerprint`) also folds in that var's own
CURRENT `init()`-override fingerprint
(`FingerprintInitOverrides`, `init_fingerprint`'s own source) when it
has one, the same tracking `init_fingerprint` already gives a var that
IS the linked ref itself. Before this, a var reached only as a
reference (read by some OTHER linked function, never itself directly
linked) never had its own override tracked at all -- a real field-
testing find (gin's own "agent-view" tenth round): a requirement
linked to `NotFoundHandler`, the function that reads `NotFoundBody`,
rather than to `NotFoundBody` directly, saw no drift at all when a
later `init()` quietly rewrote it, since `NotFoundBody`'s own DECLARED
fingerprint never changed and nothing else was watching its override.
`changed_refs` below, blame, and `--explain`'s own `OldCode`/`NewCode`
all use this same combined value, so a drift caused purely by a
referenced var's override is caught, attributed to the override's own
location (not the var's stale, untouched declaration), and actually
visible to the agent (the override statement folded into both sides,
labeled the same way `init_fingerprint`'s own override text already
is) rather than showing identical text on both sides of a real change.

`ref_files` carries the same keys as `ref_fingerprints`, each mapped
to that referenced symbol's own file at the time this ref was filled
or acked. A referenced symbol whose ID no longer resolves is not
always treated as changed: when its own file (`ref_files`) currently
fails to parse, nothing reliable can be said about it either way
until that syntax error is fixed, so it is skipped rather than
flagged -- a real field-testing find, a syntax error in one file
marking every OTHER requirement that merely referenced something in
that same file "changed" too, pure noise on top of the parse error
already reported for the broken file's own symbols. It is also
skipped when exactly one CURRENT symbol shares its own OLD
fingerprint (the same reasoning a linked symbol's own disappeared ID
already gets) -- it did not vanish, it moved or was renamed with an
identical body, so its own effective behavior is unchanged. Either
way, a reference that genuinely was removed, with nothing sharing its
old fingerprint and no file-level excuse, is still reported changed.

`init_fingerprint` is present only for a linked `var` (never a `const`,
`type`, `func` or `method`), and only when some `init()` function
anywhere in the var's own package assigns to it -- "" otherwise, the
ordinary case. A `var`'s own declared initializer is not necessarily
its *effective* starting value: Go runs every `init()` in a package
before anything else, unconditionally, so a same-package `init()` can
quietly overwrite it. A fourth field-testing round's real case: a 404
handler's response body, declared once in one file, silently rewritten
by an `init()` added later in a different file -- the var's own
declaration never changed, so nothing comparing only that noticed.
Only `init()` is tracked, deliberately, not every function that might
ever write to the var (an ordinary setter called during normal
operation is not drift; `init()` is a narrow, always-executed special
case, not a general write-tracking mechanism). Computed and compared
the same way `ref_fingerprints` is.

`file`, `lines` and `fingerprint` always come from SpecPin's own code
index, never from the agent's reply -- an agent's values for these, if
it supplies any, are ignored.

`doc.json` gains a `linksets` array:

```json
"linksets": [
  {"k": 1, "doc_version": 2, "status": "approved", "commit": "1a2b…", "created_at": "…", "approved_at": "…", "approved_by": "Aashish", "by": "claude"}
]
```

At most one unapproved link set per doc, the same rule as doc versions.

In a connected repo only a proposal is kept here, with one more field:
`asked`, the rules it is about. The approved links are in the committed files
below.

## Committed link files

`.specpin/links/<module>.yaml` in a connected repo (`internal/linkfile`,
[docs/decisions/0006](decisions/0006-committed-links.md)). `<module>` is the
module's name in lower case with everything but letters and digits as `-`;
project-wide rules are in `project.yaml`, and a module called Project in
`module-project.yaml`. A name that isn't plain ASCII, is
very long, or that Windows keeps for itself gets a bit of its hash added.

```yaml
# specpin links for Wallet. Written by specpin; commit this file.
# One link per line, so git can merge most changes on its own.
version: 1
module: "Wallet"
links:
  - {rule: "WAL-3", symbol: "example.com/app/wallet.ApproveRefund", rule_version: 2, rule_text_hash: "sha256:9f2c…", state: current, status: "implemented", how: "…", role: "implements", commit: "1a2b…", file: "wallet/refund.go", lines: [14,30], fingerprint: "9c1e…"}
  - {rule: "WAL-20", symbol: "", rule_version: 1, rule_text_hash: "sha256:41ab…", state: current, status: "not_implemented", how: "Nothing asks for a reason yet."}
```

Lines are sorted by rule (WAL-3 before WAL-20), then symbol, and strings are
written as JSON. The fields after `state` are those of a link set's item and
symbol above, and an empty one is left out. `symbol` is `""` when nothing
carries the rule. `commit` is where the code was when the link was approved.

`state` is `current`, `needs_recheck` (the rule's wording changed since) or
`orphaned` (the rule was retired, or this repo doesn't get it any more). A
person clears `needs_recheck` with `specpin recheck`, or by linking again;
pull never does.

A higher `version` is refused, and so is a field this version doesn't know:
writing the file again would lose it.

## specpin.yaml

At the repo root, committed. Written by `specpin connect` only
(`internal/projectfile`):

```yaml
# specpin.yaml: ties this repo to its specpin project. Commit this file.
# Written by `specpin connect`. Holds no rules and no secrets.
version: 1
project: 7d2c9e4a-1b3f-4c55-9a0e-2f6b8d1c3e70
project_name: Wallet
repo: 0a91f3c2-6e4d-4b7a-8c15-d93e2b7f4a16
github_repo_id: 812345678
```

`project_name` is only for messages. `github_repo_id` is left out for a repo
that isn't on GitHub. An unknown key is a warning, so an older binary can
read a newer file; a higher `version` is refused. While this file exists the
repo is *connected*: the pulled rules are the only doc in use.

## Pulled rules

`.specpin/remote/rules.json`, replaced whole by every `specpin pull` that
brings a change (`internal/remote.Copy`). Its parts are the server's own
types, in `wire/`:

| Field | Meaning |
|---|---|
| `wire_version` | The version of the JSON shared with the server |
| `project`, `repo` | Whose rules these are, with the repo's default branch |
| `version` | The project's rules version. The next pull sends it |
| `filter` | Which rules the server picked for this repo: modules, role, contract rules |
| `pulled_at`, `checked_at`, `pulled_by` | When the rules came, when the server was last asked, and whose login was used |
| `rules` | Every rule: `key`, `version`, `kind`, `text`, `module`, `roles`, `contract`, `text_hash`, `source`, `approved_at` |
| `ignore` | Paths where a changed function without a rule is fine, as in a `.gitignore` |
| `previous` | Older wordings that a link still needs for its recheck |

`.specpin/remote/approvals.json` is written with it: the findings an owner
approved on the dashboard, for the rules' current versions.

The same rules are kept as the doc `project-rules`, one approved version per
change, made from this file (`docs/decisions/0005`). Its versions carry
`rules_version`, and its requirements `module`, `rule_version` and
`text_hash`.

## Decision log

`.specpin/decisions.jsonl`, one JSON object per line, append-only, never
edited:

```json
{"at":"…","by":"Aashish","kind":"ack","doc":"passwordless-login","req":"O-2","commit":"…","symbols":[{"id":"…","from":"9c1e…","to":"77b0…"}],"note":"test-only change"}
```

`kind` is one of `approve_doc`, `approve_links`, `ack`, `relink`,
`fix_requested`, `recheck`.

## Verify report

The result of `internal/drift.Verify` (which runs `Check`, then fills
in each changed/moved/missing symbol's `commits` with `gitx.Blame`),
extended by `specpin verify` (D3) with `generated_at`, `commit` and
`dirty`, and cached at `.specpin/cache/last-verify.json`:

```json
{
  "format": 1,
  "generated_at": "2026-12-13T10:00:00Z",
  "commit": "8f3c2e1…",
  "dirty": false,
  "summary": {"ok": 40, "partial": 1, "not_implemented": 1, "changed": 2, "moved": 1, "missing": 0, "stale": 1, "unlinked": 3, "not_applicable": 2},
  "docs": [
    {
      "doc": "passwordless-login",
      "title": "Passwordless login",
      "baseline": 2,
      "linkset": 1,
      "requirements": [
        {
          "id": "O-2",
          "text": "Codes stop working 5 minutes after they are sent.",
          "state": "changed",
          "how": "Clears the code 5 minutes after it is sent.",
          "symbols": [
            {
              "id": "example.com/app/otp.codeTTL",
              "state": "changed",
              "file": "otp/expiry.go",
              "lines": [14, 14],
              "commits": [{"sha": "8f3c2e1…", "author": "Dev M.", "date": "2026-12-13T09:00:00+00:00", "subject": "fix flaky expiry test"}]
            }
          ],
          "explanation": {"verdict": "drifted", "agreed": "Codes stop working after 5 minutes.", "built": "Codes now last 10 minutes.", "why": "codeTTL was changed from 5 to 10 minutes.", "by": "claude", "cached": false}
        },
        {
          "id": "O-3",
          "text": "A login token is valid for 30 days after it is issued.",
          "state": "changed",
          "how": "Sets the token lifetime in main().",
          "symbols": [
            {
              "id": "example.com/app.main",
              "state": "changed",
              "file": "main.go",
              "lines": [40, 60],
              "sub_lines": [42, 42],
              "commits": [{"sha": "2f9a7b3…", "author": "Dev M.", "date": "2026-12-14T11:00:00+00:00", "subject": "widen the token lifetime"}]
            }
          ]
        }
      ]
    }
  ]
}
```

A symbol's `file`/`lines` reflect where it is now; for a `missing`
symbol, where it was last known to be. `commits` is only filled for a
`changed`, `moved` or `missing` symbol (never `ok`), most recent
first; a trailing entry with `"sha": ""` and
`"subject": "uncommitted changes"` means the working tree itself
differs from HEAD in that symbol's lines. It is empty when the doc has
no approved link set tied to a commit (approved with `--dirty` on a
repo with no history).

A `missing` symbol's `parse_error`, when present, means its own file
failed to parse (a syntax error, a leftover merge-conflict marker) --
the symbol was never deleted, the file just could not be indexed.
`state` is still `missing` (nothing can be found in a file that
doesn't parse), but the real cause is different and worth knowing
before assuming the code was removed.

A `changed` symbol's `changed_refs`, when present, names which of its
`ref_fingerprints` entries have themselves changed or disappeared --
set only when that is the actual reason this symbol is `changed` while
its own fingerprint (or `sub_fingerprint`) is unchanged, so a person
is told the real cause (e.g. "abortIndex changed") instead of seeing a
function that looks untouched reported as plain "changed" with nothing
visibly different. `commits` for such a symbol point at the changed
reference's own current location, not the unchanged linked symbol's --
blaming the linked symbol's own lines here would show stale, unrelated
history.

(G55, G63, G66, G68, G70) A symbol's `outside_anchor_changed` (renamed
from `new_code_outside_anchor`, which stopped being accurate the
moment this also started covering a removal) is `true` when its own
`sub_stmts`/`sub_field` anchor is itself unchanged, but something
changed OUTSIDE it -- either direction:
  - (a PURE `sub_stmts` anchor only, `sub_field` unset -- G70) ANY
    change to the SET of top-level CALL statements
    (`codeindex.Index.CallStatementsOutsideRange`) against its stored
    `outside_calls_fingerprint` -- added, removed, or edited in place
    -- see `outside_calls_fingerprint`'s own doc comment above for the
    real gin cases this closes (an admin route wired into `Default`
    after its already-narrowed `Use(...)` line; a limit check's own
    comparison operator edited in place; a call swapped for a
    harmless non-call statement).
  - (G68, `sub_field` only, via an override) ANY change to the SET of
    sibling override statements on the same receiver variable against
    its stored `sibling_overrides_fingerprint` -- added, removed, or
    edited in place (a status-code override dropped outright; a
    latency override's own value edited in place). Never set for a
    field resolved only through a struct literal's own key (no
    receiver to correlate through).
  - (G63, `sub_stmts` only) a DECREASE in the TOTAL top-level
    statement count (`codeindex.Index.TopLevelStatementCount`) below
    its stored `anchor_stmt_total` -- a statement removed from
    outside the anchor, regardless of whether it was itself
    call-shaped (see `anchor_stmt_total`'s own doc comment above).
Set only when it is the actual reason `state` reports `changed`, the
same rule `changed_refs` already follows. Never set when the relevant
stored field was never tracked (0/"" -- no anchor at all, a link set
from before it existed, or `sub_field` resolved only through a
literal key).

A symbol's `override_lines`, when present, names every extra
location -- beyond its own `lines`/`sub_lines` -- that its own
fingerprint folds in: a later plain reassignment to a field it sets
(the same one `sub_field`/`sub_stmts`'s own combined fingerprint
hashes), or a same-package `init()` function's own assignment to a
linked `var` (`init_fingerprint`'s own source). Always present when
such an override exists, regardless of `state` -- not only when it is
the actual reason this symbol reports `changed`. `commits`, for a
symbol with no `changed_refs`, blames every one of `override_lines`'
own locations too, merged with its own anchored lines -- the same
reasoning `changed_refs`' own blame already uses: an override
location is where the real edit may actually be, even though the
anchored lines never show it. `--explain`'s own prompt folds the same
override text into its `OldCode`/`NewCode`, and also includes the
current code of any symbol the linked one references now but did not
at link/ack time (a new callee added since, a const first used here)
-- `ref_fingerprints` only ever compares against what it already
recorded, so a brand new reference never appears in `changed_refs`
even though the function's own edit already makes it `changed`. When
any symbol shown this way (the linked symbol itself, a `changed_refs`
entry, or a newly-referenced one) is a `var` whose current value is a
composite literal with an explicit named type
(`codeindex.Index.ValueTypeMethods`), that type's own methods are
folded in too -- a sixth field-testing round's real case: showing only
an interface-typed var's new one-line construction
(`JSON = laxJSONBinding{}`) named a type without showing any of what
it actually does, leaving `--explain` unable to judge whether the new
implementation behaves differently.

(G47) A reference known at link/ack time but not itself in a
`changed_refs` entry -- the unchanged middle function in a two-step
call chain, say -- is still included once in `NewCode`, labeled
`(unchanged, shown for context -- part of the call chain)`, rather
than silently dropped from both sides: before this, the agent saw the
linked symbol's own code and whatever actually changed two calls
below it, but never the connective call in between.

(G56) This "context" inclusion is bounded three ways, found necessary
by a real field-testing round that watched the prompt grow without
limit on a symbol with many references: (1) only a reference that
itself directly leads to something that actually changed qualifies --
`onPathToChange` checks the candidate's own direct references for a
`changed_refs` entry, so an unrelated, unchanged reference that leads
nowhere (a logging helper called alongside the real call chain) is
dropped, not shown as if it were connective tissue; (2) a reference
living in a `_test.go` file is never shown at all, as context or as a
newly-referenced symbol -- never real production behavior, so never
real signal for judging drift; (3) at most `maxContextBlocks` (3) such
context blocks are added across one explanation's whole prompt --
when more would qualify, the excess is noted
(`// (N further unchanged reference(s) omitted for brevity)`), not
silently dropped. An override
statement (`FieldOverrideSource`/`RangeOverrideSource`/
`InitOverrideSource`'s own source -- a bare `x.field = value` line,
not a whole function body) is labeled with its own symbol ID too
(`(overridden elsewhere in the same function)`), since unlike a
function body it has no `func ...` line of its own to say which
symbol it belongs to. Every block in `OldCode`/`NewCode`, and every
entry in `identifiers`, is deduplicated by exact text before joining
-- two linked symbols whose current values construct the same
concrete type each independently discover and fold in that type's own
methods (`ValueTypeMethods`, above), which otherwise showed the same
method's source to the agent twice with nothing connecting the
copies.

(G51) A reference shown because it is itself what actually changed
(`changed_refs`'s own source, or a reference made reachable since
link/ack time) is labeled with its own symbol ID too --
`(this is the reference that actually changed)` or
`(a newly referenced symbol since this was last linked)`. Without
this, the linked symbol's own narrowed text can already mention that
same name as a plain call site (gin's own `redirectTrailingSlash`,
narrowed to its one `redirectRequest(c)` statement) -- the bare name
then appeared a second time, as the changed callee's own full
definition, with nothing distinguishing a genuine duplicate from two
deliberately different, both-needed views of the same reference.

`explanation` is only present for a `changed` or `moved` requirement,
and only when `specpin verify --explain` was used -- a plain `verify`
never adds it. For a `moved` requirement, no agent is ever actually
asked (G51): `checkSymbol` only ever reports `moved` when the current
body's own fingerprint already equals the ref's own baseline one
exactly (a pure rename, or a rename behind a thin wrapper), so old and
new are, by construction, byte-for-byte identical -- `verdict` is
synthesized as `still_matches` directly, with no cache entry written
and no agent call made at all. A real field-testing find: asking an
agent to compare two identical bodies cost one real call every time,
with only one possible answer. `verdict` is `still_matches`,
`drifted`, or `unsure` (the agent's answer couldn't be validated even
after a retry: `why` is then the fixed string "The agent's answer
could not be checked.").
`explanation` never changes `state`; `still_matches` is advice, not a
clear. `cached` means this answer was reused from
`.specpin/cache/explain/<key>.json` rather than asked again -- the key
is `sha256(req text + quote + old fingerprint(s) + new fingerprint(s)
+ prompt version)`, so a cached answer is invalidated the moment either
side's code changes again.

`how` is the approved link item's own explanation of how the code
carries this requirement (`store.LinkItem.how`), present whenever the
requirement is linked at all (any state but `unlinked`). It needs no
agent call -- it is exactly what the linking agent wrote. For a
`partial` or `not_implemented` requirement with nothing changed since
linking, this is the only place the actual gap ("checks 8 characters,
not 10") is written down; unlike `explanation`, which only exists for
`changed`/`moved` and describes drift since linking, `how` describes
the link as made and can go stale the moment the code changes again.

`relink_hint` is `true` only for a `not_implemented` requirement, when
either (a) a sibling requirement's own linked symbol, in a file that
changed since the doc's link set was approved, shares a real,
SPECIFIC word (idf-weighted, `codeindex.SymbolRelevanceSpecific`) with
this requirement's own text, or (b) a new, uncovered symbol
(`omitted`, same doc) does.
A `not_implemented` requirement has no symbols of its own to notice
drift with (that is the whole reason it needs a human to relink it in
the first place), so nothing flags it on its own the moment the gap
actually gets closed; this is the closest available signal that
nearby or brand-new code moved on and a relink
(`specpin relink <doc> <ID>`) might turn up something new -- not
`specpin link <doc> --only changed`, which relinks only requirements
whose own *text* changed; a not_implemented requirement's text is
unchanged by definition, so that command would link nothing for it.
It is not a guarantee the gap is closed, only a hint worth checking.

(G46) Before this, (a) fired on ANY sibling file changing at all,
regardless of whether the change had anything to do with the
not_implemented requirement -- a real field test found this fired on
13 of 18 scenarios, common enough that a person learns to ignore it --
and (b) did not exist at all, so a gap closed entirely by brand-new
code nothing had ever linked to (an `init()` rewriting a 404 body)
got no hint whatsoever.

(G57) `SymbolRelevanceSpecific` tightened "shares a word" (the bare
`SymbolRelevance > 0` both (a) and (b) used before) to "shares a
SPECIFIC word" -- the same idf-floor specificity bar `link`'s own
name-matching (`nameMatchMinWordIDF`, G48) already applies: a shared
word sitting AT idf's own mathematical floor (meaning it appears in
at least half of every symbol in the repository) carries almost no
information that this particular symbol is actually relevant. A real
field-testing miss (gin round 7): the hint fired on any single shared
word at all, however generic.

A doc's `blame_unavailable`, when present, means its approved link
set's commit is not reachable in this repository's history at all --
the signature of a shallow checkout (a CI job's default clone depth,
most often) that never fetched back far enough, not an ordinary git
failure. Every requirement and symbol above it are still fully
correct (fingerprints never needed history); only `commits` and
`relink_hint`, both computed from history, are skipped for the whole
doc rather than failing `specpin verify` outright or silently showing
nothing. Set once per doc, not repeated per symbol.

A doc's `omitted`, when present, lists exported symbols new since the
doc's own approved link set commit that no approved link set, in any
doc, covers at all -- a different kind of finding than a requirement
drifting from what it once linked: code that showed up with nothing in
the whole spec acknowledging it. Each entry's `possible_non_goal`, when
present, names a non-goal requirement in the same doc (`kind:
"nongoal"`) whose own text overlaps this symbol's name, signature and
doc comment more than any other non-goal does (idf-weighted word
overlap, `codeindex.SymbolRelevance`) -- ties, or no real overlap at
all, leave it empty rather than guessing which non-goal was meant. A
real field-testing miss: a new rate limiter a repo's own non-goal
explicitly ruled out showed up as plain `omitted`, with nothing tying
it back to the non-goal it actually violates.

Requirement `state`: `ok`, `partial` (link status `partial`: the
agent found the code only partly carries this, whether or not the
linked code has changed since), `not_implemented` (link status
`not_implemented`: the agent found nothing implementing it -- or, for
a non-goal, found the code that violates it instead -- which is
not the same as `unlinked` below), `changed`, `moved`, `missing`,
`stale` (the requirement changed in the doc since linking), `unlinked`
(no link item for it at all -- never linked, not merely linked and
found lacking), `not_applicable` (a non-goal, by link status). When
several symbols disagree, the requirement takes the worst state in
this order: `missing` > `changed` > `not_implemented` > `partial` >
`stale` > `moved` > `unlinked` > `ok` > `not_applicable`.
A requirement added to the doc since the approved link set was made
has no entry in that link set at all, so it reports `unlinked`
directly -- it is not also marked `stale`, unlike a requirement whose
text changed.

`partial` and `not_implemented` count toward `NeedsAttention` (a
non-zero `specpin verify` exit code, and a blocking pre-push hook)
exactly like `changed`/`missing`/`stale` do: both are a linking
agent's own on-record admission of a gap, not a clean match. An
earlier version checked a `partial` link exactly like `implemented`
(so an unchanged partial symbol silently read as `ok`) and folded
`not_implemented` into `unlinked` -- both let a known, approved gap
pass `verify` clean indefinitely, as long as nobody touched that code
again. Found by running this against a real repo, not by a unit test.

(G58) `moved` does NOT count toward `NeedsAttention`, unlike every
other non-`ok` state: `checkSymbol` only ever reports `moved` when
the current body's own fingerprint already equals the ref's own
baseline one exactly (a pure rename, or a rename behind a thin
wrapper), so by construction it is never a behavior change -- a
non-zero exit code (and a blocking pre-push hook) over it is noise a
person can do nothing about beyond acking the rename. Still fully
reported (`summary.moved`, each requirement's own `state`) for
traceability; only whether it trips `NeedsAttention` changes. It
still counts toward `Summary.DriftOnly` below -- a rename genuinely
did happen since linking, which is the narrower question `DriftOnly`
answers; `NeedsAttention` answers "is this worth a non-zero exit
code," which a behavior-identical rename is not.

`specpin verify --fail-on changed` (G45) exits non-zero only for
`Summary.DriftOnly`'s own narrower bar: `changed`/`moved`/`missing`/
`stale`/omitted (unlike `NeedsAttention`, `DriftOnly` still counts
`moved` -- see G58 above), never a bare `partial` or `not_implemented`
with
nothing new since linking. A real field-testing find: a baseline that
already carries a partial or not_implemented requirement (common --
most repos have a few) otherwise makes the default `NeedsAttention`
exit code identical whether or not anything new actually happened,
which a CI gate specifically needs to tell apart. The default remains
`--fail-on attention` (`NeedsAttention`, unchanged from before this
flag existed) -- both known-gap statuses are still a real, on-record
finding worth surfacing by default; `--fail-on changed` is an explicit
opt-in for a narrower question ("did anything change since I last
looked").

(G65) A `changed` requirement whose `explanation.verdict` is
`still_matches` for the CURRENT fingerprint pair does NOT count
toward `NeedsAttention` or `DriftOnly` either, the same exclusion
`moved` already gets (G58) and for the same reason: `state` itself
stays `changed` (only `ack` clears a change, D4/D5's own rule,
untouched here -- `explanation` is advice, never an automatic clear),
but counting a verdict that already, correctly, says nothing real
changed toward a non-zero exit code is the same kind of noise a
person can do nothing about beyond acking it. Only an ALREADY-CACHED
verdict counts -- `--explain` has to have actually run and judged
this exact fingerprint pair before; nothing here ever triggers a new
agent call just to decide an exit code, and a stale verdict can never
apply, since the cache key itself is the old+new fingerprint pair.
A real field-testing find: once a whole-function link (G53) makes
several requirements share one hub function, a single harmless edit
to it flags EVERY one of them `changed`, even when `--explain`
already judges each one `still_matches` -- before this, the exit
code ignored that judgment entirely, so the one mechanism meant to
tell a harmless edit from a real one had no effect on the one thing a
CI gate actually checks. `--fail-on changed`'s own `DriftOnly` bar
gets the identical exclusion, for the same reason.

In a connected repo the report also has:

- `rules`: the pulled rules it was checked against (`project`, `repo`,
  `version`, `pulled_at`, `checked_at`).
- On a requirement, `module`.
- Two more states. `needs_recheck`: the code is as it was, but the rule's
  wording changed since it was linked. `approved`: the code changed, and an
  owner approved it as it is now. `stale` never occurs there.
- On the doc, `linkset` is 1 when there are committed links, and
  `links_to_check` lists every link whose rule changed or was retired, with
  both versions and, when it was kept, the old wording. A link with the state
  `not_pulled` was made against a newer rule than the ones here.
- In the summary, `needs_recheck`, `approved` and `orphaned` (links, not
  requirements).

None of these changes the exit code.

## Release check result

`specpin release check --json`:

```json
{
  "head": "4f2a91c…",
  "target": "9c03e7b…",
  "target_kind": "branch",
  "added": 1,
  "changed": 1,
  "only_on_target": 1,
  "code_changed": 1,
  "rules_checked": 4,
  "findings": [
    {"rule_key": "WAL-20", "rule_version": 2, "module": "Wallet", "symbol": "example.com/app/wallet.Refund", "file": "wallet/refund.go", "kind": "drift", "side": "changed", "body_hash": "b1:9c1e…", "text": "refund limit in code is 50000, rule says 20000"}
  ],
  "notes": [
    {"rule_key": "WAL-3", "symbol": "example.com/app/wallet.TopUp", "new_symbol": "example.com/app/wallet.TopUpWallet", "new_file": "wallet/topup.go", "text": "renamed to TopUpWallet in wallet/topup.go, same code. Update the link with specpin link"}
  ]
}
```

`added`, `changed` and `only_on_target` count links that differ between the
two commits. `code_changed` counts links that are the same on both while the
code they watch isn't. Findings and notes are the wire format's (`wire/check.go`),
the same that `specpin ci` sends.

| `kind` | Meaning |
|---|---|
| `drift` | Code that doesn't do what its rule says. The only kind that can fail a pull request |
| `not_covered` | A new or changed function that no link names. A warning |
| `broken_link` | The linked function is gone, or was renamed with its code changed. `moved_to` is the file where one of the same name is |
| `needs_recheck` | The rule changed since the link was made |
| `orphaned` | The rule was retired |
| `only_on_target` | The target has this link and this branch doesn't |
| `not_pulled` | The rule isn't in the pulled copy, or is newer than it |
| `not_built` | A rule that no link names code for. A warning. `lost_code` when it had some |

`body_hash` is `b1:` and the function's fingerprint (see above). For `drift` a
`+` follows, with a hash of everything the function uses, such as the functions
it calls. An approval from the dashboard counts for one rule version, one
function and one body hash. When only the part after the `+` changed, the judge
says whether the approval stays.
