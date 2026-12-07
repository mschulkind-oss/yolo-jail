---
title: "Provisioner sets — program needs, provisioner precedence, locator variables, and host CA trust"
status: accepted
stage: CURRENT
verified: 2026-12-07
verified_commit: e5d68043c
covers:
  - flake.nix
  - internal/catrust/catrust.go
  - internal/cli/apply.go
  - internal/cli/applyhostdepgate.go
  - internal/cli/applyhostdeps.go
  - internal/cli/check/check.go
  - internal/cli/check/packs.go
  - internal/cli/check/section_nix_probe.go
  - internal/cli/check/section_packageprofile.go
  - internal/cli/describe.go
  - internal/cli/hostfloor.go
  - internal/cli/internal.go
  - internal/cli/run/hostcatrust.go
  - internal/cli/run/hostfonts.go
  - internal/cli/run/packs.go
  - internal/config/inherit.go
  - internal/config/provisioners.go
  - internal/config/sharehostfonts.go
  - internal/darwinpkg/darwinpkg.go
  - internal/depcheck/depcheck.go
  - internal/entrypoint/catrust.go
  - internal/entrypoint/requires.go
  - internal/entrypoint/shims.go
  - internal/hostfloor/ensure.go
  - internal/hostfloor/floor.go
  - internal/hostfloor/provisioners.go
  - internal/installerbody/installerbody.go
  - internal/macosuser/cabundle.go
  - internal/macosuser/cagodebug.go
  - internal/macosuser/fontsconf.go
  - internal/notty/notty.go
  - internal/packdecl/contributes.go
  - internal/packdecl/kinds.go
  - internal/packdecl/packdecl.go
  - internal/packdecl/programneed.go
  - internal/packload/footprint.go
  - internal/packload/programneeds.go
  - internal/render/configkeys.go
tags: [packs, program, provisioning, nix, brew, host, guest, ca-trust, fonts, reference]
summary: "As-built reference for yolo-jail's provisioner model across jail, guest, and host notches: unified `program` kind (needs and providers, OQ-PS11/OQ-PS5/PS-D18/PS-D20), pack-first default precedence and user-scope `provisioners` override (PS-D9/PS-D11/PS-D12), detached vendor installers and body checks (PS-D1/PS-D4/PS-D6/PS-D7), flake-pinned nix closures in the host floor (PS-D2), non-container locator variables and `share_host_fonts` (OQ-NX4/OQ-NX8/OQ-NX9/PS-D5/PS-D19), and host CA trust import across every jail (OQ-PS14..OQ-PS16, PS-D10, PS-D14..PS-D17)."
---

# Provisioner sets — program needs, provisioner precedence, locator variables, and host CA trust

**Status:** Verified 2026-12-07 against `e5d68043c`. Graduated from `docs/design/provisioner-sets.md`
(which absorbed `noncontainer-nix-environment.md` on 2026-09-11).
BUILT: unified `program` kind ([`OQ-PS11`](#OQ-PS11), [`OQ-PS5`](#OQ-PS5), `PS-D18`, `PS-D20`); user-scope `provisioners`
precedence override at the host (`PS-D9`, `PS-D11`, `PS-D12`, `PS-D3`); `PS-D2` flake-pinned nix
closure into host floor entries (`PS-D13` retired); detached vendor installers (`PS-D1`, `PS-D7`),
download-check-run body check (`PS-D4`, `PS-D6`), and `detectManager` probing nix last (`PS-D8`);
`packages:` inertness at host ([`OQ-NX8`](#OQ-NX8)), `yolo check` nix daemon probe off macOS (`PS-D5`),
core locator rows ([`OQ-NX4`](#OQ-NX4): `PKG_CONFIG_PATH` `share/pkgconfig`, per-session `fonts.conf`), and
`share_host_fonts` with staged copy in separate-account mode ([`OQ-NX9`](#OQ-NX9), `PS-D19`); host CA trust
import across macos-user (System + login keychains + `SSL_CERT_FILE`, both modes) and container
jails ([`OQ-PS14`](#OQ-PS14)–[`OQ-PS16`](#OQ-PS16), `PS-D10`, `PS-D14`–`PS-D17`).
UNMEASURED on Mac hardware: a live TLS handshake through git, Node, uv, and a Go 1.27 client in
separate-account mode against a server signed by a real MDM / login-keychain CA (`PS-D14`–`PS-D17`,
items in [the Mac runbook](../plans/runbooks/macos-user-manual-checks.md)); macOS podman and
Apple Container keychain reads (`PS-D16`); and the `describe` provisioner-set summary and
non-host provisioner overrides remain unbuilt.

**Reads with:**
- [`../design/provisioner-evidence.md`](../design/provisioner-evidence.md) — the companion survey:
  ten-row provisioner inventory per notch, coverage matrix, nix resolver depth, and dated probe
  tables.
- [`program-delivery/README.md`](program-delivery/README.md) — jail-side delivery classes,
  evergreen updates, launchers, and receipts (this reference covers the environment/provisioner
  axis across jail, guest, and host notches).
- [`host-agent-environment.md`](host-agent-environment.md) — the host agent floor (`HP-DIR3`,
  `HP-DIR4`, `HP-D2`), launch PATH (`HE-DIR1`), and host readiness.
- [`pack-system.md`](pack-system.md) — pack manifest schema and `program` contribution rules.
- [`macos-user-provisioning.md`](macos-user-provisioning.md) and
  [`macos-user-nix-and-features.md`](macos-user-nix-and-features.md) — macos-user package floor,
  provisioning stage, and session env files.
- [`report-tiers.md`](report-tiers.md) — `--assert` dependency gate and report tiers.
- [`install-capture.md`](install-capture.md) — capture store recording and materialization.

---

## Model and five principles

yolo is a package manager whose **backends differ per environment**. A **provisioner** is a
mechanism that can make a binary present in an environment, together with whether yolo drives it
there. An environment's **provisioner set** is the provisioners it offers, and a provisioner's
**disposition** at a notch is one of **drives** (yolo runs it), **hints** (yolo prints its command
and manifest and stops), or **absent** (no code path).

Two earlier frames do not hold:
- *"Install vs presence"* describes only the check performed in a jail, not the cause; at the host
  both collapse to the same probe.
- *"yolo produces it vs something external produces it"* fails because `via: npm` drives an
  external package manager and `depcheck.presentAt` accepts any binary already on PATH regardless
  of provenance.

A declaration describes **what yolo would do if the binary were absent** — a claim about yolo's
capability in this environment. Five principles govern every ruling below:

- **P1.** *The environment and the user choose the provisioner; the pack declares the need.* A
  pack says what binary it needs and which recipes can produce it; who produces it is resolved
  where the binary runs ([`OQ-PS3`](#OQ-PS3)).
- **P2.** *A notch's provisioner choice does not propagate.* npm in a container jail is a fact
  about the jail; a user pinning an agent to Homebrew at the host does not affect any jail.
- **P3.** *Every provisioner an environment has is either driven or hinted out loud — never
  rendered and inert.*
- **P4.** *A default is platform-conditional*, because the environment includes the OS and its
  package manager (Homebrew covers six of six agent CLIs on macOS; apt covers none on Linux).
- **P5.** *There is no universally right answer, so yolo ships a good default plus a clean user
  override* ([`OQ-PS4`](#OQ-PS4)).

---

## Unified `program` kind: needs and providers

By owner ruling ([`OQ-PS11`](#OQ-PS11) and [`OQ-PS5`](#OQ-PS5), 2026-10-23), `program` and
`requires` collapsed into a single contribution kind named **`program`** — distinct from nix
`packages:` and every other term. The legacy `requires` kind is refused with its rewrite
(`retiredKinds` in `internal/packdecl/kinds.go`), with no transition period.

- **With a recipe (`via` set):** a provider entry that can install the binary (via `npm`,
  `installer`, or `source` fork build).
- **Without a recipe (`via` omitted):** a **program need** (`internal/packdecl/programneed.go`),
  carrying `bin` and optional `install_hints`.
- **Cross-pack satisfaction ([`OQ-PS5`](#OQ-PS5)):** a recipe-less `program` need in one selected
  pack is satisfied by any other selected pack whose `program` entry carries a recipe for the same
  binary name (and is published for the target platform). `ResolveProgramNeeds` and `ProvidedNeeds`
  in `internal/packload/programneeds.go` resolve this over the **selected packs only**, read by
  launch pre-flight (`internal/cli/run/packs.go`), `yolo check` (`internal/cli/check/packs.go`),
  and jail boot (`internal/entrypoint/requires.go`), each naming the providing pack.
- **One provider per program name ([`PS-D18`](#PS-D18)):** if two or more selected packs carry a
  recipe for the same binary name, launch, `yolo host apply`, and `yolo check` refuse, naming
  every provider and instructing the user to drop all but one from `packs`. A recipe-less need
  with no selected provider keeps presence-check + hint behavior.
- **One declaration per machine within a pack ([`PS-D20`](#PS-D20)):** within one pack, declaring
  both a recipe-less need and a recipe for the same binary is refused, as are two recipes whose
  `platforms` overlap (`validateProgramBins` in `internal/packdecl/contributes.go`). Disjoint
  `platforms` (for example, an installer on darwin and an npm package on linux) stay allowed.

---

## Provisioner precedence and the user override

### Default order: pack-first at every notch

By [`OQ-PS1`](#OQ-PS1), [`OQ-PS6`](#OQ-PS6), and [`HP-DIR4`](host-agent-environment.md#HP-DIR4),
yolo's default precedence puts **each pack's own recipe first at every notch**:

- **In a jail (container or `macos-user`):** the pack's own launcher and capture store. Agent CLIs
  are never pulled from nix by default (closing the absorbed [`OQ-7`](#OQ-PS6)).
- **At the host:** the [host agent floor](host-agent-environment.md#the-host-agent-floor) (`pack`
  provisioner: npm on the floor's official Node or captured vendor installer). Where the floor has
  no entry, `depcheck.Check` ranks the pack's own recipe first and the detected system manager's
  hint second.
- **Recipe-less `program` needs:** keep printing the detected system manager's hint.

The version-currency trade of leading with a system package manager (a distro or Homebrew package
moves on the manager's cadence rather than the vendor's evergreen updater) is an **accepted cost**
only when the user opts into it via their override ([`OQ-PS4`](#OQ-PS4)). The evergreen ruling in
[`program-delivery/evergreen-and-updates.md`](program-delivery/evergreen-and-updates.md) remains a
jail policy and does not constrain a user's host choice (P2).

### User-scope `provisioners` override (`PS-D9`, `PS-D11`, `PS-D12`, `PS-D3`)

The user-scope `provisioners` config key (`internal/config/provisioners.go`) lets a user override
precedence at the host:

- **`host` (advertised):** an ordered list of provisioner names (`pack`, `apt`, `dnf`, `pacman`,
  `brew`, `nix`). `brew` covers `brew-cask` hints as `hintFor` reads them.
- **`per_package` (unadvertised, documented in `yolo config-ref`):** a map of binary name to
  environment map to ordered list, replacing the environment's list for that binary.

Resolution rules (`internal/depcheck/depcheck.go`):
- **Re-ranks and never removes ([`PS-D11`](#PS-D11)):** resolution walks the user's list, then
  yolo's default (`pack`, then the detected manager), picking the first provisioner that is on the
  launch PATH and has a recipe/hint from the selected packs. A name covering nothing on this
  platform is skipped; an npm-only program under a brew-first order still keeps its own installer.
- **Runner-up preserved:** the runner-up of the other sort stays printed as the alternative
  (a manager after `pack`, or `pack` printed as *"or the pack's own installer"* after a ranked
  manager).
- **Refusals ([`PS-D3`](#PS-D3), [`PS-D11`](#PS-D11)):** validation refuses a non-object, unknown
  or repeated provisioner names, `"jail"` or any environment other than `"host"` (a jail never
  reads `provisioners`, and the key is excluded from inherited jail user scope), workspace-scope
  `provisioners`, a `per_package` binary no selected pack declares (when selection resolved
  whole), and a `per_package` provisioner no selected pack ships a recipe for (naming the
  `host_floor` opt-out route instead of accepting arbitrary user-named commands).
- **Host agent floor integration ([`PS-D12`](#PS-D12)):** the host agent floor IS the `pack`
  provisioner (`hostfloor.Outranker` in `internal/hostfloor/provisioners.go`). When `depcheck.Winner`
  gives a program to a system manager, the floor holds no entry for that program: `yolo host -- <agent>`
  runs the copy on the launch PATH (or stops naming the manager's install command and how to
  restore `pack` first), `yolo check-deps` and `yolo host apply` offer the manager's command, and
  under `host_management: "own"` the next `yolo host apply --assert` removes the floor's copy. A
  forked program (`via: "source"`) is never outranked by a system manager.

---

## Host dependency remedies, installer safety, and nix floor closures

- **Confirm-gated driving and written manifests ([`OQ-PS2`](#OQ-PS2)):** `yolo check-deps` writes
  the host manifest (`~/.config/yolo/Brewfile` and kin) without executing installs.
  `yolo host apply --assert` runs its dependency gate (`internal/cli/applyhostdepgate.go`),
  offering missing programs behind one confirm prompt listing exact commands; a decline is fatal
  under `--assert`, and no TTY degrades to print-only. No system-manager command ever runs without
  confirmation.
- **`detectManager` probes `nix` last ([`PS-D8`](#PS-D8)):** `detectManager` (`internal/depcheck`)
  probes `nix` on PATH like every other manager and returns `depcheck.NoManager` when none is
  found (never returning `nix` by elimination). With no manager, a pack's own installer still
  leads with no manager alternative, and a hint-only need reports no known package manager on PATH.
- **Helping users install nix ([`OQ-PS9`](#OQ-PS9)):** yes in principle, not built now. Because
  nix is not a default host provisioner, an installer helper would serve `yolo check`'s nix
  requirement rather than agent needs, and installing nix is a machine-wide daemon + store
  elevation class that cannot be cleanly undone.
- **Vendor installers run with no controlling terminal ([`PS-D1`](#PS-D1), [`PS-D7`](#PS-D7)):**
  every vendor installer yolo runs receives no controlling terminal and `/dev/null` stdin — in the
  capture jail, in jail launchers via `yolo internal no-terminal` (`internal/notty/notty.go`), and
  in the host dependency gate. System-manager hints keep the terminal so `sudo` can prompt.
  `yolo internal no-terminal` forwards `SIGINT`/`SIGTERM`/`SIGHUP` to the child and exits with
  that signal (`notty.WrapperExit`) so bash/gate callers stop cleanly on Ctrl-C (narrowed for
  in-jail launch updates by [`OQ-PD22`](program-delivery/rulings.md#OQ-PD22)). Launchers probe
  `yolo internal no-terminal -- true` first so older `yolo` binaries degrade to `/dev/null` stdin
  with a one-line notice.
- **Installer body check at the host gate ([`PS-D4`](#PS-D4), [`PS-D6`](#PS-D6)):** a
  `via: installer` remedy is printed and executed as a download-check-run command (fetch to a
  temp file, run `yolo internal installer-check` to refuse HTML, binaries, or non-text bytes
  naming the URL, then execute). The Go implementation (`internal/installerbody`) and the jail
  launcher's shell `_installer_body_kind` are held to one shared fixture table
  (`installerbody.Fixtures`) by a parity test.
- **Flake-pinned nix closure in the host floor ([`PS-D2`](#PS-D2), [`OQ-PS10`](#OQ-PS10)):** when
  a user's `provisioners` order ranks `nix` above `pack` for an agent, yolo builds a closure
  pinned by its own `flake.lock` via `darwinpkg.MaterializeAt` into that program's host floor
  entry (`hostfloor.NixRecipeFor`, `installFromNix` in `internal/hostfloor/floor.go` and
  `ensure.go`), GC-rooted inside the host prefix with no `nix profile` created. (The temporary
  hold warning `PS-D13` / `provisionersNixWarning` is retired.)

---

## Non-container nix: locator variables, `packages:` at host, daemon probes, and host fonts

- **System-neutral nix mechanism (`N2`, [`OQ-NX2`](#OQ-NX2), [`OQ-NX6`](#OQ-NX6)):**
  `flake.nix` exposes `yoloNoncontainerPackages` / `yoloUnavailablePackages` via `NativeSystem()`,
  GC-roots realized profiles via `--out-link` at `build/package-roots/packages` (outside `prune`'s
  image roots), and warns-and-skips unfree attributes via `meta.available` without ever setting
  `allowUnfree` for the user.
- **`packages:` at the host ([`OQ-NX8`](#OQ-NX8), [`HP-DIR3`](host-agent-environment.md#HP-DIR3)):**
  `packages:` is a project dependency and is permanently inert at the host, whatever the runtime
  setting. `yolo check` (`internal/cli/check/section_packageprofile.go`), `yolo describe`
  (`internal/cli/describe.go`), and `yolo host apply` (`internal/cli/apply.go`) all report it as
  inert by design at info level (keeping WARN for a Linux `guest` notch, which has no package
  layer yet). `internal/render/configkeys.go` classifies `packages` as `KeyNotApplicable` at the
  host.
- **Declared packages shadowing system commands ([`OQ-NX5`](#OQ-NX5)):** yolo's claim is "no
  undeclared pollution" and it builds no shadowing warner. yolo's own macos-user floor stays
  BSD-clean ([`OQ-P2`](macos-user-provisioning.md#why-it-is-this-way)); a user who explicitly
  declares a GNU tool such as `gnugrep` in `packages:` gets it on PATH.
- **`yolo check` nix probes off macOS ([`PS-D5`](#PS-D5), [`OQ-NX9`](#OQ-NX9) nix half):**
  `sectionPackageProfile` runs wherever `PrimBakedImage` is absent (`internal/cli/check/check.go`).
  The nix daemon connectivity probe (`nix store info` in `section_nix_probe.go`) runs on every OS
  where `nix` is found (with that OS's restart remedy, e.g. `sudo systemctl restart nix-daemon` on
  Linux), skipping only inside a container jail whose launch mounted no host nix daemon. The
  trusted-user verdict, extra-platforms, and Linux-builder checks remain macOS-only.
- **Core locator rows on non-container notches ([`OQ-NX4`](#OQ-NX4)):** core ships the scoped
  built-in rows rather than a pack/user locator extension point:
  - `PKG_CONFIG_PATH` includes both `lib/pkgconfig` and `share/pkgconfig` when present
    (`internal/darwinpkg/darwinpkg.go`).
  - Per-session `fonts.conf` (`internal/macosuser/fontsconf.go`) written beside the session env
    file, pointing `FONTCONFIG_FILE` and `FONTCONFIG_PATH` at it, explicitly including
    `<fontconfig.out>/etc/fonts/conf.d` (because nixpkgs builds fontconfig with
    `--sysconfdir=/etc`), listing `/System/Library/Fonts`, `/Library/Fonts`, the newest
    `/System/Library/Assets{,V2}/com_apple_MobileAsset_Font*` directory, and
    `<profile>/share/fonts`, and setting `~/.cache/fontconfig` as the writable cache dir.
  - Certificate trust rows (see [Host CA trust across every jail](#host-ca-trust-across-every-jail)).
  - No `TZDIR` or `LD_LIBRARY_PATH` row on macOS (unneeded there).
- **Host fonts and `share_host_fonts` ([`OQ-NX4`](#OQ-NX4), [`OQ-NX9`](#OQ-NX9), [`PS-D19`](#PS-D19)):**
  - Run-as-you mode (`seatbelt-self`) always reads and lists `~/Library/Fonts` in `fonts.conf`.
  - Container jails and separate-account mode (`seatbelt-yolo-account`) do not share the user's
    own fonts by default. Setting user-scope `share_host_fonts = true`
    (`internal/config/sharehostfonts.go`) opts in and discloses the share at launch:
    - Container jails bind-mount the user's font directory read-only (`internal/cli/run/hostfonts.go`).
    - Separate-account mode copies readable files from `~/Library/Fonts` (never following symlinks)
      into a content-addressed directory under `/Users/Shared/yolo-staged/fonts/<digest>` (0700 with
      one inheriting read ACE for `_yolojail`, atomic rename via `.new-*`, removed on opt-out) via
      `macosuser.stageFontCopy`, never granting `_yolojail` access into the user's home
      ([`PS-D19`](#PS-D19)).

---

## Host CA trust across every jail

By owner ruling ([`OQ-PS14`](#OQ-PS14), [`OQ-PS15`](#OQ-PS15), [`OQ-PS16`](#OQ-PS16), 2026-10-23),
**every jail imports the host's trusted certificate authorities** fresh at each launch and names
them with their source. Keychains stay denied to every macOS sandbox; yolo reads them on the host
as the invoking user and hands the jail a composed PEM bundle file.

### `macos-user` (`PS-D10`, `PS-D14`, `PS-D15`, `PS-D17`)

- **Host trust sources (`internal/macosuser/cabundle.go`, `internal/catrust/catrust.go`):**
  1. `/Library/Keychains/System.keychain` (`security find-certificate -a -p`, no sudo).
  2. `~/Library/Keychains/login.keychain-db` (`security find-certificate -a -p <path>`, no stdin,
     15s deadline). Merged System-first; filtered to unexpired CAs with absent/TLS-server/any EKU
     that `security verify-cert -l -L -R offline -p ssl` accepts.
  3. The bundle named by the launching user's `SSL_CERT_FILE` (when set), adding any in-date
     certificates not already in the profile roots or keychains (`ReadSSLCertFileTrust`).
- **Per-session files and variables:** writes `<session>.ca-bundle.crt` (profile roots + kept
  host CAs) and `<session>.extra-ca.pem` (kept extras alone, when non-empty) beside the session
  env file, swept when the session ends.
  - `NIX_SSL_CERT_FILE`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`, `GIT_SSL_CAINFO`
    all point at the bundle (or profile roots when nothing was added). If the launch's own env
    layers (`env_sources`, profile, pack) set any of the five, **all five** take that value and
    no session bundle is written (avoiding tool-specific vars overriding a user's `SSL_CERT_FILE`).
  - `NODE_EXTRA_CA_CERTS` points at `<session>.extra-ca.pem` when non-empty and unset by layers.
- **Mode split ([`PS-D15`](#PS-D15)):** in `self` mode, files are written as the user with no
  sudo/ACL and read by exact path; Seatbelt reaches `com.apple.trustd.agent` only (`com.apple.trustd`
  system daemon is **not** allowed unless a Mac measurement proves it required). In
  separate-account mode, files are written with one read ACE for `_yolojail`.
- **Go TLS trust in separate-account mode ([`PS-D17`](#PS-D17)):** when running as the separate
  account with `SSL_CERT_FILE` pointing at the session bundle, `internal/macosuser/cagodebug.go`
  appends `x509sslcertoverrideplatform=1` to `GODEBUG` (preserving existing entries and respecting
  any explicit user value), so Go 1.27+ programs verify against the session bundle instead of the
  sandbox account's empty login keychain. No keychain is written and no GUI prompt is raised.
- **Failures narrow, never refuse:** an unreadable or locked login keychain prints one note with
  `security unlock-keychain` and continues with System CAs; an unreadable System keychain warns
  naming `env_sources` and falls back to profile roots.

### Container jails (`PS-D16`)

- **Host read (`internal/cli/run/hostcatrust.go`):** on Linux, reads `SSL_CERT_FILE` if set, else
  the first readable file in Go's `root_linux` list (every parseable in-date cert is kept). On
  macOS, reads System + login keychains + `SSL_CERT_FILE` via the same helpers. Applies to
  **sealed builds** too (`internal/cli/run/seal.go`), because CA certificates are public and
  required behind inspecting proxies.
- **Delivery:** writes one labelled PEM file and mounts it read-only at `/run/yolo-host-ca.pem`
  (podman) or copies it to `~/.config/yolo-host-ca.pem` (Apple Container), named by
  `YOLO_HOST_CA_FILE`.
- **Boot composition (`internal/entrypoint/catrust.go`, `generate_ca_bundle`):** joins the image's
  public roots, host certs not already in the image, and loophole CAs into `~/.yolo-ca-bundle.crt`,
  and writes everything beyond the public roots (plus any user `NODE_EXTRA_CA_CERTS` file,
  appended rather than replacing loophole CAs) into one file `~/.config/yolo-extra-ca.pem` for
  `NODE_EXTRA_CA_CERTS`. Reads user env file overrides so a user's bundle wins for all five
  variables, exports them, and writes `~/.config/yolo-ca-env.sh` sourced by jail shells.

---

## Recorded Mac measurements (M1–M5) and unmeasured checks

Five hardware measurements ran on 2026-09-11 on an Apple Silicon Mac (raw commands and output
live in git history at `mac-provisioner-measurements.md`, deleted 2026-10-16):

- **M1 — guest `program` provisioners:** three `via: installer` packs installed and ran; both
  `via: npm` packs failed loudly with `npm: command not found` (`⚠ <bin> not available`, exit 1)
  before `nodejs_24` was added to `darwinpkg.FloorNames()`. Also revealed that vendor installers
  reach past their prefix: codex prompted on `/dev/tty` (opening [`OQ-PS8`](#OQ-PS8) / `PS-D1`) and another
  prepended to login rc files.
- **M2 — generated Brewfile runnable:** `brew bundle check --verbose` parsed the generated
  `Brewfile` including `brew-cask` lines and reported per-entry misses without syntax errors
  (precondition for [`OQ-PS2`](#OQ-PS2)).
- **M3 — darwin `unfree` refusal and `nix profile`:** the `unfree` refusal is real on darwin,
  and the opt-in requires `--impure` (not just an env var). `nix profile --profile <dir>` works
  but tracks the channel tarball rather than yolo's `flake.lock`, and unfree attrs build locally.
- **M4 — capture recording on hardware:** capture's recording half worked end to end on macOS in
  one pass needing only `curl` and `bash`.
- **M5 — darwin `..` resolution:** darwin resolves `..` physically like Linux, confirming
  [`macos-user-home-tiers.md`](macos-user-home-tiers.md#the-mirror-and-the-relative-credential-link-it-exists-for)'s
  sidecar mirror.

**Remaining Mac hardware confirmations** (tracked in [`../plans/roadmap.md`](../plans/roadmap.md)
and [`../plans/runbooks/macos-user-manual-checks.md`](../plans/runbooks/macos-user-manual-checks.md)):
- Live TLS handshake through `git`, Node, `uv`, and a Go 1.27 client (`gh`) in separate-account
  mode against a server signed by a real MDM / login-keychain CA (`PS-D14`, `PS-D15`, `PS-D17`;
  `TestMacosUserTrustsSystemKeychainCA` and `TestTheLoginKeychainReadNeverWaitsOnAPrompt` passed
  on a Mac with a real Jamf MDM CA on 2026-10-23, checking variables, files, and disclosure).
- `com.apple.trustd` check `a4t` in `docs/plans/runbooks/macos-user-model-prototype/run-checks.sh`
  (`PS-D15`).
- Keychain read on a macOS podman or Apple Container host (`PS-D16`), and Determinate /
  nix-darwin `/etc/zshenv` variable persistence.

---

## Decision Ledger

All settled rulings and implementation decisions from `provisioner-sets.md` (including `NX`-prefixed
rulings inherited from the retired `noncontainer-nix-environment.md`). Owner rulings are marked as
owner/maintainer rulings; implementation decisions are marked as reversible implementation choices.

| ID | Ruling / Decision | Date | Built / Evidence |
| :--- | :--- | :--- | :--- |
| <a id="OQ-PS1"></a>[`OQ-PS1`](#OQ-PS1) | **Owner ruling:** the user's nix serves an agent need at the host only when the user's override ranks it up ([`OQ-PS7`](#OQ-PS7)), never by default; the host floor's default source is each agent's official installer, captured ([`OQ-HP3`](host-agent-environment.md#OQ-HP3)). `packages:` gets no host caller (`HP-DIR3`). | 2026-09-29 | Built via `PS-D2`, `PS-D11`, `PS-D12` |
| <a id="OQ-PS2"></a>[`OQ-PS2`](#OQ-PS2) | **Owner ruling:** yolo drives the winning host provisioner behind a confirm prompt, keeping the written manifest (`Brewfile` and kin) as the floor. (`yolo host apply --assert`'s dependency gate shipped `f94b2c97`; elevation-class batching closed as not owed by [`OQ-EM1`](what-yolo-is.md#why-its-this-way).) | 2026-09-11 | `internal/cli/applyhostdepgate.go` |
| <a id="OQ-PS3"></a>[`OQ-PS3`](#OQ-PS3) | **Owner ruling:** a pack declares a **need** plus the recipes that can produce it; the environment and precedence order resolve it (P1 turned into a contract). Custom builds are a recipe kind, not a selector. | 2026-09-11 | `internal/packdecl`, `internal/depcheck` |
| <a id="OQ-PS4"></a>[`OQ-PS4`](#OQ-PS4) | **Owner ruling:** yolo ships a default precedence order, overridden by user config (P5). Leading with a system manager's version cadence is an accepted cost for a user who configures it. | 2026-09-11 | `internal/config/provisioners.go` |
| <a id="OQ-PS5"></a>[`OQ-PS5`](#OQ-PS5) | **Owner ruling:** keep **`program`** as the unified kind name (distinct from nix `packages:`). A recipe-less `program` need in one pack is satisfied by any other selected pack's `program` entry carrying a recipe for the same binary name. | 2026-10-23 | `internal/packload/programneeds.go`, `internal/cli/run/packs.go`, `internal/cli/check/packs.go`, `internal/entrypoint/requires.go` |
| <a id="OQ-PS6"></a>[`OQ-PS6`](#OQ-PS6) | **Answered by [`OQ-PS1`](#OQ-PS1) + `HP-DIR4`:** the default order puts each pack's own recipe first at every notch (host agent floor at host; launcher + capture store in a jail, never nix for an agent CLI, answering absorbed [`OQ-7`](#OQ-PS6) no). | 2026-09-30 | `internal/depcheck/depcheck.go` |
| <a id="OQ-PS7"></a>[`OQ-PS7`](#OQ-PS7) | **Owner ruling (recorded as [`PS-D9`](#PS-D9)):** one per-environment ordered provisioner list (`host`) is the advertised surface, plus an unadvertised per-package override (`per_package`). | 2026-10-05 | Built as `PS-D11` |
| <a id="OQ-PS8"></a>[`OQ-PS8`](#OQ-PS8) | **Implementation decision ([`PS-D1`](#PS-D1)):** core runs every vendor installer with no controlling terminal and `/dev/null` stdin; no per-recipe env field is added for non-interactivity. | 2026-09-30 | Built as `PS-D1`, `PS-D7` |
| <a id="OQ-PS9"></a>[`OQ-PS9`](#OQ-PS9) | **Owner reframe, narrowed by [`OQ-PS1`](#OQ-PS1):** helping a user install nix is yes in principle, not now; serves `yolo check`'s nix requirement rather than default agent needs. | 2026-09-30 | Deferred; `detectManager` bug fixed in `PS-D8` |
| <a id="OQ-PS10"></a>[`OQ-PS10`](#OQ-PS10) | **Implementation decision ([`PS-D2`](#PS-D2)):** when the user's override ranks nix above `pack`, build a `flake.lock`-pinned closure into the program's host floor entry, GC-rooted inside the host prefix, with no `nix profile`. | 2026-09-30 | Built as `PS-D2` |
| <a id="OQ-PS11"></a>[`OQ-PS11`](#OQ-PS11) | **Owner ruling:** collapse `program` and `requires` into one kind with no transition period; the `requires` kind is refused with its rewrite. | 2026-10-23 | `internal/packdecl/kinds.go`, `programneed.go`, `contributes.go` |
| <a id="OQ-PS12"></a>[`OQ-PS12`](#OQ-PS12) | **Implementation decision ([`PS-D3`](#PS-D3)):** `provisioners` re-ranks recipes declared by selected packs and refuses recipes no selected pack ships. | 2026-09-30 | Built as `PS-D3` / `PS-D11` |
| <a id="OQ-PS13"></a>[`OQ-PS13`](#OQ-PS13) | **Implementation decision ([`PS-D4`](#PS-D4)):** the host dependency gate prints and runs a download-check-run command for `via: installer` remedies. | 2026-09-30 | Built as `PS-D4`, `PS-D6` |
| <a id="OQ-PS14"></a>[`OQ-PS14`](#OQ-PS14) | **Owner ruling:** every jail imports the host's trusted CAs fresh at launch as a bundle file (keychains stay denied to macOS sandboxes). | 2026-10-23 | Built as `PS-D10`, `PS-D15`, `PS-D16` |
| <a id="OQ-PS15"></a>[`OQ-PS15`](#OQ-PS15) | **Owner ruling:** on macOS, also export CAs trusted for TLS in the invoking user's login keychain, in both `macos-user` modes (no opt-in key). | 2026-10-23 | Built as `PS-D14`, `PS-D15` |
| <a id="OQ-PS16"></a>[`OQ-PS16`](#OQ-PS16) | **Owner ruling:** in separate-account mode, Go programs that ask macOS for trust also trust the login keychain's CAs. | 2026-10-23 | Built as `PS-D17` |
| <a id="OQ-NX1"></a>[`OQ-NX1`](#OQ-NX1) / `N3` | **Answered by events:** the host notch is a place agents run (`yolo host -- <cmd>` with composed launch env, `d546e9e1`, `e23df4aa`). | 2026-09-02 | Shipped |
| <a id="OQ-NX2"></a>[`OQ-NX2`](#OQ-NX2) / `N1` | **Owner ruling:** GC-root the realized non-container profile via `--out-link` at `build/package-roots/packages` (outside `prune`'s image roots). | 2026-08-05 | Shipped `23cee7a6` |
| <a id="OQ-NX4"></a>[`OQ-NX4`](#OQ-NX4) | **Owner ruling:** core locator rows only (`PKG_CONFIG_PATH` including `share/pkgconfig`, per-session `fonts.conf`, CA bundle); no pack kind or `packages:` env field for now. Run-as-you mode always gets `~/Library/Fonts`; separate-account and container jails do not by default. | 2026-10-23 | `internal/darwinpkg/darwinpkg.go`, `internal/macosuser/fontsconf.go`, `cabundle.go` |
| <a id="OQ-NX5"></a>[`OQ-NX5`](#OQ-NX5) | **Owner ruling:** the claim for declared `packages:` is "no undeclared pollution"; yolo builds no system-command shadowing warner. | 2026-09-29 | No warner built |
| <a id="OQ-NX6"></a>[`OQ-NX6`](#OQ-NX6) | **Owner ruling:** warn-and-skip unfree `packages:` attrs via `meta.available`; never set `allowUnfree` for the user. | 2026-08-02 | Shipped `e40df9f1` |
| <a id="OQ-NX8"></a>[`OQ-NX8`](#OQ-NX8) | **Owner ruling:** at the host, `packages:` is reported inert by design at info level whatever the runtime setting (`HP-DIR3`). | 2026-10-23 | `section_packageprofile.go`, `describe.go`, `apply.go`, `configkeys.go` |
| <a id="OQ-NX9"></a>[`OQ-NX9`](#OQ-NX9) | **Two rulings under one ID:** (1) *Nix probes off macOS* — decided as [`PS-D5`](#PS-D5) (2026-09-30): daemon connectivity probe runs on every OS where `nix` is found; trusted-user/builder checks stay macOS-only. (2) *Host fonts opt-in* — owner ruling (2026-10-23): build `share_host_fonts` now for separate-account mode and container jails. | 2026-09-30 · 2026-10-23 | `PS-D5`; `sharehostfonts.go`, `hostfonts.go`, `PS-D19` |
| <a id="N2"></a>`N2` | **Owner ruling:** the non-container nix mechanism is per-system (`yoloNoncontainerPackages` / `yoloUnavailablePackages` / `NativeSystem()`), not `yoloHostPackages`. | 2026-08-05 | Shipped `11f8bb72` |
| <a id="PS-D1"></a>`PS-D1` | *Implementation decision (reversible, answering [`OQ-PS8`](#OQ-PS8)):* every vendor installer yolo runs gets no controlling terminal and `/dev/null` stdin (capture jail, jail launchers via `yolo internal no-terminal`, host dependency gate). System-manager hints keep the terminal for `sudo`. | 2026-09-30 | `internal/notty/notty.go`, `shims.go`, `applyhostdepgate.go` |
| <a id="PS-D2"></a>`PS-D2` | *Implementation decision (reversible, answering [`OQ-PS10`](#OQ-PS10)):* when `provisioners` ranks `nix` above `pack` for an agent, build a `flake.lock`-pinned closure via `darwinpkg.MaterializeAt` into the program's host floor entry, GC-rooted inside the host prefix, with no `nix profile`. | 2026-09-30 | `internal/hostfloor/provisioners.go`, `floor.go`, `ensure.go`, `internal/cli/hostfloor.go` |
| <a id="PS-D3"></a>`PS-D3` | *Implementation decision (reversible, answering [`OQ-PS12`](#OQ-PS12)):* `provisioners` re-ranks recipes selected packs declare and refuses recipes no selected pack ships, naming the `host_floor` opt-out route. | 2026-09-30 | `internal/config/provisioners.go`, `internal/depcheck/depcheck.go` |
| <a id="PS-D4"></a>`PS-D4` | *Implementation decision (reversible, answering [`OQ-PS13`](#OQ-PS13)):* a `via: installer` remedy at the host gate prints and runs a download-check-run command (`yolo internal installer-check`). | 2026-09-30 | `packdecl.InstallerRemedy`, `internal/cli/internal.go`, `applyhostdepgate.go` |
| <a id="PS-D5"></a>`PS-D5` | *Implementation decision (reversible, answering [`OQ-NX9`](#OQ-NX9) nix half):* `yolo check`'s `nix store info` daemon probe runs on every OS where `nix` is found (skipping inside container jails with no mounted host nix daemon); trusted-user and builder lines stay macOS-only. | 2026-09-30 | `internal/cli/check/section_nix_probe.go` |
| <a id="PS-D6"></a>`PS-D6` | *Implementation decision (reversible, inside `PS-D4`):* keep two installer body-check implementations — shell `_installer_body_kind` in launchers and Go `internal/installerbody` for `yolo internal installer-check` — pinned to one shared `installerbody.Fixtures` table by parity test. | 2026-09-30 | `internal/installerbody/installerbody.go`, `internal/entrypoint/shims.go` |
| <a id="PS-D7"></a>`PS-D7` | *Implementation decision (reversible, inside `PS-D1`):* jail launchers probe `yolo internal no-terminal -- true` first (degrading to `/dev/null` stdin with a notice if absent), forward signals, and exit with the forwarded signal (`notty.WrapperExit` / `notty.Stopped`). Narrowed 2026-10-01 by [`OQ-PD22`](program-delivery/rulings.md#OQ-PD22) for in-jail launch updates. | 2026-09-30 · narrowed 2026-10-01 | `internal/notty/notty.go`, `shims.go`, `applyhostdepgate.go` |
| <a id="PS-D8"></a>`PS-D8` | *Implementation decision (reversible):* `detectManager` probes `nix` last on PATH like every other manager and returns `depcheck.NoManager` when none is found, rather than returning `nix` by elimination. | 2026-09-30 | `internal/depcheck/depcheck.go` |
| <a id="PS-D9"></a>`PS-D9` | **Owner ruling ([`OQ-PS7`](#OQ-PS7) A):** one ordered provisioner list per environment (`host`) is the advertised surface, plus an unadvertised `per_package` override. | 2026-10-05 | Built as `PS-D11` |
| <a id="PS-D10"></a>`PS-D10` | *Implementation decision (reversible, under 2026-10-04 delegation; widened by [`OQ-PS14`](#OQ-PS14)/[`OQ-PS15`](#OQ-PS15) into `PS-D14`–`PS-D16`):* `macos-user` exports System keychain TLS CAs at launch into per-session `<session>.ca-bundle.crt` and `<session>.extra-ca.pem`, discloses them, and lets any user env-layer override of one CA var win for all five. | 2026-10-04 | `internal/macosuser/cabundle.go` |
| <a id="PS-D11"></a>`PS-D11` | *Implementation decision (reversible, building `PS-D9`):* user-scope `provisioners` key (`host` list + unadvertised `per_package` map) re-ranks recipes selected packs ship for `yolo check-deps`, `yolo host apply`, and the host floor; never removes recipes, refuses unknown/duplicate/non-host/workspace spellings. | 2026-10-06 | `internal/config/provisioners.go`, `internal/depcheck/depcheck.go`, `internal/cli/applyhostdeps.go` |
| <a id="PS-D12"></a>`PS-D12` | *Implementation decision (reversible, inside `PS-D11`):* the host agent floor is the `pack` provisioner; when `depcheck.Winner` ranks a manager first, the program has no floor entry (`hostfloor.Outranker`) and `yolo host -- <agent>` uses PATH (or names the manager's install). Forks are never outranked. | 2026-10-06 | `internal/hostfloor/provisioners.go`, `internal/cli/hostfloor.go` |
| <a id="PS-D13"></a>`PS-D13` | *Retired implementation decision:* temporary `provisionersNixWarning` while `PS-D2` was unbuilt; removed when `PS-D2` landed. | 2026-10-06 | Retired in `internal/config/provisioners.go` |
| <a id="PS-D14"></a>`PS-D14` | *Implementation decision (reversible, building [`OQ-PS15`](#OQ-PS15)):* `macos-user` in both modes also exports `~/Library/Keychains/login.keychain-db` TLS CAs (no stdin, 15s deadline), merged System-first with source attribution; locked/missing login keychain narrows with a note and continues. | 2026-10-23 | `internal/macosuser/cabundle.go`, `real.go`, `internal/catrust/catrust.go` |
| <a id="PS-D15"></a>`PS-D15` | *Implementation decision (reversible, building [`OQ-PS15`](#OQ-PS15) "both modes"):* `self` mode writes CA files as the user with no sudo/ACL and reads them by exact path; Seatbelt allows `com.apple.trustd.agent` only and **not** `com.apple.trustd`. | 2026-10-23 | `internal/macosuser/cabundle.go`, `cabundle_test.go` |
| <a id="PS-D16"></a>`PS-D16` | *Implementation decision (reversible, building [`OQ-PS14`](#OQ-PS14) "in general"):* every container jail (podman, Apple Container, sealed builds included) imports the host's CAs (`SSL_CERT_FILE` / `root_linux` on Linux; System + login keychains + `SSL_CERT_FILE` on macOS) via `YOLO_HOST_CA_FILE`, composed at boot with image roots and loophole CAs into `~/.yolo-ca-bundle.crt` and one `~/.config/yolo-extra-ca.pem` (`NODE_EXTRA_CA_CERTS`), with user bundle override winning for all five vars. | 2026-10-23 | `internal/cli/run/hostcatrust.go`, `internal/entrypoint/catrust.go`, `internal/catrust/catrust.go` |
| <a id="PS-D17"></a>`PS-D17` | *Implementation decision (reversible, building [`OQ-PS16`](#OQ-PS16)):* in separate-account mode when `SSL_CERT_FILE` names the session bundle, append `x509sslcertoverrideplatform=1` to `GODEBUG` so Go 1.27+ programs verify against the session bundle without touching keychains or raising GUI prompts. | 2026-10-23 | `internal/macosuser/cagodebug.go`, `cabundle.go` |
| <a id="PS-D18"></a>`PS-D18` | *Implementation decision (reversible, inside [`OQ-PS5`](#OQ-PS5)):* one provider per program name in a launch; two or more selected packs with recipes for the same binary are refused at launch, `yolo host apply`, and `yolo check`. | 2026-10-23 | `internal/packload/programneeds.go`, `packs.go`, `apply.go` |
| <a id="PS-D19"></a>`PS-D19` | *Implementation decision (reversible, inside [`OQ-NX9`](#OQ-NX9) fonts):* with `share_host_fonts` on in separate-account mode, yolo copies readable files of `~/Library/Fonts` (no symlinks) into `/Users/Shared/yolo-staged/fonts/<digest>` (0700 + `_yolojail` read ACE), never granting `_yolojail` access to the user's home. | 2026-10-23 | `macosuser.stageFontCopy` |
| <a id="PS-D20"></a>`PS-D20` | *Implementation decision (reversible, inside [`OQ-PS11`](#OQ-PS11)):* one pack declares a program once per machine (`validateProgramBins` refuses a need beside a recipe or overlapping `platforms` for the same bin within one pack). | 2026-10-23 | `internal/packdecl/contributes.go` |

---

## Retired alternatives

Recorded so settled forks are not re-proposed:

- **Per-notch `via` in pack manifests (`via: {jail: npm, host: brew}`):** rejected (P1, P4, P5 — a
  pack author cannot know the user's distro or preference).
- **Rename `program` to `package`:** rejected ([`OQ-PS5`](#OQ-PS5) — `program` stays distinct from nix
  `packages:`).
- **Agent CLIs from nix in the jail:** rejected ([`OQ-PS6`](#OQ-PS6) / absorbed [`OQ-7`](#OQ-PS6) — freshness and
  evergreen jail policy).
- **Yolo-owned mutable `nix profile` at the host:** not built (`PS-D2` — host floor already
  provides stable paths and rollback; `flake.lock`-pinned closures avoid channel drift).
- **`security add-trusted-cert` in separate-account mode:** rejected (`PS-D17` — user-domain
  writes require GUI authentication; admin-domain writes require root and are machine-wide).
