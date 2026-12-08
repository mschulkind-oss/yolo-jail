---
status: current
verified: 2026-12-08
verified_commit: d4170e8d1853
covers:
  - internal/config/validate.go
  - internal/config/validateprofiles.go
  - internal/config/validateproviders.go
  - internal/config/envsources.go
  - internal/packdecl/packdecl.go
  - internal/packdecl/kinds.go
  - internal/agentcfg/manifest/
  - internal/loopholes/supersede.go
  - internal/loopholes/supersederefusal.go
  - internal/cli/run/supersessionrefusal.go
  - internal/cli/check/reporter.go
  - internal/cli/check/sections_loopholes.go
tags: [principle, validation, packs, config, diagnostics]
---

# Principle: stringly-typed references fail closed — at a point that can decide, and an actor who can act

**Status:** PRINCIPLE, current as of 2026-12-08, verified against `d4170e8d1853`.

**Audience:** anyone designing a manifest field, configuration key, or cross-component reference
where one component names another by string — pack slugs, profile tags, capability identifiers,
service names, surface slots, provider names.

A principle keeps its rationale on purpose. This one has two halves that look like one rule, and the
half people drop is placement: severity says *what* happens, placement says *where*, and placement
is what makes the severity affordable.

**Sibling principles:** [`gate-placement-principle.md`](gate-placement-principle.md) (put the gate
where the authority changes — **[R5](#r5-place-the-gate-where-the-reference-is-decidable-and-the-failure-is-actionable)
is that principle applied to references**),
[`extension-point-principle.md`](extension-point-principle.md) (who designs an extension point), and
[`fill-the-matrix-principle.md`](fill-the-matrix-principle.md) (fill the matrix with one blessed path).

---

## The principle

> **Every reference that names another component by string must fail closed. A name that matches
> nothing is a fatal error, never a silent skip — and the refusal belongs at the first point that
> can DECIDE the reference and whose actor can ACT on the failure. Where no such point exists, that
> is plumbing to fix, not a licence to downgrade to a warning.**

## Why

1. **Typos in strings are undecidable without closed verification.** When component A references
   component B by string (`target: "claude"` vs `target: "cloude"`), a permissive system silently
   drops the payload. The author believes it worked; the system boots unconfigured.
2. **The silent-skip debugging nightmare.** An adapter or profile that silently fails to apply
   presents downstream as mysterious auth failures, absent environment variables, or a loophole that
   should have been superseded and is still running. The distance between cause and symptom is the
   whole cost.
3. **Explicit intent beats implicit guessing.** An author who genuinely means "apply this only if
   that component is present" can say so. An author who typed a name wrong cannot say anything,
   which is why the two cases must not share a disposition
   ([below](#a-reference-asks-two-questions-and-only-one-of-them-is-optional)).
4. **The repo already moved this way twice, for measured reasons.** A failed nix build used to fall
   back to the cached image, and a broken build then looked like a working jail running **stale**
   code, reported two layers from its cause. The in-jail reachability witness became fatal after a
   total loopback-TLS outage went unnoticed for days. Both are the same lesson: **a warning nobody
   reads is more expensive than a refusal everybody sees.**

## A reference asks two questions, and only one of them is optional

Collapsing them is the mistake this section exists to prevent — an `optional` flag that skips an
unmatched reference *without asking why it was unmatched* re-creates the exact failure the principle
names.

| Question | Checked against | Disposition |
| :--- | :--- | :--- |
| **Does this string name a real thing?** | the resolvable **universe** — every pack, capability or provider this build could know | **Fatal, always.** `optional` does not excuse a typo. |
| **Is that thing active here?** | the **selected** set for this launch | Fatal when required; a clean, reported skip when `optional: true`. |

`optional` answers the second question only. An opportunistic adapter that names four agents and
finds one selected is working as designed; an opportunistic adapter that names `cloude` is broken,
and marking it optional must not make it look fine.

## Where the gate goes

A refusal is only worth what the person receiving it can do about it. Two conditions:

- **Decidability.** The check must run somewhere the full candidate set is in hand. A validator that
  can decode a claim but cannot resolve the registry cannot refuse it — and that is a fact about
  *that point*, not about the rule.
- **Actionability.** The actor receiving the refusal must be able to fix it. A jail that cannot run
  `just load` cannot act on "your image is older than your tree."

**When a point fails either test, move the gate — do not lower the severity.** In practice the
upstream point almost always exists: the host launch path holds the complete resolved set and the
user standing at it has every remedy available.

And where an actor genuinely cannot act — the in-jail read across a version boundary —
skip-and-report is not a weaker fail-closed. It is a **different gate**, and the fail-closed one
belongs upstream, where the remedy lives.

## The worked contrast: two answers to skew, both right

**Skew** *(coined in this repo)* — the pack tree and the binary that reads it are on independent
clocks. `/workspace` is bind-mounted live; the jail's binaries are chosen at launch and frozen for
the session. So the usual skew is not an exotic third-party-pack-from-the-future case — it is *your
own working tree being newer than your own image*, which is the normal state between loads. Not the
same thing as a typo, and not the same thing as an unselected target: the name is right, the reader
is old.

The tree holds two dispositions for it, and the discriminator is **not** severity:

| Site | On skew | Why that is right there |
| :--- | :--- | :--- |
| `packdecl.DecodeTolerant` | skip + report: *"this build does not know it, so the contribution is not rendered (version skew; a build that knows the kind will render it)"* | The in-jail reader **cannot** `just load`. Refusing failed the boot for a manifest yolo ships. |
| `ensureJailImage` in `integration/` | **abort, naming the fix command** | The host-side actor **can** rebuild. |

Same failure class, opposite dispositions, and the discriminator is *who can act* — which is
[`gate-placement-principle.md`](gate-placement-principle.md) exactly.

### The departure that produced R5

`loopholes.unmatchedSupersessions` documented its own divergence from the capability design's
"refused at load" wording, and the divergence is where R5 came from. Its premise — *"the namespace
is closed by the loopholes present, so this is decidable"* — is true of the SET, but the set is a
fact about one machine at one moment, and a refusal keyed on it is refusable by circumstance.
**The departure is closed** (2026-09-30): the match is refused at the host launch, graded
`[FAIL]` by `yolo check` and reported by `yolo loopholes list`, which is R5's remedy as written
([as-built enforcement](#as-built-diagnostics-and-enforcement)). The argument below is kept because
it is how R5 was derived.

Of the three reasons the comment gave, **one survives as stated, and it argues for relocation
rather than downgrade:**

1. **"The claim is decodable long before the loopholes are"** — `pack.json` is validated by
   `yolo pack lint` and by the in-jail entrypoint, neither of which holds the
   bundled+pack+user+config loophole set. **True, and it is R5's decidability test failing.** The
   answer is to check where the set exists — the host launch path — not to warn.
2. **"Would brick every jail on a pre-`just load` image."** *Brick* is overstated: the recovery is
   `just load`, run on the host, which by definition is not inside the jail that refused. That is a
   breaking change with a one-command fix. What the reason gets right is that the **message** must
   name skew as skew — *"your image predates your working tree; run `just load`"* — rather than
   reporting a mismatch the author cannot otherwise explain.
3. **"A refusal would take down `yolo loopholes list` — the very command a user runs to find out
   what happened."** **This does not survive.** It is an argument about placement wearing severity's
   clothes. Refuse at launch; report at `list`. Fail-closed never required one disposition at every
   surface.

> [!WARNING]
> **Do not read the departure as licensing a warning wherever skew is possible.** The half of that
> comment worth keeping is its distinction — structural validity (decidable from the declaration
> alone, version-invariant) versus matching against a runtime-assembled set. The structural half
> **is** refused at load, in `packdecl`, where it is version-invariant; the match half was
> reported. R5 keeps that split and moves the match half to a gate that can hold it, which is what
> shipped. The remedy the comment drew from the distinction was weaker than the one this repo
> already had.

> [!WARNING]
> **Relocating a check must KEEP ITS SENTENCE.** `unmatchedSupersessions`' message is the best
> diagnostic of its kind in the tree and [R3](#r3-rich-diagnostics--the-message-is-most-of-the-value)
> is modelled on it: it names the offending string, suggests the nearest served capability at a
> length-scaled edit distance, lists what *is* served, and states the consequence — *"Nothing was
> superseded, so every loophole keeps running."* The defect is where it lands and how loud it is,
> never what it says.

## The rules

IDs are stable — R1–R4 keep their numbering because sibling docs and code comments cite them, and
R5 was added without renumbering for the same reason.

### R1: Fail closed by default

A reference whose target does not exist in the resolvable universe aborts. This is not conditional
on `optional`.

### R2: Explicit opt-in for permissive *selection*, never for existence

`"optional": true` means *"apply only if the named target is selected here."* It never means *"skip
if the name is wrong."* An optional reference to a nonexistent name is still fatal, and the message
should say which of the two rules it tripped.

### R3: Rich diagnostics — the message is most of the value

Never a generic `invalid target`. Name **the offending string**, **the declaring component**, **the
active candidate set**, a **did-you-mean** at a length-scaled edit distance, and **the explicit
remedy** ("add `claude` to `packs`, or mark this fragment `optional: true`"). When the mismatch is
attributable to skew, say *that*, with the rebuild command.

### R4: Closed enums where fixed, live-registry validation where open

- **Fixed syntactic slots** — a name the schema owns — are closed Go enums checked at parse time.
  The shipped instances are contribution `kind` (`packdecl.KnownKind`, over the `footprints` map),
  surface `mode` and `codec` (`internal/agentcfg/manifest`), and `providers.*.wire_api`
  (`config.validateWireAPI`, over `packdecl.KnownWireAPIs`). *(`notch` is not an instance of this
  rule at all: it is a Go type a constructor sets, never a manifest string.)*
- **Open semantic slots** — pack slugs, profile names, capability identifiers, provider names — are
  validated against the live resolved registry, at the point R5 selects.

### R5: Place the gate where the reference is decidable and the failure is actionable

If the natural validation point cannot resolve the registry, or its actor cannot act on the
refusal, move the gate upstream. Lowering severity to fit the wrong location is the anti-pattern
this rule exists to name.

## The shape of the enforcement, mechanism by mechanism

Each string-valued mechanism in the tree has exactly one disposition, and the disposition — not a
count of how many have reached the target — is the durable fact. Every entry names the symbol that
decides it, so a reader can re-measure rather than trust a tally.

| Mechanism | The string | Disposition today |
| :--- | :--- | :--- |
| Config **key** names | the key itself | **Fatal.** `config.reportUnknownKeys` — this row is the model the rest are measured against. |
| `profile` | the `<cli>` key (every one but `"*"`) | **Fatal** at `check` and at launch, against the installed-CLI universe. `config.validateProfile`; retired spellings (`use_profiles`, `agent_profiles`) refuse by name. |
| `providers.*.wire_api` | the value | **Fatal**, closed enum (R4). `config.validateWireAPI`. |
| `providers.*.base_url` | the value | **Fatal** where the URL carries userinfo — a plaintext credential in a git-tracked file. `config.providerURLProblem`. |
| Contribution `kind` | the value | **Fatal** at load for a known build; **skip + report** across the version boundary. `packdecl.KnownKind` / `packdecl.DecodeTolerant`. |
| `supersedes.capability` | the capability name | **Structurally** fatal at load in `packdecl`; the **match** is **fatal** at the host launch, a pack pre-flight over the staged set (`run.refuseUnmatchedSupersessions`), and at `yolo host` through the same gate (`run.UnmatchedSupersessionRefusal`), a `[FAIL]` in `yolo check`, and reported by `yolo loopholes list`/`status`. One sentence at all three (`loopholes.unmatchedSupersessions`, surfaced by `SupersessionProblems`), plus a skew clause when `version.SourceSkew` proves one. |
| `env_sources` | file paths | **Warn + skip**, and correctly so. `config.ResolveEnv`. |

> [!IMPORTANT]
> **The supersession match departed from R1–R5 until 2026-09-30, and no longer does.** It was
> reported, not refused, while where its refusal should land was
> [`OQ-RM2`](#OQ-RM2) (refuse the launch, or refuse the pack?).
> [`OQ-TP6`](trust-paths.md#OQ-TP6) answered it (refuse the launch), and the
> [as-built enforcement](#as-built-diagnostics-and-enforcement) moved the check to the host launch
> with its sentence intact. Do not read the table above as a to-do list: each row is a disposition,
> and `env_sources`' is right as it stands.

The asymmetry worth internalising is what the table shows in one glance: **field names live in a
closed namespace and were enforced from the start; references to *components* were not.** Mistype a
key and validation names it; mistype a value that names a component and, historically, nothing
happened. That asymmetry is the entire subject of this principle.

## What this does not license

**It is not a mandate to refuse everything unresolvable.** `env_sources` is permissive and should
stay permissive: a host path is not a reference into a namespace, there is no candidate set to
suggest from, and absence on one machine is the portability case the field exists for. The rule
covers references into a **closed universe of named components**, not environment probes. By the
same token `loopholedecl.Requires` (`command_on_path`, `file_exists`) is not an instance of this
principle — it asserts facts about a host.

**It is not a licence to refuse across a version boundary from a place that cannot recover.**
That is R5's second test, and `DecodeTolerant` is the shipped case where skip-and-report is right.

**It does not make a warning acceptable because a refusal is inconvenient to place.** Inconvenient
placement is the finding, not the exemption.

**It says nothing about severity for values that are not references.** A malformed URL, a bad enum,
a missing required field are schema validation and were already fatal. This principle is only about
one component naming another.

---

## As-built diagnostics and enforcement

The rollout that closed the gap between R1–R5 and the code landed across September 2026 (formerly
tracked in `docs/design/reference-mismatch-diagnostics.md`, now retired). Six mechanisms enforce
the principle end to end:

### 1. One counted warning channel in `yolo check`

`yolo check` must never print a bare stderr warning that bypasses the reporter's summary counts.
The old `warningLine` helper was deleted and is forbidden by test
(`TestNoUngradedWarningChannelSurvives`, `TestEveryConfigWarnSinkIsGraded` in
`internal/cli/check/warningchannel_test.go`). Every config-resolution finding (`env_sources`,
skipped pack entries, config warnings) routes through the reporter as a counted `[WARN]` row so
the summary line matches what printed, and `checkLoopholes` (`internal/cli/check/sections_loopholes.go`)
grades unmatched `supersedes` claims directly through the reporter rather than letting `Discover`
bury them on stderr.

### 2. Config and CLI reference checks

- **Profile target keys (`profile`, formerly `use_profiles` / `agent_profiles`).**
  `config.validateProfile` (`internal/config/validateprofiles.go`, message
  `unknownProfileCLIMessage`) refuses any key other than `"*"` that does not match an installed CLI
  of the selected packs, listing every installed CLI name. Shape checks still run even when a pack
  cannot be resolved (`internal/config/useprofilekeys_test.go`). CLI `-p <name> -- <bin>` targets
  are pre-flighted by `checkProfileTargets` (`internal/cli/run/packs.go`).
- **`providers.*.wire_api` closed enum.** `config.validateWireAPI`
  (`internal/config/validateproviders.go`) checks values against `packdecl.KnownWireAPIs` so the
  refusal always renders the live vocabulary.
- **`providers.*.base_url` credential refusal.** `config.providerURLProblem`
  (`internal/config/validateproviders.go`) refuses URLs carrying userinfo (`user:pass@host`) so
  plaintext credentials cannot sit in git-tracked config.

### 3. Unmatched `supersedes` refusal across notches

An unmatched `supersedes.capability` claim refuses at every launch notch through one gate,
`run.UnmatchedSupersessionRefusal` (`internal/cli/run/supersessionrefusal.go`), backed by
`loopholes.SupersessionProblems` / `SupersessionProblemsFor` / `UnmatchedSupersessionFix`
(`internal/loopholes/supersederefusal.go`):

| Surface | Disposition | Where |
| :--- | :--- | :--- |
| Container & `macos-user` launch, and attach | **Fatal refusal** before any loophole discovery | `refuseUnmatchedSupersessions` in `stagePacksInto` (`internal/cli/run/packs.go`), ahead of `checkViaRoutes` ([RM-D3](#RM-D3)) |
| `yolo host --` and `yolo host env` | **Fatal refusal** through the same gate | Host launch composition (`internal/cli/host.go`), ahead of `run.PlanHostDoorways` ([RM-D5](#RM-D5)) |
| `yolo host apply` | Not run | Starts no loophole and opens no doorway ([RM-D5](#RM-D5)) |
| `yolo check` | **`[FAIL]`** with non-zero exit and *"The launch refuses this."* | `checkLoopholes` (`internal/cli/check/sections_loopholes.go`, [RM-D1](#RM-D1)) |
| `yolo loopholes list` / `status` | **Report only** | Keeps diagnostic commands usable when a pack is broken ([RM-D1](#RM-D1)) |

The refusal prints the discovery warning's exact sentence once (never first as a warning and again
as a refusal), naming the offending pack and capability, the length-scaled did-you-mean suggestion,
what *is* served, and the consequence. Pinned by `TestLaunchRefusesAnUnmatchedSupersession`,
`TestLaunchRefusalIsTheOnlyPrintingOfItsSentence` (`internal/cli/run`),
`TestHostLaunchRefusesAnUnmatchedSupersession` (`internal/cli`),
`TestCheckLoopholesGradesAnUnmatchedSupersession` (`internal/cli/check`), and
`integration/supersession_test.go`.

### 4. Lazy source-skew clause

When a `supersedes` claim fails to match, `loopholes.UnmatchedSupersessionFix` calls
`version.SourceSkew` lazily — never on the happy path and never via `nix eval` ([RM-D2](#RM-D2),
[RM-D4](#RM-D4)). When the running `yolo` binary is provably older than the checkout it builds
from, both the launch refusal and `yolo check`'s `[FAIL]` row append both commits and `just
install`. When skew cannot be proven, no skew clause is printed.

### 5. Provider credential preflight

`ProviderCredentialGaps` (`internal/cli/run/providerpreflight.go`) refuses a launch when the
selected profile's `api_key_env_name` is unset in the host environment. `yolo check` intentionally
does not grade unset credentials, so it stays runnable on machines where API keys are exported only
in the shell that launches the jail.

### 6. No escape hatch for unmatched references

Unlike `YOLO_ALLOW_STALE_IMAGE`, `YOLO_ALLOW_UNREACHABLE_SERVICES`, `YOLO_NO_HOST_LOOPBACK`, and
`YOLO_ALLOW_SOURCE_SKEW` — which cover host or environment conditions outside the user's config —
an unmatched reference is always a typo or stale name in config or a pack manifest. There is no
`YOLO_ALLOW_*` override ([RM-D6](#RM-D6) / [OQ-RM4](#OQ-RM4)).

## Decision Ledger

| ID | Decision | Date | Source |
| :--- | :--- | :--- | :--- |
| <a id="RM-P1"></a>RM-P1 | **Fail closed, and break things.** Pre-1.0, one maintainer, no external pack ecosystem — a breaking change with a one-command recovery is cheaper than a silent wrong result. *"it's breaking, so it breaks, what's wrong with that? we're early, we can break things."* | 2026-08-30 | Maintainer ruling; [R1](#r1-fail-closed-by-default) |
| <a id="RM-P2"></a>RM-P2 | **Skew is not an exemption from fail-closed; it is a message.** The remedy for a version-boundary mismatch is a diagnostic that names the rebuild, not a downgrade to a warning. | 2026-08-30 | [R5](#r5-place-the-gate-where-the-reference-is-decidable-and-the-failure-is-actionable) |
| <a id="RM-P3"></a>RM-P3 | **The gate moves, the severity does not.** Where a validation point cannot resolve the registry or its actor cannot act, relocate the check upstream rather than lowering it. | 2026-08-30 | [R5](#r5-place-the-gate-where-the-reference-is-decidable-and-the-failure-is-actionable) |
| <a id="OQ-RM2"></a>[`OQ-RM2`](#OQ-RM2) | **Answered by [`OQ-TP6`](trust-paths.md#OQ-TP6)'s ruling** (2026-08-18, the maintainer: *"If the installer is refused, that should be fatal. We can't run packs with selective things disabled by refusals. Fix the pack, remove the pack, approve. Those are the choices."*): an unmatched supersession refuses the launch. Refusing only the pack would run the rest with that pack disabled by a refusal, and would remove the pack on the user's behalf. | 2026-09-30 | [As-built §3](#3-unmatched-supersedes-refusal-across-notches) |
| <a id="RM-D1"></a><a id="OQ-RM1"></a>RM-D1 ([`OQ-RM1`](#OQ-RM1)) | *Implementation decision, reversible.* **`yolo check` predicts the launch's disposition.** A check the launch refuses on is a `[FAIL]` with a non-zero exit, and a check the launch only warns about is a `[WARN]`. `checkLoopholes` reads `Set.SupersessionProblems` — the same gate the launch applies — and marks unmatched claims `[FAIL]`. Grading a row `[FAIL]` only counts it (`reporter.fail`), so the report around it still prints. `yolo loopholes list` and `status` keep reporting so diagnostic commands stay usable. | 2026-09-30 | [As-built §3](#3-unmatched-supersedes-refusal-across-notches) |
| <a id="RM-D2"></a><a id="OQ-RM3"></a>RM-D2 ([`OQ-RM3`](#OQ-RM3)) | *Implementation decision, reversible.* **The skew clause reads `version.SourceSkew`, lazily, on the refusal path only.** The image no longer carries yolo's binaries, so `nix eval --raw .#imageIdentity` cannot explain a mismatch; a host `yolo` older than the checkout it builds from can. Only after a match fails does the refusal call `version.SourceSkew`; when skew is proven it names both commits and `just install`, and when unproven it omits the clause rather than guessing. | 2026-09-30 | [As-built §4](#4-lazy-source-skew-clause) |
| <a id="RM-D3"></a>RM-D3 | *Implementation decision.* **The launch's gate is a pack pre-flight over the packs it just staged, ahead of loophole discovery.** `refuseUnmatchedSupersessions` sits in `stagePacksInto` beside the other pack pre-flights (where the `needs` closure is complete and every `yolo run` backend and attach pass through), reads the staged packs directly via `SupersessionProblemsFor`, and runs before `checkViaRoutes` so the sentence prints once as the refusal rather than first as `Discover`'s warning. Every loophole yolo ships is a pack's and config-declared loopholes carry no `serves` (`TestConfigDeclaredLoopholesServeNothing`). | 2026-09-30 | [As-built §3](#3-unmatched-supersedes-refusal-across-notches) |
| <a id="RM-D4"></a>RM-D4 | *Implementation decision.* **One fix, printed by both enforcing surfaces, with a skew clause read from `version.SourceSkew` itself.** `loopholes.UnmatchedSupersessionFix` renders the remedy (*fix the pack or remove it*) and the skew clause when proven. Both the launch refusal and `yolo check`'s `[FAIL]` row print it, calling `version.SourceSkew` directly so `macos-user` and `check` (which do not run `run.refuseOnSourceSkew`) get the same clause. | 2026-09-30 | [As-built §4](#4-lazy-source-skew-clause) |
| <a id="RM-D5"></a>RM-D5 | *Implementation decision*, on [NC-D1](../plans/notch-convergence.md#7-decision-ledger). **`yolo host --` and `yolo host env` refuse an unmatched claim too, through the jail's gate.** Host launch composition calls `run.UnmatchedSupersessionRefusal` over its selection before `run.PlanHostDoorways`, so a mistyped claim cannot leave a host doorway open and the sentence prints once. `yolo host apply` does not run it (starts no loophole, opens no doorway). | 2026-09-30 | [As-built §3](#3-unmatched-supersedes-refusal-across-notches) |
| <a id="RM-D6"></a><a id="OQ-RM4"></a>RM-D6 ([`OQ-RM4`](#OQ-RM4)) | *Designer decision (2026-12-03, reversible by the owner).* **No escape hatch for an unmatched reference (as built).** `YOLO_ALLOW_STALE_IMAGE`, `YOLO_ALLOW_UNREACHABLE_SERVICES`, `YOLO_NO_HOST_LOOPBACK`, and `YOLO_ALLOW_SOURCE_SKEW` exist for conditions outside the user's config (an offline machine, a host that cannot forward loopback, a stale installed binary). An unmatched reference is always a typo or stale name in config or a pack manifest, where fixing the name is shorter than any workaround — matching [RM-P1](#RM-P1) and `paths.WorkspaceScopeBreach`. Reversible by the owner: if a real non-config case ever turns up, `YOLO_ALLOW_UNMATCHED_REFERENCES` is the reserved spelling matching the family. | 2026-12-03 | [As-built §6](#6-no-escape-hatch-for-unmatched-references) |
