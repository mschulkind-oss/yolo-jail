# Coming from SandVault or Agent Safehouse

You can bring an existing **SandVault** or **Agent Safehouse** setup into yolo without writing a
configuration file from scratch. `yolo try` runs the translated setup from memory so you can see
what yolo's environment adds; `yolo import` writes the same configuration to a per-workspace file
for every later launch.

## Environment first

Both SandVault and Agent Safehouse describe the sandbox boundary and which agent to run, while
leaving tools, agent settings, skills, and model routing to your host. When you try or import one
of those setups, yolo translates your boundary (`mounts`, `[env]` `files`, `workspace_readonly`,
and `setup`) and your agent choice (`packs`), then supplies yolo's own environment around it:

- **Tools and packages.** Pinned Nix packages and `mise` tool versions inside the jail, without
  changing your host machine.
- **Agent settings, skills, and house rules.** Composed into each selected agent's config files on
  every launch.
- **Providers and logins.** Model routing through the wire bridge and host-kept logins, with your
  host SSH keys, cloud credentials, and agent logins kept out of reach.

Neither `yolo try` nor `yolo import` executes `sv`, `safehouse`, or your shell startup files
(`~/.zshrc`, `~/.bashrc`). Both read files, environment variables, and (for SandVault) the local
user directory (`dscl`) read-only.

---

## Try it without writing config: `yolo try`

Run `yolo try` from your project workspace on the host:

```bash
# SandVault (from a workspace under /Users/Shared/sv-$USER)
yolo try sandvault claude

# Agent Safehouse (pass Safehouse flags and wrapped command after --)
yolo try safehouse --trust-workdir-config -- claude
```

If you run an ordinary packless launch (`yolo -- bash`) on the host and yolo detects a usable
SandVault or Safehouse setup, the empty-packs notice prints the `yolo try <tool>` command to run.

What `yolo try` does:

1. **Writes no configuration file.** The translated configuration runs as an in-memory user layer for
   that launch.
2. **Discloses everything before building.** Every trial prints what yolo adds first, then the
   backend line and every input categorized as `mirrored`, `approximated`, `not mirrored`,
   `declined`, or `not needed`.
3. **Uses `<workspace>/.yolo/` for jail home state.** If `<workspace>/.yolo/` did not exist before
   the trial, the disclosure names it and `rm -rf .yolo` as the undo. Keeping one home layout means
   a `/login` you do during the trial survives `yolo import`.
4. **Passes `--env-pass` / `SAFEHOUSE_ENV_PASS` for the trial only.** Non-reserved set variables
   are passed into the trial launch and disclosed by name (never by value). Reserved names
   (`PATH`, `HOME`, `SHELL`, `USER`, `YOLO_*`) are declined.
5. **Locks workspace source files read-only.** Any workspace file the translator read (such as
   `.safehouse`, an appended `.sb` profile, or a dotenv file) is locked read-only inside the jail.

Useful flags:

- `--setup <name>` — choose a container setup (`podman-self` or `apple-container-self`).
- `--trust-workdir-config[=BOOL]` / `--always-trust-workdir-config[=BOOL]` — honor Safehouse's
  ordered `.safehouse` trust rules for this run without modifying Safehouse's `trusted-workdirs`.
- `--without-profile FILE` — drop a Safehouse `.sb` profile that contains `(deny` rules.
- `--dry-run` — print the disclosure and in-memory layer without launching or creating `.yolo/`.

`yolo try` refuses when a jail is already running for the workspace (run `yolo stop` first), when
an imported file already exists (run a plain `yolo` launch or `yolo import --remove`), on Seatbelt
setups, or on policy-only Safehouse requests (`--stdout` or no wrapped command; use
`yolo import safehouse --dry-run -- ...` instead).

---

## Keep it for later launches: `yolo import`

When you want to keep the translated setup, run `yolo import` from the workspace on the host:

```bash
yolo import sandvault
yolo import safehouse --trust-workdir-config -- claude
```

`yolo import` uses the exact same translator as `yolo try` and writes one per-workspace file:

```text
~/.config/yolo-jail/workspaces/<slug>-<hash>.imported.toml
```

What `yolo import` does:

- **Applies on every fresh launch in that workspace.** Every launch that reads the file prints a
  one-line disclosure (`Imported from <tool>: <path>`).
- **Never overwrites silently.** If `.imported.toml` already exists (or a source file changed),
  `yolo import` prints the diff and exits 1 unless you pass `--replace`.
- **Never writes secrets or `--env-pass`.** Environment variable values are never written to
  `.imported.toml`. Safehouse `--env=FILE` is recorded as an absolute path under `[env]` `files`
  (files using `$`-expansion, command substitution, or setting `PATH`, `HOME`, `SHELL`, `USER`, or
  `YOLO_*` are refused with a next step). `--env-pass` is reported as `not mirrored` on import;
  put those variables in a dotenv file under `[env]` `files` instead.
- **Keeps source locks enforced.** Workspace files read during translation remain locked read-only
  in `workspace_readonly` after all workspace, local, and included config is composed — even if a
  workspace config sets `workspace_readonly = []` or legacy JSONC `null`.
- **Inspect or remove anytime.** Use `--dry-run` to print the report and file contents without
  writing, `--global` to print a `config.toml` block to paste without writing, and
  `yolo import --remove` to delete the workspace's `.imported.toml`.

---

## Per-backend support

Both `yolo try` and `yolo import` run on container setups (`podman-self` or
`apple-container-self`). Seatbelt setup compatibility (`seatbelt-self` and `seatbelt-yolo-account`)
is declined because Seatbelt's current profile and workspace placement rules are wider or require
ACLs that would modify SandVault's tree.

| | `seatbelt-self` | `seatbelt-yolo-account` | Apple Container (`apple-container-self`) | podman (macOS, `podman-self`) | podman (Linux, `podman-self`) |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **SandVault trial** | declined: runs as the host user, wider in kind than SandVault's separate account. Names the container trial | declined: `DenyDefaultProfile` still allows `com.apple.DiskArbitration.diskarbitrationd`, and granting `_yolojail` access in place would modify SandVault's ACLs. Names the container trial | ✅ the workspace is bind-mounted; the host user owns it | ✅ | n/a: SandVault is macOS-only |
| **SandVault import** | declined, as above | declined, including `--setup seatbelt-yolo-account`, until the DiskArbitration delta is closed and a provenance-preserving migration is designed. No copy-then-import route is offered | ✅ | ✅ | n/a |
| **Safehouse trial** | declined: `DenyDefaultProfile` still opens `(allow ipc-posix-sem)` for all names, `(allow network-bind/inbound (local ip))`, and host-cache aliasing, with no native Safehouse-parity measurement yet. Names the container trial | declined: carries the same profile deltas and requires `/Users/Shared/yolo` workspace placement with ACLs, so a Safehouse workspace in `$HOME` cannot run in place | ✅ subject to the read-only gate below | ✅ | ✅ from a `.safehouse` file or passed arguments |
| **Safehouse import** | declined, as above | declined, as above | ✅ subject to the read-only gate below, including every later imported launch | ✅ | ✅ |
| Mount paths | real host paths (not offered for either source) | real host paths (not offered for either source) | `/ctx/<name>` | `/ctx/<name>` | `/ctx/<name>` |
| How close the boundary is | `(deny default)` adapted from Safehouse, but wider in the named operations above and unmeasured for compatibility | separate `_yolojail` account plus `DenyDefaultProfile`, but allows DiskArbitration and cannot read `/Users/Shared/sv-$USER` without changing SandVault's ACLs | a VM boundary, stronger in kind than both tools; the paths differ | as Apple Container | as Apple Container |

**Read-only gate:** any trial, import, or later imported launch needing a read-only grant or
source lock requires **Apple Container 1.1.0 or later with a known version**. An older or
unreadable version refuses before writing or launching, naming the upgrade or `--setup podman-self`.

---

## What does not cross

- **Host agent logins.** Log in once inside the jail (`/login`); your host `~/.claude` or
  SandVault account home is never read or modified.
- **Shell functions.** Safehouse functions in `~/.zshrc` or `~/.bashrc` are not parsed; pass
  their flags after `--` (`yolo try safehouse -- ...` or `yolo import safehouse -- ...`).
- **SBPL `.sb` profiles.** Appended profiles without `(deny` rules are reported as `not mirrored`;
  profiles with `(deny` rules refuse unless you drop them with `--without-profile FILE` after
  expressing the restriction in yolo (for example via `workspace_readonly`).
- **Ongoing sync.** `yolo import` is a one-time snapshot. After importing, edit your yolo config
  normally (`yolo pack`, `yolo config set`), or re-run `yolo import --replace` if you update the
  other tool's setup.
