---
title: "Named setups: one name chooses every wall, and nothing follows from your OS"
date: 2026-11-03
status: accepted
stage: BUILT
next: "All slices built (slice 8 host-yolo-account on macOS built 2026-12-02; post-landing Mac witness W-SU3 remains per SUP-D50)"
depends-on:
  - macos-user-model.md#OQ-MM10
tags: [design, setups, confinement, macos-user, seatbelt, podman, naming]
summary: "Where an agent runs is chosen by naming a setup: a named set of values, one per independent field, for which technology walls the agent in (Podman, Apple Container, Seatbelt, Landlock or none), and which account runs it (self or the yolo account). The network is not a field: it follows from the technology, and Podman's one real choice stays the project key network.mode. yolo ships built-in setups named by one rule, the field values joined with hyphens; a user may define more and choose one in user config, the command line picks one with --setup, and a project config that names or defines one is refused as invalid. No name changes meaning by OS; each OS has one named default setup. Each setup keeps its own home under the project's .yolo, so two run side by side. confinement, runtime, macos_user_mode, --at and YOLO_RUNTIME are removed, each refused naming its replacement."
vantage:
  status-chip: true
---

# Named setups: one name chooses every wall

**Status:** 2026-11-06, re-checked against the plan 2026-11-12. Setup naming and per-setup state remain the accepted direction, while
[OQ-SU5](#OQ-SU5) is ruled: an existing home moves silently once no jail of the workspace runs. The listing commands are
designed in [§12](#12-listing-what-runs-yolo-ps-and-yolo-stores) (one machine-wide list across every
technology, ruled 2026-11-06 as [OQ-SU6](#decision-ledger)). Of the plan's slice 11, 11a, 11b and 11c
are built, and `yolo stop`, `ps`, `stores` and `setup list` act per setup (slice 6b, `e83501cd5`);
the one machine-wide `yolo ps`, its `--setup` narrowing and one `yolo stores` inventory (11d to 11f) are built and on main (2026-11-12); their Mac witnesses W-SU11 and W-SU14 passed in full on 2026-11-24 ([plan](named-setups-plan.md#mac-checks)).
A private 6a/6b prototype has focused synthetic-only closure of three held-bind findings; a separate
local rootful Linux Podman/crun probe establishes narrow bind-mount and descriptor-holder behavior.
A self-process `--preserve-fds` countercontrol also shows the raw source descriptor available to
guest code, so direct pass-through is not an acceptable production fix. Neither probe is accepted
production source, and the legacy-home adoption red remains. See
[plan Slice 6a](named-setups-plan.md#slice-6a--one-home-and-run-state-per-setup-after-4b-5-and-9-launch-path).
[OQ-SU7](#OQ-SU7) is ruled (2026-11-06): bind-source custody is required on no backend, and the
swap race it would close is an accepted risk ([§9](#9-state-per-setup)). Per-setup homes (6a-ii)
and the setup-qualified run state (6a-iii) are built to that ruling and landed on main at
`e67b3c81f` (2026-11-09); see the [plan's implementation status](named-setups-plan.md).

> **In short.** The question "where does this agent run?" has one answer: the name of a setup, a
> set of technology-named values in which no field's value depends on another's, and none on your OS.

**Why it matters.** Today one concept has five names (`guest`, `macos-user`, account mode,
"the sandbox account", the second account), and the run-as choice lives in a key one backend
reads. A project that wants both "run as me" and "run as the yolo account" has to edit config to
switch.

**The shape.** Built-in setups and user-defined setups, both `[setups.<name>]` tables; one
selection, `setup = "<name>"` or `--setup <name>`; one home per setup.

**Cost.** `confinement`, `runtime`, `macos_user_mode`, `--at` and `YOLO_RUNTIME` are removed and
refused. A bare "container, whichever is
installed here" can no longer be written; each OS has one default setup, which refuses when its
technology is missing.

**Start at [§4](#4-the-fields)**, the fields; everything else falls out of them.

**Needs your ruling:** nothing open.

**Reads with:** [the macos-user model](macos-user-model.md) (the two ways of running Seatbelt this
names), [its plan](macos-user-model-plan.md#MMP-D25) (slice 12a's per-project home), [the
charter's confinement dial](../reference/what-yolo-is.md#the-confinement-dial) (which this
replaces), [loophole grants](../reference/loophole-grants.md) (the allow and request model the
ceiling reuses).

## 1. The problem

Terms of art used throughout:

- **Walls**: whatever stops the agent reaching the rest of your machine: a container, a rule list
  the kernel enforces, a separate account, or nothing.

- **Podman**: a container runtime. On Linux it runs containers directly; on a Mac, inside one Linux
  virtual machine (the Podman Machine).
- **Apple Container**: Apple's container runtime for macOS 26 on Apple silicon, one small Linux
  virtual machine per container. Its CLI is `container`.
- **Seatbelt**: macOS's built-in confinement, which runs a program under a rule list of what it may
  touch (`sandbox-exec`). yolo's rule list denies by default.
- **Landlock**: the Linux kernel's rule list of what a process may touch; yolo's planned Linux
  equivalent applies it through **bwrap** (Bubblewrap, a tool that starts a process in new Linux
  namespaces). Not built.
- **The yolo account**: a separate OS user yolo creates once with an admin step, `_yolojail` on a
  Mac ([OQ-MT4](#OQ-MT4)). It holds none of your files.

The terminology this design replaces ([Appendix A](#appendix-a-where-todays-words-came-from) records its origins):

| Term / spelling | What it means | Where it shows |
| :--- | :--- | :--- |
| `confinement = "jail" \| "guest" \| "host"`, `--at` | A three-notch dial; `guest` selects macos-user on a Mac and refuses on Linux | Config, flag, footer, [the guide](../../userguide/guides/confinement.md) |
| "Guest" | The earlier guide used this for the in-development macOS `macos-user` setup, described as running under a separate account; the current guide distinguishes the two Seatbelt setups | [Seatbelt setups](../../userguide/guides/confinement.md#seatbelt-setups) |
| `runtime = "podman" \| "container" \| "macos-user"`, `YOLO_RUNTIME` | The backend; `container` is Apple Container | Config, env var, [settings per setup](../../userguide/reference/settings-per-setup.md) |
| `macos_user_mode = "account" \| "self"` | Which account macos-user runs as; user scope only | Config |
| "sandbox account", "second account", "hidden macOS user" | `_yolojail` | Setup output, launch lines, guides |
| `network.mode`, `--network` | Bridge (own loopback) or host (shared) networking; Seatbelt has only host | Config, flag |

Three faults follow: one word (`guest`) means three things; a value (`runtime`) means something only
beside one value of another key (`confinement = "jail"`); and switching how one project runs means
editing a file.

## 2. The idea

A **setup** *(the word is [settings per setup](../../userguide/reference/settings-per-setup.md)'s;
its precise sense here is coined in this doc)* is a named set of values, one for each of its two
fields ([§4](#4-the-fields)). A field it does not write takes **that field's own
default**, which never depends on another field's value. It is **not** an override of another
setup, a preset layered over other keys, or a provider choice. Selecting one is the whole answer to "where does this agent run?"

- **Built-in setups** ship with yolo, one per buildable combination, named by one rule
  ([§5](#5-the-built-in-setups)).
- **User setups** are `[setups.<name>]` tables in your user config.
- **The selection** names one, resolved in this order, first match wins:

  1. `--setup <name>` on the command line;
  2. `YOLO_SETUP=<name>` in the environment;
  3. `setup = "<name>"` in your user config (never a project's: [§8](#8-the-security-ceiling));
  4. **the default setup for this OS**, one named setup per OS and no probing: on Linux
     `podman-self`; on a Mac `apple-container-self`, today's Mac default. The Mac
     default becomes `seatbelt-self` when the owner says the Seatbelt path is ready, shipped with
     the macos-user plan's [slice 11 default flip](macos-user-model-plan.md#slice-11--the-rerun-gate-then-the-default-flips-after-6-to-10-and-12a-human-mac-run); slice 11 shipping does not
     move it by itself ([OQ-SU4](#OQ-SU4)). A default whose technology is not installed refuses, naming the
     install and the built-ins that are available here ([§6](#6-config-by-example)).

**What we lose, decided.** No setup name resolves per OS. `podman-self` is Podman on both systems
(directly on Linux, in the Podman Machine on a Mac), and `seatbelt-self` exists only on a Mac. The
one per-OS answer is step 4: each OS has a default setup, and an unset selection names it. A name that meant different technology on two machines would make a committed
`setup` line ambiguous, and `yolo describe` would print a different answer for the same file. A
user who wants one name everywhere leaves the selection unset; one who keeps a user config for a
Mac and a Linux machine selects per machine in a `config.d` fragment linked on that machine only.

Every launch line, the agent's footer and its briefing name the setup and spell its fields:

```text
yolo: setup seatbelt-self (Seatbelt, deny-by-default, as you; shares the Mac's network) - from --setup
```

## 3. The noun

**`setup`**, chosen over the alternatives:

| Candidate | Verdict |
| :--- | :--- |
| **setup** | Chosen. [Settings per setup](../../userguide/reference/settings-per-setup.md) already calls a backend on a host OS a setup, and that table's columns become built-in setups. Short as a key, a flag (`--setup`) and a verb (`yolo setup list`). |
| profile | Refused by the owner, and taken twice: the Seatbelt rule list is a profile, and so is the provider `[[profile]]` yolo is retiring. |
| confinement | It is one field's name ([§4](#4-the-fields)); reusing it for the bundle would make `confinement = "podman-self"` and `confinement = "seatbelt"` mean different things in two tables. |
| containment | A near-synonym of the field name; two words that close in one config read as a typo. |
| sandbox | Avoided by ruling: it names the whole category, and today it names three different things in yolo's own text. |

The yolo account's verbs are `yolo yolo-account create`, `remove`, `share` and `unshare`, on both
systems ([OQ-MT8](#OQ-MT8)); the old `yolo macos-setup` collided with the noun. "Jail" names the
product and nothing else; where yolo's text meant the walls, it says "a container".

## 4. The fields

A setup has two fields, `confinement` and `run_as`, for every technology. The network is not one
of them ([SU-R3](#SU-R3)), and neither is a rule list ([SU-R4](#SU-R4)). Every value names a
technology or an account, never a strength.

| Field | Values | On macOS | On Linux | Refused where |
| :--- | :--- | :--- | :--- | :--- |
| `confinement` | `podman` | Podman Machine: Linux containers in one VM | Rootless Podman containers | Where Podman is not installed |
| | `apple-container` | One small Linux VM per container | Does not exist | Linux; an Intel Mac; macOS before 26 |
| | `seatbelt` | Your real Mac under yolo's deny-by-default Seatbelt rule list: Seatbelt denies everything, then allows the workspace, the agent's home, the tools and the system's read-only files ([§7 of the model](macos-user-model.md#7-the-ruled-model-two-modes-one-profile); `DenyDefaultProfile` in [`seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go), built, not yet run on a Mac); no image, no VM | Does not exist | Linux |
| | `landlock` | Does not exist | Planned: bwrap plus Landlock, no image | macOS; Linux until built, naming `podman` |
| | `host` | No walls: you, your Mac, your credentials | The same | Every selection except `yolo host` ([§8](#8-the-security-ceiling)) |
| `run_as` | `self` | The agent runs as you | The same | Nowhere |
| | `yolo-account` | As `_yolojail`, crossed to by a sudo rule `yolo yolo-account create` installs | A Linux yolo account: not built ([MT-R2](#decision-ledger)) | With `podman` or `apple-container`: not built, refused naming `podman-self`, future work with no built-in name ([OQ-MT7](#OQ-MT7)); on Linux until built |

**Every field has one default of its own**, the same whatever the other fields say
([OQ-SU1](#OQ-SU1)):

| Field | Default | Why this one |
| :--- | :--- | :--- |
| `confinement` | `podman` | The one technology on both systems |
| `run_as` | `self` | Needs no admin step |

- **A default never bends to fit.** A default that followed `confinement` would be the dependency
  the rule forbids.
- **A field added in a later release** gets a default chosen so that every existing setup behaves
  exactly as before. A setup that wants something else writes the new field.

How to read it:

- **`confinement` names the technology that draws the walls.** Its values are the technologies
  themselves; `host` is the one value that names no technology, because none is used.
- **`run_as` names the account.** `self` is your own account; `yolo-account` is the yolo account. No
  value is a bare `account`, because running as yourself is an account too ([OQ-MT2](#OQ-MT2)).
- **Seatbelt has one rule list, deny-by-default** ([SU-R4](#SU-R4)). The older allow-by-default
  list, which needed a rule for every place a secret may live
  ([§1 of the model](macos-user-model.md#1-the-problem-in-one-example)), is not offered. Someone
  who wants fewer refusals than Seatbelt gives turns Seatbelt off and runs as the yolo account
  instead: `host-yolo-account`, no rule list, an account that holds none of your files. That
  setup is built by this design on macOS ([SU-R6](#SU-R6)), and runs only through `yolo host` ([§8](#8-the-security-ceiling)).
- **The network is not a field** ([SU-R3](#SU-R3)). Three technologies have exactly one network,
  and only Podman has a choice:

  | `confinement` | The network | `network.mode` (a project key, outside the setup) |
  | :--- | :--- | :--- |
  | `podman` | Bridged by default, or the host's | Honored: `bridge` or `host`. Podman inside a container still runs on the host's, as today |
  | `apple-container` | Always bridged: its own VM and loopback | `bridge` passes; `host` is refused |
  | `seatbelt` | Always the Mac's own network stack ([OQ-MM7](macos-user-model.md#OQ-MM7)) | `host` passes; `bridge` is refused |
  | `host` | Always the host's own | The same as `seatbelt` |
  | `landlock` | Its design's | Its design's |

  **A written value the technology cannot hold is refused, with its next step** ([SU-D8](#SU-D8));
  an unwritten one is that technology's network. Today Apple Container warns on `host` and
  Seatbelt says nothing on `bridge`; a project that asked for a network it does not get is told so
  before the agent starts. `--network` stays as that key's flag.
- **The same check runs in `yolo check` and at launch**, from the setup alone: a pure function of
  the setup's values and the technology installed here. No other key changes its answer.

## 5. The built-in setups

**The naming rule.** A built-in setup's name is `<confinement>-<run_as>`: its two field values,
joined with a hyphen. So a name always decodes into its fields, and there is exactly one built-in
per combination.

| Name | `confinement` | `run_as` | Platform | What it is for |
| :--- | :--- | :--- | :--- | :--- |
| `podman-self` | `podman` | `self` | Linux, macOS | The Linux default; on a Mac, the most features |
| `apple-container-self` | `apple-container` | `self` | macOS 26, Apple silicon | The Mac default |
| `seatbelt-self` | `seatbelt` | `self` | macOS | Your real Mac, as you, with no VM; the ruled model's default way to run Seatbelt |
| `seatbelt-yolo-account` | `seatbelt` | `yolo-account` | macOS | The same, as an account holding none of your files; what `macos_user_mode = "account"` runs since slice 12a |
| `landlock-self` | `landlock` | `self` | Linux: not built | Reserved for the Linux equivalent of `seatbelt-self` |
| `landlock-yolo-account` | `landlock` | `yolo-account` | Linux: not built | Reserved ([MT-R2](#decision-ledger)) |
| `host-self` | `host` | `self` | Linux, macOS | `yolo host`'s default |
| `host-yolo-account` | `host` | `yolo-account` | macOS: built here ([SU-R6](#SU-R6)); Linux: not built | `yolo host` as the yolo account, with no rule list: the looser choice for anyone Seatbelt refuses too often |

A built-in marked not built is still a name: selecting it refuses, naming the nearest built one.
Each built-in's network is its technology's ([§4](#4-the-fields)): Podman's follows
`network.mode`, Apple Container's is bridged, and Seatbelt's and host's are the machine's own.
The Landlock rows' network and final spelling are owned by the Linux design when it is written.

## 6. Config, by example

A built-in, as if written out. These tables are what yolo holds; nobody writes them, and
`yolo setup show podman-self` prints exactly this:

```toml
[setups.podman-self]
confinement = "podman"
run_as = "self"

[setups.seatbelt-yolo-account]
confinement = "seatbelt"
run_as = "yolo-account"
```

A user setup, in `~/.config/yolo-jail/config.toml`. Any name not a built-in's:

```toml
[setups.mac-as-me]
confinement = "seatbelt"
# run_as is not written, so it is its default, self
```

A project whose dev server must see the host's 127.0.0.1 says so in its own config, not in a setup.
Podman honors it; Seatbelt already shares the Mac's network; Apple Container refuses it:

```toml
# yolo-jail.toml
[network]
mode = "host"
```

Your own default, in your user config (`yolo config set setup seatbelt-yolo-account --user`
writes it). A project config cannot hold this line ([§8](#8-the-security-ceiling)):

```toml
setup = "seatbelt-yolo-account"
```

Two side by side in one project, from two terminals:

```console
$ yolo --setup seatbelt-self -- claude          # terminal 1: as you
$ yolo --setup seatbelt-yolo-account -- claude  # terminal 2: as the yolo account, beside it
$ yolo setup list
seatbelt-self               running  Seatbelt, as you                             built-in
seatbelt-yolo-account       running  Seatbelt, as the yolo account                built-in, your default
mac-as-me                   -        Seatbelt, as you                             yours
apple-container-self        -        Apple Container, as you                      built-in, this OS's default
$ yolo stop                                           # stops both, naming each
$ yolo stop --setup seatbelt-self                # stops one
```

The command line, every spelling:

```console
$ yolo --setup podman-self -- claude
$ YOLO_SETUP=podman-self yolo -- claude
$ yolo host -- claude                            # host-self
$ yolo host --setup host-yolo-account -- claude  # the yolo account, no Seatbelt
$ yolo describe --setup seatbelt-self       # what that setup would give, written nowhere
$ yolo setup list | show <name>
$ yolo setup new <name> --from <setup>           # copies that setup's values into a new table
```

Refusals, each with its next step ([the Happy Path Principle](../reference/happy-path-principle.md#the-rules)):

```text
setup "seatbelt-self" uses Seatbelt, which only macOS has. On this machine:
    yolo --setup podman-self -- claude

[setups.podman-self] redefines a built-in setup. Give yours its own name:
    yolo setup new my-podman --from podman-self

yolo-jail.toml:4: setups.fast: a project cannot define a setup; setups are yours.
Define it in your user config instead:
    yolo setup new fast --from seatbelt-self

yolo-jail.toml:3: setup: a project cannot choose where its agent runs; that is yours to choose.
For this launch:       yolo --setup seatbelt-yolo-account -- claude
As your own default:   yolo config set setup seatbelt-yolo-account --user
Then remove the line:  yolo config unset setup --project

setups.lab: Podman cannot run as the yolo account yet. Run it as you:
    yolo config set setups.lab.run_as self --user

setup "host-self" puts no walls around the agent, and only `yolo host` runs one:
    yolo host -- claude

yolo-jail.toml:7: network.mode = "host": setup apple-container-self always runs bridged, so the
jail cannot share this machine's network. For this launch, a setup that can:
    yolo --setup podman-self -- claude
Or, if the project does not need it:  yolo config unset network.mode --project

yolo-jail.toml:7: network.mode = "bridge": setup seatbelt-self always shares the Mac's network,
so the agent cannot have a loopback of its own. For this launch, a setup that can:
    yolo --setup apple-container-self -- claude
Or, if the project does not need it:  yolo config unset network.mode --project

setup "seatbelt-yolo-account" runs as the yolo account, which this Mac does not have yet.
Create it once (it asks for your admin password):
    yolo yolo-account create

setups.lab: `policy` is not a setup field; Seatbelt has one rule list. Remove it:
    yolo config unset setups.lab.policy --user
For fewer refusals, run as the yolo account with no Seatbelt:
    yolo host --setup host-yolo-account -- claude

The default setup on this Mac, apple-container-self, needs Apple Container, which is not
installed. Install it (https://github.com/apple/container), or choose an installed setup:
    yolo --setup podman-self -- claude          (yolo setup list shows the rest)

setup "landlock-self" is not built yet. The nearest built setup on Linux:
    yolo --setup podman-self -- claude

setup "fast" is not defined. Defined here: podman-self, seatbelt-self, ... (yolo setup list)
```

## 7. What else goes in, and what stays out

A field joins a setup only if **it is a property of the walls**: either the technology decides
what it can be, or choosing it changes what the agent can reach on your machine. Everything else
belongs to the project, the agent or you.

| Candidate (config key) | Verdict | Why |
| :--- | :--- | :--- |
| `confinement`, `runtime` | **In**, as `confinement` | The technology is the walls |
| `macos_user_mode` | **In**, as `run_as` | The account is the other half of who can reach what |
| Seatbelt's rule list (`seatbeltProfile` or `DenyDefaultProfile`) | **Out** ([SU-R4](#SU-R4)) | One list is offered, deny-by-default; a looser choice is `host-yolo-account`, not a second list |
| `network.mode`, `--network` | **Out**, stays the project's key ([SU-R3](#SU-R3)) | Three technologies have one network each, so as a field it only added impossible combinations; Podman's choice is the project's need (a dev server on the host's loopback), the same under any account |
| `macos_user_shared_tmp` | Out for now | A hole in one technology's walls; a candidate field once a second technology has an equivalent |
| `YOLO_NO_HOST_LOOPBACK` | Out | An escape hatch for a broken host, not a choice of walls |
| `workspace_readonly`, `per_side_paths` | Out | About the repository's files, the same under any walls |
| `mounts`, `host_files`, `devices`, `gpu`, `kvm`, `machine.ports` | Out | Holes the project needs; already inert where a technology has no wall to hole |
| `resources` | Out | About the project's workload, not the walls |
| `[allow.*]`, `[requests.*]` (loophole and broker grants) | Out | Who may do what is the same under every technology ([parity](../reference/loophole-grants.md#7-parity-across-backends-and-notches)) |
| `active_provider`, `packs` | Out | About the agent, not where it runs |
| `share_host_fonts` | Out | A convenience copy; it follows from `run_as` already |
| Which home and state directory | Out, as a field | Decided per setup by name ([§9](#9-state-per-setup)) |
| Which yolo account | Out | There is one; a second would be a new `run_as` value, not a field |

## 8. The security ceiling

1. **Setups are user scope only, defined and chosen.** A `[setups.*]` table or a `setup` line in a
   project file (`yolo-jail.toml` or `yolo-jail.local.toml`) is an invalid key there: `yolo check`
   reports it as an error and a launch refuses, naming `--setup`, `yolo config set setup <name>
   --user` and `yolo config unset setup --project` ([§6](#6-config-by-example)). It is never
   silently ignored. The workspace is writable by the agent, so a project line would be the agent
   choosing its own walls ([OQ-MT5](#OQ-MT5)).
2. **Built-in names cannot be redefined.** `podman-self` means the same on every machine.
3. **`host` confinement is never selected by config.** A `setup` line naming a `host` setup is
   refused naming `yolo host`; `--setup` with one outside `yolo host` is refused the
   same way. The charter's rule that host is never inferred and never a fallback holds unchanged.
4. **The command line and the environment are yours.** `--setup` and `YOLO_SETUP` need no
   approval: the person typing the command is the authority the config-change prompt
   stands in for.
5. **Grants do not move.** A setup changes the walls, not what the project is granted; the one
   grant record per project serves every setup in it.

## 9. State per setup

> **Superseded for container setups** by [one home per workspace](unified-workspace-home.md), whose first slice is built: Podman and Apple Container share one unified home and keep a small slice each, so a switch between them keeps the sessions. The rest of this section still describes the guest setups (`seatbelt-self`, `seatbelt-yolo-account`) until that design's later slices are built, and the slice's own path and the move of the legacy home below stand.

**Each setup in a project has its own home and run state**, under
`<project>/.yolo/setups/<name>/`. Two setups never share a home:

- **Why per setup, not one shared `<project>/.yolo/home`.** Each technology lays its home out
  differently, and the shared one is already refused when Apple Container left its copy there
  ([MMP-D32](macos-user-model-plan.md#MMP-D32)). Two setups running at once would also write one
  home concurrently. Per name is the one rule that needs no compatibility judgment.
- **What is per setup:** the agent's home (logins it keeps there, transcripts), the copies
  `per_side_paths` keeps, the running setup's staged pack tree and its boot-time config baseline.
  This design fixes the split; the implementation plan lists the files.
- **What stays per project:** the config-change approval record, the grant record,
  `.yolo/durable`, the handoff file and `launch.log`, whose every line names its setup.
- **Running at once.** Two different setups in one project run side by side. The same setup twice
  behaves as its technology does today: a second `yolo` joins a running container; Seatbelt starts
  another session.
- **Machine-wide state is unchanged.** Shared login directories and caches are keyed by
  technology and account as today, so one login serves every setup that shares them.
- **Existing homes.** An identifiable `<project>/.yolo/home` moves to its setup's home
  **automatically and without asking**, the first time a launch finds it **and no jail of that
  project is running** ([SU-D6](#SU-D6), ruled in [OQ-SU5](#OQ-SU5)). While one runs, the launch
  leaves the old home where it is and moves it at a later launch once all have stopped, the way
  other changes wait for `yolo stop`. The move happens only once the launch is committed (after
  the config approval and the image build), so a launch you decline or that fails moves nothing.
  An Apple Container setup does not take a home Podman laid, and a Podman setup does not take one
  Apple Container laid; each leaves it and says which setup to launch. The move prints one informational line naming both paths;
  it is never a prompt. The source must be a real directory owned by the invoking user, never a
  symbolic link or other file type; anything else is left in place and the line says so with
  the `mv` to run. A home that cannot be attributed to one setup is left in place, never
  deleted, with the same line.

  **Why no prompt.** Both paths are yolo's own internal state, and the earlier
  source-swap race gains a writer nothing: it needs a writer of the project's `.yolo` during
  the move. With no jail running, the only such writer is a same-user host process, which can
  already rewrite those files directly. The symbolic-link case exists with or without a move,
  and the real-directory check closes it for the move itself.

**Implementation evidence is separate from this design.** Main still lacks slices 6a/6b. A
private prototype's focused review closes only three synthetic-source findings: strict phases bind
the complete selection and actual spawned process; the synthetic receiver validates descriptor
roles and kinds before ownership, requiring the lock at FD5 while preserving valid reserved sockets
at FD6/7; and withdrawal waits for operations holding real duplicated file descriptors before
acknowledgment. A file descriptor (FD) here means an open kernel handle, not a pathname.

A separate local nested Linux Podman 6.1.4/crun probe (`rootless=false`, `remote=false`) used
production-style bind-mount `-v` with owned dummy containers. In those cells the engine resolved
the source at START: a live directory-FD path mounted the original writable tree across a pathname
swap, while path-only and same-process descriptor-slot-reuse controls mounted the replacement; an
absent descriptor made START fail. A real Go `ExtraFiles` holder kept the original writable bind
usable after its producer exited; after holder death, a separate created-but-not-started container
failed at START. This does not determine what happens to an already-started bind after holder
death or prove production keeper/lease integration, all admission paths, rootless or remote Podman,
Apple Container, macOS or Seatbelt behavior.

A separate one-command local `podman run --preserve-fds=1` countercontrol passed the raw original
directory FD into guest code. The guest verified that FD3 was the same directory backing the mount,
then used FD-relative parent traversal to read an owned sibling outside the mounted leaf. This is a
negative isolation result for direct FD pass-through, not proof of access to unrelated host paths or
credentials; none were tested. The engine process resolving `/proc/self` was not identified, and
this was not a detached create/start or keeper-protocol test. Do not pass the raw host directory FD
to an untrusted guest. The outside/foreign-pack pathname red is the same check-then-start swap
on a pack's shared-directory bind source, so it falls under the accepted risk below
([OQ-SU7](#OQ-SU7)); the legacy-home move is separate, and [OQ-SU5](#OQ-SU5) settles it. Neither
source prototype nor local probe authorizes activation; see [plan Slice 6a](named-setups-plan.md#slice-6a--one-home-and-run-state-per-setup-after-4b-5-and-9-launch-path)
for the remaining proof boundary.

**Bind-source swaps are an accepted risk ([OQ-SU7](#OQ-SU7)).** yolo binds each per-setup home
by pathname, after the same no-link check today's `<ws>/.yolo/home` gets. It does not hold the
source in *custody* (a term coined by the plan's evidence: the directory the engine mounts is the
one yolo checked, held as an open descriptor, and not whatever the path names when the engine
reads it). That leaves one race, and it is accepted under the
[misguided-agent principle](../reference/misguided-agent-principle.md): yolo defends against an
over-helpful agent, not a malicious one, and this race needs a deliberate watcher timed to another
setup's launch.

- **The writer.** Code in any running jail whose writable binds cover a directory on the bind
  source's path. For per-setup state, that is every container jail of the same project: each
  binds the whole workspace read-write at `/workspace`, `.yolo` included, and hides nothing
  beneath it. A jail whose workspace contains this project's workspace can also write it, and so
  can a Seatbelt guest of the project, since its rules let it write the workspace.
- **The swap.** yolo checks a source such as `<ws>/.yolo/setups/<name>/home` (or one of its
  per-directory children, which podman binds one by one) through a no-link descriptor chain. The
  engine reads the pathname later, when it starts the container, and podman follows symbolic links
  in a bind source (re-verified 2026-11-06). In between, the writer renames or replaces a
  component (`.yolo`, `setups`, `<name>`, `home` or a child) with a symbolic link or another
  directory.
- **The gain.** The new jail gets a read-write bind of a host directory the writer chose:
  anything the account resolving the path can reach, such as `~/.ssh`, `~/.config/yolo-jail`,
  another project, or another setup's home. Under rootful podman that account is root.
- **Other setups' homes are open too.** For the same reason, every jail of a project can read the
  homes of the project's other setups under `.yolo/setups`, and change them, since the workspace
  bind is read-write. This is part of the same accepted risk.

**What closes the race when no jail runs.** [OQ-SU5](#OQ-SU5)'s premise covers bind sources:
with no running jail whose writable binds cover the source's chain, the only writer left is a
same-user host process, and a swap gains it nothing it lacked. This holds when the engine resolves
paths with the user's own authority (rootless podman), or when the user is root (yolo under
rootful podman). The race is open only while another jail of the project runs, while a jail whose
workspace contains this one runs (a hazard older than this design), or under rootful podman run by
a non-root user; today's `<ws>/.yolo/home` binds carry the same race in those cases.

**What yolo does not do about it.** There is no held descriptor, no project-wide refusal of
side-by-side setups, and no mask over `.yolo/setups`.

> [!WARNING]
> **Masking `.yolo/setups` alone does not stop the writer.** A local probe put a tmpfs over
> `/workspace/.yolo/setups` in a jail that bound the workspace read-write. The jail could not
> rename the mount point itself (EBUSY), but it renamed the parent `.yolo` aside and planted a
> link at the host's `.yolo/setups`.

**Available if the threat model changes, not adopted.** Two mounts per container jail make the
race impossible on podman: `.yolo` bound onto itself, so that renaming it fails with EBUSY, and an
empty read-only bind over `.yolo/setups`, so that no jail reaches another setup's home. A local
probe on 2026-11-06 confirmed both on podman. A Seatbelt guest mounts nothing, so these mounts do
not reach it. A held `/proc/<holder-pid>/fd/<n>` source, probed on rootful Linux podman
([plan Slice 6a](named-setups-plan.md#slice-6a--one-home-and-run-state-per-setup-after-4b-5-and-9-launch-path)),
is also not adopted.

**Cost.** Changing setup in a project starts with that setup's own transcripts: `claude --resume`
under `seatbelt-self` does not see a conversation held under `podman-self`.

## 10. What is removed

A removed spelling is refused, never aliased, and the refusal names its replacement
([MT-R3](#decision-ledger)):

| Removed | Refused with |
| :--- | :--- |
| `confinement = "jail"` | *"`confinement` now lives in a setup. For a container: `yolo config set setup podman-self --user` (or `apple-container-self` on a Mac), or leave it unset for the default."* In a project file, also `yolo config unset confinement --project` |
| `confinement = "guest"` | *"`guest` is now a setup: `yolo config set setup seatbelt-yolo-account --user` (as the yolo account) or `seatbelt-self` (as you)."* |
| `confinement = "host"` | *"Run on your own machine with `yolo host -- <cmd>`."* |
| `runtime = "podman"`, `"container"`, `"macos-user"` | *"`runtime` is now a setup: `yolo config set setup podman-self --user`"*, `"apple-container-self"`, or the Seatbelt names |
| `YOLO_RUNTIME` | *"Use `YOLO_SETUP=<name>`"*, naming the setup the old value meant |
| `macos_user_mode` | *"Choose the account by setup: `seatbelt-self` or `seatbelt-yolo-account`."* |
| `--at <notch>` | *"Use `--setup <name>`"*; `--at host` names `yolo host` |
| `yolo macos-setup`, `macos-teardown`, `macos-fix-permissions`, `macos-unshare` | *"Now `yolo yolo-account create`"*, `remove`, `share` (the old fix-permissions) and `unshare` |
| Footer `guest`, "second account", "sandbox account", "jail" for the walls | Not refused (no input); replaced by the setup name, "the yolo account" and "a container" |

A launch, `yolo check` and `yolo config migrate` all refuse the same way; `migrate` writes the
replacement where the old value names exactly one.

## 11. What done looks like

- `yolo setup list` shows every built-in and user setup, which are running in this project, and
  which the selection picks and why.
- Every launch's first yolo line names the setup and its fields; the footer and briefing say
  the same.
- `yolo --setup seatbelt-self` and `yolo --setup seatbelt-yolo-account` run at once in one project,
  each with its own home under `.yolo/setups/`.
- Every removed spelling in [§10](#10-what-is-removed) refuses with its replacement, in `yolo check`
  and at launch.
- No code path reads one setup field to decide another's meaning or default.
- On a Mac running a `podman-self`, an `apple-container-self` and a `seatbelt-self` jail, one
  `yolo ps` lists all three with their setups; stopping Apple Container's system makes the same
  command still list the other two, print the Apple Container line with `container system start`,
  and report `"complete": false` in JSON, and no launch record of the Apple Container jail is
  deleted.

**Not in scope:** building Landlock, building the yolo account on Linux, building
`host-yolo-account` on Linux or a container run as the yolo account, or changing what any technology's walls allow. This design names them; their
own designs build them.

## 12. Listing what runs: `yolo ps` and `yolo stores`

**One list of every running jail on this machine, whatever its setup, one row each.** `yolo ps`
asks every technology this machine has, at once, and shows the rows in one table and one JSON
document, each row naming its setup, its technology and its workspace. Nothing is split by
backend, and no environment variable is needed to see a second technology's jails
([OQ-SU6](#decision-ledger)). Nothing about today's table or JSON shape is preserved.

Today `yolo ps` asks one runtime, the one `YOLO_SETUP` or the platform picks
([`psRun`](../../internal/cli/ps.go)), so a Mac with Apple Container and Seatbelt jails needs
`YOLO_SETUP=apple-container-self yolo ps` and `YOLO_SETUP=seatbelt-self yolo ps` to see both, and
the Seatbelt empty state says exactly that. Two terms used below:

- **A source** *(coined here)*: one technology's way of answering "what is running": `podman ps`,
  Apple Container's `container ls`, the Seatbelt session records, the `yolo host` session records.
  Not a setup: two setups on one technology (`seatbelt-self`, `seatbelt-yolo-account`) share one
  source.
- **A launch record** *(coined here)*: the file the host launcher writes when it starts a jail,
  saying what it started. Today's container tracking file under yolo's state dir (`containers/<name>`,
  [`tracking.go`](../../internal/runtime/tracking.go)) holds only the workspace path; the Seatbelt
  session record ([`SessionRecord`](../../internal/runtime/macosusersessions.go)) holds the notch,
  the workspace and the jail name. Both become one shape, below. Not the boot-time config baseline
  in the workspace's `.yolo`, which the agent can write.

### 12.1 Discovery: every source, in parallel, each with its own answer

1. **Which sources.** Every technology this OS has and yolo has built: on Linux Podman and host; on
   a Mac Podman, Apple Container, Seatbelt and host. Landlock joins when it is built. A technology
   of the other OS is not a source and is never mentioned.
2. **Each source is asked concurrently**, with a 10 second budget for its listing. Rows are
   assembled only after every source has answered or run out of time, so the output order never
   depends on which answered first.
3. **Each source ends in exactly one state** (the D11 tri-state, kept per source):

   | State | Meaning | Its rows |
   | :--- | :--- | :--- |
   | `listed` | Asked and answered | The rows it gave, possibly none |
   | `not-installed` | Its binary is not on this machine (`podman`, `container`), so it was not asked | None, and that is a fact |
   | `unreachable` | Installed, asked, and the ask failed (spawn error, non-zero exit) | **Unknown, never "none"** |
   | `timed-out` | Installed, asked, no answer within 10 s | Unknown, never "none" |

   Seatbelt and host sessions are read from directories, so they are `unreachable` only when the
   listing itself fails, as [`ListSessions`](../../internal/runtime/macosusersessions.go) reports today.
4. **Each row is then filled in** from its launch record, with per-row runtime calls (inspect,
   `top`) bounded at 5 seconds each. A row whose call fails keeps its row and shows the fields it
   could not fill as unknown; a per-row failure never changes its source's state.
5. **`YOLO_SETUP` does not narrow the list.** Every launch exports it into the session it starts
   ([SUP-D4](named-setups-plan.md#SUP-D4)), so honoring it would silently narrow every `yolo ps`
   typed inside a jail. `--setup <name>` narrows ([§12.6](#126-narrowing-with---setup)).

> [!WARNING]
> **A launch record is pruned only on its own technology's answer.** Today's prune keeps only
> the names the one asked runtime listed and deletes every other file under `containers/`, so
> on a Mac `YOLO_SETUP=podman-self yolo ps` deletes the records of running Apple Container
> jails ([`PruneStaleTrackingFiles`](../../internal/runtime/tracking.go) is given only Podman's
> names). The rule: a record naming its technology goes only when that source is `listed` and
> did not list it; a record from an older yolo, which names none, goes only when every installed
> container source is `listed` and none listed it. Session directories are not pruned by
> `yolo ps`; the launch's own sweep of dead sessions keeps doing that.

### 12.2 What a row knows, and where it reads it

**The launch record carries the row.** The launcher writes it at launch, before the jail starts,
under yolo's state dir: one JSON document per jail with the jail name, setup name, `confinement`,
`run_as`, workspace, start time, the selected packs and the yolo version that launched it. The
container tracking file becomes this document, and the session record gains the same fields.
A jail started by `yolo` at an attach writes nothing new; its record is the first launch's.

Each field is read in this order, first answer wins:

| Field | 1. Launch record | 2. The runtime | 3. Otherwise |
| :--- | :--- | :--- | :--- |
| Setup name | `setup` | Containers: `YOLO_SETUP` in the inspected environment, which every launch since slice 4a sets ([`assemble.go`](../../internal/cli/run/assemble.go)) | Unknown |
| `confinement` | `confinement` | The source that listed it, which is authoritative when the two disagree | Never unknown |
| `run_as` | `run_as` | The setup's, when its name is a built-in or defined in your user config | Containers: `self` (no container runs as the yolo account, [OQ-MT7](#OQ-MT7)); Seatbelt: unknown |
| Workspace | `workspace` | Containers: `YOLO_HOST_DIR` in the inspected environment (today's fallback) | Unknown |
| Started | `started` | Podman's own start time | Unknown |
| Packs | `packs` | — | Unknown |
| Status | — | The source: `running`; a session whose lock cannot be read yet is `starting`, as today's "starting or unknown" | — |

**A jail whose setup is unknown** was launched by a yolo older than its launch record and slice
4a. It is listed, never dropped, with `?` in the table and `null` in JSON, and one footnote under
the table: *"? — launched by an older yolo, which did not record its setup. It ends when its agent
exits; a new launch records it."* It is not a problem: nothing about it needs fixing.

**`yolo host` launches are listed, as setup `host-self` or `host-yolo-account`.** The owner asked
for every agent with its runtime and config in one list, and a `yolo host` agent is one: it holds
your workspace and your credentials with no walls at all, which is the row you most want to see.
Today only a `yolo host` launch that opens a doorway writes a session record
([`loopholesruntime.go`](../../internal/cli/run/loopholesruntime.go)), so a list built on that
would silently miss the rest. **Every `yolo host -- <command>` therefore opens a session record
for its lifetime**, with no sockets when it publishes none, and the host source is as complete as
the Seatbelt one. `yolo host apply` and `yolo host env` start nothing and leave no row.

**Problems** are the rows that need a person, each with one next step:

| Kind | When | Next step printed |
| :--- | :--- | :--- |
| `workspace-gone` | The workspace path no longer exists | Containers: `podman stop <name>` or `container stop <name>`; a session: *"it ends when its agent exits; close the terminal running it"* |
| `stuck-provisioning` | Podman only, as today ([`StuckReasonFromTop`](../../internal/runtime/stuck.go)); Apple Container has no `top` | `yolo doctor`, as today |

A consumer must accept a problem `kind` it does not know: more may be added.

### 12.3 Sort order and the table

Rows sort by workspace, then setup name, then jail name, all byte order, so two setups of one
project sit next to each other. The workspace is the first column and prints `~` for your home;
JSON always carries the absolute path. The jail name is in JSON and in problem lines, not in the
table: the workspace and setup already say which jail it is, and the name is long.

```text
$ yolo ps
WORKSPACE           SETUP                  STATUS    AGE  PACKS
~/code/notes        mac-as-me              running   2d   pi
~/code/site         seatbelt-yolo-account  starting  4s   claude
~/code/yolo-jail    podman-self            running   3h   claude, codex
~/code/yolo-jail    seatbelt-self          running   12m  claude
~/code/yolo-jail    host-self              running   40m  claude
~/old-thing         ?                      running   5d   ?

? — launched by an older yolo, which did not record its setup. It ends when its agent exits;
    a new launch records it.

Apple Container could not be asked (container system is not running); its jails are not listed.
Start it:
    container system start

1 problem:
  ~/old-thing  workspace gone. Stop it:
    podman stop yolo-old-thing-3f9a2c1d
```

- **AGE** is the largest whole unit (`4s`, `12m`, `3h`, `2d`), `?` when unknown. **PACKS** is
  the launch record's selected packs, comma-separated, `?` when unknown.
- **A source that is not `listed` gets one line under the table**, whatever the rows, naming
  the technology, the reason, and its next step: `container system start`, `podman machine start`
  on a Mac, `podman info` on Linux to see why. When an unreachable source has no launch record
  naming it, the line is dim and says so (*"Podman is installed but not answering; no yolo jail is
  recorded on it."*), because a Mac with Podman installed and its machine stopped is ordinary.
  When records name jails on it, the line is red and counts them (*"2 jails recorded on Podman
  could not be confirmed"*).
- `not-installed` sources print nothing in the table: a missing technology is not news.

**The empty states**, each ending in a step:

| Situation | What `yolo ps` prints |
| :--- | :--- |
| Every source `listed` or `not-installed`, no rows | *"No jails running (asked Podman, Apple Container, Seatbelt and yolo host). Start one in a project: `yolo -- <agent>`."* |
| No rows, and a source not `listed` | No "no jails" sentence at all: that source's line, above, is the whole answer, and its step |
| Every source `not-installed` except host, no rows | The same as the first row: host is always asked, so the list is complete |
| `--setup <name>` and no rows | *"No jails running under setup `<name>`. Every setup's: `yolo ps`."* |
| Inside a jail | The first line says *"Jails inside this jail:"*; the sources are the ones this jail has (a nested Podman). The host's jails are listed on the host |

### 12.4 The JSON document

`yolo ps --format json` prints one document on every path, including when a source failed:

```json
{
  "schema": "yolo.ps/1",
  "frame": "host",
  "complete": false,
  "sources": [
    {"confinement": "podman", "state": "listed", "jails": 2},
    {"confinement": "apple-container", "state": "unreachable",
     "detail": "container system is not running", "next_step": "container system start"},
    {"confinement": "seatbelt", "state": "listed", "jails": 3},
    {"confinement": "host", "state": "listed", "jails": 1}
  ],
  "jails": [
    {
      "name": "yolo-yolo-jail-8c1e04aa-podman-self",
      "setup": "podman-self",
      "confinement": "podman",
      "run_as": "self",
      "workspace": "/Users/matt/code/yolo-jail",
      "status": "running",
      "started": "2026-11-06T14:02:11Z",
      "packs": ["claude", "codex"],
      "yolo_version": "0.17.0+12",
      "problems": []
    },
    {
      "name": "yolo-old-thing-3f9a2c1d",
      "setup": null,
      "confinement": "podman",
      "run_as": "self",
      "workspace": "/Users/matt/old-thing",
      "status": "running",
      "started": "2026-11-01T09:40:00Z",
      "packs": null,
      "yolo_version": null,
      "problems": [
        {"kind": "workspace-gone", "detail": "/Users/matt/old-thing does not exist",
         "next_step": "podman stop yolo-old-thing-3f9a2c1d"}
      ]
    }
  ]
}
```

- **`schema`** names the document and its version, as the brokers' `yolo.access.prediction/1`
  does; a change a consumer must notice bumps the number. (The names, paths and version in the
  example are illustrative.)
- **`complete`** is true exactly when every source is `listed` or `not-installed`. A consumer
  checks it before believing that a jail is *not* running; `jails` is never the place that says so.
- **`sources`** lists every source of this OS in a fixed order (Podman, Apple Container, Seatbelt,
  host), `not-installed` ones included, so a consumer can tell "not asked" from "asked". `jails`
  is the count it listed, present only when `listed`; `detail` and `next_step` only when not.
- **`confinement` and `run_as`** use the setup field values ([§4](#4-the-fields)), never the
  internal backend strings (`container`, `macos-user`).
- **Unknown is `null`**, never `"unknown"` and never an empty string. `problems` is always an array.
- **The exit code is 0** whatever the sources said: `yolo ps` reports, it does not judge, and
  `complete` carries what an exit code would. Bad flags exit 2, as today.

### 12.5 `yolo stores`, unified the same way

`yolo stores` lists disk stores, not jails, but several of its rows belong to one technology and
today it reads one runtime for all of them: [`Inventory`](../../internal/cli/stores/inventory.go)
asks once, and rows such as the image store, the scratch volumes and Apple Container's tool disks
are about that runtime only. The same ruling applies:

- **One inventory for the whole machine.** Every technology-bound section is collected for every
  `listed` source and carries that source's `confinement`; its heading names it
  (*"container image store — Podman"*, *"container image store — Apple Container"*).
- **Every other row appears exactly once**, with no `confinement`: the state dir, the shared
  cache, the host caches yolo aliases, the yolo-account rows, and each project's durable row. A
  durable row is per project, so the projects every source names are merged before the rows are
  made; a project two technologies both run gets one row.
- **A judgment that needs to know what is running uses every source.** The unused tool versions,
  the durable rows' workspaces and Copilot's version keep read the union of all sources' running
  jails. If any container source is not `listed`, that judgment declines, as its `declined` note
  does today, naming the source and its next step: a jail yolo could not see may be using the
  bytes.
- **A technology-bound row's trigger names the command that reclaims it for that technology**:
  `YOLO_SETUP=apple-container-self yolo prune --apply`, as the macos-user rows already name the
  container runtime's prune. `yolo prune` itself still acts for one technology; unifying it is
  not this design.
- **The JSON** drops root `runtime` and gains `"schema": "yolo.stores/1"` and the same `sources`
  array and `complete` flag as `yolo ps`; each store gains `confinement` (absent for a
  machine-wide row). The rest of the store row is unchanged.

### 12.6 Narrowing with `--setup`

`yolo ps --setup <name>` and `yolo stores --setup <name>` show one setup:

- The name is checked as a launch checks it: a name that is not a built-in or a user setup is
  refused with the launch's own message (*"setup "fast" is not defined. Defined here: …"*).
  A setup this machine cannot build is not refused: there is nothing to run, so it lists nothing
  and says why.
- Only that setup's technology is asked. Its rows are those whose setup is that name; a row whose
  setup is unknown is not matched, and when any exist the footnote counts them: *"2 jails whose
  setup is not recorded are not matched; `yolo ps` lists them."*
- `stores --setup` keeps the machine-wide rows and only the technology-bound sections of that
  setup's technology.
- `--setup` does not prune launch records: a narrowed listing is not an answer about the others.

**`yolo setup list`'s running column** reads the same discovery, narrowed to the current
workspace, so the two can never disagree about what is running.

## 13. Alternatives considered

| Alternative | Verdict |
| :--- | :--- |
| Three independent keys (`confinement`, `runs_as`, `runtime`), the fourth draft's recommendation | Rejected: switching runs means editing files, and `runtime` meant something beside one `confinement` value only |
| The backend inside one value (`container:podman`) | Rejected: a mini-syntax nowhere else in config |
| The yolo account as a fourth notch | Rejected: no place for the yolo account with no rule list |
| One value per combination (`sandbox+yolo-account`) | Kept in spirit: a setup is that value, given a name and made definable |
| Names that resolve per OS (`container` meaning the best container here), or a probing default | Rejected in [§2](#2-the-idea); each OS has one named default setup |
| Per-backend output for `yolo ps` and `yolo stores`: today's one-runtime-per-call shape, or per-backend sections or envelopes beside the legacy root fields | Rejected by [OQ-SU6](#decision-ledger): a person wants to see every running agent in one list, and a backend split is a fact about yolo's code, not about the jails; one list with a per-row `confinement` and a per-source state carries everything the split did |
| Bind-source custody for per-setup homes: a held descriptor on every launch, a project-wide refusal of side-by-side setups while another jail could write the path, or each where a backend has it | Rejected by [OQ-SU7](#OQ-SU7): yolo's threat model is a misguided agent, and the race needs a deliberate watcher in another jail; the swap stays a documented accepted risk ([§9](#9-state-per-setup)) |
| A user setup that inherits from another (`from = "podman-self"`), or must write every field | Rejected by [OQ-SU1](#OQ-SU1): inheriting makes one setup's meaning depend on another's, and writing every field breaks every user setup when a field is added; per-field defaults do neither |

## 14. Open Questions

None are open.

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="SU-R1"></a>SU-R1 | **Where an agent runs is a named set of values, selectable on the command line.** The owner: *"containment profiles, where you specify all of these things"*; *"we don't want to be shuffling config files. We need configurations that can be named on the command line."* No field's value is derived from another's, so *"there's no complex dependencies"*, and each field has its own default ([OQ-SU1](#OQ-SU1)); yolo ships built-in sets under *"some consistent naming policy"*; users may define their own. Not called "profile"; "sandbox" is avoided; values name the technologies (Seatbelt, Landlock, Podman, Apple Container); the account is a field with `self` for running as you. | 2026-11-03 | [§2](#2-the-idea), [§4](#4-the-fields) | — |
| <a id="OQ-SU1"></a>[OQ-SU1](#OQ-SU1) | **Every field has its own default, independent of every other field; a user setup may leave any field out and gets that default; a field added later gets a default that keeps every existing setup's behavior.** No `from =` inheritance and no fill command. A default that contradicts a setup's `confinement` is refused naming the value to write, never adjusted. The owner: *"I meant there aren't dependent fields, like filling in one field doesn't fill in the other, but we can have defaults for fields. So if we add a fourth and a fifth, those are going to be some defaults, and you can update your config if you need them differently. And we'll be careful, obviously, to not change behavior with the defaults if we add a new field."* *Its network part (a `bridge` default refused under Seatbelt) is superseded by [SU-R3](#SU-R3): no setup has a network field.* | 2026-11-03 | [§4](#4-the-fields) | — |
| <a id="SU-R3"></a>SU-R3 | **The network is not a setup field.** Seatbelt and host always share the host's network, Apple Container is always bridged, and only Podman has a real choice, which the project key `network.mode` (and its `--network` flag) keeps covering, outside the setup. A setup has three fields, `confinement`, `run_as` and `policy`, and no network combination is impossible. The owner, accepting that proposal: *"yes I like that solution for network."* | 2026-11-03 | [§4](#4-the-fields), [§7](#7-what-else-goes-in-and-what-stays-out) | — |
| <a id="SU-R4"></a>SU-R4 | **Seatbelt runs only yolo's deny-by-default rule list; allow-by-default is dropped, and with it the `policy` field.** A setup has two fields, `confinement` and `run_as`; the Seatbelt built-ins are `seatbelt-self` and `seatbelt-yolo-account`. Anyone who wanted allow-by-default's looseness runs `host-yolo-account` instead: no Seatbelt, as the yolo account (through `yolo host` only, by [SU-D5](#SU-D5); built on macOS by [SU-R6](#SU-R6)). The macos-user plan's slice 13, which deletes the allow-by-default profile (`seatbeltProfile` in [`seatbelt.go`](../../internal/macosuser/seatbelt.go)), stands again. Landlock gets no reserved `policy` either: it denies by default by construction, so there is nothing to choose. The owner: *"ok, so drop default allow, and if someone wants they can just turn seatbelt off totally and use the yolo-account."* | 2026-11-03 | [§4](#4-the-fields), [§5](#5-the-built-in-setups) | — |
| <a id="OQ-SU3"></a>[OQ-SU3](#OQ-SU3) | **Moot: allow-default dropped** by [SU-R4](#SU-R4), so there is no rule list to pair with an account. The owner: *"drop default allow."* | 2026-11-03 | [§5](#5-the-built-in-setups) | — |
| <a id="SU-R5"></a>SU-R5 | **A written `network.mode` the setup's technology cannot hold is refused**, confirming [SU-D8](#SU-D8). The owner: *"correct on refusing wrong network mode."* | 2026-11-03 | [§4](#4-the-fields), [§6](#6-config-by-example) | — |
| <a id="OQ-SU4"></a>[OQ-SU4](#OQ-SU4) | **The Mac default setup is `apple-container-self` for now; it becomes `seatbelt-self` when the owner says the Seatbelt path is ready.** The switch ships with the macos-user plan's [slice 11 default flip](macos-user-model-plan.md#slice-11--the-rerun-gate-then-the-default-flips-after-6-to-10-and-12a-human-mac-run), but the trigger is the owner's call, not slice 11 shipping by itself. The owner: *"for now apple-container-self, but we will switch to seatbelt-self when we're ready."* | 2026-11-03 | [§2](#2-the-idea) | — |
| <a id="OQ-MT5"></a>[OQ-MT5](#OQ-MT5) | **A project config may not choose a setup; `setup` and `[setups.*]` are user scope only, and in a project file they are an error, not ignored.** The owner: *"This should be user config only. Not only is that whatever ignored in a workspace and config, it's an error because it's an invalid thing to set."* | 2026-11-03 | [§8](#8-the-security-ceiling) | — |
| <a id="OQ-SU2"></a>[OQ-SU2](#OQ-SU2) | **Moot under [OQ-MT5](#OQ-MT5):** a project cannot choose a setup, so it cannot choose one per OS. One user config used on a Mac and on Linux selects per machine with a `config.d` fragment, which needs no new form. | 2026-11-03 | [§2](#2-the-idea) | — |
| <a id="OQ-MT7"></a>[OQ-MT7](#OQ-MT7) | **A container run as the yolo account is refused for now**, naming `podman-self`, and recorded as future work with no built-in name. The owner took the leaning: *"Refuse it for now: it is a real, stronger pairing, but nobody has asked for it."* | 2026-11-03 | [§4](#4-the-fields) | — |
| <a id="OQ-MT8"></a>[OQ-MT8](#OQ-MT8) | **The verbs are renamed and "jail" means the product only.** `yolo yolo-account create`, `remove`, `share`, `unshare` on both systems; the four `macos-*` verbs are refused naming them; the guide says "a container" where it meant the walls. The owner took the leaning: *"Rename both: each word then means one thing, and the verbs name what they make."* | 2026-11-03 | [§3](#3-the-noun), [§10](#10-what-is-removed) | — |
| <a id="SU-R2"></a>SU-R2 | **Seatbelt's deny-by-default and allow-by-default rule lists are both choices, paired with both accounts; and an unset setup is one default setup per OS.** The owner: *"for seatbelt, we'll want the default allow and the default deny policies as choices, pair with self and yolo as we already have them with the default setups. leaving the setup unset auto-detects means we just have a default setup by OS I guess."* Which pairings ship is [OQ-SU3](#OQ-SU3). *Its allow-by-default part is superseded by [SU-R4](#SU-R4); the default setup per OS holds.* | 2026-11-03 | [§4](#4-the-fields), [§5](#5-the-built-in-setups), [§2](#2-the-idea) | — |
| <a id="OQ-MT2"></a>[OQ-MT2](#OQ-MT2) | No value is called a bare `account`: running as you is an account too. The owner: *"I hate 'account' here because 'self' is also an account."* The separate user's value is `yolo-account`. | 2026-11-03 | [§4](#4-the-fields) | — |
| <a id="OQ-MT4"></a>[OQ-MT4](#OQ-MT4) | `_yolojail` is **the yolo account** in messages and docs. The owner: *"I like the YOLO account here … instead of account, just use YOLO account."* | 2026-11-03 | [§1](#1-the-problem) | — |
| MT-R1 | Superseded by [SU-R1](#SU-R1). It rejected naming by mechanism (a notch `sandboxed`, a runtime `seatbelt`) in a single dial; the owner's later idea names technologies as field values inside a setup, which is a different shape. | 2026-11-03 | — | — |
| MT-R2 | Every spelling is tested against a future Linux mode that runs the agent as a separate yolo user. The owner: *"what if we add a Linux guest user mode?"* Holds: `landlock-yolo-account` and `run_as = "yolo-account"` on Linux are reserved. | 2026-11-03 | [§5](#5-the-built-in-setups) | — |
| MT-R3 | **What a rename costs existing configs is not a criterion; current spellings may break.** The owner: *"are these costs migration from current? I don't care. we can break current."* A removed spelling is refused naming its replacement; no aliases. | 2026-11-03 | [§10](#10-what-is-removed) | — |
| OQ-MT1 | Superseded by [SU-R1](#SU-R1): no plan among the five; the backend is a `confinement` value in a named setup. | 2026-11-03 | [§13](#13-alternatives-considered) | — |
| OQ-MT3 | Superseded by [SU-R1](#SU-R1): `macos-user` is retired; the technology is named `seatbelt`, and `runtime = "macos-user"` is refused naming the two Seatbelt setups. | 2026-11-03 | [§10](#10-what-is-removed) | — |
| OQ-MT9 | Superseded by [SU-R1](#SU-R1): no value is `container` or `jail` (the technologies are named), and running as you is `self`, the owner's word: *"self spells better in a hyphenated thing."* | 2026-11-03 | [§4](#4-the-fields) | — |
| <a id="SU-R6"></a>SU-R6 | **`host-yolo-account` is built on macOS by this design**, under that name: no Seatbelt, run as the yolo account, through `yolo host` only ([SU-D5](#SU-D5)). It trades two exposures for fewer refusals: every workspace can read and write every other (all run as the one account), and the account can read whatever on the Mac is world-readable; your keychain and your processes' arguments and environments stay out of reach by the account boundary alone. Linux waits on the yolo account there. The owner: *"yes, let's include it, and host-yolo-account is the right name for it."* | 2026-11-03 | [§5](#5-the-built-in-setups), [§8](#8-the-security-ceiling) | Slice 8 built (`Unconfined` account plan + `yolo host`/`apply`/`config` dispatch); post-landing Mac witness W-SU3 per SUP-D50 |
| <a id="OQ-SU5"></a>[OQ-SU5](#OQ-SU5) | **An existing `.yolo/home` moves to its setup's home silently, once no jail of the project runs**, with one informational line; a source that is not a real directory owned by the user, or not attributable to one setup, is left in place with a printed `mv`. The owner: *"It kind of seems to me like we shouldn't be bothering users about this. Like it's already an internal path. It's going to move to a different internal path. […] we just wait for like all the jails in that workspace to be stopped and then we move it without saying anything like we can print out a informational logline."* The source-swap race needs a writer of `.yolo` during the move; with every jail stopped the only one left is a same-user host process that already has that reach. | 2026-11-06 | [§9](#9-state-per-setup) | — |
| <a id="OQ-SU6"></a>[OQ-SU6](#OQ-SU6) | **`yolo ps` and `yolo stores` show one machine-wide list across every technology, each row naming its setup, technology, workspace and config; no compatibility with today's table or JSON.** The owner: *"I'm not worried about the existing format, existing scripts. We don't have to preserve anything here. Have the designer design something that looks and works nice for what you would want for a clean design going forward. It seems like we should just list these all with their runtimes and configs and whatever unified list that we can. I don't know that splitting by backend doesn't seem all that useful."* | 2026-11-06 | [§12](#12-listing-what-runs-yolo-ps-and-yolo-stores) | — |
| <a id="OQ-SU7"></a>[OQ-SU7](#OQ-SU7) | **Bind-source custody is not required on any backend; per-setup homes are bound by pathname after the no-link check, as `.yolo/home` is today.** No held `/proc` descriptor, no project-wide refusal of side-by-side setups, no mask over `.yolo/setups`; options A, B and C are all rejected. The race (a jail of the project swaps a component of another setup's bind-source path for a symbolic link between yolo's check and podman's start, so the new jail binds a host directory of its choosing read-write), and every jail's read of other setups' homes, stay documented as an accepted risk under the [misguided-agent principle](../reference/misguided-agent-principle.md). Two mounts that would close it on podman are recorded, not adopted. The owner: *"I think this is probably going to be an acceptable risk. Like, we already have the well-intentioned idiot principle for, like, instead of malicious... agents inside, and this is just like having a Watcher in one jail while the other one starts up, just to ask some files, and I don't know, this is just way too far-fetched, and I think we should just ignore this. It's a risk, we can document it, but it's just such a small risk compared to the 7,000 other holes that we have."* | 2026-11-06 | [§9](#9-state-per-setup) | — |
| <a id="SU-D9"></a>SU-D9 | **Discovery asks every source of this OS concurrently, 10 s each, and keeps a state per source** (`listed`, `not-installed`, `unreachable`, `timed-out`); a source that did not answer is never "no jails", and `complete` says whether every source answered. `YOLO_SETUP` does not narrow the list; `--setup` does. A design decision: D11's tri-state, kept per source so one stuck technology never hides the others. | 2026-11-06 | [§12.1](#121-discovery-every-source-in-parallel-each-with-its-own-answer), [§12.6](#126-narrowing-with---setup) | — |
| <a id="SU-D10"></a>SU-D10 | **A launch record is pruned only on its own technology's answer**; one from an older yolo, which names no technology, only when every installed container source listed. A design decision fixing a defect: today's prune keeps only the one asked runtime's names, so a Podman-only `yolo ps` on a Mac deletes running Apple Container jails' records. | 2026-11-06 | [§12.1](#121-discovery-every-source-in-parallel-each-with-its-own-answer) | — |
| <a id="SU-D11"></a>SU-D11 | **The launch record is one host-side JSON shape for containers and sessions**, naming the setup, `confinement`, `run_as`, workspace, start time, selected packs and yolo version; the runtime fills what an older record lacks, and an unknown setup shows as `?` / `null`, listed, never dropped. A design decision. | 2026-11-06 | [§12.2](#122-what-a-row-knows-and-where-it-reads-it) | — |
| <a id="SU-D12"></a>SU-D12 | **`yolo host` launches are rows**, as `host-self` or `host-yolo-account`, and every `yolo host -- <command>` opens a session record for its lifetime so the host source is complete. A design decision under [OQ-SU6](#decision-ledger)'s *"list these all"*: an agent with no walls is the row most worth seeing, and listing only the launches that opened a doorway would claim a completeness it does not have. | 2026-11-06 | [§12.2](#122-what-a-row-knows-and-where-it-reads-it) | — |
| <a id="SU-D13"></a>SU-D13 | **The table and JSON shapes are [§12.3](#123-sort-order-and-the-table) and [§12.4](#124-the-json-document)**: rows sorted by workspace, setup, name; `schema: "yolo.ps/1"`; unknown is `null`; field values are the setup vocabulary, never `container` or `macos-user`; exit 0 always. A design decision. | 2026-11-06 | [§12.3](#123-sort-order-and-the-table), [§12.4](#124-the-json-document) | — |
| <a id="SU-D14"></a>SU-D14 | **`yolo stores` is one inventory**: technology-bound sections per `listed` source, each row tagged with its `confinement`; machine-wide, account, cache and project-durable rows exactly once; liveness judgments use every source and decline when a container source did not answer; root `runtime` is replaced by `sources` and `complete`. A design decision under [OQ-SU6](#decision-ledger). | 2026-11-06 | [§12.5](#125-yolo-stores-unified-the-same-way) | — |
| <a id="SU-D1"></a>SU-D1 | **The noun is `setup`.** A design decision: the user guide already calls a backend on a host OS a setup, and the other candidates are a field's name, a near-synonym of it, or refused. | 2026-11-03 | [§3](#3-the-noun) | — |
| <a id="SU-D2"></a>SU-D2 | **No setup name resolves per OS; each OS has one named default setup, with no probing chain**: Linux `podman-self`, macOS `apple-container-self`, then `seatbelt-self` by [OQ-SU4](#OQ-SU4). A default whose technology is missing refuses, naming the install and the built-ins available. A design decision answering the owner's *"I'm not clear that that's hugely important"*, narrowed by [SU-R2](#SU-R2): a committed name must mean one thing on every machine. | 2026-11-03 | [§2](#2-the-idea) | — |
| <a id="SU-D3"></a>SU-D3 | **The fields are `confinement`, `run_as`, `network`, and `policy` where the technology has a rule-list choice** (Seatbelt; reserved for Landlock). `confinement` decides only which fields exist, so a `policy` written for any other technology is refused. A field joins only if it is a property of the walls; the rest stays out ([§7](#7-what-else-goes-in-and-what-stays-out)). *Its field list is superseded by [SU-R3](#SU-R3): `network` left, so the fields are `confinement`, `run_as` and `policy`.* *Its `policy` part is superseded by [SU-R4](#SU-R4): the fields are `confinement` and `run_as`.* | 2026-11-03 | [§4](#4-the-fields) | — |
| <a id="SU-D4"></a>SU-D4 | **Built-in names are `<confinement>[-<policy>]-<run_as>`**, `policy` shortened to `deny` or `allow`, the other values spelled exactly; one built-in per combination; built-ins cannot be redefined. *Its `policy` part is superseded by [SU-R4](#SU-R4): names are `<confinement>-<run_as>`.* | 2026-11-03 | [§5](#5-the-built-in-setups) | — |
| <a id="SU-D7"></a>SU-D7 | **The rule-list field is `policy = "deny-default" \| "allow-default"`.** A design decision: `deny-default` is already the profile's name in the code and its tests, and each value says what the rule list does with whatever it does not mention. `allow-default` keeps the `(allow default)` profile the model plan's slice 13 would delete. *Superseded by [SU-R4](#SU-R4): there is no `policy` field.* | 2026-11-03 | [§4](#4-the-fields) | — |
| <a id="SU-D8"></a>SU-D8 | **A written `network.mode` the setup's technology cannot hold is refused, naming a setup that can and the `unset` for the key**: `host` under Apple Container, `bridge` under Seatbelt or host. An unwritten one is the technology's network. A design decision: today Apple Container warns and Seatbelt is silent ([`assemble.go`](../../internal/cli/run/assemble.go), [`backendcaps.go`](../../internal/cli/run/backendcaps.go)), so a project could start an agent believing it has a network it does not. *Confirmed by the owner as [SU-R5](#SU-R5).* | 2026-11-03 | [§4](#4-the-fields), [§6](#6-config-by-example) | — |
| <a id="SU-D5"></a>SU-D5 | **Definitions are user scope only; `host` setups only through `yolo host`**; the command line needs no approval. Choosing is user scope only too, by [OQ-MT5](#OQ-MT5). | 2026-11-03 | [§8](#8-the-security-ceiling) | — |
| <a id="SU-D6"></a>SU-D6 | **One home and run state per setup**, under `<project>/.yolo/setups/<name>/`; approvals, grants and durable state stay per project; an existing identifiable `.yolo/home` that is a real directory moves to its setup's home automatically, with one informational line and no prompt, once no jail of the project runs ([OQ-SU5](#OQ-SU5), 2026-11-06); anything else is left in place with a printed `mv`, never deleted. **For container setups the unified home amends the home itself:** the agent state is one unified home shared by every container setup and only a slice stays per setup ([UH-D1](unified-workspace-home.md#decision-ledger), built in slice 1). | 2026-11-03 | [§9](#9-state-per-setup) | — |

## Appendix A: where today's words came from

From `git log -S`. **`guest`**: `ce65b68dc` (2026-07-28), renamed from `sandbox` because that word
names the whole field ([the charter](../reference/what-yolo-is.md#why-guest-not-sandbox)).
**`macos-user`, "sandbox account", the setup verbs**: `4c85023fd` and `30f91946e` (2026-07-12),
when the backend only ran as a separate user. **`macos_user_mode = "account" | "self"`**: the
2026-10-22 prototype's `--mode self|account` (`5a57b9c42`), copied into config by
[MMP-D3](macos-user-model-plan.md#MMP-D3) with no ruling on the words; the model itself is
[OQ-MM1](macos-user-model.md#OQ-MM1). **"the second account"**:
[MM-R2](macos-user-model.md#decision-ledger). **"guest yolo", `GuestRealHome`**:
[MCWP-D10](macos-user-model-plan.md#MCWP-D10), the confined side's processes.
