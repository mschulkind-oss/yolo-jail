---
title: "Agent directory maps — classifying every path under an agent's directory"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/packdecl/directory.go
  - internal/packdecl/kinds.go
  - internal/packdecl/contributes.go
  - internal/packload/footprint.go
  - internal/render/fieldset.go
  - internal/basehome/projection.go
  - internal/entrypoint/hostbrokenlink.go
  - internal/dirmap/
  - internal/cli/check/section_dirmap.go
  - internal/cli/packmap.go
  - internal/cli/hostdirmap.go
  - internal/cli/run/hostsourceunread.go
  - packs/pi/pack.toml
tags: [packs, agent-directories, host, check, dotfiles, credentials, pi]
summary: "Each agent pack declares its agent's home-relative directory whole through the `directory` contribution kind: every path is state, cache or yours, while yolo's own writes (composed files, laid links, retired names) and shared-credential marks are derived from the declarations that already cause them. One read-only evaluator runs where the agent runs, reports dangling links, wrong types, shadows, relocations and unexplained entries without ever refusing or deleting anything, and answers 'can I wipe it?' via `yolo pack map <pack>`."
---

# Agent directory maps — classifying every path under an agent's directory

**Status:** Verified 2026-12-03 against `d6e0b8df6`. The `directory` contribution kind, shared
manifest projection, read-only evaluator, wipe-answer formatter, print-when-new seen record, all
five CLI call sites (`yolo check`, `yolo host apply`, `yolo host -- <agent>` preflight,
`yolo pack map <pack>`, `yolo config ls` / `yolo surface ls`), the jail-launch dangling-source
line, and pi's measured map (`packs/pi/pack.toml`) are built and pinned by unit and call-site
tests. Follow-on agent maps (`opencode`, `claude`, `codex`, `copilot`, `agy`, `omp`) are not yet
built ([Follow-on rollout](#follow-on-rollout)). Live nested-jail `yolo check` and macOS
observations are unverified.

yolo manages an agent's directory across every path the agent owns rather than only the paths some
config surface happens to name. Each agent pack declares one or more `directory` roots and assigns
every path a declared class (`state`, `cache`, or `yours`); yolo's own writes (`composed`, `laid`,
`retired`) are derived per notch from the contributions that already cause them. One read-only
evaluator walks the directory in the agent's own namespace, reports structural problems and
unexplained entries as warnings, and answers "what would wiping this directory lose?" without ever
deleting or refusing anything.

| Component | Lives in |
| :--- | :--- |
| The `directory` kind, validation, same-pack `credential` refusal | `internal/packdecl` (`directory.go`, `kinds.go`, `contributes.go`, `packdecl.go`) |
| Footprint summary and collision checks | `internal/packload` (`footprint.go`), `internal/render` (`fieldset.go`) |
| Shared pack-declaration projection (`ProjectPacks`) | `internal/basehome` (`projection.go`, `decls.go`) |
| Shared symlink chain walker (`LinkChainEnd`, `FindDanglingLink`) | `internal/entrypoint` (`hostbrokenlink.go`) |
| Evaluator, wipe-answer formatter, host seen record | `internal/dirmap` (`dirmap.go`, `eval.go`, `format.go`, `seen.go`) |
| `yolo check` (host and in-jail) section | `internal/cli/check` (`section_dirmap.go`) |
| `yolo pack map <pack>` verb | `internal/cli` (`packmap.go`, `pack.go`) |
| `yolo host apply` group, `yolo host --` preflight, `yolo config ls` footer | `internal/cli` (`hostdirmap.go`, `apply.go`, `hostapplysurvey.go`, `hostapplyjson.go`, `host.go`, `configls.go`) |
| Jail-launch dangling host-source notice | `internal/cli/run` (`hostsourceunread.go`) |
| Pi's shipped map (`~/.pi`, jail-only `~/.pi-shared-credentials/`) | `packs/pi/pack.toml` |

**Reads with:** [`pack-system.md`](pack-system.md#directory) (the `directory` pack contribution
kind), [`report-tiers.md`](report-tiers.md#what-the-verdict-does-not-cover) (why host apply's
post-verdict *"In your agent directories"* group never changes the verdict),
[`composed-file-permissions.md`](composed-file-permissions.md) (the Derived/Shared/State postures
reused for wipe answers), [`host-agent-environment.md`](host-agent-environment.md#HC-D4) (host
apply's write-through broken-link rule), and [`jail-home.md`](jail-home.md#invariants) (why
evaluation runs in the agent's own namespace).

---

## Terms, in plain words

- **Notch.** A setting of yolo's confinement dial: jail, guest or host
  ([the dial](what-yolo-is.md#the-confinement-dial)). macos-user is treated separately from the
  container jail wherever the two differ.
- **Surface.** One agent config file a pack declares, with a **mode** of `stateful`, `computed`,
  `rmw` or `unrendered` ([the four modes](config-ownership.md#surface-modes-and-the-layer-stack)).
- **Agent directory.** A home-relative directory, or single file, that an agent reads and writes as
  its own: `~/.pi`, `~/.claude`, `~/.claude.json`, `~/.codex`. Distinct from a `state`
  contribution, which is a jail mount.
- **Root.** The agent directory as a pack declares it: the top of one map. A declared root is
  always home-relative.
- **Derived root.** A directory yolo's own launch points an agent at by setting the agent's
  relocation variable, such as codex's managed home under `yolo host --` or per-session
  `session_homes` setting `PI_CODING_AGENT_DIR` / `CODEX_HOME`. Never declared, evaluated with the
  entries of the root the variable relocates, and the only kind of root that may lie outside
  `$HOME` ([AM-D13](#AM-D13)).
- **Map.** A pack's declaration of every path under a root, with a class for each.
- **Entry.** One line of a map: a path or one-segment glob relative to the root, plus its class
  and optional marks/attributes.
- **Class.** What a path is and whose it is: three **declared** classes (`state`, `cache`,
  `yours`), three **derived statuses** (`composed`, `laid`, `retired`), and one residual case
  (`unexplained`).
- **Finding.** Something the evaluator reports. Always a warning line and never a refusal.
- **Broken link.** A symlink on a destination's path whose chain ends in a directory that does not
  exist ([`report-tiers.md`](report-tiers.md#broken-links)), exempting a link at the destination
  itself whose target's directory exists. The map does **not** reuse it unchanged
  ([AM-D5](#AM-D5)).
- **Dangling link.** A symlink whose chain does not end at an existing entry, or loops. Every
  broken link is dangling; a dangling link whose target's directory exists is not broken.
- **Wipe answer.** What deleting a root would lose, entry by entry, at the notch where it is asked.

---

## Principles

- **P1. The map describes the vendor's directory, and yolo's writes are derived.** An entry carries
  the class the path has **when yolo does not render it**. Whether yolo renders it, lays a link
  there, or deletes it is derived from the contribution that causes it (a surface, `files`, a hook,
  `retireOnFirstRender`) and never declared a second time.
- **P2. The map observes.** The evaluator lists directories (`ReadDir`) and inspects entries
  (`Lstat`). To classify a link, and only then, it reads the link's chain hop by hop (`Readlink`)
  and `Stat`s where the chain ends. It never opens a file, never descends through a link below a
  root, and never writes, moves or deletes anything under a root.
- **P3. The map is evaluated where the agent runs.** Links resolve only through the mount table of
  the agent's own namespace ([the jail-home invariant](jail-home.md#invariants)). A host-side walk
  of a container jail's sidecar sees mountpoint placeholders and dangling absolute links, so it is
  never reported.
- **P4. Findings are warnings, never refusals.** A vendor adding a file must not break a launch.
  The existing host-apply refusal for a destination behind a broken link refuses a **write** yolo
  was about to make and stays unchanged.
- **P5. Only harm repeats.** A dangling link, wrong type, shadow or relocation prints every time,
  because each makes the agent fail or ignore yolo's file. An unexplained entry prints once when it
  first appears ([ST-N2](pack-system.md#st-n2)'s "new or changed" rule applied to a directory).
- **P6. Core knows no agent.** Every vendor path, credential file and relocation variable comes
  from a pack ([pack-system principles](pack-system.md#principles)).

---

## Classes, derived statuses, marks and findings

### Declared classes

| Class | Definition | What losing it costs | What it is not |
| :--- | :--- | :--- | :--- |
| **state** | Bytes the agent writes that cannot come back without the user: logins, sessions, trust decisions, databases | data | not something regenerable from the network (`cache`), and not something the user authors (`yours`), even when the agent also writes it |
| **cache** | Bytes the agent, or a tool acting for it, regenerates without the user: downloaded packages, catalogs, logs, crash records, installed program bytes | time or network, never work | not anything that records a decision (`trust.json` is `state`) |
| **yours** | Bytes the user authors, by hand or by asking the agent: prompts, keybindings, custom extensions, the user's own settings file where yolo does not render it | the user's work | not "untouched by the vendor" (pi rewrites `keybindings.json` during format migrations and it is still `yours`) |

yolo never writes a `state` or `yours` path except through a **declared merge** (such as pi's
`auth.json` prelaunch key merge or `~/.claude.json`'s `rmw` surface), and never removes a path of
any declared class.

### Derived statuses

Derived statuses never appear in a map ([P1](#principles)); they are computed per notch from the
declarations that cause them:

| Status | The path is… | Derived from |
| :--- | :--- | :--- |
| **composed** | rendered by yolo at this notch | every selected pack's config surfaces and `files`, `skills` and `briefing` destinations, filtered by the notch's field set. A `skills` destination's `reserved` children are excluded |
| **laid** | a link or placeholder yolo itself places, recognized by its **exact expected target**, never by name alone | hooks' `from`→`at` links (`shared_credentials`, `shared_directory`, `per_jail_history`); macos-user layout links and overlay siblings; core's home-file redirects (`~/.claude.json` → `.claude/claude.json`); entries with the `.yolo-` bookkeeping prefix (`packdecl.StoreBookkeepingPrefix`) |
| **retired** | a name yolo deletes at this notch | a surface's `retireOnFirstRender` **per the surface's mode** (jail only: host apply never retires a sidecar), and the old link an `unshare_directory` hook recognizes. A `computed` or `rmw` surface retires its names at every boot; a `stateful` surface retires them only on its migrating boot, so a copy present when the map runs is **not** retired and falls through to its declared class or unexplained ([AM-D12](#AM-D12)). A `retireIfMatchesRender` name is **never** derived retired, because the map never reads file content ([AM-D3](#AM-D3), [AM-R1](#AM-R1)) |

The `files` mountpoint manifest is not a derived source: live placeholders sit under their bind
(already `composed`), and unclaimed ones are retired before launch (`retirePackFileMountpoints`).

What losing a **composed** path costs is its surface mode's answer: `computed` regenerates;
`stateful` regenerates and captured edits in `<workspace>/.yolo/prism` re-apply; `rmw` regenerates
only yolo's keys, so the rest is the declared class's loss (the *State* posture in
[`composed-file-permissions.md`](composed-file-permissions.md#what-yolo-injects-into-a-state-file-and-why-it-must)).
A **composed directory** is opaque to the map because its owning kind already reports on its
contents.

### Unexplained entries and structural findings

An entry is **unexplained** when the walk visits it and it matches no entry from any selected pack,
has no derived status, and sits under no opaque ancestor. Absence is never a finding, and a foreign
link that resolves at a declared name is classified by its name ([AM-D4](#AM-D4)).

Structural findings apply to every visited entry regardless of class and need no map entry to exist:

| Finding | When | Printed |
| :--- | :--- | :--- |
| **dangling link** | the entry is a [dangling link](#terms-in-plain-words). Exempt: a laid link, and a **composed file at the host notch** whose chain ends in an existing directory, because host apply creates the file through the link ([HC-D4](host-agent-environment.md#HC-D4)). A directory entry is never exempt ([AM-D5](#AM-D5)) | every time ([P5](#principles)) |
| **wrong type** | the entry's declared shape (trailing `/` = directory) differs from its **resolved** type (`Lstat` for plain entries, resolved chain target for links). A dangling link has no resolved type and is reported as dangling only | every time |
| **shadow** | an entry declared `shadows: <path>` is present, so the agent loads it instead of a composed file | every time |
| **relocated** | a variable named in `relocated_by` is set by the user in the agent's environment, so the agent reads elsewhere while yolo writes the literal path. A variable yolo's own launch sets is never this finding — it names a derived root ([AM-D6](#AM-D6)) | every time, once per variable |
| **unexplained** | visited entry matching no declaration or derived status | once when new ([Print-when-new](#print-when-new)) |

### Precedence

```mermaid
flowchart LR
    E["a visited entry"] --> C{"composed here?"}
    C -->|yes| CO["composed<br/>(opaque if a dir)"]
    C -->|no| L{"laid here?"}
    L -->|yes| LA["laid"]
    L -->|no| R{"retired here?"}
    R -->|yes| RE["retired"]
    R -->|no| M{"a map entry matches?"}
    M -->|"most specific wins"| DC["its declared class"]
    M -->|none| A{"walked ancestor has a default class?"}
    A -->|yes| DF["that class"]
    A -->|no| U["unexplained"]
```

Structural findings are checked alongside classification and do not replace the class.

### Marks and attributes

Marks refine an entry's behavior without changing its class ([AM-D22](#AM-D22)):

| Mark / attribute | Meaning | Effect |
| :--- | :--- | :--- |
| `credential` | holds login material or an API key | wipe answer names it as a logout; exempt from reclaimers; never copied, captured or archived |
| `transient` | in-flight writes: lock directories, temp siblings | never reported and never removed by any verb |
| `executes` | the agent runs what sits here at startup (e.g. pi's `extensions/`) | unexplained entries here get a louder line (*"runs at every start"*) |
| `shadows: <path>` | when present, loaded instead of `<path>` | **shadow** finding |
| `relocated_by: [VAR…]` | vendor moves this entry when the variable is set | **relocated** finding when user-set (entry not walked); **derived root** when yolo-set ([AM-D6](#AM-D6), [AM-D13](#AM-D13)) |
| `note` | one sentence in the vendor's terms, printed with the entry | replaces standalone `traps` ([AM-D28](#AM-D28)) |

### Hard cases

| Case | Example | How the map handles it |
| :--- | :--- | :--- |
| Composed file the agent rewrites | pi's `settings.json` | `composed` (`stateful`); declared `yours` (what it is under `host_management: "none"`) |
| State file yolo merges one key into | pi's `auth.json` | `state` + `credential` (derived from `shared_credentials` hook); wipe answer loses every other provider's login |
| `rmw` surface on vendor state | `~/.claude.json` | `composed` (`rmw`) over `state`; wipe answer is `state`'s |
| One path, different meaning per notch | codex's `auth.json` | one declaration (`state` + `credential`); notch difference is derived, so wipe answers differ per notch |
| Relocated by env var | `PI_CODING_AGENT_DIR`, `CODEX_HOME` | user-set → **relocated** finding; yolo-set (`session_homes`, `yolo host -- codex`) → **derived root**, no finding |
| Link yolo lays in a jail | `agent/auth.json` → `../../.pi-shared-credentials/auth.json` | `laid` by exact target, never descended; dangling laid links are exempt |
| Residue at a declared vendor name | 0-byte `APPEND_SYSTEM.md` | classed as `yours` (map classifies by name, never opens files); map view shows size — accepted limit |
| Legacy migrated layout | pi's `tools/`, `commands/`, `oauth.json.migrated` | declared with class + `note: legacy — pi migrates it` |
| Third-party extension files | `mcp-cache.json` from pi-mcp-adapter | declared via `adds_to` by the pack adding the extension, or in the local pack ([AM-D21](#AM-D21)); otherwise unexplained once |
| Another pack delivers into a `yours` dir | `themes/` from a content pack | `composed` while that pack is selected, `yours` otherwise |

---

## Evaluation, verbs and reporting

### Where the map is evaluated

| Notch | View walked | Why |
| :--- | :--- | :--- |
| Jail (podman, Apple Container) | `/home/agent` **from inside the jail** (`yolo check`, `yolo pack map`) | [P3](#principles): host-side sidecars contain mountpoints and dangling absolute links ([AM-D26](#AM-D26)) |
| macos-user | the sandbox account's home as the agent sees it | no mount namespace; sidecar holds real copies and links resolve identically |
| Host | the real `$HOME` | at **every** `host_management` value, `none` included ([AM-D7](#AM-D7)) |

Only **selected** packs' roots are walked ([`OQ-BH14`](jail-home.md#oq-bh14)).

### Each verb

| Verb | Behavior with the map | Never |
| :--- | :--- | :--- |
| `yolo check` (host and in-jail) | One *"Agent directories"* section with a per-root count header and WARN rows for every finding (dangling links, wrong types, shadows, relocations, retired files, and **every** unexplained entry). Included in JSON output | changes the exit code ([AM-D24](#AM-D24)); reads or writes the seen record; opens files |
| `yolo host apply` | After the verdict block, prints one group, *"In your agent directories"*, itemizing structural findings and **new** unexplained entries (capped at 5 per root, then *"and N more — `yolo check`"*), and populates `AgentDirectoryFindings` in `--format json` | changes the verdict token or exit code ([`report-tiers.md`](report-tiers.md#what-the-verdict-does-not-cover)) |
| `yolo host -- <agent>` preflight | Evaluates only the roots of the pack whose `program` is `<agent>` (plus `adds_to` entries from other selected packs). Prints structural findings and new unexplained entries (capped as above) to stderr and the launch log **before** the launch gate. Budget: **250 ms**; overrun prints one skip line and continues ([AM-D11](#AM-D11)) | refuses, blocks, prompts, or sits inside the `host_apply_on_launch` refusal path |
| Jail launch (host side) | **Independent of the map ([AM-D19](#AM-D19)):** names any `reads-host` grant, `readsHost` surface or `after: host:` briefing source that is a dangling link, non-regular file or unreadable, saying the jail composes without it (absent files stay silent) | walks the host's agent directories |
| Jail boot | nothing new ([AM-D26](#AM-D26)) | runs the walk as a `genStep` |
| `yolo pack map <pack>` | Read-only full evaluated map at the current notch: every present entry with class, marks, derived status and size, ending with the [wipe answer](#the-wipe-answer) ([AM-D9](#AM-D9)) | opens a file; touches the seen record; offers to delete anything |
| `yolo config ls` / `yolo surface ls` | Unchanged per row; prints a warning for any shadowed surface and a one-line-per-root footer when findings exist | lists non-surface paths; touches the seen record |
| `yolo config reset` | Unchanged (resets one surface's captured edits) | touches declared-class paths |
| `yolo prune` | Unchanged until every shipped agent has a map ([AM-D27](#AM-D27)) | — |
| Whole-root wipe / reset | **No verb exists** ([AM-D25](#AM-D25)); the wipe answer is a report and the user runs `rm` | — |

### Each class across the verbs

| Class / status | check / apply / preflight | `yolo pack map` | wipe answer |
| :--- | :--- | :--- | :--- |
| **composed** | counted | owning surface/kind and mode | the surface mode's answer |
| **laid** | silent | laying declaration + *"never follow it"* when pointing outside root | regenerates next launch; **never follow** a laid link (deleting through a shared link empties the machine store) |
| **retired** | disclosure line (*"yolo deletes this at every boot"*) | retiring surface | nothing (yolo deletes it anyway) |
| **state** | counted | listed with marks | **loses**; `credential` named as a logout |
| **cache** | counted | listed | **regenerates** (reinstall / re-clone cost) |
| **yours** | counted | listed | **loses** |
| **unexplained** | finding | listed first | **unknown**: *"look before deleting"* |

### The wipe answer

Every root in `yolo pack map <pack>` ends with a notch-aware wipe summary partitioning present
entries into **loses**, **regenerates**, and **unknown**:

- `state`, `yours`, and `rmw` composed files fall into **loses**; `credential` entries are called
  out as a logout.
- `cache` and `computed` / `stateful` composed files fall into **regenerates** (in a jail, captured
  edits in `<workspace>/.yolo/prism` re-apply; `yolo config reset` clears them).
- `unexplained` entries fall into **unknown** (*"look before deleting"*).
- `laid` links are flagged *"never follow"*, and the footer reminds the user to stop the agent
  first so transient locks/temp files are not disturbed.

### Print-when-new

The host **seen record** (`internal/dirmap/seen.go`, stored beside `host-reserved-trees.json`) is
keyed by `(root, relative path, finding kind)` ([AM-D10](#AM-D10)):

- **Only two verbs read and write it**: `yolo host apply` (when writing) and the `yolo host --`
  preflight. They share one record per home.
- **`yolo check` (host or in-jail), `yolo pack map`, and `yolo config ls` never read or write it.**
- **No in-jail record exists**: in-jail `yolo check` always lists everything ([AM-D26](#AM-D26)).
- **First run on a home** (no record yet): prints one summary line per root with counts and the
  pointer, and marks every present unexplained entry seen. Structural findings always itemize in
  full ([P5](#principles)).
- **Corrupt or unreadable record**: treated as empty (every unexplained entry is new); never fails.

---

## The `directory` contribution kind

`directory` (`packdecl.KindDirectory`, `internal/packdecl/directory.go`) is a dedicated kind
([AM-D1](#AM-D1)). It grants nothing, reads no host file contents, mounts nothing and runs
nothing, so its `yolo pack footprint` line (root and entry count) is never review-worthy.

### Shared manifest projection

`internal/basehome/projection.go` (`basehome.ProjectPacks`) is the single manifest reader shared by
`basehome` (over the shipped pack union, for legacy base-home classification) and `dirmap` (over
the **selected** packs, filtered by the notch's `render.FieldSet`, without `basehome`'s basename
credential fallback; [AM-D14](#AM-D14)).

### What is derived, and the one "declared twice" refusal

`composed`, `laid`, and `retired` are not valid values in `class` — validation refuses them as
unknown classes and says they are derived ([AM-D2](#AM-D2)). Declaring an entry at a composed,
laid or retired path is **expected** (it states the vendor's class when yolo does not render it).

| Derived fact | Single source |
| :--- | :--- |
| `composed` | `config` surfaces, `files.into`, `skills.into`, `briefing.into` (selected packs, filtered by notch) |
| excluded from `composed` | `skills.reserved` |
| `laid` | `shared_credentials` / `shared_directory` relative `from`→`at` links, `per_jail_history` absolute link, macos-user layout/overlay siblings, `paths.HomeFileRedirects`, `.yolo-` bookkeeping prefix |
| `retired` | `retireOnFirstRender` on non-`stateful` surfaces (jail only; [AM-D12](#AM-D12)), and `unshare_directory` old link |
| `credential` mark | `shared_credentials` hook's `from`, exact path only ([AM-D14](#AM-D14)) |
| merged disclosure | pack prelaunch credential-writer declaration |

**Same-pack `credential` refusal:** setting `credential = true` on a path that the **same pack's**
`shared_credentials` hook already names in `from` is refused at manifest load (`validateDirectoryCredentials`).
Setting `credential = true` from *another* pack (e.g. the local pack) is accepted because marks
only add.

### Declaration shape and rules

```toml
[[directory]]
at = ".pi"
measured_against = "pi 0.99.2"

[directory.entries]
"agent/" = { relocated_by = ["PI_CODING_AGENT_DIR"] }
"agent/settings.json" = "yours"
"agent/auth.json" = "state"                                  # credential derived from shared_credentials hook
"agent/sessions/" = { class = "state", relocated_by = ["PI_CODING_AGENT_SESSION_DIR"] }
"agent/npm/" = "cache"
"agent/*.lock/" = { class = "state", transient = true }
"agent/AGENTS.override.md" = { class = "yours", shadows = "agent/AGENTS.md" }
"agent/extensions/" = { executes = true }
```

- **Root ownership vs. additions:** `at` claims ownership of a root; `adds_to` adds entries under
  another pack's root ([AM-D21](#AM-D21)). A root may be a single file (`~/.claude.json`, with a
  top-level `class` and no `entries`) or a directory (`jail_only = true` marks a jail-only store
  like `.pi-shared-credentials/`).
- **Entry paths:** relative to the root, trailing `/` = directory, one-segment globs (`*`, `?`)
  allowed, no path traversal and no naming the root itself.
- **Directory walk modes:**
  - class and no child entries → **opaque** (not descended);
  - class and child entries → **walked** with that class as default for unmatched children;
  - no class and child entries (or root itself) → **walked strictly** (unmatched children are
    unexplained; [AM-D23](#AM-D23)).
- **Specificity:** literal beats glob; longer path beats shorter. Equal-specificity conflicts with
  different classes are skipped with a warning ([AM-D8](#AM-D8)).
- **Links:** a root that is a symlink is resolved and walked at its target; a symlink *below* a
  root is classified from its chain and never descended ([P2](#principles)).
- **Forbidden roots:** `.` (home itself), `.config`, `.local`, `.cache`, `.yolo` whole, or a path
  nested under another pack's root. Subdirectories such as `.config/opencode` are allowed.
- **Cross-pack merge & collisions:** entries merge by path across `at` + `adds_to` packs (including
  the local pack `~/.config/yolo-jail/local`). A class conflict on one path skips that entry with a
  warning (path reports unexplained). Two packs claiming `at` on the same root collide: the root is
  skipped with a warning naming both packs. Orphan `adds_to` (owner not selected) is inert and
  noted in `yolo check`.
- **Validation & version skew:** host-side strict validation refuses unknown classes, marks, fields,
  escaping paths and malformed globs. Across the version boundary, `DecodeTolerant` records unknown
  entry fields, reports them as skipped, and lets the jail boot
  ([unknown kinds](pack-system.md#unknown-kinds-across-the-version-boundary)).

---

## Pi's shipped map

Declared in `packs/pi/pack.toml` (`measured_against = "pi 0.99.2"`):

- **`~/.pi`** (walked strictly; [AM-D29](#AM-D29)): covers `agent/` (`relocated_by = ["PI_CODING_AGENT_DIR"]`),
  all pi-owned settings/auth/sessions/caches/logs/legacy paths, `agent/AGENTS.override.md`
  (`shadows = "agent/AGENTS.md"`), `agent/extensions/` and `agent/bin/` (`executes = true`),
  transient lock/temp patterns (`agent/*.lock/`, `agent/.auth.json.*`), and pi's `$HOME` project
  scope (`settings.json`, `extensions/`, `skills/`, `prompts/`, `themes/`, `SYSTEM.md`,
  `APPEND_SYSTEM.md`, `npm/`, `git/`). `agent/auth.json` declares `"state"` without `credential = true`
  because `packs/pi`'s `shared_credentials` hook derives the credential mark.
- **`~/.pi-shared-credentials/`** (`class = "state"`, `credential = true`, `jail_only = true`):
  yolo's machine-scope credential store behind `agent/auth.json`'s laid link in a jail.
- **Outside pi's roots:** `~/.pi-lens` (belongs to whichever pack adds pi-lens), `~/.agents/skills`
  (cross-agent, unmapped in v1), and `~/.config/mcp/mcp.json` (cross-tool MCP surface composed when
  pi-subagents is selected; [AM-R2](#AM-R2), [AM-D16](#AM-D16)).
- **Ecosystem package files** (`pi-mcp-adapter`, `pi-subagents`, `pi-web-access`, `pi-automode`,
  `pi-dynamic-workflows`): declared via `adds_to = ".pi"` by whichever pack adds the package (e.g.
  a personal content pack), never hardcoded in `packs/pi` ([AM-D21](#AM-D21)).
- **Known blind spot:** `settings.sessionDir` inside a project's settings file can relocate
  sessions before trust, which the map cannot see without breaking [P2](#principles).

---

## Degenerate inputs, failure paths and forbidden behavior

| Input | Behavior |
| :--- | :--- |
| Root absent | nothing (map view says "absent") |
| Root is a dangling link | one dangling-link finding, nothing walked under it |
| Root or entry resolves to wrong type | one wrong-type finding |
| Directory unreadable (`EACCES`) | one "could not read" line, never a failure |
| Entry vanishes between `ReadDir` and `Lstat` | skipped silently (agent is running) |
| Many unexplained entries | capped at 5 per root in host apply and preflight; `yolo check` lists all (bounded by walked dirs) |
| Preflight exceeds 250 ms | one skip line naming `yolo check`, launch continues |
| Unreadable seen record | every unexplained entry treated as new |

**Forbidden by design:**

- opening, parsing or hashing any file under a root (e.g. pi's `auth.json` can hold `!command` values);
- descending through a symlink below a root, or through a laid link out of it;
- writing, moving, deleting or `chmod`ing anything under a root;
- walking into an opaque or composed directory;
- walking a container jail's sidecar from the host ([P3](#principles));
- running, probing or `--version`-ing the agent;
- turning any map finding into a refusal, prompt or non-zero exit code ([P4](#principles));
- inferring `credential` from a filename or mode (e.g. `models-store.json` is `0600` cache).

---

## Follow-on rollout

Six agent maps remain after pi, in the settled rollout order ([AM-D30](#AM-D30)). **Always survey
an agent by its binary's absolute path against a scratch home — never through
`~/.yolo/bin/launch/`**, which can trigger a live hourly auto-update into the workspace.

1. **`opencode`** — four XDG roots (`.config/opencode`, `.local/share/opencode`,
   `.local/state/opencode`, `.cache/opencode`) with no `state` contribution; `relocated_by` for XDG
   and `OPENCODE_*` vars; partial shadow from `opencode.jsonc`; cache (`node_modules/`, `bun.lock`)
   inside composed `.config/opencode`.
2. **`claude`** — two roots with different `CLAUDE_CONFIG_DIR` rules (`~/.claude` and
   `~/.claude.json`, with `.device-keys.json` pinned to `~/.claude`); adds `no_link` attribute
   because Claude refuses to write `settings.json` through a symlink; measure whether
   `skills/.trash` and `skills/.staging` are siblings of `synced/` or inside it; wipe answer must
   note macOS Keychain credentials live outside `~/.claude`; expected residue includes
   `yolo-managed-mcp-servers.json`, top-level `file-suggestion.sh` and orphaned
   `jail-history/<key>.jsonl` (retiring `yolo-managed-mcp-servers.json` and auditing
   `per_jail_history` belong with this slice).
3. **`codex`** — program bytes inside `packages/standalone/` (`cache` with reinstall cost;
   keep-two prune fixed in `b0cb2678` via `versions_dir`); `auth.json` flips meaning by notch;
   `<state>/host-agents/codex` is a **derived root** under `yolo host -- codex` ([AM-D13](#AM-D13);
   dropped `config.toml` edits and stale links belong to
   [`agent-credentials.md`](agent-credentials.md#the-openai-subscription-credential-service));
   globbed SQLite schema families (`state_*.sqlite*`, `logs_*.sqlite*`); `skills/.system/` needs
   `reserved: [".system"]`; `shell_snapshots/` carries `credential`.
4. **`copilot`** — **measure first** in a scratch home whether Copilot 1.0.48's `config.json` →
   `settings.json` migration (with `//` comment header) loops against yolo's strict JSON `rmw`
   decode; reverse XDG migration lays absolute links outside `~/.copilot`; extensionless credential
   files (`mcp-oauth-config`, `mcp-secrets`).
5. **`agy`** — roots are `~/.gemini/antigravity-cli` and `~/.gemini/config` (not `~/.gemini` whole,
   correcting [`agent-credentials.md`](agent-credentials.md#agys-paths-under-gemini)); verify
   whether agy writes its OAuth token through the laid link or replaces it via rename; leftover
   gemini-cli files are unexplained.
6. **`omp`** — pi-fork shape (`~/.oh-omp/agent`), plus conditional XDG relocation ("relocated when
   this path exists"), mixed credential database (`agent.db`), and uncommitted user work in `wt/`.

<a id="survey-defects"></a>**Defects found during the 2026-09-28 surveys (already fixed):**
- Pi's `mcp.json` deletion on boot → fixed in `af5ebc21` (`TestShippedRetireNamesAreYolosOwn`) and
  `a4cc690b` (`retireIfMatchesRender`, [AM-R1](#AM-R1), [AM-R2](#AM-R2)); pi 0.99.0's built-in
  `mcp.json` client adopted in [AM-D20](#AM-D20).
- `WritePiAuth` 10 s vs. 30 s lock stale window → fixed in `2559f559` (`internal/openauthclient/pi.go`).
- Codex launcher version prune missing `.codex/packages/standalone/releases` → fixed in `b0cb2678`
  (`packs/codex/pack.toml` `versions_dir`, `internal/entrypoint/shims.go` `_prune_versions`).
- `configuring-the-jail` skill and [`agent-briefings.md`](agent-briefings.md) naming `.yolo/state/pi` instead of
  `.yolo/home/pi` → fixed 2026-09-30 (`TestConfiguringTheJailSkillNamesPisRealOverlay`).
- Core exporting `PI_TELEMETRY=0` instead of `packs/pi` → fixed 2026-09-30
  (`TestPiTelemetryComesFromThePiPackNotCore`, `TestBashrcExportsNoAgentsVariable`).

---

## Why it's this way

### Maintainer rulings

| ID | Ruling | Date | Built |
| :--- | :--- | :--- | :--- |
| <a id="AM-R1"></a>AM-R1 | *"yes, we should clean up mcp.json."* yolo deletes the `~/.pi/agent/mcp.json` it wrote, but only when the file is yolo's own, and leaves it untouched otherwise ([AM-D15](#AM-D15)) | 2026-09-28 | `a4cc690b`: `retireIfMatchesRender` on `pi/mcp` |
| <a id="AM-R2"></a>AM-R2 | *"yes we should write that file if subagents needs it. subagents should have access to them if the subagents extension is selected."* While pi-subagents is selected for pi, yolo writes the MCP servers into a file pi-subagents reads in `{mcpServers: {...}}` shape, and writes nothing otherwise ([AM-D16](#AM-D16)–[AM-D18](#AM-D18)) | 2026-09-28 | `a4cc690b`: `pi/subagents-mcp`, `whenListed`, `notAtHost` |

### Settled decisions

`AM-D1`–`AM-D20` were decided in the design and implementation (2026-09-28 to 2026-10-01);
`AM-D21`–`AM-D30` are **designer decisions** (2026-12-02) settling [`OQ-AM1`](#OQ-AM1)–[`OQ-AM10`](#OQ-AM10) that the
owner may overturn.

| ID | Decision | Date | Built |
| :--- | :--- | :--- | :--- |
| <a id="AM-D1"></a>AM-D1 | The map is a new `directory` kind, not a field on `state`, a surface, `skills.reserved` or `traps` | 2026-09-28 | `aecfa863a`: `packdecl.KindDirectory` |
| <a id="AM-D2"></a>AM-D2 | `composed`, `laid` and `retired` are derived and refused as unknown classes in a map; an entry at a derived path is expected and carries the vendor's class. The one "declared twice" refusal is a same-pack `credential: true` on a `shared_credentials` hook's `from` path | 2026-09-28 | `aecfa863a`: `internal/packdecl/directory.go` |
| <a id="AM-D3"></a>AM-D3 | Evaluator uses `ReadDir`, `Lstat`, and (for link classification only) `Readlink` + `Stat`. Never opens files, never descends links below a root, never writes under a root | 2026-09-28 | `aecfa863a`: `internal/dirmap/eval.go` |
| <a id="AM-D4"></a>AM-D4 | A foreign link that resolves is classified by name and is not a finding; only a dangling link is (plus `no_link` entries from the claude slice on) | 2026-09-28 | `aecfa863a`: `internal/dirmap/eval.go` |
| <a id="AM-D5"></a>AM-D5 | The map's finding is **dangling link**, not `FindBrokenLink` unchanged: the write-through exemption holds only for a composed file at the host notch ([HC-D4](host-agent-environment.md#HC-D4)), never for directories. One shared chain walker (`LinkChainEnd`) serves both | 2026-09-28 | `aecfa863a`: `entrypoint.LinkChainEnd`, `dirmap` |
| <a id="AM-D6"></a>AM-D6 | User-set relocation variables are named and not walked; yolo-set relocation variables are never a finding and name a derived root ([AM-D13](#AM-D13)) | 2026-09-28 | `aecfa863a`: `internal/dirmap/eval.go` |
| <a id="AM-D7"></a>AM-D7 | The map runs at every `host_management` value, `none` included | 2026-09-28 | `aecfa863a`: `internal/cli/hostdirmap.go`, `section_dirmap.go` |
| <a id="AM-D8"></a>AM-D8 | Most specific entry wins; equal-specificity class conflicts are skipped with a warning, never fatal | 2026-09-28 | `aecfa863a`: `internal/dirmap/dirmap.go` |
| <a id="AM-D9"></a>AM-D9 | Full evaluated view is `yolo pack map <pack>`; `yolo check` carries findings | 2026-09-28 | `aecfa863a`: `internal/cli/packmap.go` |
| <a id="AM-D10"></a>AM-D10 | Structural findings print every time; unexplained entries print once via a per-home seen record read/written only by `yolo host apply` and `yolo host --` preflight. `yolo check` and `yolo pack map` never touch it; no in-jail record | 2026-09-28 | `aecfa863a`: `internal/dirmap/seen.go` |
| <a id="AM-D11"></a>AM-D11 | `yolo host --` preflight runs before and independently of the launch gate with a 250 ms budget; overrun prints one skip line and continues | 2026-09-28 | `aecfa863a`: `internal/cli/hostdirmap.go` |
| <a id="AM-D12"></a>AM-D12 | `retireOnFirstRender` is derived `retired` only for `computed` and `rmw` surfaces (jail only), not `stateful` surfaces | 2026-09-28 | `aecfa863a`: `internal/dirmap/dirmap.go` |
| <a id="AM-D13"></a>AM-D13 | A directory yolo's own launch names via an agent's relocation variable is a **derived root**: never declared, evaluated with the relocated root's entries, and the only root allowed outside `$HOME` | 2026-09-28 | `aecfa863a`: `internal/dirmap/eval.go` |
| <a id="AM-D14"></a>AM-D14 | `credential` is derived from `shared_credentials` hooks' `from` by exact path, never by basename. `dirmap` and `basehome` share `basehome.ProjectPacks` | 2026-09-28 | `aecfa863a`: `internal/basehome/projection.go` |
| <a id="AM-D15"></a>AM-D15 | [AM-R1](#AM-R1)'s match is decoded equality with what `pi/mcp` renders at the same boot (`retireIfMatchesRender`, the one form a shipped vendor filename may be retired in; `TestShippedRetireNamesAreYolosOwn`) | 2026-09-28 | `a4cc690b`: `surfaceretire.go` |
| <a id="AM-D16"></a>AM-D16 | [AM-R2](#AM-R2)'s file is `~/.config/mcp/mcp.json`, `stateful` and not declared in full, adopting existing content | 2026-09-28 | `a4cc690b`: `packs/pi/pack.toml` |
| <a id="AM-D17"></a>AM-D17 | "Selected" for pi-subagents is pi's own `packages` list in `pi/settings`, gated via generic `whenListed` referencing an earlier surface of the same pack | 2026-09-28 | `a4cc690b`: `whenListed` |
| <a id="AM-D18"></a>AM-D18 | `pi/subagents-mcp` is never rendered at the host (`notAtHost`), because host apply renders no derive content | 2026-09-28 | `a4cc690b`: `notAtHost` |
| <a id="AM-D19"></a>AM-D19 | Jail-launch notice names every non-absent unreadable host source (dangling link, ancestor dangling link, non-regular file, stat/read error) across `reads-host`, `readsHost` and `after: host:` briefings via `entrypoint.FindDanglingLink`, never refusing | 2026-09-30 | `internal/cli/run/hostsourceunread.go`, `entrypoint.FindDanglingLink` |
| <a id="AM-D20"></a>AM-D20 | `pi/mcp` renders pi 0.99.0+'s `~/.pi/agent/mcp.json` (`stateful`, not declared in full) and retires `mcp-adapter.json` via [AM-D15](#AM-D15) | 2026-10-01 | `packs/pi/pack.toml` |
| <a id="AM-D21"></a><a id="OQ-AM1"></a>AM-D21 ([`OQ-AM1`](#OQ-AM1)) | *Designer decision (2026-12-02, reversible by the owner).* Agent pack declares vendor names; packs adding third-party packages declare their files via `adds_to`; users explain personal files in `~/.config/yolo-jail/local`. Rejected: hardcoding third-party packages in the agent pack; defaulting `agent/` children to `yours` | 2026-12-02 | `aecfa863a`: `adds_to` |
| <a id="AM-D22"></a><a id="OQ-AM2"></a>AM-D22 ([`OQ-AM2`](#OQ-AM2)) | *Designer decision (2026-12-02, reversible by the owner).* Three declared classes (`state`, `cache`, `yours`), marks (`credential`, `transient`, `executes`), derived statuses (`composed`, `laid`, `retired`), residual `unexplained`; legacy is a `note`, program bytes are `cache`. Rejected: promoting marks to classes; making `composed` a declared class | 2026-12-02 | `aecfa863a`: `internal/packdecl/directory.go` |
| <a id="AM-D23"></a><a id="OQ-AM3"></a>AM-D23 ([`OQ-AM3`](#OQ-AM3)) | *Designer decision (2026-12-02, reversible by the owner).* Strict at every walked level, printed when new; opaque subtrees and default classes control volume. Rejected: top-level-only strictness; structural-only at launch/apply | 2026-12-02 | `aecfa863a`: `internal/dirmap/eval.go` |
| <a id="AM-D24"></a><a id="OQ-AM4"></a>AM-D24 ([`OQ-AM4`](#OQ-AM4)) | *Designer decision (2026-12-02, reversible by the owner).* Never refused at any verb; no map finding changes any exit code. Rejected: launch refusal or non-zero `yolo check` exit on dangling links | 2026-12-02 | `aecfa863a`: all CLI call sites |
| <a id="AM-D25"></a><a id="OQ-AM5"></a>AM-D25 ([`OQ-AM5`](#OQ-AM5)) | *Designer decision (2026-12-02, reversible by the owner).* Report-only wipe answer, no deleting verb (cache-only reclaim later only if explicitly asked; never removes `state`, `yours` or `credential`). Rejected: whole-root archiving reset | 2026-12-02 | `aecfa863a`: `internal/dirmap/format.go` |
| <a id="AM-D26"></a><a id="OQ-AM6"></a>AM-D26 ([`OQ-AM6`](#OQ-AM6)) | *Designer decision (2026-12-02, reversible by the owner).* In-jail evaluation via in-jail `yolo check` and `yolo pack map`, never host-side over `<ws>/.yolo/home` ([P3](#principles)); jail boot prints nothing new. Rejected: host-side sidecar walk; host-only v1 | 2026-12-02 | `aecfa863a`: `section_dirmap.go`, `packmap.go` |
| <a id="AM-D27"></a><a id="OQ-AM7"></a>AM-D27 ([`OQ-AM7`](#OQ-AM7)) | *Designer decision (2026-12-02, reversible by the owner).* `yolo prune` unchanged in the pi slice (keeps `internal/prune/agentlogs.go`); opt-in age-based cache reclaim deferred until every shipped agent has a map. Rejected: permanent hand-written lists; indiscriminate cache reclaim | 2026-12-02 | deferred until all agents have maps |
| <a id="AM-D28"></a><a id="OQ-AM8"></a>AM-D28 ([`OQ-AM8`](#OQ-AM8)) | *Designer decision (2026-12-02, reversible by the owner).* Absorb [`pack-declared-file-diagnostics.md`](../design/pack-declared-file-diagnostics.md)'s `traps` as map entries with `note` (and `shadows` where applicable), superseding that design and closing its [`OQ-1`](../design/pack-declared-file-diagnostics.md#oq-1)–[`OQ-3`](../design/pack-declared-file-diagnostics.md#oq-3). Rejected: maintaining both `traps` and `directory` | 2026-12-02 | `aecfa863a`: `note` / `shadows` |
| <a id="AM-D29"></a><a id="OQ-AM9"></a>AM-D29 ([`OQ-AM9`](#OQ-AM9)) | *Designer decision (2026-12-02, reversible by the owner).* Root pi's map at `~/.pi` (walked strictly, `agent/` walked child) plus jail-only `~/.pi-shared-credentials/`. Rejected: `~/.pi/agent` only | 2026-12-02 | `aecfa863a`: `packs/pi/pack.toml` |
| <a id="AM-D30"></a><a id="OQ-AM10"></a>AM-D30 ([`OQ-AM10`](#OQ-AM10)) | *Designer decision (2026-12-02, reversible by the owner).* Rollout order after pi: `opencode`, `claude`, `codex`, `copilot` (after measuring its `config.json` loop), `agy`, `omp`. Rejected: `claude` second; `copilot` second | 2026-12-02 | [Follow-on rollout](#follow-on-rollout) |

### Rejected alternatives

- **Extending `FindBrokenLink` to declared destinations only:** stays on the incidental boundary and
  misses undeclared vendor paths (`models-store.json`, `npm/`).
- **Runtime vendor introspection** (reading minified bundles or running `doctor`): private,
  unversioned, and violates [P2](#principles); kept only as an offline pack-authoring aid.
- **First-boot observed baseline:** baselines pre-existing broken links as normal and cannot explain
  what any path is.
- **Flagging every foreign symlink:** breaks dotfiles-manager (rcm/stow) users whose links resolve.
- **Defaulting unknown files to `yours`:** hides unexplained residue; available per subtree via a
  walked directory's default class instead.
