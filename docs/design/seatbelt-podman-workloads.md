---
title: "macOS Seatbelt Podman Workloads (`yolo-workloads` machine)"
date: 2026-12-18
status: accepted
stage: DECIDED
next: "Execute Task pmw4 in seatbelt-podman-workloads-plan.md, then mark PMW-D5 built and advance stage to BUILT"
tags: [design, macos, seatbelt, podman, loopholes, security]
summary: "Gives macOS seatbelt-self jails a safe, opt-in way to run rootless Linux containers (such as MSSQL/Oracle via wharf) using a dedicated zero-host-mount Podman machine (`yolo-workloads`) auto-created on first launch and verified on every launch."
vantage:
  status-chip: true
---

# macOS Seatbelt Podman Workloads (`yolo-workloads` machine)

**Status:** 2026-12-20. Decided (all owner rulings settled); Tasks `pmw1`–`pmw3` built (`6fdb9f9de`, `cfbdd0534`, `da0f5a747`), Task `pmw4` (`yolo check`, `yolo stores`, and setup reference docs) pending. Originated from `YOLO-JAIL-123-seatbelt-podman-machine-loophole`.

> **In short.** When a workspace requests and the user allows the opt-in `podman-workloads`
> pack/loophole on macOS (`seatbelt-self`), `yolo` auto-creates and starts a dedicated `applehv`
> Podman machine (`yolo-workloads`, Rosetta enabled for `linux/amd64` workloads) with **zero host
> virtiofs mounts** (`--volume ""`). On every launch, `yolo` inspects the machine to prove zero
> host mounts exist before emitting a single Seatbelt `(allow network-outbound (remote unix-socket
> (path-literal ...)))` rule for that VM's API socket, setting `CONTAINER_HOST`, and exposing
> `podman` on the jail `PATH`.

**Why it matters.** Workloads like `wharf` (owned MSSQL and Oracle database containers) only need
named volumes, `--env-file`, `podman cp`, `exec`, `logs`, `inspect`, and localhost port
publishing — zero host bind mounts. Today `seatbelt-self` blocks host Podman sockets because the
host's default `podman-machine-default` mounts `/Users/<user>` over virtiofs (which would be a
full jail escape).

**Reads with:** [`seatbelt-podman-workloads-plan.md`](seatbelt-podman-workloads-plan.md),
[`loophole-system.md`](../reference/loophole-system.md),
[`seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go) (`NixDaemonSocket` socket allowlist
and default `/var/run/podman/podman.sock` deny rules),
[`happy-path-principle.md`](../reference/happy-path-principle.md).

---

## 1. Security Model & Trust Boundaries

1. **Zero host-filesystem exposure (hard-enforced on every launch, [`PMW-D1`](#PMW-D1)).**
   - Default macOS `podman machine init` mounts `/Users/<user>` into the VM over virtiofs.
     Forwarding that socket would allow `podman run -v /Users/<user>:/host` to read/write host
     credentials.
   - `yolo` never forwards `podman-machine-default` or any machine with host mounts. It creates
     a dedicated machine named **`yolo-workloads`** initialized with `--volume ""` (zero virtiofs
     host mounts).
   - Before every launch (and in `yolo check`), `yolo` runs `podman machine inspect yolo-workloads`
     (parsing the JSON output, never scraping human text) and **hard-refuses** if any host/virtiofs
     mount is present on the machine. The refusal names the offending mount and the exact command
     to recreate a clean zero-mount machine.
2. **Exact-socket Seatbelt allowlist ([`PMW-D2`](#PMW-D2)).**
   - [`internal/macosuser/seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go) continues to
     deny `/var/run/docker.sock`, `/var/run/podman/podman.sock`, and host-home Podman sockets by
     default.
   - Only when `podman-workloads` is selected and granted — and only after the zero-mount inspect
     proof passes — does the Seatbelt profile emit one exact `(allow network-outbound (remote
     unix-socket (path-literal "<resolved-socket>")))` rule (following the existing
     `NixDaemonSocket` pattern, placed after the default deny rules) for `yolo-workloads`'s
     resolved API socket (`EvalSymlinks` resolved so `/var` vs `/private/var` matches Seatbelt).
   - Host `~/.config/containers` and `~/.local/share/containers` remain denied so in-jail
     `podman machine *` commands cannot mutate host machine definitions.
3. **Cross-jail isolation ([`PMW-D3`](#PMW-D3), Owner Ruling: Option A).**
   - One shared `yolo-workloads` VM serves all jails granted `podman-workloads` on the host.
   - Because any jail granted this loophole shares the VM's daemon, the launch trust disclosure
     explicitly states that other jails granted `podman-workloads` share the same workload VM and
     can see each other's containers and volumes.
4. **Host loopback reachability ([`PMW-D4`](#PMW-D4), Owner Ruling).**
   - Containers inside the `applehv` VM can reach `host.containers.internal` (macOS loopback), the
     same posture as bridged container isolation modes. No special VM egress proxy is added; the
     standard grant disclosure covers it.

---

## 2. Pack, CLI & Lifecycle Design

### 2.1 Opt-in Pack (`packs/podman-workloads`)

- **Nothing active by default:** shipped as an opt-in pack (`packs/podman-workloads/pack.toml`)
  declaring a loophole contribution gated by `yolo allow` / `yolo request` (following
  [`OQ-A10`](../reference/loophole-system.md#oq-a10)).
- **Jail environment when granted on macOS (`seatbelt-self`):**
  - Sets `CONTAINER_HOST=unix://<resolved-yolo-workloads-socket>`.
  - Exposes the host `podman` client binary on the jail `PATH` (read-only access to the binary
    path, e.g. `/opt/homebrew/bin/podman` resolved via `exec.LookPath("podman")` on the host,
    never exposing unrelated Homebrew host state).
  - Sets `PODMAN_IGNORE_CGROUPSV1_WARNING=1` if helpful, without altering user `CONTAINER_HOST`
    when the loophole is not active.
- **Other setups:** On Linux `podman-self` (where nested rootless podman already runs inside the
  container) or `yolo host`, the pack discloses cleanly and does not try to run `podman machine`.
  On `seatbelt-yolo-account`, if the dedicated VM socket cannot be reached cross-UID safely, the
  launch refuses clearly naming `seatbelt-self` as the next step.

### 2.2 Auto-Create & Start Lifecycle ([`PMW-D5`](#PMW-D5), Owner Ruling: Happy Path)

On the first `seatbelt-self` launch with `podman-workloads` granted:

1. **Locate host `podman`:** If `podman` is not found on the host `PATH`, refuse with the exact
   install command (`brew install podman`).
2. **Ensure `yolo-workloads` exists:** Check `podman machine inspect yolo-workloads`.
   - If absent, auto-create it on first launch with zero host mounts and DB-ready defaults:
     - `podman machine init --volume "" --cpus <default> --memory <default> --disk-size <default> yolo-workloads`
       (default memory `>= 4096` MiB — e.g. `4096` MiB or `6144` MiB, configurable — so MSSQL/Oracle
       workloads do not OOM as in `YOLO-JAIL-85`; Rosetta enabled by default on Apple Silicon
       `applehv` when supported by the host `podman` version).
   - Serialize concurrent first-launch creation/start with a host file lock under
     `paths.LocksDir()` (`podman-workloads.lock`) so two simultaneous launches do not race
     `podman machine init` / `start`.
3. **Verify zero host mounts (mandatory TCB gate):**
   - Inspect `yolo-workloads` JSON (`Mounts` / `HostUser` / `ConnectionInfo.PodmanSocket.Path`).
   - If **any** host mount is non-empty, **refuse the launch** before starting or allowing the
     socket, naming the mount(s) and printing the exact recovery command
     (`podman machine rm -f yolo-workloads` and relaunch).
4. **Ensure running:** If `yolo-workloads` is stopped, auto-start it (`podman machine start
   yolo-workloads`) with clear launch progress reporting.
5. **Resolve socket & arm Seatbelt:** Resolve `ConnectionInfo.PodmanSocket.Path` via
   `filepath.EvalSymlinks`, verify the socket exists on disk, emit the exact Seatbelt
   `network-outbound` rule, inject `CONTAINER_HOST` and `podman` PATH access, and print the
   non-suppressible launch trust disclosure.
6. **Observability & reclaim:**
   - `yolo check` reports `yolo-workloads` status (missing / stopped / running, mount-proof
     status, socket path, memory/CPU).
   - `yolo stores` lists `yolo-workloads` VM disk usage (clearly labeled so the user can inspect
     or remove it with `podman machine rm`).

---

## 3. Verification & Call-Site Tests

1. **Zero-mount TCB gate (`TestPodmanWorkloadsRefusesAnyHostMount`):** Exercises the production
   inspect/gate call site with fake `podman machine inspect` JSON containing:
   - zero mounts → admitted, exact resolved socket returned;
   - a `/Users/alice` virtiofs mount → hard refusal naming the mount and exact recovery command;
   - malformed/unreadable inspect JSON → hard refusal (fail closed).
2. **Seatbelt profile rendering (`TestSeatbeltProfileAllowsOnlyVerifiedPodmanWorkloadsSocket`):**
   - Without `podman-workloads`: `/var/run/podman/podman.sock` and all host podman sockets remain
     denied, and no `yolo-workloads` socket allow rule is emitted.
   - With `podman-workloads`: emits `(allow network-outbound (remote unix-socket (path-literal
     "<resolved>")))` **after** the default deny block, while `/var/run/podman/podman.sock` and
     host `~/.config/containers` stay denied.
3. **Auto-create & concurrency lock (`TestPodmanWorkloadsAutoCreatesAndStartsOnFirstLaunch`):**
   - First launch when `inspect` reports missing runs `init --volume ""` + `inspect` (zero-mount
     check) + `start`; second launch when already running skips `init`/`start` and only re-runs
     the zero-mount `inspect` proof.
4. **Live Mac witness (post-merge, `mac-handoff`):** On macOS `seatbelt-self` with `wharf`, verify
   `podman info` succeeds inside the jail, `podman run -v /Users:/host` cannot see host home, and
   a `wharf` MSSQL/Oracle container starts cleanly.

---

## 4. Decision Ledger

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="PMW-D1"></a>`PMW-D1` | **Owner ruling (Option 1):** Use a dedicated zero-host-mount Podman machine (`yolo-workloads`, `--volume ""`) rather than proxying `podman-machine-default`; hard-refuse on every launch if `podman machine inspect` reports any host mount. | 2026-12-18 | [§1](#1-security-model--trust-boundaries) | Yes (`6fdb9f9de`, `cfbdd0534`, `da0f5a747`) |
| <a id="PMW-D2"></a>`PMW-D2` | Emit one exact Seatbelt `(allow network-outbound (remote unix-socket (path-literal ...)))` rule for the verified, symlink-resolved `yolo-workloads` socket only; keep default Docker/Podman sockets and host container config denied. | 2026-12-18 | [§1](#1-security-model--trust-boundaries) | Yes (`da0f5a747`) |
| <a id="PMW-D3"></a>`PMW-D3` | **Owner ruling (Option A):** Share one `yolo-workloads` VM across jails granted `podman-workloads`, with an explicit launch trust disclosure that granted jails share the VM's containers and volumes. | 2026-12-18 | [§1](#1-security-model--trust-boundaries) | Yes (`cfbdd0534`, `da0f5a747`) |
| <a id="PMW-D4"></a>`PMW-D4` | **Owner ruling:** Accept and disclose standard `host.containers.internal` loopback reachability from inside the VM (same posture as other isolation modes; no custom egress proxy). | 2026-12-18 | [§1](#1-security-model--trust-boundaries) | Yes (`da0f5a747`) |
| <a id="PMW-D5"></a>`PMW-D5` | **Owner ruling (Happy Path):** Auto-create and auto-start `yolo-workloads` on first launch (lock-serialized, DB-ready memory floor, Rosetta enabled on Apple Silicon), with `yolo check` and `yolo stores` visibility and actionable refusals on every failure. | 2026-12-18 | [§2.2](#22-auto-create--start-lifecycle-pmw-d5-owner-ruling-happy-path) | Partial (lifecycle, lock, probes, and launch refusals in `cfbdd0534`, `da0f5a747`; `yolo check` and `yolo stores` pending `pmw4`) |
