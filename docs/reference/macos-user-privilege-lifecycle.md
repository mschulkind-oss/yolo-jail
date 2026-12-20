---
title: "macos-user privilege lifecycle — passwordless startup through one run-as rule"
status: current
stage: CURRENT
verified: 2026-12-20
verified_commit: d4170e8d1
covers:
  - internal/macosuser/privilege.go
  - internal/macosuser/statedir.go
  - internal/macosuser/commands.go
  - internal/macosuser/preconditions.go
  - internal/macosuser/macosuser.go
  - internal/macosuser/orchestrator.go
  - internal/macosuser/real.go
  - internal/macosuser/envfile.go
  - internal/macosuser/cabundle.go
  - internal/macosuser/sessionfiles.go
  - internal/macosuser/capture.go
  - internal/macosuser/seatbelt.go
  - internal/macosuser/seatbeltcapture.go
  - internal/macosuser/runplan.go
  - internal/cli/check/sections_macos.go
  - integration/macosuserpasswordless_test.go
  - integration/macosusergate_test.go
  - .github/workflows/macos-user.yml
tags: [macos-user, privileges, security, lifecycle, sudo]
summary: "After one administrator setup, routine macos-user startup and exit never ask for a sudo password. Setup installs one rule, `(_yolojail) NOPASSWD: /usr/bin/env`, for one enrolled host user per Mac; the host user writes and removes every per-launch file in a host-owned staging root under /Users/Shared, with no root helper."
---

# macos-user privilege lifecycle — passwordless startup through one run-as rule

**Status:** Verified 2026-12-20 against `d4170e8d1`. Built and in `main` since 2026-10-16
(`5072b0941`, `a4ef8073b`); the setup verbs were later renamed to `yolo yolo-account create` /
`remove` (`563a42895`) and `create` made password-free on an already-configured Mac unless
`--recheck` is passed (`17d89faf4`). MEASURED: the 16-expectation host-owned staging fixture
passed as `_yolojail` on 2026-10-15, and the narrow-sudo cell (`PasswordlessStartAndExit`,
`TheGuestCannotWriteTheStagingRoot`, `TerminateEndsTheSessionThroughItsTeardown`) passed on a
developer Mac on 2026-10-19 (`executed=3 skipped=0`,
[`macos-user-suite-on-a-developer-mac.md`](macos-user-suite-on-a-developer-mac.md#verification-status)).
UNMEASURED: `macos-user.yml`'s narrow-sudo step on macOS CI, and
[the owner's Mac upgrade check](../plans/runbooks/macos-user-manual-checks.md#11-passwordless-start-and-stop-the-owners-check--new-2026-10-16-never-run),
which needs explicit authorization before installing on a real Mac.

**Graduation:** complete, and nothing about this subject is left to graduate. This page replaced
the design `docs/design/macos-user-privilege-lifecycle.md` and its plan
`docs/design/macos-user-privilege-lifecycle-plan.md`, both removed in `b5580648e` with every
inbound link repointed here. The roadmap entry for it is in [the roadmap](../plans/roadmap.md),
the repository's only roadmap; `docs/tillr/roadmap.md` does not exist. A queue item that still
asks to graduate this subject, retire its design doc or update `docs/tillr/roadmap.md` is
already satisfied by the tree. It needs no new edit, and creating a `docs/tillr/` roadmap would
duplicate the one roadmap.

> **In short.** One administrator setup (`yolo yolo-account create`) installs a single sudoers
> rule that lets one enrolled host user run `/usr/bin/env` as `_yolojail` without a password,
> never as root. Every per-launch file is written and removed by the host user in a host-owned
> staging root under `/Users/Shared`, read-only to the guest. Routine launches, captures, stops
> and exits never invoke root `sudo` and never prompt for a password.

**Reads with:** [`macos-user-provisioning.md`](macos-user-provisioning.md) (the five launch
steps, session key and legacy sweep), [`macos-no-vm-direction.md`](macos-no-vm-direction.md)
(where this backend sits), [`sandvault-macos-privileges.md`](../research/sandvault-macos-privileges.md)
(the upstream model), [`keychain-from-a-jail.md`](../design/keychain-from-a-jail.md),
[`configurable-workspace-root.md`](../design/configurable-workspace-root.md),
[`jail-keeper.md`](jail-keeper.md#the-keeper-at-macos-user-and-yolo-host),
and [the manual-checks runbook](../plans/runbooks/macos-user-manual-checks.md#11-passwordless-start-and-stop-the-owners-check--new-2026-10-16-never-run).

---

## The one-rule contract

In account mode (`seatbelt-yolo-account`), every crossing from the host user into `_yolojail`
goes through one sudoers rule installed at `/etc/sudoers.d/yolo-jail` (`macosuser.SudoersFile`,
[`privilege.go`](../../internal/macosuser/privilege.go)):

```text
Defaults>_yolojail secure_path="/usr/bin:/bin:/usr/sbin:/sbin"
<host user> ALL=(_yolojail) NOPASSWD: /usr/bin/env
```

- **Exact argv shape (`RunAsSandboxArgv`).** Every crossing is built as
  `/usr/bin/sudo -n [--set-home] --user=_yolojail /usr/bin/env <argv…>` and routed through
  `RunAs.Argv` (`mode.go`). `-n` guarantees a missing or mismatched rule fails immediately
  instead of prompting; `--set-home` is the only extra sudo flag admitted (any other panics);
  `/usr/bin/sudo` and `/usr/bin/env` are named by absolute path so a PATH-shadowed binary cannot
  bypass the audit. `RunAsArgvProblems` checks every sudo argv in the launch plan against this
  exact shape.
- **Readiness probe (`RunAsGrantProbeArgv`).**
  `/usr/bin/sudo -n --user=_yolojail /usr/bin/env /usr/bin/true`. A bare `/usr/bin/true` does
  not match the rule because sudo matches the command path and the rule names `/usr/bin/env`.
- **Safe validation and atomic publish.** Setup writes the rule to `/etc/sudoers.d/.yolo-jail.new`
  (`SudoersStagingFile`, ignored by sudo because its name contains `.`), validates it with
  `/usr/sbin/visudo -c -f`, and renames it into `/etc/sudoers.d/yolo-jail`. `SudoersRule`
  refuses any username that is not a plain identifier or that names `root`, `ALL` or `_yolojail`.
  `Defaults>_yolojail` scopes `secure_path` to the sandbox account so the admin's other sudo
  configuration is untouched.
- **No root helper.** Routine launch, provisioning, supervision, capture, fork-build, stop and
  teardown never run as root. Only the explicit administrator commands `yolo yolo-account create`
  and `yolo yolo-account remove` invoke root `sudo`.

## Host-owned staging root

Because routine launches do not run as root, every per-launch file is written, sealed and
removed by the host user in `/Users/Shared/yolo-staged` (`macosuser.StagingRoot()`, returned by
`macosuser.StateDir()` in [`statedir.go`](../../internal/macosuser/statedir.go)):

| Path under `/Users/Shared/yolo-staged` | Contents | Ownership & mode |
| :--- | :--- | :--- |
| Root and category dirs (`bin/`, `packs/`, `home-overlay/`, `ctx/`, `captures/`, `captures/entries/`, `captures/staging/`) | Per-launch staging categories | Host-owned `0755`, no ACL |
| `profile-<session>.sb` | Session Seatbelt profile | Host-owned `0444` |
| `bin/<name>` | Staged guest binaries (fresh inode per update) | Host-owned `0555` |
| `packs/<tree>/`, `home-overlay/<tree>/`, `ctx/<tree>/`, `captures/entries/<key>/` | Sealed per-launch trees | Host-owned `0555` dirs, `0444` files (`0555` executables) |
| `env/` | Session and daemon env files, CA bundles | Host-owned `0700` + `user:_yolojail allow search` ACE |
| `env/<session>.*` | Credential-bearing env and CA files | Host-owned `0600` + `user:_yolojail allow read` ACE |

- **Why `/Users/Shared` and not `$HOME`.** On macOS, `/Users/<host user>` is `0750` group
  `staff`, and `_yolojail` is not in `staff`, so a directory under the host user's home is
  untraversable by the guest. `/Users/Shared` is `1777`, so a name there could be squatted by
  another account (including `_yolojail`). Setup creates `/Users/Shared/yolo-staged` as the host
  user and refuses any pre-existing directory owned by another account; every launch repeats
  that ownership and safety check before staging.
- **Seatbelt alignment.** Both the session profile (`seatbelt.go`) and the capture profile
  (`seatbeltcapture.go`) allow reads of the staging root (`staging-root-read-allow`) while
  denying writes to it.

The `home-overlay/` and `ctx/` trees beneath the staging root are reclaimed by `yolo prune --apply`
only when their jail has no running session and no sandbox process may still read them, and
`home-overlay/` is staged by APFS `clonefile(2)` with a regular-copy fallback. See
[`disk-footprint.md`](disk-footprint.md#MSO-D1).

## Setup, enrollment and teardown

- **One enrolled host user per Mac.** Multi-user Macs are unsupported for `seatbelt-yolo-account`.
  The enrolled user is whoever owns `/Users/Shared/yolo-staged`; setup also inspects
  `/etc/sudoers.d/yolo-jail` to refuse a rule naming another user. If another human account is
  enrolled, `yolo yolo-account create` refuses before creating anything and names the remedy:
  that user runs `yolo yolo-account remove` (or an admin removes `/etc/sudoers.d/yolo-jail` and
  `/Users/Shared/yolo-staged`).
- **Run as the normal admin user, never under `sudo`.** `refuseIfRoot` stops `yolo yolo-account`
  verbs invoked as UID 0 so shared-workspace ACLs are never assigned to `root`.
- **Idempotent setup without a password prompt once configured.** `AccountCreateWith`
  ([`commands.go`](../../internal/macosuser/commands.go)) checks whether the account, home,
  staging root, capture root and G2 probe already hold; if so, it succeeds without invoking root
  `sudo`. Pass `yolo yolo-account create --recheck` to force the admin path and rewrite the rule.
- **Repairing an unsafe host-owned root.** If `/Users/Shared/yolo-staged` or
  `/Users/Shared/yolo-captures` is owned by the host user but has an unsafe mode or ACL, setup
  repairs it without root; a symlink or non-directory is refused.
- **Teardown.** `yolo yolo-account remove` deletes `_yolojail` and removes both
  `/etc/sudoers.d/yolo-jail` and `/Users/Shared/yolo-staged`. If the account was already removed
  by hand while this user's enrollment remains, it still removes the rule and staging root.

## Shared preflight

Four preconditions in [`preconditions.go`](../../internal/macosuser/preconditions.go) gate every
privileged caller before expensive work (native nix build, automatic capture, context probes or
staging). Launch (`RunMacosUser`), `yolo check --no-build`
([`sections_macos.go`](../../internal/cli/check/sections_macos.go)), automatic capture, capture
and fork-build, and the host floor all consume the same predicate (`PrivilegeUnmet`):

| Precondition ID | Checks | Refusal remedy |
| :--- | :--- | :--- |
| `staging-root` | `/Users/Shared/yolo-staged` exists and is inspectable (`StagingRootAbsent` / `StagingRootUnknown` refuse) | `yolo yolo-account create` |
| `staging-root-owner` | Staging root is owned by `geteuid()` (requires `not-root` so `sudo` never misreads ownership) | Enrolled user runs `yolo yolo-account remove`, or admin inspects and removes it, then `yolo yolo-account create` |
| `staging-root-safe` | Regular directory, not a symlink, `mode & 0022 == 0`, no ACL (`JudgeStagingRoot`) | `yolo yolo-account create` |
| `run-as-grant` | Noninteractive G2 probe succeeds (`RunAsGrantProbeArgv`) | `yolo yolo-account create` |

Unknown is always a refusal, never a pass.

## Teardown, capture scratch and legacy `/var/yolo-jail` state

- **Session file teardown and sweep.** Normal exit, failed startup, signal teardown and the
  next-launch sweep of ended liveness records remove the session's five files as the host user
  without `sudo` ([`sessionfiles.go`](../../internal/macosuser/sessionfiles.go)). Failed removal
  retains the liveness record and warns with the exact `/bin/rm -f` command; it does not turn a
  successful command exit into a failure.
- **Capture scratch cleanup.** Scratch under `/Users/Shared/yolo-captures` is prepared and
  removed by the host user ([`capture.go`](../../internal/macosuser/capture.go)). If a vendor
  installer stripped the inherited ACE from files owned by `_yolojail`, cleanup falls back to
  `/bin/chmod -R u+w` and `/bin/rm -rf` as `_yolojail` through the one rule, then retries host
  `rm -rf`. Any remaining failure stays a warning.
- **Legacy `/var/yolo-jail` state (`LegacyStateDir()`).** Older yolo versions staged root-owned
  files under `/var/yolo-jail`. Running sessions from an older launcher continue untouched. If a
  launch sweep claims an ended liveness record whose `/var/yolo-jail/profile-<key>.sb` exists,
  it keeps the record and warns once naming `yolo yolo-account create`. Setup (the admin act)
  removes those exact five legacy paths with `sudo` for claimable ended records. Yolo never
  removes legacy trees under `/var/yolo-jail`; `yolo stores` lists them with the manual command.

## Non-goals and independent authorities

| Subject | Authority that stays independent |
| :--- | :--- |
| Account password | `_yolojail` keeps its random password set via stdin at creation. |
| Keychain | [`keychain-from-a-jail.md`](../design/keychain-from-a-jail.md) ([`OQ-KC1`](../design/keychain-from-a-jail.md#8-decision-ledger)–[`OQ-KC5`](../design/keychain-from-a-jail.md#OQ-KC5)); the keychain is always the host's and no account keychain is provisioned. |
| Workspace policy | [`configurable-workspace-root.md`](../design/configurable-workspace-root.md) ([`OQ-CW2`](../design/configurable-workspace-root.md#OQ-CW2)); neutral-ground checks and `yolo yolo-account share` stay separate from privilege setup. |
| Keeper and stop | [`jail-keeper.md`](jail-keeper.md#what-it-owns-there-and-the-roster); no resident root service or account-wide `launchctl bootout` / `pkill -u`. |
| Guest pack-tree retention | [`macos-user-provisioning.md#JD-10`](macos-user-provisioning.md#JD-10); dispatched guest pack trees are retained and never removed by session-file sweeps. |

## What is measured, and what is not

### Measured on hardware

- **Host-owned staging contract (2026-10-15).** Measured on a developer Mac as `_yolojail`
  (uid 602) through `sudo -u _yolojail /usr/bin/env -i … /bin/sh -c` against a host-owned
  fixture under `/Users/Shared`. All 16 expectations held: `_yolojail` could read a `0444`
  profile, run a `0555` copy of `yolo`, read a `0444` file two `0555` directories down, and read
  a `0600` env file via its per-file read ACE inside a `0700` search-ACE directory; it could not
  append, `chmod`, delete, rename, list `env/`, or create files or links in any of those
  directories. A control account (`sandvault-matt`) could not read the credential file.
- **Narrow-sudo integration cell (2026-10-19).** On a developer Mac where root `sudo` requires
  a password (`c3a38e634`), `TestMacosUserPasswordlessStartAndExit`,
  `TestMacosUserTheGuestCannotWriteTheStagingRoot` and
  `TestMacosUserTerminateEndsTheSessionThroughItsTeardown` passed with
  `YOLO_TEST_MACOS_USER_NARROW_SUDO=1` (`executed=3 skipped=0`;
  [`macos-user-suite-on-a-developer-mac.md`](macos-user-suite-on-a-developer-mac.md#verification-status)).

### Verification coverage

| Claim | Linux (`just check-ci`) | macOS CI without sudo | macOS CI (`macos-user.yml`) | Real Mac |
| :--- | :---: | :---: | :---: | :---: |
| Every crossing argv matches the rule; no routine root `sudo` | yes | yes | — | — |
| Preconditions and call sites (launch, check, auto-capture, capture, fork, floor) | yes | yes | — | — |
| `writeHostFileReal` modes, no-follow, no replace | yes | yes | — | — |
| Staging argvs execute and seal; `chmod +a` ACEs apply | partly (no ACLs) | yes | — | — |
| Seatbelt profile admits staging-root reads and refuses writes | text only | — | yes | — |
| Setup installs a rule `visudo` accepts; G2 passes after `sudo -k` | argv order only | — | UNMEASURED | UNMEASURED |
| Start and exit with root sudo out of reach, no terminal | — | — | UNMEASURED (`narrow-sudo` step) | MEASURED (developer Mac 2026-10-19) |
| Upgrade from `/var/yolo-jail` with old session running; capture; `yolo stop` | — | — | — | UNMEASURED ([runbook §11](../plans/runbooks/macos-user-manual-checks.md#11-passwordless-start-and-stop-the-owners-check--new-2026-10-16-never-run)) |

---

## Why it's this way

### Design principles

- **P1 — Setup is administrative; routine use is not.** Account provisioning and rule
  installation require an administrator; routine startup and exit do not.
- **P2 — No arbitrary root execution.** A host-controlled guest binary, pack hook or installer is
  never root code.
- **P3 — Bind authority to OS identity.** Enrollment binds to the host account's OS identity and
  staging-root ownership, never an environment variable or session name.
- **P4 — Publish safe files before dispatch.** Credentials never cross on argv or in logs;
  per-launch files are sealed before guest execution. The account's launch argv carries only
  non-secret launch facts, such as the workspace path as `YOLO_HOST_DIR`
  (`LaunchArgvWithGuard`, [`macosuser.go`](../../internal/macosuser/macosuser.go)), and
  the plan check `SandboxArgvEnvProblems` ([`envfile.go`](../../internal/macosuser/envfile.go))
  reports any other composed variable on it; composed values cross in the session env file.
- **P5 — Unknown lifetime retains evidence and bytes.** Failed cleanup keeps its liveness record
  and warns; dispatched guest pack trees stay retained under `JD-10`.

<a id="points-settled-in-the-walkthrough-2026-10-15"></a>

### Walkthrough points settled on 2026-10-15

1. **SandVault's literal run-as rule, no root helper.** Setup writes
   `<host user> ALL=(_yolojail) NOPASSWD: /usr/bin/env`. It grants nothing beyond what
   `_yolojail` can already do, and never runs as root. Readiness probe G2 goes through the same
   rule as `sudo -n --user=_yolojail /usr/bin/env /usr/bin/true`.
2. **Per-launch root writes (G3–G10) dropped.** Because the 2026-10-15 measurement confirmed
   `_yolojail` can read host-owned `0444`/`0555` files and `0600` ACL-granted credential files
   under `/Users/Shared` without being able to modify or delete them, no root staging, root
   cleanup or root ownership-receipt helper is needed. The earlier protected-helper design
   (a short-lived root helper over a peer-authenticated Unix socket) was declined and not built.
3. **One enrolled host user per Mac.** Multi-user Macs are unsupported; setup refuses a second
   enrolled user until the first enrollment is removed, avoiding cross-user exposure on the
   shared `_yolojail` account.
4. **Explicit `secure_path` and absolute paths.** Setup writes its own scoped
   `Defaults>_yolojail secure_path` in the sudoers file, and every command yolo runs through
   sudo is named by absolute path.

### What yolo declined from SandVault

SandVault v1.32.0 (analyzed in [`sandvault-macos-privileges.md`](../research/sandvault-macos-privileges.md))
also grants standing root `launchctl bootout user/<uid>`, `pkill -9 -u <account>`, and a root
home-sync script running `rsync --copy-unsafe-links` from a host-writable install tree. Yolo
declines all three: `_yolojail` serves multiple workspaces, yolo stops its own process group
without root, and root never reads host-writable paths or writes into guest-writable homes.

<a id="decision-ledger"></a>

### Decision ledger

| ID | Ruling / Decision | Date | Status |
| :--- | :--- | :--- | :--- |
| <a id="MP-B1"></a>**MP-B1** | **Build authorized.** The owner, asked whether to build the implementation plan: *"yes I want to go ahead on 1. tell me what to do."* Authorized the source change (tasks 1–10) only; did not authorize installing on a real Mac, which keeps its own authorization step in [runbook §11](../plans/runbooks/macos-user-manual-checks.md#11-passwordless-start-and-stop-the-owners-check--new-2026-10-16-never-run). | 2026-10-16 | Built (`5072b0941`, `a4ef8073b`) |
| <a id="OQ-MP10"></a>[**OQ-MP10**](#OQ-MP10) | **Signed off, reduced.** G1 and G2 as one SandVault-form rule, `(_yolojail) NOPASSWD: /usr/bin/env`, with no root helper; G3–G10 dropped because the 2026-10-15 `_yolojail` measurement confirmed host-owned read-only staging works without root; one enrolled host user per Mac, a second refused at setup. | 2026-10-15 | Built (`5072b0941`, `a4ef8073b`); narrow-sudo cell measured on developer Mac 2026-10-19; CI step and owner's Mac check unmeasured |
| <a id="OQ-MP1"></a>[**OQ-MP1**](#OQ-MP1) | **Partial: yes to standing bounded authority in principle.** The owner: *"Yes, but before we do this, we need to talk about precisely what it is we're granting and how and why. This is exactly what we need to adopt from SandVault. We should use their model, but still, got to go through this more specifically."* Exact grants settled by [OQ-MP10](#OQ-MP10). | 2026-10-10 | Superseded into [OQ-MP10](#OQ-MP10) |

<a id="build-decisions"></a>

### Build decisions (`PL-1` to `PL-18`)

Reversible mechanism choices taken by the implementation plan and build under [`OQ-MP10`](#OQ-MP10) (not
owner rulings; the owner may overturn any of them):

| ID | Decision | Reason |
| :--- | :--- | :--- |
| <a id="PL-1"></a>**PL-1** | The staging root is `/Users/Shared/yolo-staged` with the same layout as `/var/yolo-jail` (`bin/`, `packs/`, `home-overlay/`, `ctx/`, `captures/`, `env/`, `profile-<key>.sb`). | `Staged*` helpers already take the state dir as a parameter; stays separate from `/Users/Shared/yolo` (the `_yolojail`-writable workspace root). |
| <a id="PL-2"></a>**PL-2** | Staging root and category dirs are host-owned `0755` with no ACL; each per-launch tree is sealed `0555` dirs / `0444` files (`0555` binaries); `env/` is `0700` + search ACE. | `0755` and `0555` give `_yolojail` identical rights (neither owner nor group) while avoiding `u+w` races between concurrent launches writing `bin/` or `packs/`. |
| <a id="PL-3"></a>**PL-3** | The enrolled user is whoever owns the staging root; setup reads `/etc/sudoers.d/yolo-jail` with `sudo` only to refuse a rule naming someone else. | The sudoers file is `0440 root`, unreadable by a launch; staging-root ownership is readable by anyone. |
| <a id="PL-4"></a>**PL-4** | Sudoers file is `/etc/sudoers.d/yolo-jail`, staged as `/etc/sudoers.d/.yolo-jail.new` and renamed; `Defaults>_yolojail secure_path=…`. | sudo ignores `sudoers.d` names containing `.`; `Defaults>` leaves the admin's other sudo untouched. |
| <a id="PL-5"></a>**PL-5** | `yolo yolo-account remove` (formerly `macos-teardown`) removes the rule and the staging root as well as the account. | Serves as the "remove the existing enrollment" remedy; teardown already needs admin privilege. |
| <a id="PL-6"></a>**PL-6** | Setup creates `/Users/Shared/yolo-staged` as the host user (`/Users/Shared` is `1777`) and refuses any root owned by another account; uses `sudo` only for root-owned `/Users/Shared/yolo-captures` and the rule. | Same result as root-create-and-chown with fewer root acts. |
| <a id="PL-7"></a>**PL-7** | Capture scratch cleanup runs as the host user; on failure it runs `/bin/chmod -R u+w` and `/bin/rm -rf` as `_yolojail` through the rule, then host `rm -rf` again. Failure stays a warning. | Handles vendor installers that strip inherited ACEs from files `_yolojail` owns without needing root. |
| <a id="PL-8"></a>**PL-8** | A launch sweep that claims an ended record with `/var/yolo-jail/profile-<key>.sb` keeps the record and warns once naming `yolo yolo-account create`; setup removes those five legacy paths with `sudo`; legacy trees are never removed by yolo (`yolo stores` lists them). | Preserves no routine root removal and `JD-10` guest-tree retention. |
| <a id="PL-9"></a>**PL-9** | `sudo` is invoked as `/usr/bin/sudo`. | Matches walkthrough point 4's absolute-path rule so PATH shadowing cannot defeat `RunAsArgvProblems`. |
| <a id="PL-10"></a>**PL-10** | `staging-root-owner` requires `not-root`. | Under `sudo`, the user's own staging root reads as foreign and the remedy would delete it. |
| <a id="PL-11"></a>**PL-11** | Setup runs enrollment checks (including the installed-rule check) before account steps. | Refusals happen before any account, root or rule is created. |
| <a id="PL-12"></a>**PL-12** | Setup reads a rule check's exit 1 as another user's rule only after `/usr/bin/sudo -n /usr/bin/true` succeeds. | Distinguishes `grep`'s "no match" from `sudo`'s authentication failure. |
| <a id="PL-13"></a>**PL-13** | Setup repairs a host-owned staging or capture root with unsafe mode/ACL via `chmod`, while still refusing a symlink or non-directory. | Performs the exact repair `staging-root-safe` names without root. |
| <a id="PL-14"></a>**PL-14** | Setup reads owner names and primary groups via `/usr/bin/id`, not `os/user`. | Pure-Go `os/user` reads `/etc/passwd`, which macOS accounts are not in. |
| <a id="PL-15"></a>**PL-15** | Staged capture entries leave their top owner-writable until renamed into `entries/`, then seal; context links are created after recursive sealing in parents opened one at a time, then resealed. | Renaming needs write on the moved directory, link creation needs write on its parent, and opening parents individually prevents recursive `chmod` from following links. |
| <a id="PL-16"></a>**PL-16** | The integration Seatbelt registry claims `staging-root-read-allow` with two runtime cases: read allowed, write denied. | Proves the read allow grants nothing more than read access. |
| <a id="PL-17"></a>**PL-17** | Integration fixture cleanup removes a workspace as `_yolojail` through the rule before falling back to root `sudo`. | Works under the narrow-sudo step where root `sudo` is removed. |
| <a id="PL-18"></a>**PL-18** | The narrow-sudo CI step moves aside non-yolo `NOPASSWD: ALL` files in `/etc/sudoers.d` and comments out `%admin` / runner `NOPASSWD: ALL` lines in `/etc/sudoers` in one `sudo` invocation, validated with `visudo -c -f` before atomic rename (with rollback on failure). | Hosted macOS runners keep `%admin` `NOPASSWD: ALL` in `/etc/sudoers` itself (`38913640055`); maintainer approved editing on the ephemeral runner (2026-10-16). |
