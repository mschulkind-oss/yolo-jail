# Security and Threat Model

This page says what yolo's isolation does, what it is built to stop, and what it does not stop. It
is written for an engineer who should be skeptical of a tool that runs an autonomous agent next to
their credentials. Where a limit exists, the page states it plainly.

**The short version.** yolo defends against an eager, misguided agent: a helper that hunts for a
token to finish its task, pushes a branch nobody asked for, or edits its own permissions. It does
not defend against a determined adversary, and it does not make code that ran in a workspace safe to
run later on your machine.

## How isolation works

**Your credentials are absent, not hidden.** A container jail has its own home and its own network.
Your SSH keys, `~/.aws`, cloud tokens, keychains and yolo's own user config
(`~/.config/yolo-jail`) are not mounted, so an agent cannot read them however helpful it means to
be. On a Mac, the Seatbelt setups run the agent under Apple's built-in sandbox with a
deny-by-default policy and explicit denies for the same places. [Where agents run →](confinement.md)

**Narrow access goes through brokers.** When an agent needs your GitHub login, your git remotes, a
Claude login or AWS credentials, the secret stays on your machine. A small host service, a
**broker**, performs the one allowed action on the agent's behalf and returns the result:

- The `github` and `git` brokers run `gh` and `git` only for this project's repositories and
  remotes, with policy on which arguments, refs and pushes are allowed. A write that no standing
  access covers becomes a request you answer with `yolo approve`.
  [GitHub →](github.md) · [Git →](git.md) · [Approvals →](approvals.md)
- The Claude and AWS login services keep one shared login fresh for every jail, so no jail holds
  your long-lived secret. [Logins →](authentication.md)
- Each broker is a **loophole**: a named connection from the jail to one capability on your host.
  Each is listed in its pack's footprint. [Host access →](loopholes.md)

**Brokers are reached over authenticated loopback TLS.** A jail talks to a host service over a
loopback connection with a per-jail bearer token, kept in a file only that jail's owner can read,
and a pinned certificate. Another jail on the same machine cannot use or impersonate the channel
without the token.

**Changes to your project's config are gated on your machine.** A jail cannot widen its own
powers by editing `yolo-jail.toml` or the project's `packs` list. At the next launch yolo shows you
the difference and asks, on the host, before anything new takes effect. A workspace may only select
shipped packs whose contributions stay inside the jail; anything else is refused.

**Crossings are disclosed.** A launch has no quiet mode. Each host crossing, each refusal and each
`YOLO_ALLOW_*` override is printed, and none can be switched off.

## What yolo protects against

- **An eager agent that goes looking for credentials.** With permission prompts off, an agent may
  search the home directory for tokens. The credentials are not there to find.
- **An agent that pushes or opens pull requests nobody approved.** A push, or a `gh` write, that no
  standing access covers waits for your answer on the host.
- **An agent that quietly widens its own access.** Edits to the project's config or packs from
  inside the jail are shown to you and need your approval at the next launch.
- **One jail reaching another's broker channel.** Per-jail tokens and certificate pinning stop a
  sibling jail from using or spoofing a host service.
- **A workspace path that would expose your home.** A launch refuses a workspace that is, contains
  or sits inside your home or yolo's own config and data directories, and there is no override.

## What yolo does not protect against

Each of these is a limit of the design, not a bug waiting for a fix.

- **Malicious code in a writable workspace that you later run on your host.** The jail protects
  your machine while the agent works. It does not make the agent's output trustworthy. Git hooks
  (`.git/hooks`), a `Makefile`, `.envrc`, `mise.toml`, `node_modules` or a build you run outside the
  jail all run as you. Review the diff before you run anything on your machine, or use
  `workspace_readonly` to lock paths the agent should not change. yolo's own
  [misguided-agent principle](https://github.com/mschulkind-oss/yolo-jail/blob/main/docs/reference/misguided-agent-principle.md)
  explains why closing every such path would end development.
- **A determined adversary.** yolo defends against a misguided helper, not an attacker working to
  escape. A container is a boundary built on the kernel you run; a kernel or runtime flaw is outside
  what yolo can fix.
- **Prompt injection that acts inside powers you granted.** An injected agent still cannot see keys
  that are absent. It can edit the files in `/workspace`, and it can use any loophole or credential
  access you granted to that workspace. Grant narrowly.
- **`yolo host`.** It applies your configuration to your real home. It confines nothing.
- **Shared network on the Seatbelt setups.** `seatbelt-self` runs as you, under your user ID, and
  shares your Mac's loopback network. It relies on the sandbox rules, not a separate user or a
  virtual machine. `seatbelt-yolo-account` runs under a separate account instead.
- **Scratch folders you opt in to sharing.** `/tmp` is private to a jail unless you explicitly
  share it with the host.
- **Anything you grant.** A loophole, a mount or a standing grant is access you chose. yolo shows it
  at launch; it does not second-guess it.

## How this was built, and how it is checked

**Most of yolo-jail's code was written with AI assistance.** That is the honest starting point, so
the project limits where unreviewed code can reach:

- **A named trusted computing base.** The code that decides what host resource enters a jail, what
  host code runs for a jail, or what operating-system wall confines an agent is listed in one file,
  [`.github/CODEOWNERS`](https://github.com/mschulkind-oss/yolo-jail/blob/main/.github/CODEOWNERS).
  A change to any listed path needs a `TCB-Audit:` trailer naming the invariant or breakout check
  that was run, and CI refuses it without one.
- **Tests that pin the real call site.** A security fix adds a test that fails if the production
  call site is removed, not only a test of a helper.
- **Fuzzing of parsers that read untrusted input.** Checked-in fuzz seeds replay on every gate run.
- **No silent drift.** A refusal, override or capability stays loud; a guard does not gain a quiet
  bypass.
- **Plain statements of limits.** The sections above are part of that rule.

The [operating principles](https://github.com/mschulkind-oss/yolo-jail/blob/main/AGENTS.md#operating-principles-the-tcb)
and the [TCB and operating-principles reference](https://github.com/mschulkind-oss/yolo-jail/blob/main/docs/reference/security-audit-and-operating-principles.md)
are in the repository.

## Reporting a vulnerability

Report a vulnerability privately, not in a public issue. Use GitHub's
[private vulnerability reporting](https://github.com/mschulkind-oss/yolo-jail/security/advisories/new)
for this repository. The repository's
[SECURITY.md](https://github.com/mschulkind-oss/yolo-jail/blob/main/SECURITY.md) has the details
and links the organization's security policy.

Useful reports name the setup (`podman-self`, `seatbelt-self` and so on), the yolo version, and the
smallest steps that show the problem. A report that a limit listed above exists is not a
vulnerability, but a way past something listed under "protects against" is.
