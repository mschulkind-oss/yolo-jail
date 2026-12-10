---
status: current
stage: CURRENT
verified: 2026-12-10
verified_commit: e29fd0cc
covers:
  - userguide/
  - internal/paths/docsurl.go
  - internal/paths/docsurl_test.go
  - scripts/build-site.sh
  - scripts/check-userguide-closed-tree.py
  - scripts/check-site-output-dir.py
  - scripts/site-base-href.py
  - docs-wrangler.toml
  - docs-worker.js
  - Justfile
  - .github/workflows/ci.yml
tags: [docs, website, userguide, vantage, cloudflare, deploy]
summary: "How the user guide is published: userguide/ is a closed tree of Markdown, scripts/build-site.sh turns it into a static Vantage export with the latest vantage-md, a static-assets Cloudflare Worker serves that export, and Cloudflare Workers Builds is the one thing that deploys it, on every push to main. The local gate refuses a guide link that leaves the tree, and a build script whose output the Worker does not serve or that leaves its pages' relative URLs unpinned to the site root."
---

# The docs website — how the user guide is built, served and deployed

**Status:** verified 2026-12-10 against `e29fd0cc`. The site architecture graduated on 2026-10-01
from `docs/design/docs-website.md`; its remaining runtime-message question
([`OQ-DW3`](#OQ-DW3) / [`DW-D3`](#DW-D3)) settled as a designer decision on 2026-12-08, landed in
`4e4f1564e` (runtime strings and helper) and `7d099f859` (offline unit test gate), and graduated
here on 2026-12-10 (design doc and companion plan deleted). MEASURED 2026-09-30, as the design
recorded: the
site served at its address with HTTP 200, and its recent-commits list named a guide change pushed
to `main` that morning, so a push reaches the live site with nobody running anything. MEASURED
2026-10-01: the index still returns 200 and its recent-commits list names a guide change of that
morning, but a path-shaped deep link (`/guides/macos`, `/README.md`) returns HTTP 500 with
Cloudflare's error 1101, a Worker exception, and so does a deep link on `docs.vantageapp.dev`,
the setup this one copies. MEASURED 2026-10-05, on the live site: that 500 is gone (the binding
fix below), but `/guides/macos` drew a **blank page** in headless Chromium while curl got
200, because the page's scripts are named by relative path ([A root base](#the-build)). Fixed in
the build and the Worker the same day, and verified locally only (a
[Miniflare](https://developers.cloudflare.com/workers/testing/miniflare/) server, the simulator
`wrangler dev` runs, configured as `docs-wrangler.toml`, and headless Chromium); the live site
changes when the fix reaches `main`.
A page's own address on the site is its hash route (`/#/guides/macos.md`), which loaded in the
browser on 2026-10-05. UNMEASURED: whether the site's history view follows the `git mv` renames
that created the tree.

The user guide is published as a website by copying [Vantage](https://github.com/mschulkind-oss/vantage)'s
own setup whole. `userguide/` holds the content. One build script turns it into a static export of
the Vantage viewer. A Cloudflare Worker serves that export, and Cloudflare Workers Builds builds
and deploys it on every push to `main`. The one rule this repository adds is that the guide is a
**closed tree**, so what readers see on the site is what the gate checked.

| Component | Lives in |
| :--- | :--- |
| The content, in Vantage's four parts: an index, getting started, a feature tour, `guides/`, `reference/` | `userguide/` |
| The build, the one entry point Cloudflare runs | `scripts/build-site.sh` |
| The step that pins the export's pages to the site root, and its tests | `scripts/site-base-href.py`, `scripts/test-site-base-href.py` |
| The Worker that serves the export | `docs-wrangler.toml`, `docs-worker.js` |
| The closed-tree check, and its tests | `scripts/check-userguide-closed-tree.py`, `scripts/test-check-userguide-closed-tree.py` |
| The check that the build writes what the Worker serves and pins it to the root, and its tests, which also run the Worker | `scripts/check-site-output-dir.py`, `scripts/test-check-site-output-dir.py` |
| The shared Go base URL and hash-route page helper for runtime messages | `internal/paths/docsurl.go` |
| The offline unit test gate for runtime guide URLs | `internal/paths/docsurl_test.go` (`TestRuntimeGuideURLs`, `TestDocsURLScanner`) |
| The gate that runs them | `lint-ci` and `test-fast` in the `Justfile`, run by `just check-ci` locally and in `ci.yml` |
| The deploy | the Cloudflare dashboard, not this repository |

**Reads with:** Vantage's
[`static-sites.md`](https://github.com/mschulkind-oss/vantage/blob/main/userguide/guides/static-sites.md)
(what `vantage build` emits, and its limits), and
[`happy-path-principle.md`](happy-path-principle.md) (the standing rule that every stop gives a
usable next step).

---

## Terms

- **Closed tree** (coined in the design this graduated from): a directory of Markdown whose
  relative links all resolve inside it. Anything outside it is reached by an absolute URL.
- **Workers Builds**: Cloudflare's CI for Workers. A GitHub repository is connected in the
  Cloudflare dashboard, which stores a build command and a deploy command. Cloudflare runs them on
  push and reports the result as a GitHub check named `Workers Builds: <worker name>`.
- **Static-assets Worker**: a Cloudflare Worker whose `wrangler` config names an `[assets]`
  directory. Cloudflare serves the files, and the Worker's own code runs only for a request that
  matches none.
- **Single-page-application fallback**: what `not_found_handling = "single-page-application"`
  makes Cloudflare do with a request that matches no file: answer it with `index.html` and a 200,
  so the app can route it.

## The closed-tree rule

`vantage build userguide/` publishes only `userguide/`. A relative link from a guide page to
`../docs/reference/…` passes every local check, because the file exists in the checkout, and on
the site it points at nothing. So:

- **Every relative link in `userguide/` resolves inside `userguide/`.** A link to anything else is
  an absolute `https://github.com/mschulkind-oss/yolo-jail/blob/main/<path>` URL, readable on the
  site and on GitHub, and honest that the reader is leaving the guide.
- **The gate enforces it.** `vantage-check` proves that a link resolves, not where it resolves, so
  `check-userguide-closed-tree.py` refuses any relative link from `userguide/` whose target is
  outside it. It reads inline and reference-style links and skips fenced code.
- **The rule runs one way.** The rest of the repository links into `userguide/` with relative
  paths.

The guide **moved** into `userguide/`; it is not a copy of anything. Two copies of a user guide
is the drift this repository's doc sweeps exist to undo.

One `docs/reference/` page crossed into the guide, as `userguide/reference/settings-per-setup.md`:
the per-setup table of what works, the one reference page written for someone choosing a setup
rather than changing the code ([DW-D1](#dw-d1)). Every other reference page stays on GitHub behind
an absolute link.

> [!WARNING]
> **Do not build the site from another directory, or copy pages into `userguide/` at build
> time.** The old guide directory held contributor material whose outbound links are the norm,
> so the closed-tree rule would have fought the whole corpus; and a copy gives one page two paths,
> with the gate checking one while readers read the other.

## The build

`scripts/build-site.sh` produces `dist/docs/` from `userguide/`, under the display name
`YOLO Jail User Guide`, and does nothing else:

- **Vantage is installed, not built.** Vantage builds its own binary because its site is also a
  test of that binary; here it is a tool, so the script runs the **latest** `vantage-md` release
  from PyPI on every build, and a Vantage release reaches the site with no commit here. It runs through `uvx` when the build image has it, and otherwise
  through a throwaway Python virtual environment kept outside the published directory, because
  Workers Builds images are not guaranteed to carry `uv`.
- **No yolo toolchain.** The script needs no Go, no nix and no `just`; the build image has none.
- **Full history.** The export includes each page's git history, so a shallow clone is unshallowed
  first rather than silently showing one commit per file.
- **A clean output.** `dist/docs` is deleted before each build, and `dist/` is gitignored.
- **A root base.** The export names its scripts and styles (`./assets/…`) and its pre-rendered
  page data (`./api/…`) by relative path, which resolve only at the site root, while the
  single-page-application fallback answers every other path with the same `index.html`. So after
  the build, `scripts/site-base-href.py` puts `<base href="/">` first in the `<head>` of each HTML
  file at the top of `dist/docs`, and fails the build if one has no `<head>` or names another
  base. Without it, `/guides/macos` asked for `/guides/assets/…`, got `index.html` back with a
  200, refused it as a script and drew a blank page (MEASURED on the live site, 2026-10-05).
  Rewriting the asset URLs alone is not enough: a local build with only those rewritten loaded its
  scripts and still failed to load its page data (`Not found: ./api/repos.json`).

What the export holds: every file, directory listing, commit and diff under the root,
pre-rendered as JSON beside the same React UI the live Vantage server uses. It has no search, no
live reload and no review mode. Because history is rendered, every commit message that touched a
guide page is public on the site, so a guide commit's message is read by learners.

A local preview needs no build: `uvx --from vantage-md vantage userguide/` serves the tree live.

## Serving

`docs-wrangler.toml` and `docs-worker.js` are Vantage's, with three changes: the Worker's name, the
`[assets]` table's `binding = "ASSETS"`, and a 404 for a missing file (below). The Worker hands
each request that reaches it to its static assets through that binding. An unmatched path is meant
to be served as the app, with a 200 (`not_found_handling = "single-page-application"`), so the viewer can
route it. The `workers.dev` address stays enabled beside the custom domain, as Vantage keeps its
own. Branch preview URLs are off: a branch build is a check, not a published preview.

**The binding is a fix Vantage's copy also needs.** Without it `env.ASSETS` is undefined, and the
Worker threw on each request that reached it. A browser never saw that: its navigation request
carries `Sec-Fetch-Mode: navigate`, which the single-page-application fallback answers before the
Worker runs. Every other request for a page that is not a file got Cloudflare error 1101, a 500:
curl, a link checker, a crawler, a link preview. MEASURED 2026-10-01: `/guides/macos` returned 500 to
a plain GET and 200 with the navigate header, here and on `docs.vantageapp.dev`; `wrangler dev`
showed `TypeError: Cannot read properties of undefined (reading 'fetch')` at `docs-worker.js:3`, and
200 for both once the binding was added. `scripts/check-site-output-dir.py` now refuses a Worker
that reads a binding its config does not declare.

**A missing file is a 404, not the app.** The fallback answers any unmatched request with
`index.html` and a 200, and the binding does the same when the Worker calls it. For a page path
that is what lets the viewer route it. For a script, a stylesheet or page data it reports a
missing file as success, which is how a blank page passed every curl. So the Worker turns an HTML
answer for a path under `assets/` or `api/`, at any depth, into a 404: neither tree holds HTML, so
HTML there is the fallback. A browser's navigation never reaches the Worker, so typing such a path
still shows the app. MEASURED locally 2026-10-05, on Miniflare configured as `docs-wrangler.toml`:
`/guides/assets/<a real name>.js` and `/assets/nonexistent.js` get a 404 where the live site
answers 200 with HTML, files and page paths are served as before, and the macOS page renders the
same text under the old Worker and the new one. The viewer already treats a missing data file as
missing, whether it gets HTML or a 404 back.

**A path-shaped address shows the guide's index, not the page it names.** The viewer routes by the
part of the address after `#`, so with the root base, `/guides/macos` loads and shows the index
page, and the macOS page's own address is `/#/guides/macos.md`. Runtime messages therefore use
hash-route URLs ([Runtime messages](#runtime-messages)).

## Runtime messages

User-facing runtime messages — CLI refusals, warnings, `yolo check` notes, `yolo config-ref`, and
generated hints — point to the published site rather than a `userguide/` repository path
([`DW-D3`](#DW-D3), landed in `4e4f1564e` and `7d099f859`):

- **Specific guide pages** print `https://docs.yolo-jail.mschulkind.dev/#/<relpath>`, where
  `<relpath>` is the file's path under `userguide/`. Go callers construct these via
  `paths.DocsPageURL(relPath)` in `internal/paths/docsurl.go` (or `paths.DocsBaseURL + "/#/<relpath>"`
  where a compile-time `const` is needed, as in `internal/reporoot/reporoot.go`);
  `internal/cli/config_ref.txt` spells the full URL directly.
- **Guide as a whole** prints the bare site root `paths.DocsBaseURL`
  (`https://docs.yolo-jail.mschulkind.dev`, no trailing slash or fragment), as in
  `internal/cli/init.go` and `internal/storegc/scheduler.go`.
- **Section headings** are named in prose beside the page URL — e.g.
  `https://docs.yolo-jail.mschulkind.dev/#/guides/storage.md ("Storage & Persistence")`. Never
  append a second `#section` fragment after `#/<relpath>`: Vantage's hash router parses the
  fragment as the document path.

> [!WARNING]
> **Do not print path-shaped deep links such as `https://docs.yolo-jail.mschulkind.dev/guides/macos`.**
> With the root-base fix (`423fd9b94`), a path-shaped URL loads with HTTP 200 but displays the
> guide's index page rather than the named page. The hash-route form `#/<relpath>` loads the
> target page directly and embeds the exact `userguide/`-relative path for checkout readers too.

**Structural gate (`internal/paths/docsurl_test.go`).** `TestRuntimeGuideURLs` (covered by
`TestDocsURLScanner`) runs offline under `just test-fast` and `just check-ci`, parsing every
non-test Go file under `cmd/` and `internal/` with `go/parser` + `go/ast` and scanning
`internal/cli/config_ref.txt`:

- every published hash-route URL, `paths.DocsPageURL(...)` call (requiring a constant argument),
  and constant `paths.DocsBaseURL + "..."` concatenation must resolve to an existing regular file
  under `userguide/`, with no second `#section` fragment;
- any path-shaped deep link (`https://docs.yolo-jail.mschulkind.dev/<path>` not starting with
  `/#/`) fails the test;
- any non-test Go string literal or `config_ref.txt` line containing `userguide/` fails the test.

**Out of scope:** `docs/reference/` paths (not published on the site; see
[What this does not do](#what-this-does-not-do)), Go comments, `*_test.go` files, Markdown under
`docs/`, and `packs/*/README.md`.

## Deploying

The Worker is connected to this repository in the Cloudflare dashboard, which holds the build
command, the deploy command and the production branch. **Nothing in this repository can change
them.**

- **Trigger.** Every push to `main` builds and deploys. A push to any other branch builds and
  reports as the `Workers Builds: yolo-jail-docs` check, without deploying.
- **One writer.** Workers Builds is the only thing that deploys. There is no `just` recipe and no
  laptop deploy, because a second deployer could publish from a dirty tree, and `ci.yml` has no
  deploy step.
- **Failure.** A failed build deploys nothing: the previous deployment keeps serving, and the red
  check is the only signal. A broken link does not get that far, because the local gate refuses it
  first.

> [!WARNING]
> **Renaming or moving `scripts/build-site.sh` breaks the deploy invisibly** unless the
> dashboard's build command changes in the same breath. Vantage paid for this once: it deleted its
> build script, the dashboard kept running the old name for three months, and every pull request
> carried a red check nothing in its tree could explain. The two defenses are copied from its fix:
> the script's header comment, and the `AGENTS.md` line on the `Workers Builds: yolo-jail-docs` check.

## The gate

`lint-ci`, and so `just check-ci` locally and in CI, runs these site checks on every landing:

- `vantage-check` over `userguide/`, for links and anchors;
- the closed-tree check, after its own tests;
- the output-directory check, after its own tests: every `vantage build` invocation in the build
  script writes the directory `docs-wrangler.toml` serves, so the two files cannot drift apart, and
  the root-base step runs on that directory after the last build. Its tests also run the shipped
  Worker under node, when node is on `PATH`, against a stand-in for the fallback;
- the root-base step's own tests.

Running `vantage-check` over the rest of `docs/` is the corpus convention
([`../plans/README.md`](../plans/README.md#keeping-this-corpus-honest--the-five-checks-so-they-are-re-runnable))
and stays outside the gate.

## What this does not do

- **No landing page.** Vantage's lives outside its repository. If yolo-jail wants one, it is a
  separate site; the docs address is a subdomain, which leaves the apex free for it.
- **No publishing of `docs/`.** Design, plans, research and most reference material stay
  GitHub-only.
- **No search, versioned docs or per-release sites.** The static export has no search, and the one
  site tracks `main`.
- **No generated reference pages.** `yolo config-ref` and `yolo --help` stay the authorities for
  keys and flags; the guide's reference pages link to them rather than transcribing them.

## Why it's this way

Each row is a ruling a maintainer could undo on purpose, kept under its original id.

| Ruling | Why |
| :--- | :--- |
| <a id="oq-dw1"></a>[`OQ-DW1`](#oq-dw1): the address is `docs.yolo-jail.mschulkind.dev`, a `docs.` subdomain attached in the dashboard, with the `workers.dev` address kept (maintainer, 2026-09-25) | A subdomain leaves the apex for a landing page, as Vantage does, and attaching it is a dashboard action no repository file has to follow. |
| <a id="oq-dw2"></a><a id="dw-d1"></a>[`OQ-DW2`](#oq-dw2), decided as [`DW-D1`](#dw-d1): **`settings-per-setup.md` crosses into the guide, and no other reference page does** (2026-09-30) | It is the one page the guide links that is written for a reader choosing a setup: the maintainer's review of it said *"this is for a user learning about yolo, not me as a developer"*. Moving nothing would send a learner to GitHub for the table of what works in their setup. Moving another page later is a `git mv` and its links, and the closed-tree check refuses any link left pointing out. |
| <a id="dw-d2"></a>[`DW-D2`](#dw-d2): the move's "no file names the deleted guide directory" check prints only path-shaped words, drops URLs, and skips the files that record the move (2026-09-30) | A bare search over the same paths could never print nothing: it matched its own line, and text that names the deleted directory on purpose. |
| <a id="OQ-DW3"></a><a id="oq-dw3"></a><a id="DW-D3"></a><a id="dw-d3"></a>[`OQ-DW3`](#OQ-DW3), decided as [`DW-D3`](#DW-D3): **runtime messages print published hash-route URLs (`https://docs.yolo-jail.mschulkind.dev/#/<relpath>`) for specific guide pages and the bare site root for the guide as a whole, never a `userguide/` repository path, enforced by an offline unit test** (designer decision, 2026-12-08; owner may overturn; built in `4e4f1564e` and `7d099f859`) | Homebrew and release-archive installs have no repository checkout, so a `userguide/` path is a dead end that breaks the [Happy Path Principle](happy-path-principle.md). Hash-route URLs load the target page directly and already embed the exact `userguide/`-relative path, making a printed dual URL + repo path redundant. `TestRuntimeGuideURLs` in `internal/paths/docsurl_test.go` keeps printed pages aligned with `userguide/` offline. |
| **No deploy from GitHub Actions** | It is not Vantage's setup, it would be a second deployer, and it would put a deploy token in CI. |
| **The latest `vantage-md` on every build, and the latest `vantage-check` in the gate**, never a pinned version (maintainer, 2026-10-01 for the site, 2026-10-02 for the gate) | The site and the gate pick up each Vantage release without a bump commit. The cost is that a Vantage release can change the published site, or fail `lint-ci` on a new rule, with no commit here. |

## Current values

Verified at `d4e435a3`, and the last two rows on 2026-10-05. The prose above explains what each of
these is for; this table is the only place the values themselves are stated.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| The address | `https://docs.yolo-jail.mschulkind.dev` | the Cloudflare dashboard ([`OQ-DW1`](#oq-dw1)); `DocsBaseURL` in `internal/paths/docsurl.go` ([`DW-D3`](#DW-D3)) |
| The Worker's name, and so the check's | `yolo-jail-docs`, `Workers Builds: yolo-jail-docs` | the Cloudflare dashboard, which `docs-wrangler.toml`'s `name` matches. The dashboard's name wins: while the file still said `yolo-jail`, the push of `3e556c0ab` deployed to `yolo-jail-docs`, the only Worker of either name (seen in the dashboard 2026-10-02) |
| The build command | `bash scripts/build-site.sh` | the Cloudflare dashboard |
| The deploy command | `npx wrangler deploy --config docs-wrangler.toml` | the Cloudflare dashboard |
| The production branch | `main` | the Cloudflare dashboard |
| The site's Vantage | the latest `vantage-md` release | `scripts/build-site.sh` |
| The export's display name | `YOLO Jail User Guide` | `scripts/build-site.sh` |
| The export directory | `dist/docs` | `scripts/build-site.sh`; `[assets] directory`, `docs-wrangler.toml` |
| Unmatched paths, `workers.dev`, previews | `single-page-application`; on; off | `docs-wrangler.toml` |
| The export's base | `/` | `scripts/site-base-href.py` |
| The trees whose missing files get a 404 | `assets/`, `api/` | `docs-worker.js` |
| The gate's `vantage-check` | the latest `vantage-check` release | `lint-ci`, `Justfile` |
