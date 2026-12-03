# SDD ledger — plan: docs/superpowers/plans/2026-12-02-spec-compiler.md
Spec: docs/superpowers/specs/2026-12-02-spec-compiler-design.md
Setup: Ruling: no worktree/branch/commits (user rule) — BASE is a tree snapshot (snap.sh N), review packages are snapshot diffs (pkg.sh N) — cost if wrong: none.

## Pre-flight
| Rows | Produces vs consumes | Finding |
|---|---|---|
| T0 → all | golden digest test | must stay unedited after T0; checked each task |
| T1 → T4–T8 | pkg/template replaces internal/tmpl | T4–T7 import pkg/template; consistent |
| T2 → T3–T8 | Pos on spec entries; Raw on DependencySpec | consistent |
| T2 → T8 (self) | T2 purges compiled-only fields (FieldRef, Value/Values) but linked spec types + current pkg/catalog + internal/catalog use them until T8 | CONFLICT → Ruling P1 |
| T3 → T4–T8 | Registry[T], Diagnostics, Errorf | consistent |
| T4 → T5–T8 | Parameters (embeds *Registry[Parameter]), Bind | consistent |
| T4 (self) | copies computeFns from internal/catalog → temporary duplication | rubric may flag → Ruling P2 |
| T5 → T6–T8 | Products registry of []Product; Format | consistent |
| T5/T6 tests vs T8 | equivalence tests compare with internal/catalog + LinkCenters, which T8 deletes | → Ruling P3 |
| T6 → T7, T8 | *Registry[Center] | consistent |
| T7 → T8 | Layouts, *Registry[Set], Set.Digest | consistent |
| T8 (self) | rewrites pkg/catalog.Catalog accessors from specifications.* to live types; root Offerings return type unchanged (*pkg/catalog.Catalog) | consistent |
| T9 | verification only | — |

Ruling P1: Task 2 adds only Pos and DependencySpec.Raw; the spec-type purge (FieldRef, dropping Parameter.Value/Values, removing linked types) moves to Task 8, where the linked types are deleted — doing it in T2 would rewrite code T8 deletes anyway — cost if wrong: spec types stay dual-use for a few tasks.
Ruling P2: the computeFns copy in Task 4 is plan-mandated temporary duplication, removed in Task 8; reviewers may still flag it and it is adjudicated then — cost if wrong: none after T8.
Ruling P3: in Task 8, equivalence tests that compare against the deleted path are converted: keep the assertions that pin behaviour on embedded specs as expected values (offering sequences, patterns) captured before deletion, or drop them where the internal plan/discover suites already cover the behaviour — cost if wrong: weaker guard after switch-over.
Task 0: complete (snapshot snap-0, review clean; 2 minor noted: %v failure output, inline setup)
Task 1: complete (snapshot snap-1, review clean; minors: bindings.go:28 comment width, report listed main.go wrongly, docs still name internal/tmpl → T9 README step)
Task 2: dispatch carries Ruling P1 (add Pos + Raw only; no FieldRef rename, keep Parameter.Value/Values until T8).
Task 2: complete (snapshot snap-2, review clean; minors parked: positions asserted only >0, CacheCollection.Pos untested, double parse per load)
Task 3: complete (snapshot snap-3, review clean; minors parked: no Names() mutation test, zero-value Registry panics on Add)
Task 4: complete (snapshot snap-4, review clean). Parked minors: untested Match on empty pattern, non-UTC Compute input, Bind on one date only; an invalid parameter is skipped rather than registered (downstream stages are gated anyway).
Task 4: Ruling: the embedded *Registry exports Add on Parameters (mutable after compile) → Task 8 must expose registries read-only from Catalog (Get/Names/Len, not Add); Compile-stage functions may keep the embedded form internally — cost if wrong: callers could mutate a compiled catalog.
Task 5: Ruling: the implementer wrote code before tests (TDD skipped) — accepted without redo because the main test is an oracle comparison against the old path on the real specs; the reviewer is asked to check the tests would catch a wrong implementation — cost if wrong: weaker tests on edge cases.
Task 5: review → 2 Important (Products.Get returns internal slice; no mixed good/bad binding test).
Task 5: Ruling: reviewer Minor 2b (a filename placeholder patterned only by the format's own undeclared ref was accepted by the old path but is rejected now) is re-graded in-scope — the global constraint "results must not change" — so it goes into the fix round; Minor 2a (pins from ref Value) is moot because spec refs can't carry a value — cost if wrong: none.
Task 5: minor (deferred): duplicate product IDs detected via reg.Get, so a duplicate of a faulty first definition goes unreported.
Task 5: minor (deferred): format.go double params.Get; unused Format.pos field; equivalence test checks old pins ⊆ new only.
Task 5: fix round 1/5 (3 addressed, 0 open — Products.Get copy; mixed-binding test; format-patterned placeholder restored; snap-5r1)
Task 5: complete (snapshot snap-5, review clean after 1 round)
Task 6: review → 1 Important (three mutation survivors: value dedupe, extension order, duplicate server/offering skip).
Task 6: Ruling: reviewer Minor 3 (promoted Offering.Parameters()/Parameter() return the un-narrowed product params) is re-graded in-scope, because a live Offering that misreports its own field pattern breaks the design's "live object" contract. Fixing it also gives the unused params argument (Minor 2) its purpose (a pin on an unlisted field adds an inherited parameter) — cost if wrong: small extra API.
Task 6: minor (deferred): dup-center diagnostic test checks only the prefix, not the ID.
Task 6: minor (deferred): an invalid center pin pattern isn't diagnosed, and Offering.Pattern and Offering.Parameter disagree in that case (the old code didn't validate it either).
Task 6: fix round 1/5 (4 addressed, 0 open — dedupe/extension-order/dup-skip tests; narrowed Offering.Parameter[s]; snap-6r1)
Task 6: complete (snapshot snap-6, review clean after 1 round)
Task 7: review → 1 Important (digest test can't see ordering: every corpus set has one distinct product).
Task 7: Ruling: Minor 2 re-graded in-scope. CompileLayouts gains a `params Parameters` argument (a deviation from the plan signature), because with no products a bad layout directory field now passes where the old code reported it — "identical meaning" constraint — cost if wrong: one changed signature.
Task 7: minor (deferred): duplicate-layout diagnostics at line 0 (CacheSpec has no Pos); "offered" now excludes pin-dropped offerings (arguably more correct, a change of meaning); Layout.Spec() returns a shared *CacheSpec (plan-mandated, for workspace); no test for the "pattern does not compile" case; a zero-value Products panics.
Task 7: fix round 1/5 (2 addressed, 0 open — multi-product digest order test; CompileLayouts(params) checks dirs with zero products; snap-7r1)
Task 7: complete (snapshot snap-7, review clean after 1 round)
Task 8: Ruling P3 concretised: before deleting the old path, the implementer captures golden testdata from it (per-center offering sequences; per-product variant key/filename/pins/patterns) and the converted tests compare the new path against that golden data — cost if wrong: the golden data reflects old behaviour exactly, by design.
Task 8: NEEDS_CONTEXT, because the frozen golden test, a client test and gnss-ppp-processing all use Set.Name/Set.Digest as fields.
Task 8: Ruling: Option A. pkgcatalog.Set exposes Name and Digest as exported string fields (the design's "keeps Name and Digest"); the other accessors stay methods; Catalog.Set / registry Set return a pointer to a fresh copy so the compiled catalog can't be mutated. The client test's loadSet helper may change, since it uses the deleted resolve.LoadSetFS (allowed by the "uses APIs this plan deletes" clause) — cost if wrong: Task 7's Set API changes shape slightly.
Task 8: review: search index, Classify, patterns and Bind are byte-identical old vs new (independent dump); golden data faithful; 1 Important.
Task 8: Ruling: the Layout embed of a mutable *CacheSpec breaks immutability. Drop the embed; Layout gets copying accessors; client_test.go:61 may change, because the element type of registry.Catalog.Layouts changed (allowed by the "uses APIs this plan deletes" clause) — cost if wrong: one test line edited.
Task 8: minor (deferred): the registry relabels Pos.File by hand on 8 spec types; TestSetsMatchRegistry is now circular (the golden test is the real guard); workspace.Register re-derives ownership instead of using Layout.Home; Catalog.CompileLayouts shares a name with the package func; resolve.Set alias kept.
Task 8: fix round 1/5 (1 addressed, 0 open — Layout copies via unexported spec + Collections()/Spec() deep copies; snap-8r1)
Task 8: complete (snapshot snap-8, review clean after 1 round; deviation kept: Catalog.CompileLayouts helper for workspace/fetch tests)
Task 9: complete (snapshot snap-9; verification-only plus docs; its review is folded into the final whole-plan review — Ruling: no separate task reviewer for a docs-only diff whose checks I re-ran (suite 0 failures) — cost if wrong: a doc error caught later)
Final review (opus): 0 Critical, 3 Important (center/server/offering duplicates don't name the first definition; Template.Fields leaks its slice; Layout keeps the caller's *CacheSpec). Fix-now triage: invalid center pin diagnostic; Format.pos/double Get; dead "does not compile" branch in set.go → use Parameter.Match.
Final: minor (deferred): anchored-regex helper repeated 4x; Product.Parameters recompiles regexes per call; API rough edges (View vs *Registry mix, Errorf non-error, Compile returns errors.New not typed Diagnostics, Pins vs Pinned); zero-value Catalog panics; plus the ledger minors the reviewer judged fine to defer.
Final: fix wave (6 addressed, 0 open; offering with an invalid pin pattern is skipped + diagnosed)
