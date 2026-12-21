---
status: current
verified: 2026-10-07
verified_commit: 31312f66
covers:
  - internal/loopholes/
  - internal/loopholedecl/
  - internal/hostservice/boundedcommand.go
  - internal/packload/loopholesource.go
  - internal/packload/served.go
  - internal/packbin/
  - internal/cli/packbinaries.go
  - internal/packload/hostaccess.go
  - internal/packstage/loopholeowners.go
  - internal/cli/run/packloopholes.go
  - internal/cli/run/loopholeinert.go
  - internal/cli/run/loopholeretire.go
  - internal/cli/run/loopholesruntime.go
  - internal/cli/run/loopholesettings.go
  - internal/httpauthproxy/
  - internal/cli/check/sections_loopholes.go
  - internal/config/validate_loopholes.go
  - internal/config/loopholeplacement.go
  - internal/config/workspacefile.go
  - internal/render/fieldset.go
  - packs/
tags: [loopholes, packs, activation, trust, config]
summary: "How a loophole gets onto a machine and when it runs: the `loophole` contribution kind that lets a pack ship one, the three-predicate activation model (Enabled / Active / Honored) under which a selected pack's loophole runs and grants nothing until a grant covers the project, the pack-shipped subset a distributed manifest is held to, the total crossing enumeration behind `yolo pack footprint` and the per-launch disclosure, the install scope and the placement rule that makes it sound, and the reports for a loophole that will do nothing on this machine."
---

# The loophole system — packaging, activation and disclosure

**Status:** CURRENT as of 2026-10-07, checked against the worktree based on `31312f66`. The broker section and the `OQ-BP` rows were added on 2026-10-16, checked against `8e65f3444`, when the broker-as-a-pack design graduated here and into [`pack-binaries.md`](pack-binaries.md). The principles, the activation sections and their ledger rows were rewritten on 2026-11-02, checked against `14801eccf`, when the switch was replaced by grants; that system's own account is [`loophole-grants.md`](loophole-grants.md). The custom host-daemon contract and declarative HTTP/SSE auth-proxy loophole (`[http_proxy]`, `[allow.<pack>]`, and [`OQ-HP1`](#oq-hp1)–[`OQ-HP4`](#oq-hp4)) graduated here and into [`loophole-protocol.md`](loophole-protocol.md#the-publishes--socket-lifecycle-and-settings-contract) on 2026-12-07, verified against `aacecfa7f`. The bound-loophole rule and the remaining packaging decisions ([`LP-D1`](#LP-D1), [`LP-D2`](#LP-D2)/[`OQ-LP5`](#OQ-LP5), and [`LP-D3`](#LP-D3)/[`OQ-LP7`](#OQ-LP7)) graduated here on 2026-12-07, verified against `0de234fef`.

A **loophole** is a single controlled permeability point between a jail and the host: a
declared, narrow passage through the wall, and the only extension point that can put a
process on the real machine. This document covers how one *arrives* on a machine, how it
*runs*, what the user is *told*, and where it does nothing at all. What a project may reach
through one is a grant, and that system has its own account,
[`loophole-grants.md`](loophole-grants.md). The wire it speaks
is [`loophole-protocol.md`](loophole-protocol.md); how a jail reaches it is
[`loophole-transport.md`](loophole-transport.md).

Two sentences carry most of the design. **Every loophole yolo ships is a pack's, and there
is no other channel** — there is no loophole registry, no reserved namespace, and no
built-in service compiled into the run pipeline. And **selection runs, and only a grant
gives access**: a loophole's machinery runs because its pack is selected and this machine can
run it, and a project reaches the host through it only once a grant covers that project
([`loophole-grants.md`](loophole-grants.md)).

| Component | Lives in |
| :--- | :--- |
| The manifest schema as a leaf: decode, static validation, enums, the pack-shipped subset, claim-value sanitation | `internal/loopholedecl` (`Manifest`, `Decode`, `DecodeTolerant`, `Setting`, `packshipped.go`, `sanitize.go`) |
| Resolved records, the predicates, discovery, the converged set, supersession | `internal/loopholes` (`Loophole`, `Set`, `Discover`, `NewHostSet`, `Active`, `Honored`, `MayRunHostCode`, `Superseded`) |
| Container argv, daemon specs, `doctor_cmd` execution, the inert report | `internal/loopholes` (`RuntimeArgsFor`, `ManifestHostDaemonSpecs`, `RunDoctorChecks`, `InertNote`, `PlatformInertNotes`) |
| The placement rule, both faces | `internal/config` (`loopholeplacement.go`), `internal/loopholes` (`placement.go`) |
| Crossing enumeration for a pack's loophole | `internal/packload` (`loopholesource.go`'s `loopholeClaims`), merged into the pack's footprint by `FootprintOf` |
| The launch disclosure, the spawn boundary, the inert lines, name exclusivity | `internal/cli/run` (`disclosureClasses`, `startLoopholesDisclosed`, `loopholeinert.go`, `loopholesettings.go`, `PackLoopholeNameConflicts`) |
| Declarative HTTP/SSE auth-proxy daemon, fenced token reader, URL/ceiling validator, and jail-side adapter | `internal/httpauthproxy` (`ValidateUpstreamURL`, `ValidateRoutePatterns`, `daemon.go`, `proxy.go`, `sse.go`, `fencedfile.go`, `adapter.go`), `internal/loopholedecl/httpproxy.go` |
| State retirement on deselect, and its sweeper | `internal/packstage` (`RetireLoopholeState`), `internal/cli/run` (`loopholeretire.go`), `internal/prune` (`PruneRetiredLoopholeState`) |
| Config validation, scope refusals, workspace-switch disclosure, settings | `internal/config` (`validate_loopholes.go`, `validate_loopholesettings.go`, `WorkspaceLoopholeSwitches`) |
| The host-target refusal and the jail-census exclusion | `internal/render` (`fieldset.go`) |
| The shipped loopholes themselves | `packs/*/loopholes/*/loophole.toml` |

**Reads with:** [`../guides/loopholes.md`](../../userguide/guides/loopholes.md) — the authoring guide,
and the user-facing half of everything here: the manifest keys one by one, the config
block, the CLI, and a worked example. This document does not restate it.
[`pack-system.md`](pack-system.md) is the framework a loophole is a contribution to
(kinds, collisions, selection, the credential boundary, a pack's own config keys);
[`loophole-transport.md`](loophole-transport.md) and
[`loophole-protocol.md`](loophole-protocol.md) are the layers below.
`yolo config-ref` is the authority for config keys.

---

## Principles

The six activation rulings keep their original ids, because sibling docs, code comments
and shipped manifests cite them by number.

**R1. Presence never activates.** A loophole runs only because its pack is selected (or, for
one declared in config, because that config says so); a manifest found on disk or a program
found on `PATH` starts nothing.

**R2. Retired.** It made `default_enabled`, on the manifest, the pack author's default state.
Every loophole now runs whenever its pack is selected, so the key would have one legal value;
it is refused at load ([LG-D3](loophole-grants.md#LG-D3)). The author's remaining declaration is
what can be granted, under `[[grants]]`.

**R3. The sniffing mechanism is not the way to decide activation.** `requires` answers
*"can this machine run it"*, never *"should it be on"*. A loophole whose program is
missing should fail loudly at spawn, not vanish silently from a list.

> [!WARNING]
> **R3 is narrower in the code than it reads.** `requires.command_on_path` is **alive** —
> parsed, type-checked, inside the pack-shippable subset, and declared by a shipped manifest
> (`packs/host-processes` requires `ps`). What was deleted is that key *from the broker's
> manifest*, where a host-`PATH` probe stood in for a dependency pack selection now
> expresses directly. Read R3 as being about that use, not about the schema.

**R4. Access is never granted by default.** Being useful is not a reason to be automatic. A
grant kind a manifest marks *requestable by default* is only askable: a project still requests
it and a human still answers y ([§4.2](loophole-grants.md#42-the-approval-in-two-layers)).

**R5. Host-reaching install is user scope; access is a grant in two layers.** Any pack with host
reach, credential steering, or cross-workspace state (including every loophole pack) is user-scope
only; a workspace config may select only shipped packs whose every contribution stays inside the
jail ([`workspace-packs.md`](workspace-packs.md)). Access is the user's
ceiling (`[allow.<pack>]`: what every project gets, and what one may ask for) and the project's
request (`[requests.<pack>]`), approved at the config-change gate and recorded per workspace
([`loophole-grants.md`](loophole-grants.md)). So the weak, agent-editable scope can ask, and
never grant: a request outside the ceiling is skipped and named. In a TOML config the install is
`yolo pack add <name>`, the ceiling `yolo allow <pack> [always|on_request] <kind>` and the request
`yolo request <pack> <kind>`, not an edit by hand.

> [!IMPORTANT]
> **The brokers were first, and keep their own spelling.** `git-broker` and `github-broker`
> declare their kinds under `brokered.grants` rather than `[[grants]]`, and their approval works
> the same way ([BB-D104](../design/boundary-broker.md#BB-D104) to
> [BB-D109](../design/boundary-broker.md#BB-D109)). That shape, ruled on 2026-10-24 in place of
> the per-project switch of [OQ-BB13](../design/boundary-broker.md#15-decision-ledger), is what
> every loophole now follows.

> [!CAUTION]
> **A setting can never widen access, and that is why every loophole setting is user scope.**
> Config merge union-merges every list at every depth, so a user-scope *ceiling* that a
> workspace *narrows* is inexpressible — a workspace can only **widen**, which for an allowlist
> inverts the intended property. The allowlists that were workspace-scope settings
> (`host-processes`' `visible`, `serial`'s `allowed_devices`) became the values of a valued
> grant kind, approved line by line at the gate, and `scope = "workspace"` on a setting is
> refused at load ([LG-D5](loophole-grants.md#LG-D5)). The same correction is recorded as `R5` in
> [`pack-system.md`](pack-system.md#why-its-this-way) — a different `R5` from this document's, in
> the one place the two vocabularies touch.

**R6. A loophole that exists only to serve one agent is a contribution of that agent's
pack.** The dependency is structural, so selecting the pack *is* the dependency — and no
`PATH` probe standing in for it can answer correctly. A separate pack would reinstate the
selection step this deletes.

The OpenAI credential service was the complementary multi-agent case: one service owns one
rotating grant that several agent packs use (`codex`, and the `codex` profiles `claude` and `pi`
ship), so `openai-auth-broker` belongs to the separate `codex-auth` pack (named `openai-auth` until
2026-10-29), and every agent pack that uses it declares it through `needs`
(`rg -l 'pack = "codex-auth"' packs/*/pack.toml` is the list). Selecting any of those agents therefore joins the same dependency automatically;
users still do not select an authentication implementation by hand, and selecting several does
not declare several daemon owners.

**There are two such cases now** (2026-09-18). `aws-auth` is the second, and it reaches the
same answer from a different direction: its consumers are not all agents yet — claude's
`bedrock` provider lives in `packs/claude` and the other three agents' would live in a
`bedrock` pack — so a contribution of either would make one pack depend on the other. R6's
test is about where the dependency SITS rather than about how many agents there are, which is
what makes it give this answer here and the opposite one for the Claude broker.

Three more principles come from the packaging half.

**A claim-free crossing must be unrepresentable.** Every declaration that reaches the host
emits its own string: the daemon it runs, each host it intercepts, each path it mounts,
each socket it connects you to, each device it passes through, each CA it installs. This is
the load-bearing rule of the whole design, and the reason is a short-circuit: a
crossing-set that is empty reads as *"nothing to tell you about"*, so a loophole that
crosses the boundary and claims nothing would cross it silently.

**The transport belongs to the framework, not to the loophole.** A loophole never
implements TLS, never opens a port, and never publishes a credential — see
[`loophole-transport.md`](loophole-transport.md).

**A rule with one exception is two rules.** This is why nothing yolo ships is exempted
from activation, from the subset, or from the name pre-flight, and why removing the last
exemptions was the point of the work rather than tidying after it.

## Vocabulary

- **Loophole** — a host capability deliberately exposed into a jail through a mediated,
  declared channel. Not a sandbox escape (that is a bug, and undeclared) and not a plain
  network route (that carries no policy).
- **Module directory** *(coined in the packaging design this reference replaces)* — the
  on-disk unit a loophole *is*: a directory holding `loophole.toml` plus whatever else
  that loophole needs. The same keys in JSON, a `manifest.jsonc`, are still read for the
  legacy window, and a module holding both files is refused naming the one to delete
  ([RC-D28](config/rulings.md#RC-D28)). The shape is identical wherever it comes from, which is what makes
  a loophole developable standalone and then droppable into a pack unchanged.
- **Contribution** — one entry in a pack's `contributes[]`. A loophole arrives as
  `{ "kind": "loophole", "from": "loopholes/<name>" }`, which **points at** a module
  directory rather than inlining a manifest.
- **The pack-shipped subset** — the narrower manifest vocabulary a *distributed* loophole
  is held to. Not a different schema: the same decoder plus a set of refusals.
- **Crossing** — one thing a loophole reaches on the host. **Claim** — the single string
  that discloses one crossing. The two are one-to-one by construction.
- **Inert** — a loophole that will do nothing on this machine, for a categorical reason
  (this platform, this backend) rather than a probe result. Distinct from *inactive*,
  which is the probe answer.
- **Selected, running, granted, configured** — the four words that split what "enabled" used to
  mean: a pack named in `packs`; its machinery up for this launch, decided by yolo; a project's
  approved access, by grant kind; a parameter that admits nothing. Defined in
  [`loophole-grants.md` §1](loophole-grants.md#1-the-verdict-in-four-words). **Install** is the
  older word for *selected*; the scope rule over it is R5.

## Activation

### Three predicates, and what each one means

| Predicate | Means |
| :--- | :--- |
| `Enabled` | true for every loophole of a selected pack, which has no switch; for a loophole declared in config, that entry's `enabled` |
| `Active` | `Enabled` **and** the machine can run it |
| `Honored` | `Active` **and** this record came from a resolved pack set |

`Active` is five gates — `Enabled`, then `!Superseded()` (a selected pack says the job no
longer needs doing: a field read over `serves` / `supersedes`, decided once at discovery, whose
mechanism is [`pack-system.md`](pack-system.md#capabilities-and-supersession)), then
`SupportedHere()` (the `platforms` declaration, and every [downloaded
binary](#a-program-the-loophole-downloads) having a build for where it runs), then
`BinariesFetched()` (every such build is in the cache), then `RequirementsMet()` (the
`requires` probes). **The order is load-bearing and `InactiveReason` repeats
it**: cheapest and most categorical first, so no gate does work in service of a message a
later one would have replaced — and supersession before every machine fact, because an
unexplained disappearance must say *which* pack turned it off, not report a missing binary
that may also be true and is not the answer the reader needs.

> [!WARNING]
> **`Honored` no longer means what its name suggests.** It was `Active` plus a per-pack
> **origin gate**: a fetched pack ran nothing on the host until the user approved its claims.
> That gate — prompt, lockfile record and launch check — is **deleted**, because naming a pack
> in user-scope config already requires more authority than the approval withheld. What the
> predicate now refuses is a caller that assembled a slice of records **without resolving
> packs at all**: a slice carries no provenance, so the check cannot be forgotten only if it
> lives inside the function that acts on the records. Every production path passes. Do not
> read a `Honored` call site as an approval check, and do not delete it as vestigial.

**The surfaces that PERFORM a crossing do not filter on `Honored`** — the container argv
builder and the daemon-spec builder enforce the gate *inside themselves*, and so does
`doctor_cmd` execution, because a filter the caller must remember to apply is a filter the
next caller omits. `Honored` exists for the surfaces that **describe** what crossed, above
all the **briefing**, which is instructions the agent acts on: advertising a loophole that
never crossed sends the agent to debug host wiring that was deliberately withheld.

<a id="default_enabled-versus-enabled"></a>

### `default_enabled` and `enabled`: no switch on a pack's loophole

Two keys used to share one job, and neither switches a pack's loophole now.

- **`default_enabled`**, on the **manifest**, is **refused at load**, naming `[[grants]]`
  ([§5 of the grants reference](loophole-grants.md#5-every-stop-and-its-next-step) quotes the
  message). A loophole runs whenever its pack is selected, so the author's default had one legal
  value left.
- **`loopholes.<name>.enabled`**, in **config**, switches nothing for a pack's loophole. In a
  legacy JSONC file, for a grant-declaring loophole it is read as a legacy grant until the file is
  migrated ([§6](loophole-grants.md#6-migration)); for any other pack's loophole the launch and
  `yolo check` say the key switches nothing and name the key to remove. It still switches a
  loophole **declared in config** (an inline entry with a `command`), which no pack ships.

> [!WARNING]
> **The manifest's old `enabled` key is recognized and REFUSED, never tolerated**, and so is
> `default_enabled`. Silently dropping either would leave a reader guessing what the author
> meant, which is exactly why the manifest must not be guessed at.

> [!WARNING]
> **Skew runs both ways, and both fail closed.** An *older* yolo reading a current manifest,
> which carries neither key, reads the absence as off, so it does not run a loophole written for
> this build. This build reading a frozen older pack tree (a jail an older yolo launched, at an
> attach) refuses the record's `default_enabled` until the jail is relaunched. The generic
> unknown-key skew note would have been wrong here: it tells the reader a *newer* build will read
> the key, which is backwards for a removed one.

<a id="disclosure-of-the-users-switch-in-both-directions"></a>

### Disclosure of a workspace's switch

A workspace file is agent-editable, so **disclosure is the protection, not scope**. One function
answers *"what did workspace scope say about this loophole's `enabled`"*, returning the file and
the value; absence means *"workspace scope said nothing"*. For a pack's loophole the answer is
always disclosed as a key that switches nothing, naming the key to remove and the `yolo request`
that gives the project access instead. For a loophole declared in config, the launch names the
loophole **and the file** in either direction, and `yolo check` **warns rather than passing
green**; a workspace that switches on a config loophole that is not installed fails the launch.

### `requires`, `platforms`, and the difference

`requires` is a **runtime probe** — *the thing I need is present* — and it does not decide
activation on its own. `platforms` is a **categorical declaration** — *I only exist for
this platform* — spelled in Go's own `<goos>` / `<goos>/<goarch>` vocabulary against a
**closed** list on both halves.

The closed list is the whole point: under an open one, `["darwins"]` is a loophole
supported nowhere, on every machine, forever, with no message — the silent-nothing shape
the field exists to end. Absent means every platform, so a manifest written before the key
keeps its meaning; an explicitly **empty** list is an error, because honoring it literally
makes the loophole inert everywhere and honoring it loosely ignores what the author wrote.
The declaration is static and its **evaluation** is a pure function of the target pair: the
schema package never reads the running platform, because a leaf that reads the world grows
an import.

> [!WARNING]
> **The unsupported-platform message must say that nothing is missing.** The failure the
> field exists to fix is a Linux-only daemon reported on macOS as an unmet `requires`,
> which reads as *"install the missing thing"* — advice that can never succeed. A reader
> who is not told otherwise spends the afternoon proving there is nothing to install.

> [!WARNING]
> **An unknown `platforms` KEY is tolerated; an unknown GOOS/GOARCH VALUE is not.** So a
> value only a newer Go knows is a refusal on an older build. That is the version-skew
> shape that has bricked jails before, and it is why the closed lists live beside the enums
> they resemble.

### Inside a jail, presence decides — deliberately

Inside a jail, `requires` is answered by whether the bind mount landed, which is presence
deciding activation. That is not an R1 violation: **the mount IS the host's decision made
visible.** Per-mount presence skipping is the same reasoning one level down — a declared
bind mount or device whose host path is absent is **skipped with a warning**, which is
adaptation inside a capability the user already consented to.

> [!WARNING]
> **Do not "fix" either branch.** Someone implementing R1 by grepping for presence checks
> will read them as violations and break every jail-side evaluation.

## The `loophole` contribution kind

`{ "kind": "loophole", "from": "loopholes/acme-proxy" }`. `from` is **required** and runs
through the traversal guard every path-bearing field of every kind gets, so absolute paths,
`..` and `:` are refused as a security property.

- **The loophole's `name` must equal the module directory's basename**, enforced by the
  loader. That is what lets the name be known — and a crossing keyed by it — **without
  decoding the manifest**, which is what makes the pre-flight and the fail-closed
  unreadable-manifest case possible.
- **Combine: Exclusive, by loophole NAME.** Exclusivity is per name, not per pack, so a
  pack shipping three loopholes is ordinary.
- **A name collision is FATAL**, naming both sides and both declared `from` values.

**A missing `from` refuses; an unloadable `loophole.toml` warns**, and that is a *layer*
split rather than an inconsistency. A missing `from` is a pack-manifest error, decidable
without loading any loophole, in a tree the user explicitly selected: refusing is a fix.
An unloadable manifest is discovered in the loophole loader, whose contract across every
source is warn-and-continue, because one bad manifest must not take the others down with
it.

> [!WARNING]
> **Name exclusivity cannot be enforced inside discovery, and the generic collision pass
> does not cover it.** Discovery has **no error channel** by contract, and the generic
> footprint pass skips single-pack groups — so one pack declaring two `from` paths with the
> same basename collides with *itself* and goes unreported there. Exclusivity is therefore its
> own **launch pre-flight**, per declaration, beside the file-destination, shadowed-surface
> and config-surface pre-flights, returning an error so the launch refuses. It reports the
> declared `from` beside the resolved directory, because a reader told *"two claims on
> `acme`"* needs the two manifest lines to edit.

### Where the schema lives, and why it is a leaf

`internal/loopholedecl` is the manifest schema as a **leaf**: decode plus static
validation, no `PATH` lookup, no `stat`, no predicate evaluation. `internal/loopholes`
reads manifests *through* it and re-exports the vocabulary as **type aliases**, not new
definitions — the call sites are talking about the same things, and two definitions would
be two things a manifest could disagree with.

The split is stated where a reader picks a package: reach for `loopholedecl` to **read** a
manifest (the footprint, `pack lint`, a host-side validator — none of which may import the
runtime), and for `loopholes` to get a **resolved** loophole (paths substituted, `requires`
evaluated, container argv emitted). The cycle is measured — `loopholes` → `config` →
`packload` — and it is why the extraction happened rather than the edge being broken.

### Strict and tolerant, and why both

- **Strict** refuses an unknown key: an author must hear about a typo.
- **Tolerant** skips an unknown key and **reports it by name**, so a version boundary
  degrades audibly. A manifest yolo cannot fully understand must not make a pack's loophole
  vanish.

The key census is one vocabulary per object, so the walk and the census cannot disagree
about what is known; environment-variable maps are outside it, because every key in them is
known by construction. `version` is *recognized and read by nothing*, which is a different
and better state than declared-and-unnoticed.

**Which strictness a surface uses is a decision, not a detail.** Crossing enumeration reads
**tolerantly** — refusing a manifest there would turn a working loophole into an unreadable
one, and tolerant enumerates exactly what *this* build understands, which is exactly what it
will honor, so the claim set and the effect cannot disagree. The strict read belongs to
`pack lint`.

> [!WARNING]
> **An unknown contribution KIND must stay tolerated at the jail boundary.** The in-jail
> entrypoint is no longer baked into the image — a launch mounts it from the flake bundle it
> resolved — but that bundle and the host CLI still deploy on different cadences, and the
> launch's skew refusal (`version.SourceSkew`) fires only for a skew it can prove, so the
> entrypoint can still be a release behind the host CLI. When an
> unknown kind failed structural validation, the first pack to declare a new kind **bricked
> the jail** — the boot refused, three times in this repo's history for three different
> new kinds. The tolerant decoder skips it and reports it by name, and the boot warns each
> one so the degradation is audible. The alternative — "require a host reload first" — is
> not a mechanism, it is a hope, and it cannot be stated to a third-party author at all.

### Two module-dir tokens, and value sanitation

`{loophole_dir}` resolves **host-side** to the staged module directory;
`{jail_loophole_dir}` resolves to the module directory **where the jail sees it**: in a container,
the path the module directory is mounted at; on `macos-user`, its place in this launch's
root-owned copy of the staged packs, which keeps each file's exec bit
([JD-10](macos-user-provisioning.md#JD-10)). The guest destination is keyed by
the workspace name and the supplied host pack tree's unique directory leaf, so another launch
cannot replace the first launch's module bytes or restart target. Staging reserves the path
exclusively, fills it before a guest consumer starts, and never changes a collision. A collision
is left untouched; the refusal recommends a fresh invocation and a `sudo ls -la -- <exact-path>`
inspection, not removal. Once a writer or consumer may be active, yolo retains and discloses the
exact tree; even an ordinary return is not proof it is unused. The legacy workspace-keyed tree
is not read, replaced or collected. The capture plan accepts nil environment input and adds its
tree root without mutating the caller's environment. **Source behavior is implemented; native
ownership and modes, Seatbelt execution, overlapping-session/restart and capture behavior remain
UNMEASURED.** Two tokens rather than one, each **refused in the wrong half at load**, because
one token with two resolutions is the kind of asymmetry an author discovers by debugging; the
jail token's per-backend place is one meaning (the jail's copy of the module directory), not two.
The `macos-user` guest declines a daemon whose program there is a Linux executable, since the
sandbox runs macOS programs.

**Every value that feeds a claim is sanitized at load**, not escaped at display: control
characters, DEL, the C1 range and invalid UTF-8 are refused in every field a claim is built
from, the loophole's own name included. The reason is a real attack — disclosure lines are
rendered through a style formatter that rewrites only recognized tags, so raw escape bytes
and newlines pass through, and a manifest could inject fake disclosure lines or erase the
header of the one screen the trust story rests on. Refusing at load is one gate, and the
author hears about it.

> [!WARNING]
> **A field that starts feeding a claim must join the sanitation list in the same change.**
> Description text and environment keys are deliberately *not* sanitized, because they feed
> no claim target today and widening the refusal to fields with no consumer rejects
> manifests for no reason.

### A program the loophole downloads

A pack's own tree carries its files' exec bits by every route
([the exec bit](pack-system.md#the-exec-bit)), but a compiled program needs one build per platform, and
one committed to an official pack would ride in every `yolo` binary. So a loophole in a pack yolo
does not ship that runs a compiled program declares it as a **download** instead, under `binaries`, one build
per `<goos>/<goarch>` with an https `url` and a **mandatory** `sha256`
([`pack-binaries.md`](pack-binaries.md#the-manifest-key-and-its-two-tokens), [BP-D1](pack-binaries.md#BP-D1) to [BP-D6](pack-binaries.md#BP-D6)). The manifest pins
the bytes and the pack's commit pins the manifest, so a pinned pack pins everything that runs.

Two tokens name a binary, for the module dir's reason and one more: host and jail differ in
**platform** as well as in path.

| Token | Legal in | Resolves to |
| :--- | :--- | :--- |
| `{binary:<name>}` | `host_daemon.cmd`, `doctor_cmd` | the cached build for this machine's `<goos>/<goarch>` |
| `{jail_binary:<name>}` | `jail_daemon.cmd` | `/etc/yolo-jail/loophole-binaries/<loophole>/<name>`, where the launch mounts the `linux/<arch>` build read-only from the cache |

Each is refused in the other half, naming the fix, and in every other field, where nothing
substitutes it. A token must name a declared binary, and a declared binary must be named by a
token, since one nothing runs would be downloaded for nothing.

**Only `yolo pack install` fetches**, for every selected pack, and
whatever the loophole's switch says, but nothing for a loophole whose `platforms` leaves this
machine out. It verifies each build against its digest and admits it
by rename into `~/.local/share/yolo-jail/pack-binaries/<sha256>/<name>`, mode `0555`, a
directory no jail mounts: a host daemon's build runs from there with the user's authority.
Nothing else fills it. A
**launch never fetches**, so an offline launch of a pack whose builds are cached is an ordinary
one. What each missing piece produces:

- **No build declared** for where a token runs: the loophole is unsupported on the platform axis
  ([Where a loophole does nothing](#where-a-loophole-does-nothing)), and the message says nothing
  can be installed.
- **A declared build not fetched**: the loophole is inactive (`BinariesFetched`), and the launch's
  inert report, `yolo loopholes list` and `yolo check` all say to run `yolo pack install`. A
  `doctor_cmd` whose build is missing is not run, and says why. Inside a jail a host build is
  the host's business in what the jail reports, but a nested launch runs its host daemons in
  the jail, from the jail's own cache, so it starts none whose build that cache lacks and warns
  naming the loophole.
- **A digest mismatch** at install: refused, both digests named, nothing cached, and a cached
  copy that stopped matching is fetched again rather than used.

The jail receives each build as **one read-only file bind**, never the cache directory, and the
file carries the exec bit the pack's tree could not. The `macos-user` guest declines a jail
daemon whose argv names a jail binary: that path exists only in a container, and the build is a
Linux one (placing a darwin build there is deferred, [BP-D6](pack-binaries.md#BP-D6)).
A host binary runs there as it does anywhere.

**No pack yolo ships declares `binaries`, and none may**
([`OQ-BP8`](pack-binaries.md#OQ-BP8), ruled 2026-10-18). Every official loophole program is a
subcommand, `yolo internal daemon <name>` on the host or `yolo-jaild <name>` in the jail, so it
ships with the binary it is part of, and yolo's build neither builds nor pins a pack program.
`TestNoOfficialPackDeclaresABinary` (`internal/loopholedecl`) refuses an official `binaries`
entry in the short suite, naming that route
([official packs declare no binary](pack-binaries.md#official-packs-declare-no-binary)).

> [!WARNING]
> **A yolo older than the key reads a manifest with `binaries` tolerantly**: it skips the key
> with a skew note, and the tokens reach the daemon literally, so the spawn fails naming the
> token. Only a fetched pack can be newer than the binary reading it; an embedded pack rides in
> the binary that reads it.

## The pack-shipped subset

A *distributed* manifest is held to a narrower vocabulary than one yolo ships itself — and
since every loophole yolo ships is now a pack's, **the subset applies to every manifest yolo
reads.** The refusals live in `internal/loopholedecl/packshipped.go`, each carrying the
message that names what to write instead, and **every** problem is reported rather than just
the first, because these are independent declarations rather than a parse.

What is refused, and the reason each rule survives:

| Refused | Why | Write instead |
| :--- | :--- | :--- |
| `jail_env` | it emits container environment variables, colliding with the `env` kind's target namespace, and cross-kind collisions are not detected | the `[[env]]` kind — with `served_by = "<loophole>"` when the loophole runs a `jail_daemon` or binds host sockets/devices (a **bound loophole**, [`LP-D1`](#LP-D1)), otherwise unconditional ([`LP-D2`](#LP-D2) / [`OQ-LP5`](#OQ-LP5)) |
| `host_bind_mounts[].readonly: false` | a writable bind is a wider grant than the claim vocabulary distinguishes — and see the socket caveat below | a read-only bind, or a daemon that mediates |
| `publishes: "endpoint"` (including the **default**, which decodes to it) | the enforcement asymmetry in [`loophole-transport.md`](loophole-transport.md#two-server-shapes-and-how-a-manifest-selects-one) | `publishes: "socket"` |
| an absolute or `$VAR` path in `ca_cert` or `requires.file_exists` | a `ca_cert` is a **trust install**, not a read: it is bind-mounted from the host *and* joined into the jail's node CA bundle, so an absolute value hands every node client in the jail a certificate authority the user never chose. A `file_exists` probe crosses nothing, but its **answer leaks** — the resolved path is printed as an inactive reason, turning an unscoped field into a host-filesystem probe with a readout | a relative path the pack ships, or a state-directory path |

`command_on_path` is untouched: it asks `PATH` whether a *program name* resolves, and the
answer names something installable.

**Pack-shippedness is the CALLER's fact, not the manifest's** — expressed by which loader is
called, never by a field, because a manifest cannot declare that a pack shipped it (it would
simply lie) and every reader already knows which source it came from. The reporting
projection goes back *through* the schema package rather than reimplementing the rules,
because two checkers over one subset is how a refusal and a disclosure string come to
disagree about what a pack may ship.

> [!WARNING]
> **`:ro` is not a boundary for a Unix socket. Measured, twice.** A read-only bind of an
> AF_UNIX socket is fully connectable and bidirectional — the kernel's read-only check exempts
> non-regular inodes; this is the well-known container-socket result. So the `readonly: false`
> refusal buys nothing for sockets, which is why a socket bind is **its own crossing class**
> and why the plain mount class's text carries the socket caveat verbatim instead of claiming
> "read-only" and stopping.

> [!WARNING]
> **Do not reintroduce a path rule over `host_bind_mounts[].host`.** One existed and its two
> cases were **inverted**: it permitted everything under `$HOME` and refused a session
> runtime-dir socket, so it admitted `~/.ssh` and blocked a PulseAudio socket. It was
> **withdrawn**, not widened — and the tempting fix, a closed yolo-resolved socket vocabulary,
> is an allowlist wearing an extension point's clothes, because every new socket would need a
> yolo release. What survives is a **correctness** rule, not a gate: normalize, resolve `..`,
> and refuse a declaration whose resolution is not stable between disclosure and mount — *"does
> what you were told equal what I mount"*, which yolo must guarantee, rather than *"is this path
> allowed"*, which yolo cannot judge for a user.

> [!WARNING]
> **"Or a daemon that mediates" is not an answer for a host socket the user's own session
> already exposes.** Spelled out, it means writing a proxy daemon — trading one read-only bind
> for **arbitrary host execution plus a disclosure that says so**. A rule whose escape hatch is
> "run code on the host instead" pushes authors toward the sharpest capability in the system in
> order to obtain the mildest one.

Both directions of the subset are pinned by test, so the finding cannot rot into an opinion: one
asserts an audio-shaped manifest draws exactly the refusals it should, another that the shipped
manifests stay inside the subset.

## Trust: what is gated, and what is not

### The two verbs

**For a pack's loophole there is one verb left, and a grant.** Selecting the pack is the install;
the second verb, *enable*, is gone, and access is a grant the user approves per project
([`loophole-grants.md`](loophole-grants.md)). The table below still governs a loophole
**declared in config**, an inline entry in a legacy JSONC file, which keeps its `enabled`:

| | **INSTALL** | **ENABLE** |
| :--- | :--- | :--- |
| Decides | that this code may run on this machine **at all** | whether an installed loophole is **active for this jail** |
| Scope | **user only** | **user or workspace** |
| Performable by | a human editing a file no agent can write | anyone who can edit the workspace config — including an agent |
| Cost of getting it wrong | arbitrary host execution | a vetted daemon runs for a repo you did not intend |

**The line is drawn where the risk is.** The hazard was never *"a daemon runs"* — it is
*"code nobody vetted runs"*. Install is the vetting point; enable is routing **within an
already-vetted set**, so it is safe in a file an agent can write: the worst an agent
achieves is switching on something a human already looked at.

Applied to the config block's two entry shapes — an **inline** entry declares a loophole and
must carry a `command`; an **override** entry adjusts one that already exists:

| Key | Verb | Scope | Why |
| :--- | :--- | :--- | :--- |
| `command` (inline) | install | **user** | it *is* the host execution |
| `doctor_cmd` | install | **user** | a second host execution, run by two commands users treat as read-only preflight |
| `env` — **either shape** | install | **user** | changes **what** runs, not whether: an override entry reaches a **first-party** daemon's spawn environment, so a workspace file could inject a preload into a daemon yolo itself starts |
| `enabled` | enable | **either** | changes **whether** already-installed content is active |
| `jail_env` | — | **either** | container-side only; no host effect |

A workspace that enables an **uninstalled** loophole **fails the launch**, naming the file
that asked and what installing it would grant. That is better than the every-launch warning
it replaced, which neither worked nor stopped. Any offer to install must require a real
terminal and fail closed without one, or a workspace could drive its own promotion.

### The placement rule

**Every gate governs a DECLARATION; none governs the FILE the declaration names.** The
workspace is bind-mounted read-write and agent-writable, so the one artifact that actually
executes is the one no declaration-keyed gate reads.

**The answer is not hashing, and not a confirmation.** Writing user-scope config already
demands host access as the user, who could equally use a shell profile or a cron entry — so
a dialog guarding it protects nothing. The **user-scope edit is the confirmation.**

What that argument does *not* cover is the second actor: it speaks for the human who wrote
the declaration, and the agent that rewrites the named file has none of those permissions.
So the surviving rule is about **placement**: *installed content may not live where an agent
writes.* Refused, by name, when a loophole's module directory or argv target resolves inside
the workspace this launch mounts or inside the jail-home tree yolo manages.

Both faces — the config faces (an inline entry's `command`/`doctor_cmd`, and the spawn) and
the manifest faces (the module directory, the daemon argv, `doctor_cmd`) — go through **one**
tree comparison, because two comparisons is how they would come to disagree about what
"inside the workspace" means. It is enforced at the **spawn**, the last moment before the
code runs, for the same reason exclusivity cannot be enforced in discovery. **A refused
module directory suppresses the argv refusals under it**: `{loophole_dir}` resolves to that
directory, so a module directory in an agent-writable tree means every host-side field names
an agent-writable target — including the ones no rule can see, like a Python daemon's imports
— and checking the directory says that about all of them at once.

**`yolo host` mounts no workspace, so it judges the jail-home tree alone.** Its working
directory is not a tree it hands an agent: judged as one, a run from `$HOME` refused `aws-auth`
for living under `~/.local/share/yolo-jail`. And a doorway whose host service the rule refuses
there refuses the launch before it opens, naming the file and the tree, rather than opening
pointed at a service that never started (`run.Options.placementWorkspace`,
`refusePlacementOfDoorways`).

**Every backend refuses that doorway the same way**
([HS-D34](host-notch-services.md#HS-D34)). A container jail runs the doorway inside as
a jail daemon, and macos-user opens it outside the sandbox, so either one would answer every
request `ServiceUnreachable` behind the refused service. Both launches refuse after the
config-change gate and before the keeper's spawn, a join or any host service (a macos-user dry
run is refused too), through the same check (`refusePlacementOfJailDoorways`). A service that fails at spawn for any
other reason still leaves its doorway answering with the reason
([HS-D19](host-notch-services.md#HS-D19)).

> [!WARNING]
> **The rule cannot be complete, and it has two edges.** yolo knows the workspace it is
> launching and the homes it manages, not that some other checkout is agent-writable in a
> different jail — so it catches the shape that actually occurs, a daemon sitting in the repo
> being worked on, and the permission argument covers the rest. And the check is
> deliberately conservative about what counts as a **relative** path (no whitespace, no shell
> metacharacters), because a false positive refuses a working loophole at **every** launch.
> An absolute path is read as a path whatever whitespace or shell metacharacters it holds:
> it lands in a tree only by starting with that tree's own path, and a macOS home is often
> under a path with a space.

> [!WARNING]
> **A rule about how two REAL paths relate cannot be verified by a test that invents both of
> them.** This rule once shipped too broad and refused yolo's own shipped loopholes on every
> launch of yolo's own development jail — advice nobody can follow about content they did not
> install. Every unit test built its module directory under a temp dir, so the configuration
> where the two real paths coincide is the one nobody constructs; a real nested launch is what
> found it.

### What is deliberately NOT a gate

- **A fetched pack may ship an ungated loophole**, one that declares no `[[grants]]` and so
  serves whatever it serves once selected. A pack cannot be **selected** without a human
  editing user-scope config, and its footprint and the launch disclosure name every crossing;
  yolo holds only the loopholes it ships to the closed ungated set
  ([`loophole-grants.md` §8](loophole-grants.md#8-what-this-does-not-license)).
- **A jail-side daemon, `state_files` and a loophole manifest's `requires` get no crossing
  claim.** (That `requires` is the loophole field, `command_on_path` and `file_exists`; the pack
  contribution kind of the same name is retired, by
  [`OQ-PS11`](provisioner-sets.md#OQ-PS11).) A jail daemon is
  a process inside the container, the one place a pack's code was always allowed to run;
  `state_files` resolves inside yolo's own state tree rather than a path the user would
  recognize as theirs; and a `requires` probe is a `stat` that crosses nothing, so a disclosure
  line for it would dilute a surface whose whole value is that every line is a real capability.
  The loophole `requires` is **path-scoped** instead, because the answer is readable even though nothing
  crosses. A jail daemon is still **named at launch**: each one the launch's jail runs appears on
  its pack's line in the block for pack code that runs inside the jail
  ([`OQ-TP10`](trust-paths.md#OQ-TP10)),
  which is a launch line, not a claim, so `yolo pack footprint` still shows nothing for it.

> [!WARNING]
> **The install-time approval prompt for a fetched pack is GONE, together with its lockfile
> record and its launch gate.** What a user reads instead is `yolo pack footprint` before
> selecting a pack, and the per-launch disclosure lines. The **enumeration rule survives the
> deletion unchanged and is still total** — a crossing that emits no claim is a crossing
> nobody is told about, and the footprint is now the *only* place a user sees it. Do not
> re-derive the approval from the enumeration's shape: the strings are disclosure, not
> comparison keys. Why the gate went is
> [`pack-system.md`](pack-system.md#why-there-is-no-approval-gate).

> [!WARNING]
> **Following a mutable ref IS the trust decision.** A pack pinned to a branch re-fetches
> content nobody has seen, from an author who can change it at will; that is trust extended
> continuously rather than a permission anyone exercised. The answer is documentation, not
> re-prompting: a **tag pin** is the documented shape for a pack carrying host execution. The
> facts that size the risk are the ref rule a host launch fetches by
> ([`OQ-PF1`](pack-system.md#oq-pf1)): a tag or commit pin is never re-fetched by a launch, so it
> moves only at an explicit `yolo pack install` or `yolo pack update`, while a branch is
> re-fetched at every fresh launch (LPC-D1 retired the hourly throttle). Every move
> prints `Updated pack <name>: <ref> <old> → <new>` on the launch that made it.

## The crossing enumeration

One loophole contribution emits **several** claims — one per crossing — and the classes are
distinct because their texts have to be. What each declaration produces, and the two
non-obvious foldings:

| Declaration | Claims | Note |
| :--- | :--- | :--- |
| the host daemon's argv, plus `doctor_cmd` | one **base** claim, host EXECUTION | `doctor_cmd` folds in rather than getting its own line: it is host execution too, and one claim per program is the honest unit |
| each intercepted host | one per host, carrying **where the intercept points** | the destination is folded in rather than claimed separately, because it is not a second crossing — and leaving it out made two manifests differing only in it read as **one** disclosure |
| `ca_cert` | one claim, naming the **capability** | a crossing in its own right, not a detail of the intercept: the file is mounted from the host and joined into the jail's node CA bundle, so a module-relative CA with no intercepts still installs an authority every node client trusts |
| a bind that looks like a **socket** | one per bind, host IPC | its own class, because `:ro` is no boundary for a socket |
| every other bind | one per bind | carries the socket caveat verbatim |
| each device node | one per node | not weaker than a writable bind, and the path rules do not reach a device node — which is precisely why it needs a claim |
| each build of a [downloaded binary](#a-program-the-loophole-downloads) | one per build, carrying the URL, the pinning digest, and where it runs | the bytes are not in the pack's tree, so no other line says what runs; every build is claimed, not only this machine's, so the line reads the same everywhere. A host build's execution is the base claim's, whose argv names the token |
| a manifest yolo **cannot read** | one claim, **fail-closed**, treated as host execution | an unreadable declaration is not "no claims" — that is the empty set, and a manifest this build cannot parse may well declare a daemon |

**A refused declaration** (absent directory, name collision) yields **no** module and so no
claim, which is right: nothing crosses because nothing will be discovered, and the refusal is
reported by the paths that act on it.

Three rendering rules that look cosmetic and are not. **The daemon claim carries the RAW
argv** — placeholders unexpanded, nothing elided: an elided argv collapses two different
daemons onto one string, and an expanded one is machine-specific. **The argv is joined with
shell quoting for INJECTIVITY, not for a shell** — nothing execs the string, but a bare
space join is not injective. And **host execution reads differently from a host read**, in
the text and in the marker: the footprint's review tail counts executions separately and
**first**, so a pack that runs a daemon does not read as *"1 loophole"*.

> [!WARNING]
> **The socket class's discriminator is coarser than "it is a socket", and it could not be
> otherwise.** Nothing in the producer may `stat` the path: the declared value is **raw**, and
> resolving it would make the string machine-specific; and a `stat` is a fact about this
> machine at this moment, so a class that changed when the socket happened to be absent would
> read differently on the machine where it is missing. The static evidence is therefore
> `readonly: false` **or** a `.sock`/`.socket` basename — so a read-only bind of a socket with
> a non-obvious name lands in the plain mount class. Nothing is understated, only the
> discriminator is coarse; the precise fix is a **declared socket bit** in the schema.

> [!WARNING]
> **The producers meet in ONE place: the pack's footprint.** A loophole's claims come from
> manifests that live *outside* `pack.json`, so a walk over the contributions alone misses the
> producer whose crossing is host execution. The loophole producer (`loopholeClaims`) is
> unexported and has one caller, `FootprintOf`, which folds it in beside the contribution kinds
> — so every consumer (`yolo pack footprint`, the launch disclosure) reads the same union. The
> merged-claims helper that used to sit between them, deduplicating a string set for the
> approval prompt and the lockfile, was deleted with those two consumers by
> [`OQ-TP9`](trust-paths.md#OQ-TP9).

A test that only pinned *"the consumer calls the merged helper"* could not see a post-hoc
filter dropping claims after the call, so the invariant is **behavioural** and per producer:
`TestTheFootprintCarriesEveryProducersCrossings` asserts that a pack with a `pack.json` claim
and a loophole claim shows both in its footprint.

### The per-launch disclosure

The classification of *which* claim kinds cross, and whether each crossing is a host **read**
or host **execution**, is **data** — exhaustive over the closed kind set **by test**, with an
unclassified kind defaulting to **exec**, the only fail-closed direction. It is data because
the printer's hardcoded set was exactly the defect: it dropped every kind it did not name,
with no test to catch the next one — and it was **already wrong for two shipped kinds** whose
host reads appeared at no launch.

**The read/exec split is per CLAIM, not per kind.** One loophole contribution emits several
claims and only some execute, so a kind-level answer is wrong in both directions.

**Host execution prints BEFORE the spawn.** For a read, printing afterwards is merely
cosmetic; for an execution, afterwards is not a disclosure, it is a notification that
something already happened. The ordering is **structural** rather than positional: one
wrapper is the sole call site of the spawn, pinned by a test that scans for a second one —
which is exactly how it broke before. That test reads the spawn side's own first side
effect, because asserting only that the line printed passes under the *old* ordering too.

> [!WARNING]
> **A banner showing a daemon that will NOT run is worse than silence.** The footprint reports
> what a pack **wants** — hiding a daemon argv from the report a reader opened it for would
> defeat it — while the launch answers what is **about to happen**, and the pre-spawn block's
> whole value is that every line in it is imminent. So the launch subtracts at the
> **disclosure**, never at the footprint, and as a rule over crossing classes rather than a
> special case for one kind. The block names a loophole's daemon only when the spawn's own
> selection starts it: a loophole switched off, or one the backend does not start, is left out.

## Selection and discovery

**Selection has to be enforced inside discovery**, because a pack-shipped loophole is read
**host-side, before the container exists** — the "the mount is the filter" rule that governs
every other pack surface does not reach it.

**The pack-aware loophole set is ONE constructed value, produced once on the host and read by
every consumer.** Before it was, seven surfaces assembled their own view: the briefing, the
broker predicate, the container argv, the daemon spawn, `yolo loopholes list`/`status`, config
validation, and `yolo check`'s manifest walker — and **two of them execute host code**
(`doctor_cmd`, from two commands users and the agent briefing treat as read-only preflight).

The constructor takes the pack modules *this process recorded* plus the config block, so a
consumer cannot assemble a different view, cannot forget a source, and cannot bypass the
gate. The convergence is asserted structurally by a test that walks the census files.

Three properties worth knowing:

- **Empty is fail-safe at every branch.** A process with neither a staged record nor a
  resolver sees **no** pack loopholes at all, because a pack loophole missing from a listing
  is a visible omission while an unaudited daemon self-check executing under a read-only
  preflight would not be.
- **The manifest walker stays a walker** rather than becoming a discovery call, because its
  whole job is reporting bad manifests and discovery swallows per-manifest failures by
  contract. It reads the *same* recorded modules and pairs with the gate, so a caller that
  both reports and executes gets both from one walk.
- **Two sources, and the ordering is `pack < config`.** A config entry overrides a pack's
  loophole. Name collisions never reach an ordering at all — the pre-flight is fatal.

> [!WARNING]
> **Do not reintroduce a source that discovers a loophole with no selection step.** A
> hand-placed directory in the user's home was exactly that — drop a directory in and every
> launch found it — which contradicts *"nothing is active by default"* in the one place it
> matters most. It is retired: not read by discovery, not by the health walker, and its source
> label is deleted. A populated directory is **reported, never silently dropped**.

> [!WARNING]
> **Do not reintroduce a reserved loophole namespace either.** There is none left. A reserved
> name and a pack-shipped name cannot be the same name, because the pre-flight is fatal and
> would refuse every launch that selects the pack. Reservation lists were also the mechanism
> behind a specific silent failure: a manifest under a reserved name loaded, was discovered,
> had its daemon skipped **without a word**, and still contributed its intercepts, mounts,
> devices and jail environment to the container argv — half a loophole, silently.

`yolo loopholes enable|disable` **are retired** ([LG-D8](loophole-grants.md#LG-D8)): both refuse
for every loophole, naming `yolo request` and `yolo allow` for a grant-declaring one, the read
grant for a broker, and the pack for an ungated one. `disable` first removes a switch an older
yolo wrote into the workspace's per-workspace file
([`storage-and-config.md`](storage-and-config.md#the-per-workspace-file)) and exits 0. Nothing
writes that file any more; a switch left in it is read as a legacy grant until the migration
carries it into the approval record ([§6](loophole-grants.md#6-migration)). `list` and `status`
show each kind's standing for the project.

## Settings

A loophole's own settings are **declared and typed** in its manifest, supplied by the user
under `[allow.<pack>]` (in a legacy JSONC file, `loopholes.<name>.settings`), and delivered
through a **file core writes** rather than an environment channel the workspace controls; the
same file carries the project's grants ([§4.6](loophole-grants.md#46-how-a-grant-reaches-the-machinery)).
The mechanism — the type set and the rulings behind it — is
[`pack-system.md`](pack-system.md#a-packs-own-config-keys). **Every setting is user scope**:
`scope = "workspace"` is refused at load, because a setting that decides what a project reaches is
a grant and is spelled as one (R5's caution). Two traps are loophole-specific and belong here.

> [!WARNING]
> **Never accept an opaque `settings` map.** If core validates only *"it is an object"*, it
> cannot tell a visibility allowlist from a library-preload variable — which launders the
> user-scope-only refusal that exists to keep a preload out of a host daemon's spawn, letting a
> workspace file an agent can edit reach a host process's environment.

> [!WARNING]
> **A closed type set with no enum means a string-valued mode is unvalidatable, and a typo that
> silently WIDENS host access is the shape this whole design deletes.** The journal bridge's
> old three-valued `off | user | full` was two questions wearing one key; it became a boolean,
> and then two grant kinds, `read` and `read_all`.

`host_daemon.settings_check` is an optional non-empty argv vector, executed directly (not
through a shell). It requires declared `settings`, a `{settings}` argument in both the
validator and `host_daemon.cmd`, and is resolved using the manifest's ordinary host-side
binary and `{loophole_dir}` tokens. The validator receives its own private file containing
the declaration-total, default-filled settings for this invocation. It must be a pure check:
exit zero accepts the candidate; nonzero refuses it. A manifest that omits the field keeps its
legacy start behavior.

A settings-check-enabled daemon receives a unique private settings file containing the exact
validated bytes, retained until the owned service is torn down; a validator cannot change the
bytes later published to its daemon by rewriting its own input. Since
[`HD-R1`](host-daemon-ownership.md#HD-R1) every host daemon is its launch's own, so no
other launch shares or republishes those bytes. Manifests without `settings_check` keep the
stable name-keyed settings file. The validator runner bounds execution to
2 seconds and combined captured output to 4 KiB, and emits bounded sanitized diagnostics.

A validator refusal, timeout or start failure prevents only its own `doctor_cmd` during
`yolo check --no-build`; a successful validation preserves the existing doctor as a separate
health check. Other service checks continue, and validation itself never publishes daemon
settings or replaces a running service. A service the configured backend would not start (on
Apple Container, everything but the services that backend admits) is reported as not started
there, and its validator is not run.

The validator is host code. Its source pack, service and settings-validation execution are
disclosed before it runs; it is invoked only when the selected, active, placement-valid service
is eligible to start. A launch refusal identifies the validator result and the user's next
configuration step rather than treating a host-service bypass as repair.

### `[settings.<key>]` schema and the `{settings}` JSON payload

Each `[settings.<key>]` block in `loophole.toml` declares a key in lowercase `snake_case`:

- `type` (required): `"string"`, `"bool"`, `"int"`, or `"string_list"`.
- `scope`: `"user"` (default; set only in user-scope `[allow.<pack>]`) or `"request"` (user default
  under `[allow.<pack>]`, overridden per project under `[requests.<pack>]`). `"workspace"` is
  refused at load.
- `default`: optional default coerced to `type`; when omitted, the resolved payload carries the
  type's zero value (`""`, `false`, `0`, or `[]`).
- `description`: optional one-line summary.
- `disclose`: optional launch disclosure sentence printed as `loophole <name>: <sentence>` when
  a `bool` setting resolves to `true`.
- `legacy_workspace`: optional boolean allowing a legacy JSONC project file's value for a
  user-scope setting with a one-line disclosure.

Core writes `{settings}` as a `0600` private JSON file on the host (never mounted into the jail)
with every declared key in declaration order. When the loophole also declares `[[grants]]` (or
declares `[[grants]]` with no settings), the `{settings}` snapshot carries the reserved `"grants"`
object alongside the flat settings keys:

```json
{
  "url": "http://127.0.0.1:8310",
  "grants": {
    "pack": "my-pack",
    "workspace": "/path/to/workspace",
    "container": "yolo-my-pack-a1b2c3d4",
    "launch_id": "...",
    "pid": 12345,
    "access": "access the host service",
    "kinds": {
      "use": {
        "standing": "granted",
        "values": [],
        "text": "use the host service",
        "value_noun": ""
      }
    }
  }
}
```

`standing` is one of `"granted"`, `"requestable"`, `"pending"`, or `"not_allowed"`. For mediated
loopholes, `yolo config apply` rewrites the `"grants"` block in-place so the running daemon sees
updated standings on its next request while settings stay frozen for the launch.

## Custom host daemons and declarative HTTP/SSE auth proxies

### Custom host-daemon `loophole.toml` keys

A pack shipping a custom host daemon declares:

- **`[host_daemon]`**:
  - `cmd` (required non-empty string list): host command argv, executed directly. Supports tokens
    `{socket}`, `{endpoint}`, `{settings}`, `{loophole_dir}`, `{binary:<name>}`, and
    `{repository_scope}`.
  - `publishes`: `"socket"` (required for pack-shipped loopholes; `"endpoint"` is refused).
  - `request_end`: `"framed"` (default, 4-byte length-prefixed request) or `"eof"` (front
    half-closes the upstream socket when the request direction ends).
  - `preamble`: boolean (default `true`; core prepends the host-asserted connection preamble with
    `jail_id`; set `false` for dumb-pipe daemons).
  - `settings_check`: optional non-empty argv list executed before start (must reference `{settings}`,
    and `cmd` must also consume `{settings}`).
  - `launch_check`: boolean (default `false`; requires `request_end = "framed"`).
  - `startup_reason`: boolean (default `false`).
  - `detach`: boolean (default `false`; teardown SIGTERMs only the daemon rather than its process
    group).
  - `scope`: `"jail"` (default; `"host"` is retired and refused).
  - `env`: optional environment variable mapping for the daemon process.
  - `launch_input`: optional lowercase producer name (such as `"mcp-auth-share"`).
- **`[[grants]]`**:
  - `kind` (required lowercase `snake_case`), `text` (required gate/refusal line), `valued` (bool;
    `on_request` only), `requestable_by_default` (bool; disallowed when `valued = true`),
    `value_noun` (string for valued-kind refusals), plus legacy migration keys (`legacy_enable`,
    `legacy_setting`, `legacy_values`, `legacy_default_values`).

### The `publishes = "socket"` lifecycle

1. Core allocates a host-side AF_UNIX socket path for `{socket}`, writes the `0600` `{settings}`
   JSON snapshot (running `settings_check` first if declared), and spawns `host_daemon.cmd`.
2. Core runs the audited loopback-TLS front (`svcendpoint.ServeFront`) in front of `{socket}` and
   publishes a `0600` `.endpoint` file into the jail at `/run/yolo-services/<name>.endpoint`
   (`YOLO_SERVICE_<NAME>_ENDPOINT`).
3. Each jail connection completes TLS pinning, the 64-hex token handshake (`0x01` ack), and (when
   `preamble = true`) receives the host-asserted connection preamble before bytes are spliced to
   `{socket}`.
4. Readiness and `yolo check` probe the `.endpoint` file (`svcendpoint.Probe` /
   `svcendpoint.DialLocal`); teardown sends `SIGTERM` (then `SIGKILL` after 5s) to the daemon's
   process group (or the daemon alone if `detach = true`) and unlinks `.endpoint`.
5. See [`loophole-protocol.md`](loophole-protocol.md) for the `.endpoint` wire format, TLS SNI
   (`yolo-host-service`), token frame, and frame protocol v1.

### Declarative HTTP/SSE auth proxies (`[http_proxy]` and `[allow.<pack>]`)

Instead of shipping a custom `[host_daemon]`, a pack whose CLI talks to a local or remote HTTP/SSE
API can declare `[http_proxy]` (mutually exclusive with `[host_daemon]` and `[call_broker]`). Core
runs the host-side reverse proxy (`yolo internal daemon http-auth-proxy`) behind `svcendpoint`'s
`publishes = "socket"` front and the jail-side loopback adapter (`yolo-jaild http-auth-proxy`).

The trust boundary separates three actors:

1. **The jailed agent** cannot read the real bearer token, cannot spoof host-derived identity or
   scope headers, and cannot choose or redirect the upstream destination.
2. **A workspace config** (`.yolo.toml`) cannot choose `url` or `token_file`; it can only request
   access within the user-scope ceiling ([`OQ-HP1`](#oq-hp1), [`OQ-HP2`](#oq-hp2)).
3. **User-scope config on the host** owns `url`, `token_file`, and the authorization ceiling under
   `[allow.<pack>]` ([`OQ-HP3`](#oq-hp3)).

Manifest keys under `[http_proxy]` (`internal/loopholedecl/httpproxy.go`):

- `listen`: loopback `host:port` where the jail-side adapter (`yolo-jaild http-auth-proxy`) listens.
- `caller_token`: boolean; when `true`, the jail-side adapter demands the launch's caller token.
- `strip_headers`: list of header names stripped from jail requests (in addition to `Authorization`,
  `Proxy-*`, `Yolo-*`, hop-by-hop headers, and any `inject_headers`).
- `inject_headers`: mapping of `Header-Name = "value"` injected on every forwarded request (supports
  literals or host-derived tokens such as `{actor}` and `{workspace_name}`).
- `[http_proxy]` requires user-scope `[settings.url]` and `[settings.token_file]` (`type = "string"`,
  `scope = "user"`, no `default`) and supports optional `allowed_routes` and `allowed_methods`
  (`type = "string_list"`, `scope = "user"`).

#### Optional ordinary-client shell discovery

A loophole can explicitly publish its local URL and local caller capability into
confined shells without teaching its client about proxies:

```toml
[http_proxy.client_env]
url = "EXAMPLE_URL"
token = "EXAMPLE_TOKEN"
```

This optional table requires `caller_token = true`, a nonempty `listen` and a declared
grant. Both variable names must be valid, distinct and outside `YOLO_`; shell startup, path
and identity variables such as `PATH`, `BASH_ENV` and `HOME` are reserved. The selected
service must be granted and actually served; otherwise neither variable is published.
The URL uses the actual allocated address, and the token is the running adapter's local
capability, including on attach. No upstream credential or host token-file path is
exported. Ordinary `yolo host` discovery is unchanged.

These service-owned values travel through the existing private per-entry channel
and private entry snapshots on containers, or the private native session environment
on macos-user. The token retains private classification and never enters
public config/session inputs or nested config inheritance. A nested inherited service
pointer is not republished as a fresh jail identity. Grant removal stops new publication;
retiring/rotating the serving adapter/front is required to revoke already-running callers.

Remove duplicate pack/config env assignments when adopting this table. Collisions with
public, private, removed, gated or another service's env names refuse the launch rather
than silently overriding them. A profile/platform-scoped caller capability cannot also
be projected into ordinary shells; its existing gate remains intact. This is explicit
shell-wide service access, not per-program secret isolation.

Users configure each HTTP loophole pack in user-scope `~/.config/yolo-jail/config.toml` under its
own `[allow.<pack>]` table ([`OQ-HP3`](#oq-hp3)):

```toml
[allow.flapboard]
url = "http://127.0.0.1:8310"
token_file = "~/.config/flapboard/token"
on_request = ["*"]

[allow.linear]
url = "https://api.linear.app"
token_file = "~/.config/linear/token"
```

- `url`: required upstream base URL. Plain `http://` is allowed **only** for host loopback
  (`127.0.0.1`, `[::1]`, `localhost`) or RFC 6598 / Tailscale CGNAT (`100.64.0.0/10`); every
  other target requires `https://` ([`OQ-HP1`](#oq-hp1)).
- `token_file`: required path to a host-owned, non-symlink regular file (`O_NOFOLLOW`), mode
  `0600`, `<= 8 KiB`, read strictly on the host (its path and bytes never enter the jail or logs).
- `allowed_routes` / `allowed_methods`: optional route and HTTP method ceilings; coarse ceilings
  (such as `["*"]` or omitted ceilings) require no per-route classifier and are disclosed loudly on
  the non-suppressible launch stream (`discloseHTTPProxySettings` in
  `internal/cli/run/loopholesettings.go`, [`OQ-HP2`](#oq-hp2)).
- `always` / `on_request`: grant ceilings when the manifest declares `[[grants]]`.

On every forwarded request, the host proxy strips any jail-supplied `Authorization` or configured
identity/scope headers, injects `Authorization: Bearer <token>` plus configured `inject_headers`,
and disables redirects (`http.ErrUseLastResponse`) so an upstream response can never redirect the
proxy to a second host. When an upstream responds with `Content-Type: text/event-stream`, the proxy
flushes chunks without response buffering and cancels the upstream request when the jail client
disconnects.

#### Pack-free HTTP proxies (`[http_proxy.<name>]` in user config)

A proxy needs no pack. A user declares `[http_proxy.<name>]` in `~/.config/yolo-jail/config.toml`
(or `config.d/`), beside `packs` and `[allow.<pack>]`, and the same core daemons run it:
`yolo internal daemon http-auth-proxy` on the host and `yolo-jaild http-auth-proxy` in the jail
([`PFHP-D1`–`PFHP-D8`](../design/pack-free-http-proxy.md#2-settled-shape)). Its fields match the
pack form above (`url`, `token_file`, `listen`, optional `env`, `allowed_routes`,
`allowed_methods`, `caller_token`, `strip_headers`, `inject_headers`), plus workspace targeting:

- `workspaces = [...]`: canonical absolute or `~/` workspace paths, or `["*"]` for every workspace.
  Targeting is set by the user, so a targeted workspace gets the proxy at launch with **no**
  workspace-level confirmation or launch-gate prompt ([`OQ-PFHP1`](../design/pack-free-http-proxy.md#OQ-PFHP1)).
  The non-suppressible launch disclosure still names the proxy, its URL, and its ceilings.
- `on_request = true`: the two-layer opt-in. A workspace adds `[requests.http_proxy.<name>]` to its
  `yolo-jail.toml` and goes through the ordinary config-change launch gate. The request may narrow
  `allowed_routes` and `allowed_methods` only, within the user ceiling; it never widens them and
  cannot name `url`, `token_file`, or `listen`. `workspaces` and `on_request` combine with OR.

A workspace the proxy does not reach gets **zero footprint**: no host daemon, no settings snapshot,
no `.endpoint`, no jail adapter, and no exported `env` variable ([`PFHP-D6`](../design/pack-free-http-proxy.md#23-workspace-scoping-gating-and-zero-footprint-isolation-pfhp-d6-pfhp-d7)).
A name is `^[a-z0-9][a-z0-9_-]*$`, and a name that collides with a selected pack's loophole is
refused ([`PFHP-D5`](../design/pack-free-http-proxy.md#22-fields-and-trust-boundary-pfhp-d2pfhp-d5)).
`[allow.<pack>]` is never used for a pack-free proxy, and `[http_proxy]` is refused in workspace
and inherited in-jail config ([`OQ-PFHP2`](../design/pack-free-http-proxy.md#OQ-PFHP2), `PFHP-D1`).

Support by setup ([`PFHP-D8`](../design/pack-free-http-proxy.md#24-setup-parity-and-honest-non-claims-pfhp-d8)):
`podman-self`, `seatbelt-self`, and `seatbelt-yolo-account` honor it. `apple-container-self` does not
run general host services, so a granted proxy there is declined with a launch notice naming
`--setup podman-self` or `--setup seatbelt-self`. `yolo host` treats it as not applicable.

See [`user-config.md`](config/user-config.md) for the user-side keys and `yolo loopholes status` for
the standing of each proxy (`active`, `dormant`, `skipped`) with token bytes redacted.

## A brokered loophole's repository scope

A loophole whose host daemon runs a host credential's commands for the jail declares a
**`brokered`** block (`internal/loopholedecl/brokered.go`): the `source` its approved list is
kept under, the forge `remote_host` whose git remotes make up the list, and the
`credential_paths` where the credential lives on the host. Core reads repositories, remotes and a
hostname from it and knows no tool; `packs/github`'s `github-broker` is the first
([`boundary-broker.md` §5.6](../design/boundary-broker.md#56-the-repository-scope)).

- **At every fresh launch that starts it**, by the one predicate the spawn applies
  (`loopholes.Set.BrokeredToStart`), core reads the workspace's remotes on `remote_host` as text,
  and the workspace config's `brokered.<source>.repos` list, whose `<source>` is the block's
  `source`, and puts their union through the config-change gate as the approval record's scope
  part ([`config-safety.md`](config-safety.md#the-repository-scope-the-records-second-part),
  [`workspace-widening.md`](workspace-widening.md)). A user-config `repos` list is
  refused, since it would widen every workspace.
- **At the spawn**, core writes the list that gate approved to that launch's scope file under
  `~/.local/share/yolo-jail/broker/<source>/scope/` and substitutes its path for the
  `{repository_scope}` token in `host_daemon.cmd`. The token and the block are held together at
  load, and the file goes with the daemon.
- **With the pack selected**, a workspace `mounts` entry reaching yolo's broker directory or a
  `credential_paths` entry is refused, and one from the user config is disclosed
  (`config/brokerfence.go`).
- An unknown key in the block is refused by both decoders: it is a fence, and a fence key a build
  does not read is a fence that does not exist.
- **It has no switch, and grants nothing by itself** ([BB-D104](../design/boundary-broker.md#BB-D104),
  [BB-D106](../design/boundary-broker.md#BB-D106)): it runs whenever its pack is selected, as
  every pack's loophole now does. A `loopholes.<name>.enabled` in the user config, or any switch
  of it in a workspace config, refuses the launch and fails `yolo check`, naming the read grant;
  one in the per-workspace file is ignored with a warning. A manifest declaring both `[brokered]`
  and `[[grants]]` is refused: a broker's kinds are its `brokered.grants`. yolo's shipped brokers generally refuse
  calls no `read` grant in the scope file covers ([BB-D108](../design/boundary-broker.md#BB-D108));
  the git broker's public HTTPS fetch is the narrow exception and never uses a credential. This is
  a precedent for shipped packs that yolo does not enforce on others.

## Retirement: what happens when a pack goes away

**Selection controls ACTIVATION, not REVOCATION.** Deselecting a pack stops the *next* launch
from starting its daemon and retires the state it left behind. It does not stop a daemon that
already ran: teardown kills the whole process **group**, so what survives is only what the
daemon deliberately placed outside its own group — a shell-profile line, a cron entry, a
double-forked reparented process. No packaging design changes that, and this one does not claim
to.

A **detaching daemon** (`host_daemon.detach: true`) is the one exception to "teardown kills the
group": a jail's end SIGTERMs it alone and leaves it to finish its work in flight
([`HD-R1`](host-daemon-ownership.md#HD-R1),
[Detachment and teardown](host-daemon-ownership.md#detachment-and-teardown)). The three yolo ships that do —
`claude-oauth-broker`, `openai-auth-broker` and `aws-auth` — also **exit on their own when their
state directory is removed or replaced**, which is what retirement does to it, and none of them
recreates that directory in the meantime ([`statedir.go`](../../internal/hostservice/statedir.go)).
That rule was written for the host-wide daemons an older yolo shared across jails, which no
teardown stopped, and it still covers one of those left running. So the next
launch that selects the pack again finds no daemon and spawns one against the state that exists
now, rather than adopting one whose state was archived — for the Claude broker, one that would
never mint the CA again, since it mints only when it starts.

Per-loophole **state** is keyed by loophole **name**, which puts it outside the staged tree and
lets it survive restaging — the property that makes a pack-shipped CA possible at all, since a CA
regenerated on every launch would break every long-lived TLS client in the jail. The same
property makes it **unattributed**, so the answer is to write the attribution down: an ownership
record at staging, a detector on the launch path where deselection is actually observed, and a
`prune` sweeper. The state directory **and** its per-service log are **archived, not deleted** —
dated generations, keep-newest-few, carrying a marker naming the pack that owned them, because
*"whose key is this?"* is the first question anyone asks of an archived directory.

> [!WARNING]
> **Three refusals protect a private key rather than tidiness, and each is easy to get
> backwards.** **Retire before record**: one config edit can drop a pack and select a different
> one shipping the same loophole name, and recording first would hand the new pack the old
> pack's CA. An **unknown** configured-pack set retires nothing. A **corrupt** record is neither
> acted on nor overwritten.

**One gap, and it is the same tension:** a pack still selected that has *stopped declaring* a
loophole is not detected, because that evidence is indistinguishable from a momentarily
unreadable pack tree — and the cost of being wrong is a moved private key. Retirement keys only
on the signal the user typed: the pack leaving the selection list.

The **embedded pack tree** — the on-disk copy of the packs compiled into the binary — is not
this sweeper's business: it is
one immutable tree per build, named by a content hash, owned by no pack and regenerable from the
binary. `yolo prune` and the launch's housekeeping slot reap other builds' trees by **lease** (whether a live process still holds
one), never by pack selection; see
[`storage-and-config.md`](storage-and-config.md#machine-wide-storage).

## Where a loophole does nothing

Three axes make a loophole inert, and they share **one** mechanism and **one** message rendering,
deliberately: platform, backend and binary all answer *this loophole does nothing here, and here
is why*, and two half-messages for one user-visible situation is how a whole backend once looked
provisioned while configuring nothing.

- **Platform** — the `platforms` declaration, evaluated as a pure function of the target pair.
  A selected pack's Linux-only loophole on a Mac is named at launch with the platforms it
  supports; only a loophole declared in config whose entry switches it off is not reported at all
  (`loopholes.PlatformInertNotes`). A
  [downloaded binary](#a-program-the-loophole-downloads) with no build for where it runs is this
  axis too: nothing is missing and nothing can be installed.
- **Binary** — a downloaded binary whose build is declared for this machine and not fetched yet
  (`loopholes.BinaryInertNotes`). The line names the binary and `yolo pack install`, the one
  command that fixes it, since a launch never downloads.
- **Backend** — Apple Container (`container`), which carries no container-to-host connection:
  a loopback-bound listener is never reached from the jail, and a wider bind completes a
  handshake that carries nothing (measured on `container` 1.1.0). The launch there skips every
  pack-shipped host daemon but one, and reports every pack loophole inert — the admitted one
  included, because what fails for it is the jail's dial, not the spawn. `macos-user` is **not**
  inert on this axis: its launch goes through the same spawn boundary as a container launch and
  starts the whole host-service set, so only the platform axis has anything to say there. The
  reason text is `backendInertReason` in `internal/cli/run/loopholeinert.go`.

**Backend beats platform when both apply**: an inert backend starts no host service whatever the
platform says, so the platform answer would be a second reason for one outcome — and the
actionable line is "switch backends", not "get a different machine". An unreadable manifest
prints nothing here, because the discovery layer already reports that same file and a second
complaint would read as a second bug.

The inert report hangs off the **same spawn boundary** as the execution disclosure, because
everything a user must know before host code runs — *or before concluding that it did* — belongs
in one place.

<a id="at-the-host-target-there-is-no-jail"></a>

### At the host target, a credential doorway opens at launch

`yolo host apply` writes no file for a loophole contribution, and its report names each one in
one of two clauses, per contribution, pointing at `yolo config-ref` for the reason:

- **At launch only.** A credential loophole whose `jail_daemon` declares a `host_cmd`, in a pack
  yolo ships, has a client off-container, the agent `yolo host --` runs: its **doorway** opens at
  `yolo host -- <program>` for the agent whose selection asks for it, and closes when that agent
  exits ([HS-D15](host-notch-services.md#HS-D15), built at the host by
  [HS-D21](host-notch-services.md#HS-D21)). *Doorway* is that ruling's word for the thin
  adapter an agent's client talks to, which checks the launch's caller token and forwards to the
  host daemon. The apply decides this with the launch's own composition and admission check
  (`run.HostDoorwayLoopholes` re-runs `run.PlanHostDoorways`'), so it names what an enabled
  loophole gets at `yolo host --` rather than what one launch opens. It differs from a launch in
  two ways. Every selected pack's loophole is read as running, because a pack's loophole has no
  switch at any notch. And there is no selection filter, since the apply runs no agent, so
  `openai-auth-broker` is named: a launch opens its doorway for no selection
  ([HS-D22](host-notch-services.md#HS-D22)), and `yolo host -- codex` serves that
  address from its own managed launch instead ([HS-D20](host-notch-services.md#HS-D20)).
- **Does not apply.** Every other loophole, and the reason is not the naive one. A loophole's
  effect *is* on the host, so "not applicable off-container" reads as obviously wrong. The honest
  reason is the inverse, and it is spelled out (in `config-ref`, and as the kind's entry in
  `render`'s refusal reasons) rather than left to a generic line:

  > A loophole with no doorway for a notch without a jail is a host daemon whose only client is a
  > container. With no jail there is no client, nothing to add a host entry for, no jail daemon
  > payload, and nothing for the endpoint file to be mounted into.

  An **inline loophole** of the user's (a `loopholes.<name>` entry with a `command` and no
  manifest) is one too, and since the `loopholes` key itself is honored at the host, the report
  names each enabled one by entry (`run.HostInlineLoopholes`).

Declined because its **counterparty** is missing, not because its mechanism is. **And the decline
is a feature for the trust story**: the one command that mutates the real machine deliberately
runs no pack hooks either, and even a doorway lives only for the one agent a launch runs, so
*"selecting this pack runs a daemon"* stays a statement about launching rather than about applying
a config.

> [!WARNING]
> **The jail-side census must EXCLUDE `loophole` explicitly rather than derive it.** A
> loophole's jail-side effects are real — host entries, bind mounts, jail environment — but they
> are produced by the run pipeline in the host CLI **before the container exists**, so if
> anything renders a loophole in a jail, it is not the entrypoint's surface loop. A derived
> `true` would make the census assert something no code reads.

<a id="the-claude-oauth-broker-a-contribution-of-the-claude-pack"></a>

## The Claude OAuth broker, a contribution of the claude-auth pack

The broker is the loophole whose move emptied the last bundled channel, and three of its
properties are not guessable from its manifest.

**It is a contribution of `packs/claude-auth`**, declared as a `loophole` kind from
`packs/claude-auth/loopholes/claude-oauth-broker/`, not a pack of its own ([`OQ-A10`](#oq-a10)).
It was `packs/claude`'s own contribution until 2026-10-29, when it moved beside the provider it
serves ([OQ-PE5](providers.md#OQ-PE5)); `packs/claude` `needs` `claude-auth`,
so selecting the claude pack still brings it. Selecting the claude pack is the dependency the old `requires.command_on_path: "claude"` sniff
approximated, so the manifest has no such sniff. It runs like every pack loophole: its host
daemon publishes `socket` behind the framework front and is spawned by the launch that needs it
([`HD-R1`](host-daemon-ownership.md#HD-R1) retired the `scope: "host"` singleton the
move first needed); `detach` lets a refresh in flight finish when its jail ends. What serializes
refreshes across jails is the flock on the shared credentials file, not a single process. The
in-jail terminator is a baked `yolo-jaild` subcommand, which an official pack may keep
([OQ-BP1](#oq-bp1)).

**Identity is the connection preamble, not a stamp.** Every authenticated connection is raw:
yolo never parses a daemon's payload, and prepends its own
[connection preamble](loophole-transport.md#the-connection-preamble) carrying the host-derived
jail identity ([OQ-BP2](#oq-bp2)). Two invariants follow, and the transport keeps both:

- <a id="i1"></a>**I1.** A `jail_id` in an audit record was asserted by the **host**, never by the
  jail, so a jail cannot forge another jail's identity into the log. The daemon reads it from the
  preamble (`hostservice` behind `ServeFrontedUnix`), and `yolo-ps` no longer reports its own.
- <a id="i2"></a>**I2.** A connection emits exactly one connection-level audit record. The
  preamble is not a request and creates no per-request tier; it is one frame at connection open,
  host to daemon only.

> [!WARNING]
> **A daemon behind a front must read the preamble.** One that calls the bare `ServeUnix`
> consumes the preamble *as the request*, so connections succeed, liveness is green, and every
> request fails. The broker moved to `ServeFrontedUnix` in the same change that put it behind a
> front, and its host-side liveness check is a connect probe, because a protocol round trip from
> the host would have to forge a jail identity.

<a id="the-per-jail-relay-is-gone"></a>**The per-jail relay is gone.** Before the move, a
per-jail `broker-relay` daemon terminated the jail's TLS, dialed the broker, and rewrote the first
request frame to stamp `jail_id`. Three of its four jobs were already the framework front's, and
the preamble replaced the fourth, so `internal/brokerrelay` and its whole lifecycle were deleted
rather than moved. `internal/prune`'s `ReapRelayOrphans` survives as a legacy sweep for relays an
older yolo left in `/tmp`.

<a id="host-processes-the-proving-ground"></a>**`host-processes` converted first, as the proving
ground**: the same `publishes: "socket"` flip with none of the broker's relay, CA or credential
file. The pack-shipped subset accepted its manifest unchanged, which is the evidence that the
subset's `publishes` rule is load-bearing rather than too strict: the bundled loopholes predated
it.

### What emptying the bundled channel left behind

Deleting the last bundled directory deleted the
embed package and every importer at once, and four consequences outlived the commit:

1. **There is no reserved loophole namespace.** The last reservation was the broker's, so the
   mechanism went with it. What protects a name yolo still reaches by literal, `claude-oauth-broker`
   above all, is name exclusivity across packs (fatal, so a second claimant refuses every launch
   selecting claude) and the origin gate below.
2. **The broker predicate asks for Honored.** `brokerLoopholeActive` once stopped at `Active()`
   because the record was yolo's own; now that it comes from a pack it asks `Active()` and
   `MayRunHostCode`, since it switches the in-jail terminator, the CA mount, the endpoint variable
   and the certificates the launch mints.
3. **The pack-shipped subset is universal.** Its two bundled exemptions died with the label:
   `publishes: "endpoint"` is now undeclarable by any loophole a launch honors, and the placement
   rule's self-hosting exemption is unrepresentable, a pack's module dir being its staged copy
   outside every workspace.
4. **The unrestricted loader keeps one production caller**, the inert report's
   `resolveInertLoophole`. Every discovery read goes through the subset.

> [!WARNING]
> **Retiring `publishes: "endpoint"` is not a deletion of its enum member.** `PublishesEndpoint`
> is the decoder's default for an absent `publishes`, and three refusals are expressed through
> that default: the subset's refusal of a manifest silent about publication, a credential rule,
> and the decoded record's value. Defaulting to `socket` instead turns all three into silent
> acceptances, and turns a self-publishing manifest's fix-naming refusal into a decoder error
> naming the wrong fix. Retiring the **key** is still an open follow-on; retiring the member is not
> the way to do it.

## What this does not license

- **Not** a second gate over host execution. A declaration about a default cannot widen what a
  pack may do.
- **Not** a change to the probe half. `requires.file_exists` stays: it answers *"can this machine
  run it"*, which is a real question, and it does not decide activation on its own.
- **Not** pack-level dependencies. R6 avoids needing them, and nothing here introduces a pack
  that depends on another pack.
- **Not** a change to the three-predicate model. `Enabled`/`Active`/`Honored` are right; only
  what feeds `Enabled` changed.
- **Not** a licence to "fix" the in-jail activation branch, or per-mount presence skipping. Both
  are presence deciding activation, deliberately, and both are explained above.
- **Not** infrastructure gating. The host nix-daemon socket is mounted because it exists, and
  stays ungated by ruling: it is infrastructure the *image* depends on rather than a capability a
  jail reaches for, so gating it is a separate no-nix-shaped feature. **The crossing stays named
  in any inventory** — an inventory that quietly omits the crossing it cannot justify is worth
  less than one that names it.

## Current values

Verified at `f491d192`; the retired-key, switch and setting-scope rows at `14801eccf`. The prose above explains what each of these is for; this table is the
only place the values themselves are stated.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Contribution kind, and its `from` field | `{"kind": "loophole", "from": "<pack-relative dir>"}`, `from` required | `packdecl.KindLoophole`; the full kind enumeration is `internal/packdecl/kinds.go`, pinned by `kinds_test.go` |
| Combine rule | Exclusive, by loophole **name** | `internal/packdecl/kinds.go` |
| Retired manifest keys (recognized, refused) | `enabled`, `default_enabled` (2026-11-02) | `loopholedecl.RetiredKeyEnabled`, `RetiredKeyDefaultEnabled` |
| A pack's loophole's switch | none: it runs whenever its pack is selected; access is a grant ([`loophole-grants.md`](loophole-grants.md)) | `Enabled: true` in `internal/loopholes/load.go` |
| Setting scope | `user` only; `workspace` is refused at load | `loopholedecl.DefaultSettingScope`, `SettingScopeWorkspace` |
| Module-dir tokens | `{loophole_dir}` (host), `{jail_loophole_dir}` (the jail's copy: the container mount point, or on `macos-user` the module dir under the sandbox's staged-pack copy) | `loopholedecl.TokenLoopholeDir`, `TokenJailLoopholeDir`; substituted in `internal/loopholes/load.go`, and placed for `macos-user` by `loopholes.JailDaemonSpec.InGuest` |
| Sources, in precedence order | `pack` < `config` | `loopholes.SourcePack`, `SourceConfig` |
| Retired discovery directory (named only by the migration notice) | `~/.local/share/yolo-jail/loopholes/` | `loopholes.RetiredUserLoopholesDir` |
| Module-dir mount point in the jail | `/etc/yolo-jail/loopholes/<name>` | `loopholedecl.JailLoopholeDir` |
| The module dir in the `macos-user` sandbox (added 2026-10-04) | under `/Users/Shared/yolo-staged/packs/`, keyed by the jail name and this launch's host pack-tree leaf, at the module's path relative to that host tree | `macosuser.StagedPackTreeRoot`; placed by `run.placeModuleDirsInGuest` |
| Binary tokens (added 2026-09-30) | `{binary:<name>}` (host), `{jail_binary:<name>}` (container) | `loopholedecl.TokenBinary`, `TokenJailBinary`; substituted in `internal/loopholes/load.go` |
| A jail binary's mount point (added 2026-09-30) | `/etc/yolo-jail/loophole-binaries/<loophole>/<name>` | `loopholedecl.JailBinaryPath` |
| The downloaded-binary cache, and a build's mode (added 2026-09-30) | `<global storage>/pack-binaries/<sha256>/<name>`, `0555` | `paths.PackBinariesDir`, `packbin.Path` |
| The most one download may be (added 2026-09-30) | 512 MiB | `packbin.DefaultMaxBytes` |
| Per-loophole state dir | `<global storage>/state/<name>` | `loopholes.StateDirFor` |
| Retired-state generations kept | 3 | `hostArchiveKeep` in `internal/prune/prunecmd.go`, mirrored by the post-launch slot's `hostArchiveKeepInSlot`; the sweeper is `prune.PruneRetiredLoopholeState` |
| Retired top-level config keys (now refusals naming their replacements) | `host_processes`, `journal`, `macos_log`, `agents` | `internal/config/validate.go` |
| Shipped loopholes | one manifest per `packs/*/loopholes/*/` | `packs/` |

## Why it's this way

Forward-facing rulings a maintainer would otherwise undo. Every id keeps its original
spelling: they are cited from code comments, shipped manifests, sibling docs and the roadmap,
and after the design docs were deleted this table is where they resolve.

| ID | Ruling | Why it stays |
| :--- | :--- | :--- |
| <a id="oq-a1"></a>[`OQ-A1`](#oq-a1) | **Superseded 2026-11-02.** The Claude OAuth broker's loophole is a contribution of the pack `claude` needs, and runs whenever that pack is selected, as every loophole now does; it is ungated, approved by the login itself ([§4.3](loophole-grants.md#43-each-loopholes-access-and-its-approval)) | It must be on for a user running Claude Code whether or not they know they need it: the alternative is silently reintroducing the concurrent single-use-refresh-token race the broker exists to prevent. Running on selection now gives that to every pack, so no `default_enabled` is needed. |
| <a id="oq-a2"></a>[`OQ-A2`](#oq-a2) | **Going dark is fine.** No migration machinery, no upgrade notice | A loophole you never listed behaving like an agent pack you never listed *is* the rule working. A migration writing the currently-active set into user config would make the ruling a no-op for precisely the people who already have host daemons running. |
| <a id="oq-a3"></a>[`OQ-A3`](#oq-a3) | **Superseded 2026-11-02.** `default_enabled` was available to fetched packs, unrestricted; it is now refused for every pack ([LG-D3](loophole-grants.md#LG-D3)) | What survives is the argument: a declaration cannot widen what a pack may do, and a pack cannot be selected without a human editing user-scope config. A fetched pack may still ship an ungated loophole ([What is deliberately NOT a gate](#what-is-deliberately-not-a-gate)). |
| <a id="oq-a4"></a>[`OQ-A4`](#oq-a4) | **Overruled 2026-10-30** by [LG-D13](loophole-grants.md#LG-D13): the cgroup delegate is ungated and its pack is selected by default. It had been opt-in, with `yolo-cglimit` not working out of the box | The delegate can only limit the jail (child cgroups inside the container's own, three controllers, bounded), so a grant would approve nothing of the user's. R1 still holds: the delegate runs because its pack is selected, by a default its pack declares, not because a probe found the platform able. |
| <a id="oq-a5"></a>[`OQ-A5`](#oq-a5) | **Superseded 2026-11-02.** The host-process view has **two** gates: select the pack, and grant `view` with the process names as the grant's value | The middle gate asked "is it running", which the user no longer answers. What the ruling protected survives: a non-empty list still starts nothing by itself, since running follows selection and the list is a request a human approves. |
| <a id="oq-a6"></a>[`OQ-A6`](#oq-a6) | The two remaining "builtin services" become ordinary pack-shipped manifests | A channel emptied of everything except the two things yolo happened to have compiled in has not been emptied, it has been renamed — and the asymmetry was the evidence: one was opt-in and the other could not be turned off, and nobody decided that. |
| <a id="oq-a7"></a>[`OQ-A7`](#oq-a7) | A loophole-only pack still needs **selecting**. Shipped in the binary is not installed. **One exception**, ruled 2026-10-30: `cgroup-delegate`, selected by default ([LG-D13](loophole-grants.md#LG-D13), built by slice [T15](loophole-grants.md#T15)) | A rule with one exception is two rules, so the exception is named rather than general. The tempting general option — make every embedded pack default-selected — is presence-activation moved from the daemon to the surfaces: a pack's skills, config and briefing would land because it happened to be compiled in. |
| <a id="oq-a8"></a>[`OQ-A8`](#oq-a8) | A loophole's settings are **declared and typed** in its own manifest, with a per-key scope | See the two warnings under [Settings](#settings): an opaque map cannot tell a visibility allowlist from a preload variable, and a string mode with no enum is unvalidatable. |
| <a id="oq-a9"></a>[`OQ-A9`](#oq-a9) | **One key, renamed**, then retired. The manifest's default and the user's switch were different keys with different names; the old spelling is refused, and since 2026-11-02 so is the new one ([LG-D3](loophole-grants.md#LG-D3)) | Two booleans over one state would give the manifest, the listing and the CLI three ways to disagree. With no switch left, refusing both spellings keeps a reader from guessing what an old manifest meant. |
| <a id="oq-a10"></a>[`OQ-A10`](#oq-a10) | The broker's loophole is a **contribution of the claude pack**, not a pack of its own | R6's whole argument is that the dependency is structural; a separate pack reinstates the selection step R6 deletes, and hands back the every-jail default-on failure. A user on a different provider escapes with `supersedes` on the capability, not by deselection. |
| <a id="oq-a11"></a>[`OQ-A11`](#oq-a11) | Gate the broker's host daemons on the loophole record; leave the nix socket ungated and **say why** | A daemon none of yolo's own surfaces name is worse than one that is merely on. Nix is infrastructure the image depends on rather than a capability a jail reaches for. |
| <a id="oq-a12"></a>[`OQ-A12`](#oq-a12) | `yolo check` reads pack-shipped loopholes | Otherwise the command a user reaches for when a loophole is silently off prints a cheerful "nothing installed" while every `doctor_cmd` in the tree goes unreported. |
| <a id="oq-a13"></a>[`OQ-A13`](#oq-a13) | **Superseded 2026-11-02** for a pack's loophole, which has no switch: a workspace's `enabled` for one is disclosed as switching nothing. The ON/OFF disclosure stands for a loophole declared in config | A workspace now asks for access with a request a human approves, rather than switching anything on ([R5](#principles)). |
| <a id="oq-lp1"></a>[`OQ-LP1`](#oq-lp1) | The manifest schema lives in a leaf package; the runtime re-exports it as type **aliases** | The claim producer cannot import the runtime (cycle), and two definitions of one manifest type would be two things a manifest could disagree with. |
| <a id="oq-lp2"></a>[`OQ-LP2`](#oq-lp2) | The config block's install-shaped keys are user-scope-only, and a workspace enabling an uninstalled loophole is a **fatal** error with an install offer | The migration population is everyone who followed the shipped guide, and a scope error refuses the **whole launch** rather than one loophole — which is precisely why the message has to carry the fix. Warn-then-error assumes people have somewhere to go. |
| <a id="oq-lp3"></a>[`OQ-LP3`](#oq-lp3) | A local origin is not a trusted-forever bypass — install confirms every origin | A local-origin check that constrains the path in no way means a directory an **agent** writes counts as yours. Folded into the placement rule rather than special-cased. |
| <a id="oq-lp4"></a>[`OQ-LP4`](#oq-lp4) | The front is declared by `publishes` on the daemon, never by a manifest naming a yolo subcommand in its own argv | A manifest naming yolo's CLI is the pack knowing about yolo's internals — the workaround-becomes-API failure, and a one-way door. |
| <a id="LP-D1"></a>[`LP-D1`](#LP-D1) | *Implementation decision (2026-10-04, under the maintainer's delegation; reversible).* Extend [NC-D16](../plans/notch-convergence.md#NC-D16)'s **served at this notch** to a **bound loophole**: a loophole with no `jail_daemon` that declares `host_bind_mounts` or `host_devices`. It is served at a notch when that notch's container argv carries its binds (`loopholes.Set.JailBoundNames`, over `admitsJailSideEffects`), so never at the host or on `macos-user`. A pack's `[[env]]` names it with the existing `served_by` (e.g., `packs/audio` sets `served_by = "audio"` for `PULSE_SERVER` and `PIPEWIRE_REMOTE`); every other launch withholds and names the variables (`packload.CredentialScope.UnservedEnvLines`, worded for the notch's own reason rather than a doorway's), and `yolo check` predicts the same served set | Closes the audio pack's host-breakage without permitting `jail_env` or adding a new manifest field: `PULSE_SERVER=unix:/run/pulse/native` on the host stopped libpulse from trying `$XDG_RUNTIME_DIR/pulse/native` (measured 2026-10-04 with `sox`). Known leftovers: a launch with the loophole on still sets a socket's variable on a host missing that socket; an attach composes from current config while the running jail keeps its launch binds; `macos-user` still discloses the loophole's mounts; and the pack-environment banner still lists withheld `served_by` variables beside the withheld line. Pinned by `TestAudioPackPointersAreDeliveredOnlyWhereTheLoopholeBinds`, `TestABoundLoopholesPointerReachesOnlyTheJailThatBindsIt`, `TestMacosUserHandsTheSandboxNoAudioPointer`, `TestHostEnvWithholdsTheAudioPointers`, `TestCheckPredictsABoundLoopholeServedWhereItsBindsGo`, `TestOnlyABoundLoopholesWithheldPointerIsWordedAsBound`, `TestABoundPointersNotchClauseOutranksTheLaunchsReason`, and `TestTheHostWordsAGatedBoundPointerAsTheHostsOwn`. |
| <a id="LP-D2"></a><a id="OQ-LP5"></a>[`LP-D2`](#LP-D2) ([`OQ-LP5`](#OQ-LP5)) | *Designer decision (2026-12-07, reversible by the owner).* **Keep `jail_env` refused for pack-shipped loopholes** | `[[env]]` with `served_by = "<loophole>"` (covering both `jail_daemon` loopholes and bound loopholes under [`LP-D1`](#LP-D1)) satisfies every shipped pack (`packs/audio/pack.toml`, `packs/aws-auth/pack.toml`, `packs/codex/pack.toml`, `packs/git/pack.toml`) without adding a fourth bespoke cross-kind collision pass to `packload.Collisions`. Revisit only if a future pack ships a loophole with neither a `jail_daemon` nor host binds/devices that cannot tolerate unconditional `[[env]]`; adding the cross-kind pass then is purely additive. Pinned by `TestPackShipped*` and `TestJailEnv*` in `internal/loopholedecl`. |
| <a id="oq-lp6"></a>[`OQ-LP6`](#oq-lp6) | Build the capability system (`serves` / `supersedes`) | A loophole manifest is a public surface regardless, so `serves` is a field third parties will write even if only first-party loopholes are ever superseded — and designing it once beats retrofitting it around whatever the first outside use turns out to be. |
| <a id="LP-D3"></a><a id="OQ-LP7"></a>[`LP-D3`](#LP-D3) ([`OQ-LP7`](#OQ-LP7)) | *Designer decision (2026-12-07, reversible by the owner).* **Keep `render.KindGuest` borrowing `HostFields()` (fail-closed) until the Linux `guest` notch (Phase 7.2, `bwrap` + Landlock) lands; split a dedicated `GuestFields()` census then, and not before** | `render.KindGuest` has no constructor (`internal/render/target.go`), `macos-user` reasons from `render.GuestProfileMacOS()` rather than `Target.Fields()`, and `Target.Fields()`'s only production callers (`ReconcileRenderedSurfaces` and `ReconcileHostPackResults`, `internal/entrypoint/surfacereconcile.go`) query only `Honors(packdecl.KindConfig)` (true on both `JailFields()` and `HostFields()`). Keeping `KindGuest` in the fail-closed `HostFields()` default prevents accidental over-permission (`mount`, `reads-host`, `state`) without inventing a dead third field set ahead of its consumer. Pinned by `TestGuestNotchSentenceHasExactlyOneHome`, `TestNotchUnbuiltNamesTheVerbItWasGiven`, and `TestTarget*` in `internal/render`. |
| <a id="oq-lp8"></a>[`OQ-LP8`](#oq-lp8) | **Following a mutable ref IS the trust decision.** Accept it and document it — a **tag pin** is the shape for a pack carrying host execution — rather than building re-prompting | The content-anchored approval this would have replaced has nothing left to anchor: the approval it belonged to is deleted. The two documentation sentences are now the only thing between a user and a mutable ref, which is why they are user-facing rather than only here. |
| <a id="oq-lp9"></a>[`OQ-LP9`](#oq-lp9) | Nested jails **recurse** the scope model: the outer jail is user scope for the inner one | "User level" is not a fixed path; it is the scope that owns the machine the daemon runs on. Inside a jail that is the jail's own config, legitimately owned by the jail's agent, because the blast radius is a container you can throw away. Delivered as generated per-consumer scope files plus an explicit layer flag — never a conventionally-named auto-merged file, which activates because a file exists, invisibly at the call site. |
| <a id="oq-lp10"></a>[`OQ-LP10`](#oq-lp10) | Retire the hand-placed loopholes directory in the user's home | It was the one channel that started a host daemon with **no selection step at all**. What replaces it — a loophole in the conventional local pack — keeps the drop-a-directory ergonomics and gains a disclosure the directory never had. |
| <a id="oq-lp11"></a>[`OQ-LP11`](#oq-lp11) | Every loophole yolo ships is a **pack's**; the bundled channel is gone | *Agents are packs, and core does not know what an agent is* — a loophole registry plus a magic directory plus a config block is the world before that move. Accountability is a property of who wrote it, which an official pack already carries. |
| <a id="oq-lp12"></a>[`OQ-LP12`](#oq-lp12) | **Superseded 2026-11-02**: every loophole now has request/grant machinery, the brokers' two layers (`allow` and `requests` at the config-change gate) | The residual it accepted — a workspace could enable **any** installed loophole, not only the one that repo was installed for — was what the owner refused: *"the project shouldn't have access until it has been approved"* ([`loophole-grants.md`](loophole-grants.md)). |
| <a id="oq-lp13"></a>[`OQ-LP13`](#oq-lp13) | **Not hashing, and no new confirmation** — a placement rule, and it must not judge yolo's own shipped content | *If you can edit user-level files, you have all the perms already.* A dialog guarding an act that already required the authority it protects is theatre. And the rule exists because installed content in an agent-writable tree can be swapped by an actor with **none** of the authority that installed it — so applying it to the very artifact that performs the check protects nothing it does not already presuppose. |
| <a id="oq-lp14"></a>[`OQ-LP14`](#oq-lp14) | The bind-host path rule is **withdrawn, not extended** | Its two cases were inverted: it admitted `~/.ssh` and refused a session runtime-dir socket. A gate with its cases inverted is not a weak gate, it is not a gate — and adding vocabulary to it keeps the inversion. See the warning under [The pack-shipped subset](#the-pack-shipped-subset). |
| <a id="oq-bp1"></a>[`OQ-BP1`](#oq-bp1) | The broker move and the pack-shipped binary capability ship in **one sprint, as separable commits**; an official pack may keep a baked daemon | The broker's manifest is correct on a baked daemon, so the binary work could slip without reverting it. Do not read it as "binaries are done": the mechanism followed, in [`pack-binaries.md`](pack-binaries.md), and [`OQ-BP8`](pack-binaries.md#OQ-BP8) later ruled that no official pack declares a binary. |
| <a id="oq-bp2"></a>[`OQ-BP2`](#oq-bp2) | Every connection is **raw**; yolo prepends its own connection preamble (`preamble: false` for a dumb pipe) and never parses a daemon's payload | A payload stamp needed decode, byte-identical re-encode and verbatim fallbacks for one protocol; the preamble is "write N bytes, then splice" for any protocol. Turning it off costs the daemon its identity, never yolo its audit trail. |
| <a id="oq-bp3"></a>[`OQ-BP3`](#oq-bp3) | Superseded by [`OQ-BP4`](#oq-bp4): the bind-host path rule ([`OQ-LP14`](#oq-lp14)) was a dependency of emptying the channel, through `audio`, not of the broker | Superseded, not wrong: a future goal smaller than emptying a channel gets the original answer, proceed beside it, and should not inherit the coupling. |
| <a id="oq-bp4"></a>[`OQ-BP4`](#oq-bp4) | **No inhabitants**: the bundled channel is retired, not shrunk | Deleting the last entry deleted the directory, its embed and every reader; see [What emptying the bundled channel left behind](#what-emptying-the-bundled-channel-left-behind). |
| <a id="oq-cap2"></a>[`OQ-CAP2`](#oq-cap2) | A pack **can** ship a loophole — the contribution kind, rather than working around the absence of one | The argument that a pack could not serve a capability rested on none of the contribution kinds being a daemon; this kind falsifies that premise, and the narrower conclusion survives for a better reason: selection is how a pack-shipped loophole turns on and off, so supersession is only ever needed for loopholes selection cannot remove. |
| <a id="oq-hp1"></a>[`OQ-HP1`](#oq-hp1) | Only user-scope config on the host sets `url` and `token_file` (never workspace config or pack defaults); allow plain `http://` on host loopback (`127.0.0.1`, `[::1]`, `localhost`) or RFC 6598 / Tailscale CGNAT (`100.64.0.0/10`) and require `https://` for every other target | A workspace repo cannot redirect a bearer token to an attacker-controlled upstream or point the proxy at an arbitrary host file, and bearer tokens never leave the host in cleartext (Tailscale/Headscale CGNAT peers are WireGuard-encrypted). Built in `internal/httpauthproxy/validate.go`, `internal/config/validate_loopholesettings.go`, and `internal/loopholedecl/httpproxy.go`. |
| <a id="oq-hp2"></a>[`OQ-HP2`](#oq-hp2) | User-scope config sets the API ceiling (including optional route and method limits), and workspaces request access within that ceiling; coarse ceilings without a per-route classifier are allowed when disclosed at launch | Local and host-scoped APIs that enforce workspace scope from host-injected headers do not need a per-route classifier, while narrowed ceilings are still enforced before forwarding and broad ceilings stay loud on the non-suppressible launch stream (`discloseHTTPProxySettings` in `internal/cli/run/loopholesettings.go`). |
| <a id="oq-hp3"></a>[`OQ-HP3`](#oq-hp3) | Keep `url` and `token_file` together with grant and route ceilings under `[allow.<pack>]` as declared loophole settings, with fenced-file validation on `token_file` | Matches existing loophole packs (such as `aws-auth` and `host-processes`), gives each HTTP loophole its own `[allow.<pack>]` table editable with `yolo config set`, and enforces `O_NOFOLLOW`, host UID, mode `0600`, and `<= 8 KiB` strictly on the host (`internal/httpauthproxy/fencedfile.go`). |
| <a id="oq-hp4"></a>[`OQ-HP4`](#oq-hp4) | Ship complete custom host-daemon contract documentation (`host_daemon`, `[[grants]]`, `[settings.<key>]`, `publishes = "socket"`, `{settings}`, `.endpoint`) in `yolo config-ref`, this document, and [`loophole-protocol.md`](loophole-protocol.md) alongside the HTTP/SSE auth-proxy work | Packs that outgrow declarative `[http_proxy]` need one authoritative reference for custom socket-based host daemons; pinned by `TestConfigRefDocumentsCustomHostDaemonAndHTTPProxy` in `internal/cli/configrefhostdaemondocs_test.go`. |
| <a id="LP-D4"></a>[`LP-D4`](#LP-D4) | *Designer decision (2026-12-10, from an operator request; reversible by the owner; not yet built).* Add an optional top-level string key `client_bin` to `loophole.toml` (`internal/loopholedecl/keys.go` `topKeys`, `loopholedecl.Manifest.ClientBin`), validated when present as a non-empty plain command name (no whitespace, `/`, or control characters), propagated through `loopholes.Loophole.ClientBin` (`internal/loopholes/load.go` `resolve()` and `subsetManifest()`). Populate `client_bin` on shipped loopholes that expose an in-jail CLI (`journal`: `yolo-journalctl`, `host-processes`: `yolo-ps`, `serial`: `yolo-serial`, `macos-log`: `yolo-log`, `cgroup-delegate`: `yolo-cglimit`, `aws-broker`: `aws`, `circleci-broker`: `circleci`, `git-broker`: `git`, `github-broker`: `gh`), and omit it on loopholes with no dedicated in-jail CLI (`audio`, `aws-auth`, `claude-oauth-broker`, `openai-auth-broker`, `copilot-auth-broker`, `hello-daemon`, `mcp-auth-broker`) | Lets the always-loaded briefing core ([`BD-D12`](agent-briefings.md#BD-D12)) derive each active loophole's in-jail CLI from pack/loophole metadata without any hardcoded switch in core or scraping free-text `description` prose. `loopholedecl.DecodeTolerant` already ignores unknown top-level keys, and `packs/releasedecode_test.go` decodes only `pack.toml`, so adding `client_bin` to `loophole.toml` is backward-compatible with older releases. |
