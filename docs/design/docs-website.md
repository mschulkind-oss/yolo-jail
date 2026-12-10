---
title: "The user guide becomes a website — runtime messages"
date: 2026-09-25
status: accepted
stage: BUILT
next: "Graduate DW-D3 to docs/reference/docs-website.md once owner review completes"
tags: [docs, website, userguide, vantage, cloudflare, deploy]
summary: "Runtime messages that point users to the user guide print the page's published hash-route URL on https://docs.yolo-jail.mschulkind.dev rather than a userguide/ repository path, and a local unit test verifies every printed page exists under userguide/ and forbids bare userguide/ paths in runtime strings. The built site itself graduated on 2026-10-01 to docs/reference/docs-website.md."
vantage:
  status-chip: true
---

# The user guide becomes a website — runtime messages

**Status:** 2026-12-10. Verified against `7d099f859`; built in `4e4f1564e` and `7d099f859`. The built site graduated on 2026-10-01 to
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
   specific page (`internal/cli/init.go:34` and `internal/storegc/scheduler.go:430`, wired to
   `paths.DocsBaseURL`).
3. **Section names:** when a specific heading matters, name it in prose beside the page URL — e.g.
   `https://docs.yolo-jail.mschulkind.dev/#/guides/storage.md ("Storage & Persistence")`. Do not
   append a second `#section` fragment after `#/<relpath>`: Vantage's hash router parses the
   fragment as the document path.
4. **Single base-URL definition in Go:** the site root (`paths.DocsBaseURL = "https://docs.yolo-jail.mschulkind.dev"`)
   and page-URL helper (`paths.DocsPageURL(relPath)` returning `<root>/#/<relpath>`) live in
   [`internal/paths/docsurl.go`](../../internal/paths/docsurl.go) so Go callers do not scatter
   unverified domain literals. `internal/cli/config_ref.txt` is plain embedded text and spells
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

Verified built against the tree at `7d099f859` (2026-12-10); runtime message updates landed in `4e4f1564e`, leaving zero remaining runtime `userguide/` sites:

- **Shared base-URL constant and helper:**
  [`internal/paths/docsurl.go`](../../internal/paths/docsurl.go) defines `paths.DocsBaseURL` (line 4)
  and `paths.DocsPageURL` (line 8).
- **The three former `userguide/` runtime message sites now print hash-route URLs:**
  1. [`internal/loopholes/retired.go:128`](../../internal/loopholes/retired.go) —
     `paths.DocsPageURL("guides/loopholes.md")` (`https://docs.yolo-jail.mschulkind.dev/#/guides/loopholes.md`)
  2. [`internal/runtime/machineshares.go:355`](../../internal/runtime/machineshares.go) —
     `paths.DocsPageURL("guides/macos.md")` (`https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md`)
  3. [`internal/cli/config_ref.txt:1188`](../../internal/cli/config_ref.txt) —
     `https://docs.yolo-jail.mschulkind.dev/#/guides/storage.md ("Storage & Persistence")`
- **The three page-specific sites previously on the bare root are tightened to hash-route URLs:**
  - [`internal/cli/check/sections_macos_platform.go:224`](../../internal/cli/check/sections_macos_platform.go)
    and `:273` — `paths.DocsPageURL("guides/macos.md")`
  - [`internal/reporoot/reporoot.go:74`](../../internal/reporoot/reporoot.go) (`const ReinstallSteps`) —
    `paths.DocsBaseURL + "/#/getting-started.md"`
- **The two whole-guide sites stay on the bare site root via `paths.DocsBaseURL`:**
  [`internal/cli/init.go:34`](../../internal/cli/init.go) and
  [`internal/storegc/scheduler.go:430`](../../internal/storegc/scheduler.go).
- **Unit tests pin the published URLs:**
  [`internal/loopholes/retired_test.go:106`](../../internal/loopholes/retired_test.go),
  [`internal/runtime/machineshares_test.go:247`](../../internal/runtime/machineshares_test.go), and
  [`internal/cli/check/golden_test.go:45`](../../internal/cli/check/golden_test.go).

## 4. Structural enforcement (the test gate)

`scripts/check-userguide-closed-tree.py` inspects Markdown links inside `userguide/`; it never
reads Go strings or `config_ref.txt`. Without a mechanical check, renaming or deleting a guide page
leaves a dead URL in a runtime message, and future code can reintroduce a bare `userguide/` path.

Implemented in [`internal/paths/docsurl_test.go`](../../internal/paths/docsurl_test.go)
(`TestRuntimeGuideURLs` and `TestDocsURLScanner`, landed in `7d099f859`), running offline under
`just test-fast` and `just check-ci` with zero network calls. It parses every non-test Go file under
`cmd/` and `internal/` with `go/parser` + `go/ast` (skipping comments and `*_test.go`) and scans
`internal/cli/config_ref.txt`:

1. **Page existence:** Every `https://docs.yolo-jail.mschulkind.dev/#/<relpath>` literal, every
   call to `paths.DocsPageURL(...)` with a constant `<relpath>`, and every constant
   `paths.DocsBaseURL + "<suffix>"` concatenation must resolve to an existing regular file at
   `userguide/<relpath>`, with no second `#section` fragment. Trailing prose punctuation (`.`, `,`,
   `)`, `"`, `'`) is stripped when extracting URLs from text. Missing files fail the test naming
   `file:line` and the missing `userguide/<relpath>`.
2. **No path-shaped deep links:** Any `https://docs.yolo-jail.mschulkind.dev/<path>` whose path is
   non-empty and does not start with `/#/` fails the test, preventing silent fallback to the index
   page. Bare `https://docs.yolo-jail.mschulkind.dev` passes.
3. **No bare `userguide/` paths in runtime strings:** Any non-test Go string literal or
   `config_ref.txt` line containing `userguide/` fails the test. (No non-test Go file under `cmd/`
   or `internal/` legitimately references a `userguide/` file path at runtime as of `7d099f859`;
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
| <a id="OQ-DW3"></a><a id="DW-D3"></a>**DW-D3** *(settles [`OQ-DW3`](#OQ-DW3); designer decision — owner may overturn)* | Runtime messages print the published hash-route URL (`https://docs.yolo-jail.mschulkind.dev/#/<relpath>`) for specific guide pages and the bare site root for the guide as a whole, never a `userguide/` repository path. **Tier 1 (structural):** a local unit test enforces page existence under `userguide/`, forbids path-shaped deep links, and forbids bare `userguide/` paths in non-test runtime strings. | 2026-12-08 | [§2](#2-url-format-and-routing-contract), [§4](#4-structural-enforcement-the-test-gate) | Yes (`4e4f1564e`, `7d099f859`; verified 2026-12-10) |
