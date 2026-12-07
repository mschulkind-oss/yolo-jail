---
title: "Coming from SandVault or Agent Safehouse"
status: accepted
stage: CURRENT
verified: 2026-12-07
verified_commit: 56f8397db
covers:
  - internal/compat/detect.go
  - internal/compat/xargs.go
  - internal/compat/trust.go
  - internal/compat/sandvault.go
  - internal/compat/safehouse.go
  - internal/compat/translate.go
  - internal/compat/report.go
  - internal/config/importedfile.go
  - internal/cli/import.go
  - internal/cli/try.go
  - internal/cli/run/mounts.go
  - internal/cli/run/run.go
  - integration/compat_import_try_test.go
tags: [reference, sandvault, safehouse, import, compatibility, onboarding]
summary: "As-built reference for yolo try and yolo import from SandVault or Agent Safehouse setups: read-only detection, one pure translator, Safehouse ordered trust precedence, .imported.toml user-layer integration and required source locks, per-backend container support, and the OQ-NB1..OQ-NB5 / NB-D1..NB-D23 decision ledger."
---

# Coming from SandVault or Agent Safehouse

**Status:** Verified 2026-12-07 against `56f8397db`. Graduated from
`docs/design/sandvault-safehouse-compat.md` (and its companion plan
`docs/design/sandvault-safehouse-compat-plan.md`). All settled items ([`OQ-NB4`](#OQ-NB4),
`NB-D1`–`NB-D23`) are built and pinned by unit and offline container integration tests.
External tool baselines read at source: SandVault `v1.32.0`
([`ad05889`](https://github.com/webcoyote/sandvault/tree/ad05889e9f5f7d63460d6e56a2586c724b14bcd0))
and Agent Safehouse `v0.12.0` plus 12 commits
([`398d67f`](https://github.com/eugene1g/agent-safehouse/tree/398d67ff25c3d85daf2f7bc57ed34f59dd1dcacd)).
Seatbelt setup compatibility (`seatbelt-self` and `seatbelt-yolo-account`) is declined pending
separate parity and migration work; both SandVault and Safehouse run on container setups for both
trial and import ([NB-D21](#NB-D21)).

> **In short.** A user with a working SandVault or Agent Safehouse setup can get yolo's
> environment without writing a yolo configuration: that setup is almost entirely a description of
> the boundary, which yolo reads without changing anything and translates once. `yolo try <tool>`
> runs that configuration from memory without writing a configuration file; `yolo import <tool>`
> writes the same configuration to a yolo-owned file for the workspace, so the two cannot disagree.

**Reads with:** [`migrating-from-sandvault-and-safehouse.md`](../../userguide/guides/migrating-from-sandvault-and-safehouse.md)
(end-user guide), [`config/README.md`](config/README.md) (`.imported.toml` merge order),
[`agent-safehouse.md`](../research/agent-safehouse.md) (the full Safehouse comparison), and
[`sandvault-macos-privileges.md`](../research/sandvault-macos-privileges.md) (SandVault's
privilege model).

---

## 1. Environment first and principles

yolo's charter puts the environment first and confinement second
([`what-yolo-is.md`](what-yolo-is.md),
[`what-yolo-is.md`, the one-sentence answer](what-yolo-is.md#the-one-sentence-answer)).
Both neighboring tools are confinement-first by their own descriptions. SandVault calls itself
*"a limited user account to sandbox shell commands and AI agents"*, and Safehouse calls itself
*"a macOS sandbox wrapper for coding agents"*. Their setups contain almost no environment:

| What a setup states | SandVault | Safehouse | Where it goes in yolo |
| :--- | :--- | :--- | :--- |
| The boundary | a fixed Seatbelt profile and a separate account; nothing in it is configurable | grants (`--add-dirs`, `--enable`, appended `.sb` files) | `setup`, `mounts`, gaps |
| Which agent | the subcommand (`sv claude`) | the wrapped command's basename | `packs` |
| Environment variables | none; the environment is cleared to a fixed list | a cleaned environment, plus `--env=FILE` and `--env-pass` | `[env]` `files` for `--env=FILE`; `--env-pass` for the trial launch only; host logins never cross ([NB-D22](#NB-D22)) |
| Tools | host Homebrew, or each agent's own installer (`-N`) | whatever is on the host | nothing to import; yolo supplies its own |

Importing converts the user's boundary into yolo's confinement setting and their agent choice into
a pack. Everything else the user gets is what yolo adds, so every trial disclosure leads with what
yolo adds before listing what was mirrored.

### Principles

<a id="p1-one-translator"></a>**P1. One translator.** The trial and the import call one pure
function (`internal/compat/translate.go`) from a detected setup to a yolo configuration fragment
plus gaps. For the same setup, the fragment a trial ran and the configuration keys the import
writes are equal, except for [NB-D16](#NB-D16)'s bounded deltas: an explicit `--setup` override if
the user passes a different container setup, and trial-only `--env-pass` launch grants
([NB-D22](#NB-D22)), which are launch grants and never configuration.

<a id="p2-read-never-run"></a>**P2. Read, never run.** The detector (`internal/compat/detect.go`)
reads files, environment variables, and the local user directory (one `dscl . -read` per account).
It never runs `sv`, `safehouse`, or the user's shell startup files. Both tools' durable
configuration includes shell code (`SANDVAULT_ARGS` is shell-quoted; Safehouse users keep shell
functions in `~/.zshrc`), and running shell code to discover a configuration would execute code
the user did not ask yolo to run.

<a id="p3-own-file-only"></a>**P3. Write only yolo's own file.** The import writes its one
`.imported.toml` file and nothing else. The trial writes no configuration file at all. Neither
touches SandVault's or Safehouse's files, the user's `config.toml`, or the workspace's
`yolo-jail.toml`.

<a id="p4-every-gap-names-a-step"></a>**P4. Every gap names a next step**
([`happy-path-principle.md`](happy-path-principle.md)). The step is a yolo command, a
configuration key to write, or the statement that yolo deliberately does not do this, with the
alternative.

<a id="p5-never-wider-than-the-source"></a>**P5. Never wider than the source.** A mapping is
exact, narrower than the source, or a gap. It is never wider, and the check runs per backend as
well as per mapping: a backend whose boundary is wider in kind than the source's is not offered.
Credentials are not an exception: yolo's boundary there is narrower than both tools'
([NB-D22](#NB-D22)).

<a id="p6-the-trial-is-disclosed"></a>**P6. The trial is always disclosed.** Every trial launch
prints what was mirrored, approximated, and left out. As with every other launch disclosure, no
setting hides it ([`report-tiers.md`](report-tiers.md#why-its-this-way)).

<a id="p7-the-source-cannot-be-edited-by-the-jail"></a>**P7. The jail cannot edit the source
it was translated from.** A trial or import that read a file inside the workspace locks it
read-only for the jail, so an agent cannot widen its own next trial or re-import
([NB-D17](#NB-D17)).

---

## 2. Measured source setups

### 2.1 SandVault

A single Bash script, `sv`, with a fixed design and no sandbox configuration file.

| Part | Where | Notes |
| :--- | :--- | :--- |
| Sandbox account and group | `sandvault-$USER`, home `/Users/sandvault-$USER` | created by `sv build` with `sudo` and hidden from the login window |
| Shared workspace | `/Users/Shared/sv-$USER`, owned by the host user, mode 0700 or 0770, with a group ACL | the only host area the account can write besides its home and temporary directories. `sv` treats every ACL in it as its own and strips and re-applies them on rebuild |
| Seatbelt profile | `/var/sandvault/sandbox-sandvault-$USER.sb`, root-owned | `(allow default)`, then writes denied everywhere except the shared workspace, the account's home, temporary directories, and `/dev`; `/Users`, `/Volumes` other than the startup disk, raw disk devices, and `/Library/Keychains` are unreadable; mounting is denied, and so are mach lookups of disk-arbitration, network-authentication, and Apple Events services |
| Passwordless switch | `/etc/sudoers.d/50-nopasswd-for-sandvault-$USER` | see [`sandvault-macos-privileges.md`](../research/sandvault-macos-privileges.md) |
| Install marker | `~/.config/codeofhonor/sandvault/install` | in the host user's home, which the account cannot read |
| Extra SSH keys | `~/.config/codeofhonor/sandvault/authorized_keys.d/` | |
| Dotfiles | `/Users/Shared/sv-$USER/user/` | copied into the account's home at each run |
| Default arguments | `SANDVAULT_ARGS`, split by `xargs` and placed before the command line | |
| Launch | `sv <command> [PATH] [-- ARGS]`, where `<command>` is `claude`/`cl`, `codex`/`co`, `opencode`/`o`, `gemini`/`g`, `pi`/`p`, `muse`/`m` or `shell`/`s`; plus `build`/`b` and `uninstall`/`u` | environment cleared (`env -i`) to `HOME`, `USER`, `SHELL`, `TERM`, `SV_*`, and a fixed `PATH`. Each agent except pi runs in its skip-permissions mode. A `PATH` starting with `~` means the sandbox account's home; an unreadable start directory falls back to the shared workspace |
| Session flags | `-b`/`--browser`/`--chrome`, `--lightpanda`, `-e`/`--endpoint`, `-i`/`--ios`, `-I`/`--ios-gui`, `-x`/`--no-sandbox`, `-N`/`--native-install`, `-s`/`--ssh` | flags on each run, not stored settings |
| Maintenance flags | `-r`/`--rebuild`, `-n`/`--no-build`, `-v`/`-vv`/`-vvv`, `--fix-permissions`, `--version`, `-h`; `-c`/`--clone` is removed and aborts | |
| Agent logins and history | in the account's home | unreadable to the host user without root |
| How it is installed | Homebrew, or a clone with `sv` on `PATH` **or as a shell alias** | an alias is invisible to a `PATH` lookup |

### 2.2 Agent Safehouse

Bash plus SBPL, with flags as the main surface and durable configuration across five places
([`agent-safehouse.md` §2](../research/agent-safehouse.md#2-what-safehouse-is--measured-not-from-the-tagline)).

| Part | Where | Notes |
| :--- | :--- | :--- |
| Flags on each run | `safehouse [flags] [--] <command> [args]` | flags end at the first standalone `--` or first positional argument. `NAME=VALUE` words right after `--` become the command's environment |
| Environment defaults | `SAFEHOUSE_ADD_DIRS`, `SAFEHOUSE_ADD_DIRS_RO`, `SAFEHOUSE_WORKDIR`, `SAFEHOUSE_ENV_PASS`, `SAFEHOUSE_TRUST_WORKDIR_CONFIG` | trust values and precedence are in [§3.4](#34-safehouse-trust-is-a-precedence-rule-not-an-or). `SAFEHOUSE_CLAUDE_VSCODE_MODE` is also read for an editor shim. `SAFEHOUSE_APPEND_PROFILE` in their README is a shell-function convention, not a variable Safehouse reads |
| The project's own file | `<workdir>/.safehouse`, with `add-dirs-ro=`, `add-dirs=`, `enable=` and `append-profile=` | **ignored unless trusted**; a malformed line or unknown key fails the launch; the sandbox may not write it unless `--allow-workdir-config-writes` |
| Trust record | `~/.config/safehouse/trusted-workdirs`, one absolute path per line | written by `--always-trust-workdir-config` |
| Appended profiles | any `.sb` file named by `--append-profile`, often `~/.config/agent-safehouse/local-overrides.sb` | loaded last, so their denies win; the sandbox may not write them unless `--allow-profile-writes` |
| Shell functions | `~/.zshrc`, `~/.bashrc`, or fish configuration | the setup their documentation recommends, and the part [P2](#p2-read-never-run) cannot read |
| Agent identity | the host user, with the real home | the agent's login is the user's real `~/.claude`, `~/.codex`, and so on |

---

## 3. One translator, two sinks

```mermaid
flowchart LR
  D["Detector<br/>(reads only)"] --> T["Translator<br/>(pure)"]
  A["argv the user passes<br/>yolo import safehouse -- …"] --> T
  T --> R["Result:<br/>config fragment + gaps"]
  R --> TR["Trial launch<br/>(an in-memory user layer)"]
  R --> IM["yolo import<br/>(writes one file)"]
  IM --> L["Every later launch<br/>(reads the file)"]
```

The **detected setup** is everything the detector found, with the path that supplied each fact.
The **result** is the translated yolo configuration fragment plus a list of gaps
(`internal/compat/report.go`).

Each input lands in one of five kinds, each with a fixed disclosure word:

| Kind | Meaning | Word |
| :--- | :--- | :--- |
| Exact | yolo provides the same behavior | `mirrored` |
| Unneeded | the input has no effect worth keeping in yolo (a maintenance flag, an SSH mode) | `not needed` |
| Narrower or different | yolo provides a related behavior that never allows more | `approximated` |
| Not provided | yolo has no counterpart | `not mirrored` |
| Refused | yolo deliberately does not do this | `declined` |

A **refusal** stops the trial or import before anything runs or is written, and names its next
step. It is used where dropping the input would make the result wider than the source
([P5](#p5-never-wider-than-the-source)).

### 3.1 SandVault → yolo

| SandVault | yolo | Kind | Next step the report names |
| :--- | :--- | :--- | :--- |
| `claude`/`cl`, `codex`/`co`, `opencode`/`o`, `pi`/`p` | `packs: ["claude"]` and so on | mirrored | — |
| `gemini`/`g` | no pack | not mirrored | `yolo -- bash` and install it there, or ask for a pack |
| `muse`/`m` | `muse-code` exists in yolo for Meta's Muse Code CLI (`muse`); verify SandVault's `sv muse` targets the same CLI before mapping | not mirrored until verified | `yolo pack add muse-code` if it is Meta's Muse Code, or `yolo -- bash` |
| `shell`/`s` | `yolo -- bash` | mirrored | — |
| `build`, `uninstall` | — | refusal | these are SandVault's own commands; run them with `sv` |
| current directory or `[PATH]` under `/Users/Shared/sv-$USER` | the workspace, which must be the current directory ([NB-D4](#NB-D4)) | approximated: yolo shows the agent that one folder, where SandVault showed the whole shared area | `cd PATH && <the same command>` |
| a directory outside the shared area, or a `~` `PATH` | — | refusal: `sv` would never have shown the agent that folder | `cd` into the original shared area and use a container; no copy-to-Seatbelt import route is defined |
| `-- ARGS` | passed to the agent | mirrored | — |
| the agent's skip-permissions flag | set by the pack | mirrored | — |
| account plus Seatbelt | container only; Seatbelt setups deferred ([NB-D21](#NB-D21), [§6](#6-per-backend-support)) | approximated on a container; declined on Seatbelt setups | — |
| `-b` / `--browser` / `--chrome` | `packs = ["chrome-devtools"]`, a DevTools MCP server rather than a `SV_BROWSER_ENDPOINT` URL | approximated | — |
| `--lightpanda`, `-e`, `-i`, `-I` | none | not mirrored | none planned. The report says `--ios` needs a host bridge yolo does not ship |
| `-x` / `--no-sandbox` | none; `seatbelt-self` and `seatbelt-yolo-account` always use Seatbelt | declined | a container setup, where Seatbelt does not apply |
| `-N`, `-v`/`-vv`/`-vvv`, `-r`, `-n`, `--fix-permissions`, `--version`, `-h` | yolo installs agents itself; the others maintain SandVault | not needed | — |
| `-s` / `--ssh` | on a container setup a second `yolo` in the project joins the running jail; Seatbelt setups have no attach | not needed / not mirrored | — |
| `-c` / `--clone` | removed in SandVault itself | refusal | `sv-clone`, then the trial from the clone |
| `SANDVAULT_ARGS` | parsed as if it preceded the command line ([NB-D11](#NB-D11)) | — | — |
| dotfiles in `.../user/` | not read; the jail's shell is bash, not zsh | not mirrored | `host_files` for a file the agent needs |
| `authorized_keys.d` | — | not needed | — |
| host Homebrew tools on `PATH` | not read | not mirrored | list them in `install.nix`; `yolo check-deps` shows what a pack needs |
| agent logins in the account's home | not read (P2, and root-only) | not mirrored | a one-time `/login` in the jail ([NB-D22](#NB-D22)) |
| shared host network | container: bridge networking; Seatbelt setups: the host network | approximated / mirrored | — |

### 3.2 Safehouse → yolo

| Safehouse | yolo | Kind | Next step the report names |
| :--- | :--- | :--- | :--- |
| wrapped `claude`/`claude-code`, `codex`, `copilot`/`copilot-cli`, `kilo`/`kilocode`/`kilo-code`, `opencode`, `pi` | the pack: `claude`, `codex`, `copilot`, `kilo`, `opencode`, `pi` | mirrored | — |
| wrapped `aider`, `amp`, `auggie`, `cline`, `cursor-agent`/`cursor`/`agent`, `droid`, `gemini`, `goose`, or an app bundle (`65-apps`) | no pack | not mirrored | as for `sv gemini` |
| the agent's skip-permissions flag | removed; the pack sets it ([NB-D6](#NB-D6)) | mirrored | — |
| `NAME=VALUE` words after `--` | — | not mirrored; never written | put them in a dotenv file named in `[env]` `files` |
| workdir = current directory | workspace | mirrored | — |
| `--workdir=DIR` or `SAFEHOUSE_WORKDIR` other than the current directory | — | refusal | `cd DIR && …` ([NB-D4](#NB-D4)) |
| `--workdir=` (no workdir grant) | none; a yolo launch always has a workspace | not mirrored | run from an empty folder, where the explicit grants become the only `mounts` |
| `--add-dirs-ro`, `SAFEHOUSE_ADD_DIRS_RO`, `.safehouse` `add-dirs-ro=` | a read-only `mounts` entry for each path, each at a distinct `/ctx/<name>` ([NB-D18](#NB-D18)) | approximated: the path appears at `/ctx/<name>`, not its host path | a path holding credentials (`~/.aws`, `~/.ssh`, …) is reported by name as handing a credential in, as `cloud-credentials` would |
| `--add-dirs`, `SAFEHOUSE_ADD_DIRS`, `.safehouse` `add-dirs=` | `mounts` entry `{ host = …, at = "/ctx/<name>", write = true }` | approximated, as above | a path the mount rules refuse (overlapping the workspace, containing the home) is reported with that rule's own next step |
| linked-worktree common directory | mounted read-write (`worktreegit.go`) | mirrored | [HR-D12](herdr-integration.md#HR-D12) |
| `--env=FILE` | `[env]` `files = ["<absolute FILE>"]` ([NB-D12](#NB-D12), [NB-D22](#NB-D22)) | mirrored (or refusal per [NB-D12](#NB-D12)) | — |
| `--env-pass`, `SAFEHOUSE_ENV_PASS` | trial launch only: non-reserved set variables pass, disclosed by name without values; reserved names (`PATH`, `HOME`, `SHELL`, `USER`, `YOLO_*`) declined; unset names skipped and noted; never written to `.imported.toml` ([NB-D22](#NB-D22)) | approximated (trial) / not mirrored (import) | for import: put the variables in a dotenv file named in `[env]` `files` |
| `--env` (full host environment) | — | declined | `[env]` `files` with a dotenv file |
| `--append-profile=FILE.sb` with no `deny` | — | not mirrored. SBPL has no yolo counterpart | the file is named |
| `--append-profile=FILE.sb` containing a `deny` | — | refusal: dropping a deny widens the boundary | express it as `workspace_readonly` (writes) or by leaving the folder out (reads), then rerun with `--without-profile FILE` ([NB-D19](#NB-D19)) |
| `--enable=…` | per feature, [§3.3](#33-safehouse---enable-features) | — | — |
| `.safehouse` untrusted | not read ([NB-D5](#NB-D5)) | not mirrored | `--trust-workdir-config` on the trial or import |
| `--trust-workdir-config[=BOOL]` | honor the explicit true **or false** value for this run ([§3.4](#34-safehouse-trust-is-a-precedence-rule-not-an-or)) | mirrored | — |
| `--always-trust-workdir-config[=BOOL]` | honor its effect on this run only; yolo never writes `trusted-workdirs` ([§3.4](#34-safehouse-trust-is-a-precedence-rule-not-an-or)) | approximated: persistence is not mirrored | use Safehouse itself to change its trust record |
| `--allow-workdir-config-writes`, `--allow-profile-writes` | — | declined ([P7](#p7-the-source-cannot-be-edited-by-the-jail)) | — |
| `--stdout` (with or without a wrapped command) | — | refusal: this requests policy output, not execution | remove `--stdout` and use `yolo import safehouse --dry-run -- <remaining arguments>` for a non-executing translation report; use Safehouse for SBPL output |
| `--output` | no SBPL artifact is written | not mirrored | use Safehouse for an SBPL artifact |
| `--explain` | yolo always discloses; this flag alone does not prohibit execution | not needed | `yolo import safehouse --dry-run` for a non-executing report |
| shell functions | not read (P2) | not mirrored | `yolo import safehouse -- <the function's safehouse arguments>` ([NB-D15](#NB-D15)) |
| agent login in the real home | not read | declined | a one-time `/login` in the jail ([NB-D22](#NB-D22)) |

### 3.3 Safehouse `--enable` features

| Feature | yolo | Kind |
| :--- | :--- | :--- |
| `chromium-headless`, `chromium-full`, `playwright-chrome`, `agent-browser` | `chrome-devtools` pack | approximated |
| `cloud-credentials` | `aws-auth` pack (Bedrock-scoped credentials only) | approximated; the report states the scope |
| `process-control` | `host-processes` pack (a view, with no signaling) | approximated |
| `docker` | podman inside the jail on podman setups, not the host's Docker socket; nothing on Apple Container or Seatbelt setups | approximated / not mirrored |
| `ssh`, `gpg`, `keychain`, `1password`, `kubectl` | — | declined. These hand host credentials across, and yolo's boundary is that host credentials are absent. The step names the deploy key, `github` broker, or keychain design that applies |
| `shell-init` | — | declined: host dotfiles never enter |
| `wide-read` | — | declined ([P5](#p5-never-wider-than-the-source)); the step is a read-only `mounts` entry for the specific folders |
| `clipboard`, `macos-gui`, `microphone`, `spotlight`, `cleanshot`, `launch-services`, `vscode`, `xcode`, `lldb`, `electron`, `gpu`, `browser-native-messaging`, `cloud-storage`, `herdr` | — | not mirrored |
| `all-agents` | the agent packs that exist ([§3.2](#32-safehouse--yolo)) | approximated |
| `all-apps` | — | not mirrored |
| a name not in this table | — | reported as unknown, with the Safehouse version the table was written against ([NB-D8](#NB-D8)) |

### <a id="safehouse-trust-precedence"></a>3.4 Safehouse trust is a precedence rule, not an OR

`ResolveSafehouseTrust` (`internal/compat/trust.go`) follows Safehouse's
[trust resolver](https://github.com/eugene1g/agent-safehouse/blob/398d67ff25c3d85daf2f7bc57ed34f59dd1dcacd/bin/lib/policy/request.sh#L368-L432)
without its writes. A trusted-workdir record does not override an explicit false value.

1. Parse CLI booleans by Safehouse's [boolean rules](https://github.com/eugene1g/agent-safehouse/blob/398d67ff25c3d85daf2f7bc57ed34f59dd1dcacd/bin/lib/policy/constants.sh#L16-L41):
   trim whitespace and ignore case; `1`, `true`, `yes`, `on` are true; `0`, `false`, `no`,
   `off` and the empty string are false. Invalid CLI values refuse the request. The combination
   `--always-trust-workdir-config=true` and `--trust-workdir-config=false` also refuses, as
   Safehouse's [parser](https://github.com/eugene1g/agent-safehouse/blob/398d67ff25c3d85daf2f7bc57ed34f59dd1dcacd/bin/lib/cli/parse.sh#L219-L229)
   does; the step names the conflicting flags to remove.
2. `--always-trust-workdir-config=true` trusts this run. With an explicit false value, ignore
   this workdir's stored trust **for this run**, then continue down this list. Neither case
   changes Safehouse's trust file; the report names the unmirrored persistence.
3. An explicit `--trust-workdir-config` value wins next, including false.
4. If `SAFEHOUSE_TRUST_WORKDIR_CONFIG` is set, use the same boolean rules. An effective invalid
   value **refuses** the trial or import, naming the variable and its supported values to set
   (or to unset); it never means "continue untrusted." A higher-priority CLI choice bypasses
   this variable, as upstream does.
5. Only with no CLI or environment decision does the canonical workdir's `trusted-workdirs`
   entry apply (unless excluded in step 2). Otherwise the default is untrusted.

`.safehouse` is read only when the result is trusted. Copied policy-only requests retain
Safehouse's no-execution meaning: `--stdout` before the wrapped command refuses before a trial or
import does anything; a copied argument list with no wrapped command refuses for `yolo try` and
for writing an import file, naming `yolo import safehouse --dry-run -- <the copied arguments>`
(which reports the policy-only setup without writing or launching).

---

## <a id="the-import"></a>4. The import (`yolo import`)

```console
$ yolo import sandvault [--setup <name>] [--dry-run] [--replace]
$ yolo import safehouse [--trust-workdir-config] [--without-profile FILE] [--dry-run] [--replace] [-- <safehouse arguments>]
$ yolo import --remove
```

Implemented in `internal/cli/import.go` and `internal/config/importedfile.go`.

- **Host-only and workspace-scoped.** Must run from the workspace on the host. In a jail it
  refuses and names the host command. It refuses a folder no launch may use
  (`paths.WorkspaceScopeBreach`, per [BB-D57](../design/boundary-broker.md#BB-D57)).
- **Output** is the report (each translated item with its kind and source path, then every gap
  with its next step), then the file written, then one line saying it applies from the next fresh
  launch. `--dry-run` prints the report and the file contents and writes nothing.
- **The file** is `~/.config/yolo-jail/workspaces/<slug>-<12-hex-sha256>.imported.toml`. It uses
  the same stem and canonicalization (`resolveWorkspaceForFile`) as the per-workspace switch file
  ([BB-D53](../design/boundary-broker.md#BB-D53)), in TOML, with its own header and key set
  ([NB-D2](#NB-D2)). It holds `workspace`, an `[imported]` provenance table (`tool`, `version`,
  `date`, `source_files`, `lock_hashes`) and only these configuration keys: `packs`, `mounts`,
  `env.files`, `workspace_readonly`, and `setup`. Any other key is refused with a next step. A
  file whose `workspace` does not resolve to the workspace is ignored with a warning.
- **How it is read:** as a user layer for that one workspace at `--user-layer` precedence
  ([config/README.md](config/README.md#merge-order)), for jail launches and their inspection
  commands only: `LoadConfig` / `LoadReadableConfig`, `LoadPacks` / `LoadEffectivePacks`,
  `LoadRWMounts`, `validateMountScope`, `yolo check`, `yolo config dump`, and `yolo config why`
  ([NB-D14](#NB-D14)). Nested inherited scope (`LoadConfigWithoutWorkspaceFile*`) and host-notch
  commands (`yolo host --`, `yolo host apply`) do not consume it.
- **Required source locks are enforced post-composition.** Required lock targets from `[imported]`
  provenance (or trial translator output) are unioned into effective `workspace_readonly` after
  all workspace, local, and included configuration is composed (`internal/config/importedfile.go`,
  `internal/cli/run/mounts.go`), surviving workspace `[]` and legacy JSONC `null` overrides
  ([NB-D17](#NB-D17)). Missing or escaping targets, or a backend where `roBindsUnsupported` is
  non-empty, refuse before launching rather than warning and skipping.
- **Setup selection.** Both Safehouse and SandVault imports run on a container setup
  (`apple-container-self` or `podman-self`, [NB-D21](#NB-D21), [§6](#6-per-backend-support)).
  Neither writes a `setup` key unless the user passes `--setup <container-setup>`; otherwise
  yolo's default container setup applies. Selecting `seatbelt-self` or `seatbelt-yolo-account` —
  by `--setup` or through composed configuration — refuses for either source.
- **Launch disclosure.** Every launch that reads `.imported.toml` prints one line naming the file
  and the source tool ([NB-D10](#NB-D10)).
- **Safe writes and removal.** Without `--replace`, an import over an existing file prints the
  diff and exits 1, naming `--replace`. Re-importing with `--replace` after source-file hash drift
  prints the diff first. Writes are atomic via temporary file and rename ([NB-D7](#NB-D7)).
  `--remove` deletes the file whichever tool wrote it.
- **No secrets written.** No environment variable value enters `.imported.toml`. `--env=FILE` is
  recorded as an absolute path under `[env]` `files` subject to [NB-D12](#NB-D12).
- **Degenerate cases and `--global`.** Nothing detected exits 1 naming what was checked; an empty
  config fragment writes no file; both tools detected refuses naming both spellings
  ([NB-D13](#NB-D13)); exact duplicates against user configuration are dropped and named
  ([NB-D14](#NB-D14)). `--global` prints a `config.toml` block to paste and writes nothing
  ([OQ-NB4](#decision-ledger)).

---

## <a id="the-trial"></a>5. The trial (`yolo try`)

```console
$ yolo try sandvault [--setup <name>] [--dry-run] <sandvault arguments>
$ yolo try safehouse [--setup <name>] [--trust-workdir-config] [--without-profile FILE] [--dry-run] -- <safehouse arguments>
```

Implemented in `internal/cli/try.go` and `internal/cli/run/`.

A trial starts only when the user runs `yolo try <tool>` explicitly ([NB-D20](#NB-D20)); a
missing or unknown `<tool>` refuses and names `sandvault` and `safehouse`. When an ordinary host
launch finds no selected packs and its read-only detection pass finds a usable SandVault or
Safehouse setup, `(*Options).warnIfNoPacks` (`internal/cli/run/run.go`) prints the exact
`yolo try <tool> …` command to run (or both spellings when both are detected, [NB-D13](#NB-D13)).
That pointer is host-only (never emitted inside a jail) and never blocks or fails a packless
launch.

A trial launch:

1. **Refuses when a jail is running for the workspace**, naming `yolo stop`: an attach never
   re-stages, so a trial joining a plain jail would not apply, and a plain launch joining a trial
   jail would get packs nobody imported. A plain launch attaching to a running trial jail says so
   on its first line.
2. **Refuses when an import file exists** for the workspace, naming a plain launch or
   `yolo import --remove`.
3. Runs the detector and the translator ([§3](#3-one-translator-two-sinks)) with `--setup`,
   `--dry-run`, `--trust-workdir-config`, and `--without-profile`.
4. Hands the result to the launch as an in-memory user layer (`TrialLayer`) through the same
   `.imported.toml` reader ([NB-D1](#NB-D1), [NB-D16](#NB-D16)). For Safehouse, non-reserved set
   `--env-pass` / `SAFEHOUSE_ENV_PASS` variables pass as trial-only launch grants, disclosed by
   name without values ([NB-D22](#NB-D22)). Neither the layer nor the grants are inherited by
   nested launches.
5. Prints the disclosure block ([§5.2](#52-the-disclosure)) before anything is built.
6. Launches on a container setup ([NB-D9](#NB-D9), [NB-D21](#NB-D21), [§6](#6-per-backend-support)),
   using `<workspace>/.yolo/` like any ordinary launch (disclosing its creation and `rm -rf .yolo`
   undo when newly created, [NB-D23](#NB-D23)) and enforcing required source locks
   ([P7](#p7-the-source-cannot-be-edited-by-the-jail), [NB-D17](#NB-D17)).
7. Prints a final line naming `yolo import <tool>` and the file the import would write.

Because both `yolo try` and `yolo import` use a container setup and `<workspace>/.yolo/`, a
`/login` made during the trial survives import with no move step.

### 5.1 Detection

All probes are reads (`internal/compat/detect.go`). None uses `sudo`, and none runs either tool
([P2](#p2-read-never-run), [NB-D3](#NB-D3)).

| Tool | A setup is **present** when | It is **partial** when | Version from |
| :--- | :--- | :--- | :--- |
| SandVault | the install marker exists **and** the `sandvault-$USER` account exists in the local directory | only one of the two exists, or the shared workspace is missing. Reported with SandVault's own step (`sv build`); no trial or import | the `readonly VERSION=` line of `sv`, read as text, from `PATH` or the Homebrew prefix; unknown when `sv` is a shell alias |
| Safehouse | any of: a `SAFEHOUSE_*` variable is set, the current directory has a `.safehouse` file, the current directory is in `trusted-workdirs`, or the user passed `-- <safehouse arguments>` | `safehouse` is on `PATH` and none of the others holds. A trial or import still runs with an empty boundary and the named agent, reporting that shell functions could not be read | the bundled script's version string, read as text; unknown when `safehouse` is not on `PATH` |

On Linux neither tool runs natively, so a Safehouse setup is a `.safehouse` file in a cloned
project or arguments the user passes. With no `trusted-workdirs` there, `.safehouse` is read only
with `--trust-workdir-config`.

### 5.2 The disclosure

The trial disclosure block is non-suppressible ([P6](#p6-the-trial-is-disclosed)). What yolo adds
comes first, followed by the backend line, the five disclosure words, the `state:` line when
`<workspace>/.yolo/` is newly created ([NB-D23](#NB-D23)), and the final `Keep it:` line naming
`yolo import <tool>` and the `.imported.toml` path:

```text
Trying yolo on your SandVault 1.32.0 setup — no configuration written. yolo adds: <the packs'
  environment summary: pinned packages, composed agent config, skills, brokers>.
  backend:      Apple Container (SandVault's account boundary is approximated by a VM)
  mirrored:     claude (sv claude)
  approximated: workspace /Users/Shared/sv-you/repos/app only, not the whole shared area
                --browser → chrome-devtools MCP (no SV_BROWSER_ENDPOINT)
  not mirrored: Homebrew tools on PATH → list them in "install.nix"
                agent login → one /login in the jail; your SandVault login is untouched
  state:        created .yolo/ in this project (untracked in git); undo with: rm -rf .yolo
  Keep it: yolo import sandvault   (writes ~/.config/yolo-jail/workspaces/app-3f9c….imported.toml)
```

---

## <a id="per-backend-support"></a>6. Per-backend support

| | `seatbelt-self` | `seatbelt-yolo-account` | Apple Container (`apple-container-self`) | podman (macOS, `podman-self`) | podman (Linux, `podman-self`) |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **SandVault trial** | declined: runs as the host user, wider in kind than SandVault's separate account ([P5](#p5-never-wider-than-the-source)). Names the container trial | declined: `DenyDefaultProfile` still allows `com.apple.DiskArbitration.diskarbitrationd`, and granting `_yolojail` access in place would modify SandVault's ACLs ([P3](#p3-own-file-only)). Names the container trial | ✅ the workspace is bind-mounted; the host user owns it | ✅ | n/a: SandVault is macOS-only |
| **SandVault import** | declined, as above | declined, including `--setup seatbelt-yolo-account`, until the DiskArbitration delta is closed and a provenance-preserving migration is designed. No copy-then-import route is offered | ✅ ([NB-D21](#NB-D21)) | ✅ | n/a |
| **Safehouse trial** | declined: `DenyDefaultProfile` still opens `(allow ipc-posix-sem)` for all names, `(allow network-bind/inbound (local ip))`, and host-cache aliasing, with no native Safehouse-parity measurement yet ([P5](#p5-never-wider-than-the-source)). Names the container trial | declined: carries the same profile deltas and requires `/Users/Shared/yolo` workspace placement with ACLs, so a Safehouse workspace in `$HOME` cannot run in place | ✅ subject to the read-only gate below | ✅ | ✅ from a `.safehouse` file or passed arguments |
| **Safehouse import** | declined, as above | declined, as above | ✅ subject to the read-only gate below, including every later imported launch | ✅ | ✅ |
| Mount paths | real host paths (not offered for either source) | real host paths (not offered for either source) | `/ctx/<name>` | `/ctx/<name>` | `/ctx/<name>` |
| How close the boundary is | `(deny default)` adapted from Safehouse, but wider in the named operations above and unmeasured for compatibility | separate `_yolojail` account plus `DenyDefaultProfile`, but allows DiskArbitration and cannot read `/Users/Shared/sv-$USER` without changing SandVault's ACLs | a VM boundary, stronger in kind than both tools; the paths differ | as Apple Container | as Apple Container |

**Read-only gate:** any trial, import, or later imported launch needing a read-only grant or
source lock requires **Apple Container 1.1.0 or later with a known version**. An older or
unreadable version refuses before writing or launching, naming the upgrade or
`--setup podman-self` (`roBindsUnsupported` in
[`backendcaps.go`](../../internal/cli/run/backendcaps.go)).

**Seatbelt boundary evidence:** both `seatbelt-self` and `seatbelt-yolo-account` run
`DenyDefaultProfile` ([`runplan.go`](../../internal/macosuser/runplan.go),
[`seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go)), a `(deny default)` profile
adapted from Agent Safehouse that already withholds `file-mount` and `network-auth` and explicitly
denies `com.apple.coreservices.appleevents` and `appleevent-send`. Three specific differences
remain against the source tools' boundaries:

- `com.apple.DiskArbitration.diskarbitrationd` is in the mach-lookup allowlist
  (`seatbeltdeny.go`), whereas SandVault emits an explicit
  [disk-arbitration deny](https://github.com/webcoyote/sandvault/blob/ad05889e9f5f7d63460d6e56a2586c724b14bcd0/sv#L1617-L1627);
- `(allow ipc-posix-sem)` for all names and `(allow network-bind (local ip))` /
  `(allow network-inbound (local ip))` (`seatbeltdeny.go`) are broader than Safehouse's base
  policy;
- `seatbelt-self` aliases host caches read-write by default
  ([`cachealias.go`](../../internal/macosuser/cachealias.go)).

Neither `seatbelt-self` nor `seatbelt-yolo-account` is auto-detected for a trial or import; any
trial or imported launch reaching either setup refuses for both sources.

---

## 7. Non-goals

- **No export.** yolo does not write `.sb` files, `.safehouse` files, or SandVault settings
  ([`agent-safehouse.md` §7.2](../research/agent-safehouse.md#72-where-they-genuinely-disagree) C).
- **No SBPL passthrough.** Appended `.sb` profiles are gaps or refusals and never enter yolo's
  profile.
- **No reading of the other tool's agent state.** yolo does not read SandVault's account home or
  Safehouse's real `~/.claude`.
- **No ongoing sync.** An import is a snapshot; re-run `yolo import --replace` after changing the
  other tool.
- **No shell parsing.** Shell functions and startup files are never parsed ([P2](#p2-read-never-run)).
- **No host-notch consumption.** `.imported.toml` and trial layers are not consumed by
  `yolo host --` or `yolo host apply`.

---

## 8. Adoption record (SandVault and Safehouse)

Items evaluated alongside [`agent-safehouse.md` §8](../research/agent-safehouse.md#8-what-to-adopt--ranked-by-value-against-cost)
and [`sandvault-macos-privileges.md`](../research/sandvault-macos-privileges.md):

| # | From | What | Disposition |
| :--- | :--- | :--- | :--- |
| <a id="A1"></a>A1 | SandVault | `sv-clone`: clone a repository into the shared area and add a `sandvault` remote in the source repository | Deferred candidate for `seatbelt-yolo-account` onboarding |
| <a id="A2"></a>A2 | SandVault | Profile mount denies and mach-lookup denies for disk arbitration, network authentication, and Apple Events | Mostly built in `DenyDefaultProfile` (`seatbeltdeny.go`): mounting and network authentication are denied by default, and Apple Events are denied explicitly. Only `com.apple.DiskArbitration.diskarbitrationd` remains allowed |
| <a id="A3"></a>A3 | SandVault | Passwordless runtime switching with non-interactive probe refusing and naming `build --rebuild` | Shortlisted in [`sandvault-macos-privileges.md`](../research/sandvault-macos-privileges.md) |
| <a id="A4"></a>A4 | SandVault | Dedicated account keychain | Rejected by [OQ-KC4](../design/keychain-from-a-jail.md#8-decision-ledger) (2026-10-10): the keychain is always the host's |
| <a id="A5"></a>A5 | SandVault | Session cleanup that spares sibling sessions | Part of [`jail-keeper.md`](jail-keeper.md) |
| <a id="A6"></a>A6 | SandVault | Host-side iOS Simulator bridge over HTTP on localhost | Deferred candidate macOS loophole pack |
| <a id="A7"></a>A7 | SandVault | Nested-sandbox note (`swift`/`xcodebuild` `--disable-sandbox` under Seatbelt) | Briefing text for Seatbelt setups; `-x` switch declined in [§3.1](#31-sandvault--yolo) |
| <a id="A8"></a>A8 | SandVault | `SANDVAULT_ARGS` default arguments from an environment variable | Rejected: yolo's configuration file is where defaults live |
| <a id="A9"></a>A9 | Safehouse | Linked-worktree common directory mounted read-write | Matches [HR-D12](herdr-integration.md#HR-D12) (built) |
| <a id="A10"></a>A10 | Safehouse | `.safehouse` untrusted by default and unwritable from the sandbox | Parallels [OQ-AS3](../research/agent-safehouse.md#OQ-AS3) and [RC-D24](config/rulings.md#RC-D24); honored by [NB-D5](#NB-D5) and [P7](#p7-the-source-cannot-be-edited-by-the-jail) |
| <a id="A11"></a>A11 | Safehouse | Browser Policy Builder | Not adopted; `yolo init` and `yolo import` fill its role |
| <a id="A12"></a>A12 | Both | Agent-name commands (`sv claude`, `safehouse claude`) | Settled by [NB-D20](#NB-D20) as `yolo try <tool>` rather than a `yolo <agent>` shorthand |

---

## <a id="why-its-this-way"></a><a id="decision-ledger"></a>9. Why it's this way — decision ledger

Designer decisions (`NB-D1`–`NB-D23`), reversible by the owner, plus [`OQ-NB4`](#OQ-NB4) closed by standing
rulings.

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-NB4"></a>[`OQ-NB4`](#OQ-NB4) | **Closed without a ruling owed, by standing rulings.** An import covers one workspace; `--global` prints a `config.toml` block to paste and writes nothing. A yolo-owned machine-wide layer would be the withdrawn `config.local.jsonc` ([`userlayer.go`](../../internal/config/userlayer.go)), and printing a block follows [BB-D57](../design/boundary-broker.md#BB-D57) under [OQ-BB12](../design/boundary-broker.md#15-decision-ledger) | 2026-10-08 | [§4](#4-the-import-yolo-import) | `internal/cli/import.go` |
| <a id="NB-D1"></a>NB-D1 | *Designer decision (owner may overturn).* One pure translator for the trial and the import; for each fixture setup, the trial's in-memory layer and the import file's configuration keys are equal up to [NB-D16](#NB-D16) | 2026-10-08 | [§3](#3-one-translator-two-sinks) | `internal/compat/translate.go` |
| <a id="NB-D2"></a>NB-D2 | *Designer decision (owner may overturn).* The import writes a separate `.imported.toml` beside the legacy per-workspace `.jsonc` switch file and adds no keys to that file; it holds TOML configuration (`packs`, `mounts`, `env.files`, `workspace_readonly`, `setup`) and is read as a user layer ([NB-D14](#NB-D14)) | 2026-10-08 | [§4](#4-the-import-yolo-import) | `internal/config/importedfile.go` |
| <a id="NB-D3"></a>NB-D3 | *Designer decision (owner may overturn).* Neither tool is ever executed; versions are read as text from their scripts ([P2](#p2-read-never-run)) | 2026-10-08 | [§5.1](#51-detection) | `internal/compat/detect.go` |
| <a id="NB-D4"></a>NB-D4 | *Designer decision (owner may overturn).* A `PATH` or `--workdir` other than the current directory is refused, naming `cd <it> && <the same command>` | 2026-10-08 | [§3.1](#31-sandvault--yolo) | `internal/compat/translate.go` |
| <a id="NB-D5"></a>NB-D5 | *Designer decision (owner may overturn).* `.safehouse` is read only when the ordered trust resolution in [§3.4](#34-safehouse-trust-is-a-precedence-rule-not-an-or) trusts it; explicit false beats stored trust, invalid effective env or CLI booleans refuse, and no trust-file writes occur | 2026-10-08 | [§3.4](#34-safehouse-trust-is-a-precedence-rule-not-an-or) | `internal/compat/trust.go` |
| <a id="NB-D6"></a>NB-D6 | *Designer decision (owner may overturn).* Agent skip-permissions flags (`--dangerously-skip-permissions`, `--dangerously-bypass-approvals-and-sandbox`, `--yolo`, `--dangerously-allow-all`, and similar) are stripped because the pack sets that mode; other arguments pass unchanged | 2026-10-08 | [§3.2](#32-safehouse--yolo) | `internal/compat/translate.go` |
| <a id="NB-D7"></a>NB-D7 | *Designer decision (owner may overturn).* An import over an existing file prints the diff and exits 1 unless `--replace`; `--replace` writes atomically via temp file + rename; `--remove` deletes it whichever tool wrote it; `--dry-run` writes nothing | 2026-10-08 | [§4](#4-the-import-yolo-import) | `internal/cli/import.go` |
| <a id="NB-D8"></a>NB-D8 | *Designer decision (owner may overturn).* Mapping tables are one table in code, stamped with the tool versions they were written against; unknown flags, features, or agents are reported as unknown naming that version | 2026-10-08 | [§3.3](#33-safehouse---enable-features) | `internal/compat/translate.go` |
| <a id="NB-D9"></a>NB-D9 | *Designer decision (owner may overturn).* A trial uses yolo's normal container setup selection (or an explicit `--setup <container-setup>` per [NB-D21](#NB-D21)), and [§6](#6-per-backend-support)'s Seatbelt refusals apply to whatever was selected | 2026-10-08 (amended 2026-12-02) | [§5](#5-the-trial-yolo-try) | `internal/cli/try.go` |
| <a id="NB-D10"></a>NB-D10 | *Designer decision (owner may overturn).* Every launch that reads an imported file prints one line naming it and the tool it came from | 2026-10-08 | [§4](#4-the-import-yolo-import) | `internal/cli/run/preflight.go` |
| <a id="NB-D11"></a>NB-D11 | *Designer decision (owner may overturn).* `SANDVAULT_ARGS` is split with SandVault's quoting rules (one `xargs` word per argument) and placed before the command line | 2026-10-08 | [§3.1](#31-sandvault--yolo) | `internal/compat/xargs.go` |
| <a id="NB-D12"></a>NB-D12 | *Designer decision (owner may overturn).* `--env=FILE` is recorded as its absolute path under `[env]` `files`; lines using `$`-expansion, command substitution, or setting `PATH`, `HOME`, `SHELL`, `USER`, or `YOLO_*` are reported and cause refusal until copied without those lines | 2026-10-08 | [§3.2](#32-safehouse--yolo) | `internal/compat/translate.go` |
| <a id="NB-D13"></a>NB-D13 | *Designer decision (owner may overturn).* When both tools are detected, import and trial refuse naming both spellings; the empty-packs pointer names both | 2026-10-08 | [§4](#4-the-import-yolo-import) | `internal/compat/detect.go`, `internal/cli/run/run.go` |
| <a id="NB-D14"></a>NB-D14 | *Designer decision (owner may overturn).* For jail launches and their inspection commands only, `.imported.toml` is read as a user layer for its workspace at `--user-layer` precedence (`LoadPacks` and `LoadRWMounts` included; host-notch readers excluded), dropping and naming exact list duplicates | 2026-10-08 | [§4](#4-the-import-yolo-import) | `internal/config/importedfile.go` |
| <a id="NB-D15"></a>NB-D15 | *Designer decision (owner may overturn).* `yolo import safehouse -- <args>` parses Safehouse's argv grammar (flags end at `--` or first positional; `NAME=VALUE` after `--` reported, never written); `--stdout` refuses with `--dry-run` as its step; `--explain` alone is not policy-only | 2026-10-08 | [§3.2](#32-safehouse--yolo) | `internal/compat/safehouse.go`, `internal/cli/import.go` |
| <a id="NB-D16"></a>NB-D16 | *Designer decision (owner may overturn).* Trial and import may differ in at most two ways: an explicit `--setup` override and trial-only `--env-pass` grants ([NB-D22](#NB-D22)); provenance fields are not configuration; `yolo try … --dry-run` prints the in-memory layer | 2026-10-08 (amended 2026-12-02) | [P1](#p1-one-translator) | `internal/cli/try.go` |
| <a id="NB-D17"></a>NB-D17 | *Designer decision (owner may overturn).* Every workspace file the translator read is a required source lock, unioned into effective `workspace_readonly` after all configuration composition (surviving `[]` and legacy JSONC `null`); inability to enforce any required lock refuses before launching, including Apple Container `< 1.1.0` or unknown version | 2026-10-08 | [P7](#p7-the-source-cannot-be-edited-by-the-jail) | `internal/config/importedfile.go`, `internal/cli/run/mounts.go`, `integration/compat_import_try_test.go` |
| <a id="NB-D18"></a>NB-D18 | *Designer decision (owner may overturn).* Each grant mounts at `/ctx/<basename>`, deduplicating collisions as `/ctx/<basename>-2`, etc. in source order | 2026-10-08 | [§3.2](#32-safehouse--yolo) | `internal/compat/translate.go` |
| <a id="NB-D19"></a>NB-D19 | *Designer decision (owner may overturn).* Appended `.sb` profiles are scanned as text for `(deny`; any match refuses until dropped with `--without-profile FILE`, which quotes the dropped denies | 2026-10-08 | [§3.2](#32-safehouse--yolo) | `internal/compat/translate.go` |
| <a id="NB-D20"></a><a id="OQ-NB1"></a>**NB-D20 ([OQ-NB1](#OQ-NB1))** | *Designer decision (2026-12-02, reversible by the owner).* Explicit `yolo try <tool>` command, plus a host-only read-only detection pointer in `(*Options).warnIfNoPacks` when no packs are selected | 2026-12-02 | [§5](#5-the-trial-yolo-try) | `internal/cli/try.go`, `internal/cli/run/run.go` |
| <a id="NB-D21"></a><a id="OQ-NB2"></a>**NB-D21 ([OQ-NB2](#OQ-NB2))** | *Designer decision (2026-12-02, reversible by the owner).* Container setups (`apple-container-self` or `podman-self`) for both SandVault trial and import; `seatbelt-self` and `seatbelt-yolo-account` remain refused ([§6](#6-per-backend-support)) | 2026-12-02 | [§4](#4-the-import-yolo-import), [§5](#5-the-trial-yolo-try), [§6](#6-per-backend-support) | `internal/cli/import.go`, `internal/cli/try.go` |
| <a id="NB-D22"></a><a id="OQ-NB3"></a>**NB-D22 ([OQ-NB3](#OQ-NB3))** | *Designer decision (2026-12-02, reversible by the owner).* Host agent logins never cross; `--env-pass` / `SAFEHOUSE_ENV_PASS` passes for the trial launch only (disclosed by name without values, reserved names declined); `--env=FILE` imports as `[env]` `files` | 2026-12-02 | [§3.2](#32-safehouse--yolo), [§5](#5-the-trial-yolo-try) | `internal/compat/translate.go`, `internal/cli/run/trial_test.go` |
| <a id="NB-D23"></a><a id="OQ-NB5"></a>**NB-D23 ([OQ-NB5](#OQ-NB5))** | *Designer decision (2026-12-02, reversible by the owner).* A trial uses `<workspace>/.yolo/` like any ordinary launch and discloses its creation with `rm -rf .yolo` when newly created, so a trial `/login` survives `yolo import <tool>` | 2026-12-02 | [§5](#5-the-trial-yolo-try), [§5.2](#52-the-disclosure) | `internal/cli/try.go` |
