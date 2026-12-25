---
title: "A pack.toml decode records row starts and builds the full source index only on demand"
date: 2026-12-25
status: accepted
stage: DECIDED
next: "Build the row outline, the lazy full index, and their tests as one change, in the order of section 5."
tags: [design, packs, toml, performance]
summary: "decodeTOML gets its source locations from a small outline of row starts, and builds the full configdoc.Index at most once, only when a lookup falls outside that outline."
vantage:
  status-chip: true
---

# A pack.toml decode records row starts and builds the full source index only on demand

**Status:** 2026-12-25. Nothing in this document is built on trunk. Claims about the code were read at `4d33ed530`.

> **In short.** A manifest that decodes cleanly needs only the positions of its rows and providers, so
> `decodeTOML` should record those and leave the position of every leaf value unindexed until a message
> needs one.

**Why it matters.** [`decodeTOML`](../../internal/packdecl/toml.go) starts by calling
[`configdoc.Parse`](../../internal/configdoc/document.go), which records a span for every value in the
file. The filed request's profile puts `configdoc.Parse` at 35.02% of CPU and 6.10 GB of allocation in
the `internal/config` tests (operator measurement, not repeated here).

**The shape.** A *row outline* (coined here, [§2](#2-the-row-outline)) answers a closed set of lookups. The
existing full index, built at most once per decode, answers everything else ([§3](#3-when-the-full-index-is-built)).

**Cost.** Two pieces of code know where a TOML row starts. They share the header and value scanners, and a
comparison test holds them equal ([§4](#4-what-done-looks-like)).

**Start at [§2.2](#22-a-miss-inside-the-set-is-final):** when a failed lookup is final.

**Needs your ruling:** None. [`PML-D1`](#PML-D1)–[`PML-D5`](#PML-D5) are designer decisions on an operator
request, and the owner may overturn any of them.

---

## 1. What a clean decode looks up

*Full index* below means the [`configdoc.Index`](../../internal/configdoc/document.go) that
`configdoc.Parse` builds. A *path* is the list of table keys and array positions leading to a value, such
as `autonomy[0].guarded.launch[2]`.

In a decode that reports no problem and skips nothing, [`toml.go`](../../internal/packdecl/toml.go) and
[`mcpsigninbundle.go`](../../internal/packdecl/mcpsigninbundle.go) look up exactly these paths:

| Set | Path | Used for |
| :--- | :--- | :--- |
| **P1** | `<key>[i]`, for any top-level key | `[[<kind>]]`, `[[launch]]` and `[[mcp_sign_in_bundle]]` rows |
| **P2** | `<key>[i].<posture>.launch[j]` and `<key>[i].<posture>.config[j]`, where the posture is `autonomous` or `guarded` | rows nested in `[[autonomy]]` |
| **P3** | `providers.<id>` | provider declarations, including the search for an earliest descendant |

`defaultSurfaceCodecs` also looks up each config surface row whose codec it infers, but it uses the result
only in an error message, so that lookup moves to the error branch ([§3](#3-when-the-full-index-is-built)).

One valid manifest needs more. `orderedTableKeys` normally takes a provider's model order from the decoded values.
When a provider's `models` table mixes legacy string rows with table rows, `normalizeProvider` removes the
string rows first, the key counts differ, and the function sorts by source position instead. That manifest
is valid, and it needs positions outside P1–P3.

## 2. The row outline

The **row outline** is a map from each P1, P2 and P3 path present in the file to the byte offset where it
starts. It holds no spans, comments, or leaf values. `configdoc` builds it in one pass over the TOML
parser's expressions, after the same ordered decode and date/time check that `configdoc.Parse` performs, in
the same order and with the same error text ([`PML-D1`](#PML-D1)).

### 2.1 Where each row starts

The start is the offset the full index gives today. Matching is on the resolved path and never on the
spelling, so every way of writing a row is covered.

| Written as | Start |
| :--- | :--- |
| P1 or P2 row under a `[[...]]` header | the first byte of the header's line, even when the header is indented |
| P1 or P2 row inside an inline array | the first byte of that array element |
| P3 with its own `[providers.<id>]` header | the first byte of the header's line, even when a child table comes first in the file |
| P3 whose value is an inline table | the opening brace, not the key |
| P3 assigned any other value, which is a mistake to report | the first key of the assignment |
| P3 with none of these | the earliest start among its descendants |

- **Descendants are reached through table keys only.** For the last row of the table, a descendant is a
  `[table]` header or a `key = value` line whose path extends `providers.<id>` with no array position in
  it. A header starts at its line, a `key = value` at its first key. A provider written only as
  `[[providers.<id>.<field>]]` therefore has no start, as today.
- **An inline value is entered only on the way to a row.** The pass descends into an inline table or array
  only while its path can still lead to a P1, P2 or P3 path, or while the provider holding it has no start
  yet. It never descends into model rows or other leaf values.
- **The scanners are shared.** The outline and `indexTOML` use one implementation of header path
  resolution (the numbering of nested array tables) and the same array-element scanner
  ([`PML-D2`](#PML-D2)).

### 2.2 A miss inside the set is final

- A path **in P1, P2 or P3** is answered by the outline alone. If the outline has no entry, the location
  has a file and key but no line, exactly as when the full index has no entry. The full index is not
  consulted.
- A path **outside the set** always goes to the full index.

The caller decides from the shape of the path, never from whether the lookup succeeded
([`PML-D3`](#PML-D3)). A rule of "try the outline, then the index" would build the index on clean manifests
and would hide an outline bug.

### 2.3 Offsets and columns

Line and column are computed from the start offset by the rule `Index.Position` uses: columns count
characters, not bytes. `locOffset` keeps deriving its sort key from line and column. Substituting the
outline's raw byte offset would change that key for a row that follows a non-ASCII character on its line.

## 3. When the full index is built

Each decode owns one source object holding the bytes, the ordered values, the outline, and an empty slot
for the full index. One function fills the slot, on first use, by calling `configdoc.Parse` on the same
bytes. The object is never shared between decodes, so it needs no lock ([`PML-D4`](#PML-D4)).

The slot is filled only by:

1. a message that needs a path outside P1–P3: a top-level key that is unknown, misshapen, or the legacy
   `contributes`; an unknown, renamed or refused field inside a provider; a posture's `config` table as a whole; a
   surface whose codec cannot be inferred;
2. the source-position sort in `orderedTableKeys` ([§1](#1-what-a-clean-decode-looks-up)).

A problem or skip located at a P1–P3 path uses the outline and need not build the index.
`defaultSurfaceCodecs` must look up a location only once it has a codec error to report.

The bytes have already passed every step of `configdoc.Parse`, so filling the slot should not fail. If it
does, the message is still reported, with the file and key and no line.

**What stays the same:**

- `configdoc.Parse` keeps its signature, results and errors, and every other caller keeps using it,
  `LegacyProviderSpellings` included.
- `DecodeProviderTable` passes ordered values with no source bytes. It must keep working without an
  outline or an index.
- The JSON round trips inside `decodeTOML` belong to the sibling direct-decode request.

## 4. What done looks like

1. **Same result.** Each manifest below is decoded twice in each of the strict, use and tolerant modes:
   once normally, once with every lookup answered by the full index. The manifests (every location and
   order included), problems and skips are equal. The inputs are every shipped `packs/*/pack.toml` and one
   fixture for each of:
   - every row of the [§2.1](#21-where-each-row-starts) table, plus an indented header;
   - a provider whose child table precedes its own header, one written as dotted keys, and one written only
     as `[[providers.<id>.<field>]]`;
   - `[[autonomy]]` launch and config rows as nested headers, as arrays under a posture table, and as a
     fully inline `autonomy = [...]`, with a second `[[autonomy]]` row to check numbering;
   - top-level `[[launch]]` rows merged with nested ones, and `[[mcp_sign_in_bundle]]` rows;
   - an inline row after a non-ASCII character on its line;
   - a `models` table mixing string and table rows;
   - a date value, a syntax error, and each message named in [§3](#3-when-the-full-index-is-built).
2. **The index stays unbuilt.** After a clean decode of every shipped manifest, the source object's index
   slot is empty. After the mixed `models` fixture it is filled and the model order is unchanged. The test
   runs the function `DecodeTOML` itself runs, taking the source object as an argument, so it needs no
   global counter.
3. **Allocations are capped** ([`PML-D5`](#PML-D5)). `testing.AllocsPerRun` over the public `DecodeTOML`,
   on a fixture written in the test, stays under a constant. The builder sets the constant to the measured
   count plus 10%. The same test asserts that the constant is lower than the count with the full index
   forced, so a return to eager indexing cannot fit inside the margin. The fixture carries enough model
   rows to make that gap clear, and the test does not run in parallel with others.
4. **Benchmarks exist** for the outline against `configdoc.Parse`, and for `DecodeTOML` on the shipped
   manifests. `go test -short` compiles benchmarks without running them, so the builder also runs them once
   with `-bench . -benchtime 1x`. Nothing asserts a time.
5. `FuzzTOMLParse` and the existing tests of the three packages pass unmodified.

## 5. Build order

This is one change. An outline with no caller is dead code, and the call sites cannot move without it, so
the request is not split.

1. In `configdoc`: extract the shared header path resolution, then add the outline and its benchmark.
2. In `packdecl`: add the source object with every lookup still served by the full index, and add the
   comparison test of [§4](#4-what-done-looks-like). It passes trivially at this step.
3. Route P1–P3 lookups to the outline and make the index lazy. The comparison test now does its job.
4. Add the unbuilt-index test, the allocation cap, and the decode benchmark.

## 6. Alternatives

- **Build the index eagerly but cheaper.** Rejected: it still visits every leaf value of a model catalog
  that no clean decode asks about.
- **Decode with no positions, then re-parse for locations.** Rejected: clean manifests need row locations
  for ordering and attribution, so every decode would re-parse.
- **Change `configdoc.Parse` itself to be lazy.** Rejected: its other callers edit files by span, and the
  request holds its contract fixed.

## 7. Decision Ledger

All rows are designer decisions on an operator's filed request, not owner rulings. The owner may overturn
any of them.

| ID | Decision | Date |
| :--- | :--- | :--- |
| <a id="PML-D1"></a>PML-D1 | A clean decode gets its locations from a row outline limited to P1–P3 ([§2](#2-the-row-outline)) | 2026-12-25 |
| <a id="PML-D2"></a>PML-D2 | The outline and the full index share header path resolution and the array-element scanner ([§2.1](#21-where-each-row-starts)) | 2026-12-25 |
| <a id="PML-D3"></a>PML-D3 | The path's shape picks the outline or the full index, and a miss inside P1–P3 is final ([§2.2](#22-a-miss-inside-the-set-is-final)) | 2026-12-25 |
| <a id="PML-D4"></a>PML-D4 | The full index is built at most once per decode, by one function, on first use ([§3](#3-when-the-full-index-is-built)) | 2026-12-25 |
| <a id="PML-D5"></a>PML-D5 | The allocation cap is the measured count plus 10%, and must be lower than the count with the full index forced ([§4](#4-what-done-looks-like)) | 2026-12-25 |
