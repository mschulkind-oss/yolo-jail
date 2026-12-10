---
title: "Export Chromium executable path defaults in container jails"
date: 2026-12-10
status: accepted
stage: DECIDED
next: "Implement CE-D1 through CE-D4 in internal/entrypoint with unit tests"
tags: [entrypoint, chromium, playwright, puppeteer, env]
summary: "Settled design for exporting PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH and PUPPETEER_EXECUTABLE_PATH in container jails that ship Chromium, covering both baked full images and store-delivered lean launches without overwriting user-configured values."
vantage:
  status-chip: true
---

# Export Chromium executable path defaults in container jails

**Status:** 2026-12-10. Nothing built yet. Evidence verified against `02aa54e0c`.

> **In short.** Container jails mount `$HOME` mostly read-only while shipping Chromium in the
> image or store-delivered package farm, so Playwright and Puppeteer scripts fail looking under
> `~/.cache/` unless they hardcode a jail path. A container-only boot step in `internal/entrypoint`
> exports `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` and `PUPPETEER_EXECUTABLE_PATH` to the resolved
> Chromium binary whenever each variable is unset, with zero effect on minimal images or host
> backends.

**Why it matters.** Every project running headless Chromium automation inside a jail currently has
to hardcode `/bin/chromium` (which also breaks on store-delivered lean launches where Chromium
lives under `/run/yolo/packages/bin/chromium`) just to avoid read-only `$HOME` browser-cache
failures.

**The shape.** One container-only boot step (`export_chromium_executable_env`) right after
`export_podman_required_conf` probes the store-delivered farm, `/bin/chromium`, and
`/usr/bin/chromium` in order and exports both environment variables via `setEnvBoth` when unset.

**Cost.** None to image size or `imageIdentity`: no `flake.nix` layer changes, no new persistent
files, and no image rebuild required. Minimal images and non-container backends see zero change.

**Start at [§2](#2-design-decisions)** — the four decisions (`CE-D1`–`CE-D4`). Everything else
follows from them.

**Needs your ruling:** None. `CE-D1`–`CE-D4` are designer decisions grounded in the saved request
([`item-idea-9d1bc0452c.txt`](../intake/item-idea-9d1bc0452c.txt)) and existing container boot
patterns (`export_podman_required_conf`, `export_image_ld_lib`); the owner may overturn any of
them.

**Reads with:** [`image-staging-vs-baking.md`](../reference/image-staging-vs-baking.md) (how
baked full images and `YOLO_STORE_PACKAGES=1` lean launches deliver Chromium),
[`mcp-configuration.md`](../reference/mcp-configuration.md) (how `packs/chrome-devtools` discovers
the browser separately for Chrome DevTools MCP).

---

## 1. Problem and current state

Container jails deliver Chromium through two mechanisms:

1. **Baked full image (`withChromium = true` in [`flake.nix`](../../flake.nix)).** `fullPackages`
   places `chromium` at `/bin/chromium`, and `mkBinPathLinks` symlinks `/usr/bin/chromium` (plus
   `google-chrome` and `chrome`) to the same store binary.
2. **Store-delivered lean launch (`YOLO_STORE_PACKAGES=1`).** The lean image sets
   `withChromium = false` and delivers `yoloImageExtras` via `YOLO_STORE_FHS_PROFILES`. The
   `generate_store_packages` boot step ([`storepackages.go`](../../internal/entrypoint/storepackages.go))
   links `chromium` into `/run/yolo/packages/bin/chromium` (`StorePackagesBin()`), ahead of
   `/bin` on `BootPath`, while `/bin/chromium` and `/usr/bin/chromium` are absent.
3. **Minimal image (CI / no extras).** Neither `/run/yolo/packages/bin/chromium` nor
   `/bin/chromium` nor `/usr/bin/chromium` exists.

Because container jails keep most of `$HOME` read-only, `playwright-core` and `puppeteer` fail
trying to locate or install browsers under `~/.cache/ms-playwright` or `~/.cache/puppeteer` unless
each project script hardcodes an executable path. Existing container-env boot steps
([`podmanconf.go`](../../internal/entrypoint/podmanconf.go)'s `export_podman_required_conf` and
[`storepackages.go`](../../internal/entrypoint/storepackages.go)'s `export_image_ld_lib`) already
solve the same class of problem — exporting environment defaults that point at container-delivered
binaries or configs — without modifying the OCI image or requiring a pack.

---

## 2. Design decisions

All four decisions below are designer decisions derived from the saved request and standing
entrypoint patterns, reversible by the owner.

### 2.1 Container-only entrypoint boot step (`CE-D1`)

Add a container-only boot step named `export_chromium_executable_env` to the boot step table in
[`internal/entrypoint/bootsteps.go`](../../internal/entrypoint/bootsteps.go), placed immediately
after `export_podman_required_conf` (so it runs after both `hydrate_user_env` and
`generate_store_packages`, and before `generate_bashrc` and `execBash`), with:

- `noMark: true` — preserves the existing container perf-log label golden in
  [`bootsteps_test.go`](../../internal/entrypoint/bootsteps_test.go) (`export_podman_required_conf`
  uses the same convention).
- `notDarwin` set with an explicit reason — `macos-user` runs no container image and keeps a
  writable cache tier, so host/Playwright browser discovery works without a container default.
- `notSessionPass: ""` — runs on both the jail's initial boot and attached `exec` session passes,
  because an attached container session inherits the container's base environment rather than
  PID 1's mutated process environment.
- Plain-language entry in [`bootstepwords.go`](../../internal/entrypoint/bootstepwords.go)
  (`bootStepDoing["export_chromium_executable_env"]`).

**Rejected alternatives:**

- *Exporting from `packs/chrome-devtools`.* Projects running Playwright or Puppeteer tests do not
  necessarily select the `chrome-devtools` MCP pack, and Chromium is delivered by the container
  image or store extras rather than by that pack.
- *Baking static `ENV` lines into `flake.nix`.* A static `/bin/chromium` in the image would point
  at a missing path on `YOLO_STORE_PACKAGES=1` lean launches (where Chromium lives in
  `/run/yolo/packages/bin/chromium`), would break minimal images unless branched per variant, and
  would churn `imageIdentity` across every user's cached image.

### 2.2 Candidate probe order and executable check (`CE-D2`)

Resolve Chromium by probing three fixed container locations in precedence order, selecting the
first path whose `os.Stat` target (following symlinks, because all three are symlinks into
`/nix/store`) is a regular file with at least one execute bit (`fi.Mode().IsRegular() && fi.Mode()&0o111 != 0`):

1. `filepath.Join(StorePackagesBin(), "chromium")` (`/run/yolo/packages/bin/chromium`) — matches
   `YOLO_STORE_PACKAGES=1` launches (`yoloImageExtras` and workspace `packages: ["chromium"]`).
2. `"/bin/chromium"` — matches baked full images (`fullPackages`), delivering the exact path
   requested in the saved idea.
3. `"/usr/bin/chromium"` — fallback for images that expose only the FHS symlink.

Any `os.Stat` error (missing file, broken symlink, permission error), directory, or non-executable
file is skipped silently. When no candidate passes (for example, a minimal CI image), the step is
a quiet no-op and exports nothing.

**Rejected alternatives:**

- *Walking arbitrary `$PATH` entries.* A workspace-local shim or broken script in `~/.local/bin`
  could hijack the jail default; probing the three jail-owned delivery paths matches the
  trust model of `export_podman_required_conf` and `export_image_ld_lib`.
- *Probing only `/bin/chromium`.* Silently leaves `YOLO_STORE_PACKAGES=1` lean launches broken,
  because those launches place Chromium under `/run/yolo/packages/bin/chromium`.

### 2.3 Variables exported (`CE-D3`)

When [§2.2](#22-candidate-probe-order-and-executable-check-ce-d2) resolves a Chromium executable
`path`, export both:

- `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH=<path>`
- `PUPPETEER_EXECUTABLE_PATH=<path>`

Exports use `setEnvBoth` so both the entrypoint process environment (inherited by interactive
shells, non-interactive `yolo -- <cmd>` commands, `yolo exec` sessions, and child processes) and
`e.Vars` carry the values.

**Rejected alternatives:**

- *Exporting only `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH`.* Puppeteer natively reads
  `PUPPETEER_EXECUTABLE_PATH` out of the box, the saved idea explicitly suggested both, and the
  two variables do not conflict.

### 2.4 User and pack override precedence (`CE-D4`)

Check each variable independently before exporting:

- If `e.Getenv(name) == ""` (absent or empty), call `setEnvBoth(e, name, path)`.
- If `e.Getenv(name) != ""` (already set by `env.set`, `env.sources`, `env.files`, a pack, or
  container env), preserve it untouched with no warning.

Overriding one variable does not suppress the default for the other. Repeated invocations on the
same `Env` (such as a session pass) are idempotent.

**Rejected alternatives:**

- *Warning when the user overrides either variable.* Unlike `CONTAINERS_CONF_OVERRIDE` (where a
  misconfigured file breaks nested Podman with a read-only cgroup error), pointing Playwright or
  Puppeteer at a custom browser binary is normal and intentional.

---

## 3. Non-goals and forbidden behavior

- **Do not set download-skip variables** (`PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD`,
  `PUPPETEER_SKIP_DOWNLOAD`): those change `npm install` behavior for projects that intentionally
  install browsers into a writable project-local directory.
- **Do not inject browser launch flags** (`--no-sandbox`, `--disable-gpu`, etc.): launch flags
  belong to the caller or `packs/chrome-devtools`'s `[[autonomy]]` rules.
- **Do not modify `flake.nix` or `macos-user` / `yolo host`**: container boot alone owns this
  default.
- **Never export a dangling path**: if no candidate is an executable regular file, neither
  variable is set.

---

## 4. Decision Ledger

All `CE-D*` rows below are **designer's decisions** grounded in the saved request
([`item-idea-9d1bc0452c.txt`](../intake/item-idea-9d1bc0452c.txt)) and existing container boot
patterns; none is an owner ruling, and the owner may overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="CE-D1"></a>`CE-D1` | **Designer's decision (reversible by owner):** Implement as container-only boot step `export_chromium_executable_env` (`noMark: true`, `notDarwin` set, runs on session passes) after `export_podman_required_conf` in `internal/entrypoint/bootsteps.go`, rather than in `packs/chrome-devtools` or `flake.nix`. | 2026-12-10 | [§2.1](#21-container-only-entrypoint-boot-step-ce-d1) | No |
| <a id="CE-D2"></a>`CE-D2` | **Designer's decision (reversible by owner):** Probe `/run/yolo/packages/bin/chromium`, `/bin/chromium`, then `/usr/bin/chromium` via `os.Stat` requiring a regular executable file; quiet no-op when absent (minimal images). | 2026-12-10 | [§2.2](#22-candidate-probe-order-and-executable-check-ce-d2) | No |
| <a id="CE-D3"></a>`CE-D3` | **Designer's decision (reversible by owner):** Export both `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` and `PUPPETEER_EXECUTABLE_PATH` via `setEnvBoth` when Chromium is found. | 2026-12-10 | [§2.3](#23-variables-exported-ce-d3) | No |
| <a id="CE-D4"></a>`CE-D4` | **Designer's decision (reversible by owner):** Check each variable independently and never overwrite a non-empty existing value (no warning on override); skip `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD` and launch flags. | 2026-12-10 | [§2.4](#24-user-and-pack-override-precedence-ce-d4) | No |

---

## 5. Queue hand-off

### Add Chromium browser environment defaults to container boot

Container jails mount most of the home directory read-only while shipping Chromium in either the
baked image or the store-delivered package farm. Because Playwright and Puppeteer default to
looking for browsers under the read-only home cache, project scripts fail unless every repository
hardcodes a jail-specific browser path. Adding a container-only boot step that probes the
jail-delivered Chromium locations and exports standard Playwright and Puppeteer executable-path
defaults makes browser automation work out of the box while leaving minimal images, non-container
backends, and user-configured overrides untouched.

- **Outcomes:**
  - Export Playwright and Puppeteer Chromium executable-path defaults during container boot and
    attached session passes whenever Chromium is present in the store-delivered farm or image.
  - Preserve any user- or pack-supplied value for either variable independently, and export nothing
    when a container image has no Chromium binary.
  - Exclude the step from the macOS non-VM bootstrap and pin the boot-step ordering and behavior
    with unit tests.
- **Agent Details:**
  - **Ref:** [`docs/design/chromium-executable-env.md`](chromium-executable-env.md) (`CE-D1`–`CE-D4`).
  - **Where:** `internal/entrypoint/chromiumenv.go` (new), `internal/entrypoint/chromiumenv_test.go`
    (new), `internal/entrypoint/bootsteps.go`, `internal/entrypoint/bootstepwords.go`,
    `internal/entrypoint/bootsteps_test.go`.
  - **Verify:** `go test -short -timeout 120s ./internal/entrypoint`; assert baked `/bin/chromium`,
    store-delivered `/run/yolo/packages/bin/chromium` precedence over `/bin/chromium`,
    `/usr/bin/chromium` fallback, missing/directory/non-executable no-op, independent preservation
    of user-supplied `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` and `PUPPETEER_EXECUTABLE_PATH`,
    idempotency across session passes, `notDarwin` exclusion, and `bootSteps()` call-site pinning
    (`mustBootStep` + `isRun` + container order golden + perf-label golden unchanged).

<!-- tillr: item id="item-build-chromium-executable-env" seat="build" paths="internal/entrypoint/bootsteps.go,internal/entrypoint/bootstepwords.go,internal/entrypoint/bootsteps_test.go,internal/entrypoint/chromiumenv.go,internal/entrypoint/chromiumenv_test.go" from="item-idea-9d1bc0452c" prose="2" -->

- **c1:** `internal/entrypoint/chromiumenv.go` exports `PlaywrightChromiumExecutablePathEnv` (`PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH`), `PuppeteerExecutablePathEnv` (`PUPPETEER_EXECUTABLE_PATH`), and `ExportChromiumExecutableEnv(e *Env)` probing `filepath.Join(StorePackagesBin(), "chromium")`, `"/bin/chromium"`, and `"/usr/bin/chromium"` in order via `os.Stat` for an executable regular file (`CE-D2`, `CE-D3`).
- **c2:** When a candidate resolves, each variable is set via `setEnvBoth` only when `e.Getenv(name) == ""`; non-empty existing values are preserved independently with no warning, and absent/non-executable/directory candidates produce a quiet no-op (`CE-D2`, `CE-D3`, `CE-D4`).
- **c3:** `internal/entrypoint/bootsteps.go` wires `export_chromium_executable_env` (`run: exportChromiumExecutableEnvStep`, `noMark: true`, `notDarwin` reason, `notSessionPass: ""`) immediately after `export_podman_required_conf`, and `internal/entrypoint/bootstepwords.go` adds a plain-language `bootStepDoing` entry (`CE-D1`).
- **c4:** `internal/entrypoint/bootsteps_test.go` updates `TestTheContainerBootRunsItsStepsInOrder` while keeping `TestTheMacosUserBootRunsItsStepsInOrder` and `TestTheContainerPerfLogKeepsItsLabels` green (`CE-D1`).
- **c5:** `internal/entrypoint/chromiumenv_test.go` covers baked, store-delivered precedence, `/usr/bin/chromium` fallback, missing/directory/non-executable no-op, independent user overrides, idempotent re-runs, and a `bootSteps()` call-site pin (`mustBootStep` + `isRun`), passing `go test -short -timeout 120s ./internal/entrypoint` (`CE-D1`–`CE-D4`).
