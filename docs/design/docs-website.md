---
title: "The user guide becomes a website — runtime messages"
date: 2026-09-25
status: accepted
stage: DECIDED
next: "Update the three remaining userguide/ runtime message strings to https://docs.yolo-jail.mschulkind.dev/#/<path> and add the unit test gate verifying page existence, hash-route shape, and no bare userguide/ runtime strings"
tags: [docs, website, userguide, vantage, cloudflare, deploy]
summary: "Runtime messages that point users to the user guide print the page's published hash-route URL on https://docs.yolo-jail.mschulkind.dev rather than a userguide/ repository path, and a local unit test verifies every printed page exists under userguide/ and forbids bare userguide/ paths in runtime strings. The built site itself graduated on 2026-10-01 to docs/reference/docs-website.md."
vantage:
  status-chip: true
---

# The user guide becomes a website — runtime messages

**Status:** 2026-12-08. Evidence verified at `a1785e71`. The built site graduated on 2026-10-01 to
[`../reference/docs-website.md`](../reference/docs-website.md), which is the authority for how the
guide is built, served and deployed, and where [`OQ-DW1`](../reference/docs-website.md#oq-dw1),
[`OQ-DW2`](../reference/docs-website.md#oq-dw2), [`DW-D1`](../reference/docs-website.md#dw-d1) and
[`DW-D2`](../reference/docs-website.md#dw-d2) resolve. This doc settles the one remaining question
([`OQ-DW3`](#OQ-DW3) / [`DW-D3`](#DW-D3)): designer decision (2026-12-08), pending the owner's
review; the owner may overturn.

> **In short.** Every user-facing runtime message that points to the user guide prints its
> published hash-route URL on `https://docs.yolo-jail.mschulkind.dev` instead of a `userguide/`
> repository path, and a local test gate checks both that each printed page exists under
> `userguide/` and that no runtime message reintroduces a bare `userguide/` path.

**Why it matters.** Most installs (Homebrew, release archives) have no repository checkout, so a
`userguide/...` path in a warning or refusal is a dead end — a direct violation of the
[Happy Path Principle](../reference/happy-path-principle.md).

**The shape.** Hash-route page URLs (`https://docs.yolo-jail.mschulkind.dev/#/<relpath>`) for
specific guide pages, the bare site root for the guide as a whole, a single Go constant/helper for
the base URL, and a `go/ast` + `config_ref.txt` unit test gate.

**Cost.** The site tracks `main`, so an older release can link to a page describing newer
behavior; a repository path has the same skew on GitHub and names nothing at all without a
checkout.

**Start at [§2](#2-url-format-and-routing-contract)** — the URL contract. [§4](#4-structural-enforcement-the-test-gate)
specifies the gate that keeps it true.

**Needs your ruling:** None ([`DW-D3`](#DW-D3) is a designer decision that the owner may overturn).

**Reads with:** [`../reference/docs-website.md`](../reference/docs-website.md) (the graduated
authority for the site's build, Worker, deploy, and rulings [`OQ-DW1`](../reference/docs-website.md#oq-dw1),
[`OQ-DW2`](../reference/docs-website.md#oq-dw2), [`DW-D1`](../reference/docs-website.md#dw-d1), [`DW-D2`](../reference/docs-website.md#dw-d2)),
[`../reference/happy-path-principle.md`](../reference/happy-path-principle.md) (the standing
principle that every stop gives a usable next step).

---

## 1. Context and scope

The site's build, static-assets Worker, Cloudflare Workers Builds deploy, and closed-tree gate are
all built and documented in [`../reference/docs-website.md`](../reference/docs-website.md). The
companion implementation sketch for that work was deleted on 2026-10-15 once its steps landed; the
original design's argument and Vantage measurements live in git history
(`git log --follow -- docs/design/docs-website.md`).

This document governs one remaining surface: **how yolo's runtime messages** — CLI refusals,
warnings, `yolo check` notes, `yolo config-ref`, and generated hints — **refer to pages of the
user guide.**

**Out of scope:**

- **`docs/reference/` paths.** Reference documentation is intentionally not published on the site
  ([`../reference/docs-website.md#what-this-does-not-do`](../reference/docs-website.md#what-this-does-not-do)).
  Runtime messages that still name a `docs/reference/` file need a user-facing guide page first and
  are handled separately.
- **Non-runtime text.** Go comments, `*_test.go` files, Markdown files under `docs/`, and
  `packs/*/README.md` are not runtime messages and keep repository paths.
- **Versioned docs or per-release URLs.** The one published site tracks `main`.
- **Path-to-hash redirects in the Worker or Vantage.** Hash-route URLs already load the target page
  directly; adding path-shaped deep-link routing is not part of this change.

## 2. URL format and routing contract

1. **Specific guide page:** print `https://docs.yolo-jail.mschulkind.dev/#/<relpath>`, where
   `<relpath>` is the file's path relative to `userguide/` (for example,
   `https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md`,
   `https://docs.yolo-jail.mschulkind.dev/#/guides/loopholes.md`,
   `https://docs.yolo-jail.mschulkind.dev/#/guides/storage.md`).
2. **Guide as a whole:** print the bare site root `https://docs.yolo-jail.mschulkind.dev` (no
   trailing slash or fragment) when pointing the user to the guide generally rather than to a
   specific page (as `internal/cli/init.go:34` and `internal/storegc/scheduler.go:421` already do).
3. **Section names:** when a specific heading matters, name it in prose beside the page URL — e.g.
   `https://docs.yolo-jail.mschulkind.dev/#/guides/storage.md ("Storage & Persistence")`. Do not
   append a second `#section` fragment after `#/<relpath>`: Vantage's hash router parses the
   fragment as the document path.
4. **Single base-URL definition in Go:** define the site root (`https://docs.yolo-jail.mschulkind.dev`)
   and a small page-URL helper (returning `<root>/#/<relpath>`) in one shared location so Go
   callers do not scatter unverified domain literals. Exact package placement and helper name are
   delegated to the implementer. `internal/cli/config_ref.txt` is plain embedded text and spells
   the full URL directly; the test gate in [§4](#4-structural-enforcement-the-test-gate) checks it
   alongside Go code.

> [!WARNING]
> **Do not print path-shaped deep links such as `https://docs.yolo-jail.mschulkind.dev/guides/macos`.**
> Vantage's static export routes by the hash fragment (`#/<relpath>`). With the root-base fix
> (`423fd9b94`, on `main`), a path-shaped address loads the app with HTTP 200 but displays the
> guide's index page instead of the named page, whereas `/#/guides/macos.md` loads the macOS page
> directly (measured in headless Chromium, 2026-10-05).

The hash-route form also eliminates any need to print a repository path alongside the URL:
`<relpath>` in `#/<relpath>` is the exact path under `userguide/`, so a reader with a checkout can
open `userguide/<relpath>` directly from the URL.

## 3. Current state and remaining sites

Verified against the tree at `a1785e71` (2026-12-08):

- **Three runtime message sites still print a `userguide/` repository path** and must be updated to
  their hash-route URLs:
  1. [`internal/loopholes/retired.go:128`](../../internal/loopholes/retired.go) —
     `userguide/guides/loopholes.md` → `https://docs.yolo-jail.mschulkind.dev/#/guides/loopholes.md`
  2. [`internal/runtime/machineshares.go:353`](../../internal/runtime/machineshares.go) —
     `userguide/guides/macos.md` → `https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md`
  3. [`internal/cli/config_ref.txt:1188`](../../internal/cli/config_ref.txt) —
     `userguide/guides/storage.md` → `https://docs.yolo-jail.mschulkind.dev/#/guides/storage.md`
- **Three sites already print the site root while naming a specific guide page or section** and
  may be tightened to direct hash-route page URLs in the same change:
  - [`internal/cli/check/sections_macos_platform.go:223`](../../internal/cli/check/sections_macos_platform.go)
    and `:272` (moved from `userguide/guides/macos.md` to `https://docs.yolo-jail.mschulkind.dev`
    in `023708f2d` → `https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md`).
  - [`internal/reporoot/reporoot.go:73`](../../internal/reporoot/reporoot.go) (`"Other ways to install"`
    at `https://docs.yolo-jail.mschulkind.dev` → `https://docs.yolo-jail.mschulkind.dev/#/getting-started.md`).
- **Two sites point to the guide as a whole and stay on the bare site root:**
  [`internal/cli/init.go:34`](../../internal/cli/init.go) and
  [`internal/storegc/scheduler.go:421`](../../internal/storegc/scheduler.go).
- **Existing tests asserting the old substring** (such as
  [`internal/runtime/machineshares_test.go:247`](../../internal/runtime/machineshares_test.go) and
  [`internal/cli/check/golden_test.go:45`](../../internal/cli/check/golden_test.go) if `reporoot.go`
  is tightened) update in the same commit.

## 4. Structural enforcement (the test gate)

`scripts/check-userguide-closed-tree.py` inspects Markdown links inside `userguide/`; it never
reads Go strings or `config_ref.txt`. Without a mechanical check, renaming or deleting a guide page
leaves a dead URL in a runtime message, and future code can reintroduce a bare `userguide/` path.

Add a local, offline Go unit test (running under `just test-fast` and `just check-ci`, making zero
network calls) that parses every non-test Go file under `cmd/` and `internal/` with `go/parser` +
`go/ast` (skipping comments and `*_test.go`) and scans `internal/cli/config_ref.txt`:

1. **Page existence:** Every `https://docs.yolo-jail.mschulkind.dev/#/<relpath>` literal — and
   every call to the shared page-URL helper with a constant `<relpath>` — must resolve to an
   existing regular file at `userguide/<relpath>`. Strip trailing prose punctuation (`.`, `,`,
   `)`, `"`, `'`) when extracting URLs from text. Missing files fail the test naming `file:line`
   and the missing `userguide/<relpath>`.
2. **No path-shaped deep links:** Any `https://docs.yolo-jail.mschulkind.dev/<path>` whose path is
   non-empty and does not start with `/#/` fails the test, preventing silent fallback to the index
   page. Bare `https://docs.yolo-jail.mschulkind.dev` passes.
3. **No bare `userguide/` paths in runtime strings:** Any non-test Go string literal or
   `config_ref.txt` line containing `userguide/` fails the test. (No non-test Go file under `cmd/`
   or `internal/` legitimately references a `userguide/` file path at runtime as of `a1785e71`;
   test files that read `userguide/` directly are `*_test.go` and excluded.)

**Failure and degenerate behavior:** If the test cannot locate the repository root (`userguide/`),
it fails loudly (`t.Fatal`) rather than skipping. Non-constant arguments to the page-URL helper
fail the test so every guide target remains statically verifiable.

**What done looks like:**
- `rg -n 'userguide/' internal/ cmd/ --glob '!*_test.go'` matches only Go comments (zero runtime
  string literals and zero matches in `config_ref.txt`).
- The new unit test passes under `go test -short` and catches a missing target page, a path-shaped
  deep link, or a newly added `userguide/` runtime string.

## 5. Alternatives considered

| Alternative | Verdict | Why |
| :--- | :--- | :--- |
| Keep `userguide/` repository paths (former option b) | Rejected | Violates the [Happy Path Principle](../reference/happy-path-principle.md): Homebrew and release-archive installs have no checkout, making the path a dead end. |
| Print both the URL and the repository path (former option c) | Rejected | Adds noise for zero gain: `https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md` already contains `guides/macos.md`, the exact `userguide/`-relative path. |
| Wait for path-shaped deep links (`/guides/macos`) | Rejected | Hash-route URLs already load the target page directly on the live site; adding Worker/Vantage path rewriting is extra machinery for a solved problem. |

## 6. Decision Ledger

`DW-D3` is a designer decision (2026-12-08) that the owner may overturn; earlier rulings for the
site ([`OQ-DW1`](../reference/docs-website.md#oq-dw1), [`OQ-DW2`](../reference/docs-website.md#oq-dw2)/[`DW-D1`](../reference/docs-website.md#dw-d1), [`DW-D2`](../reference/docs-website.md#dw-d2)) live in
[`../reference/docs-website.md#why-its-this-way`](../reference/docs-website.md#why-its-this-way).

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-DW3"></a><a id="DW-D3"></a>**DW-D3** *(settles [`OQ-DW3`](#OQ-DW3); designer decision — owner may overturn)* | Runtime messages print the published hash-route URL (`https://docs.yolo-jail.mschulkind.dev/#/<relpath>`) for specific guide pages and the bare site root for the guide as a whole, never a `userguide/` repository path. **Tier 1 (structural):** a local unit test enforces page existence under `userguide/`, forbids path-shaped deep links, and forbids bare `userguide/` paths in non-test runtime strings. | 2026-12-08 | [§2](#2-url-format-and-routing-contract), [§4](#4-structural-enforcement-the-test-gate) | — |
