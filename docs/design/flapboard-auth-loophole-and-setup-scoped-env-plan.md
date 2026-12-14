---
title: "Flapboard auth proxy and setup-scoped env — implementation plan"
date: 2026-12-11
status: accepted
stage: DECIDED
next: "Combined landing gates; verify real authenticated client adoption"
tags: [plan, env, setups, config, loopholes]
summary: "Build hand-off for setup-scoped env; reuse the shipped generic token-injecting proxy."
---

# Flapboard auth proxy and setup-scoped env — implementation plan

The [design](flapboard-auth-loophole-and-setup-scoped-env.md) owns behavior. The repair
supervisor settled both A choices under delegated implementation authority. The generic
proxy is shipped. Ordered setup-scoped env, canonical layers, scoped validation, private
projection/redaction and host/run/check consumers are implemented in the repair branch.
Independent env re-review is complete; combined landing gates remain.

The implemented env behavior is documented in the [shipped setup-scoped env reference](../reference/setup-scoped-env.md).
This two-part document remains active for the external authenticated-client adoption dependency
and remaining combined verification; it is not replaced by the env reference.

## 1. Pin the existing proxy boundary

Reuse `internal/httpauthproxy`, `internal/loopholedecl/httpproxy.go` and the selected pack's
loophole declaration. No Flapboard name, credential path, or agent switch belongs in core.
Add an adoption test exercising Flapboard-shaped routes, injected auth, forged destination
and auth headers, rejected routes/methods and redirect handling. Existing SSE and adapter
integration tests must remain green, including cancellation.

Document user-pack adoption using the normative [HTTP proxy reference](../reference/loophole-system.md#declarative-httpsse-auth-proxies-http_proxy-and-allowpack).
Flapboard's `FLAPBOARD_AUTH=proxy` skips client credential lookup, but also omits the adapter's
required caller Authorization. Keep `caller_token = true`; real CLI adoption depends on
Flapboard supporting a distinct launch-scoped local-adapter caller credential. Compatibility
has been requested from its maintainers. Do not disable the gate to bypass client incompatibility. Only the host proxy reads
`token_file`; the jail sees a local listener, never bearer bytes or the host token path.
Host-self retains its implicit host config. Operator config migration is a separate approved
operation, not a repository implementation shortcut.

## 2. Preserve layers before adding scoped hydration

`internal/config/envlowering.go` currently preserves dotenv list order, but inline `set` and
`unset` ownership is erased by `mergeConfig` / `mergeReadableConfigModeWithScope` in
`load.go` / `readablemerge.go`. Do not apply scopes only after the existing merge: that lets
a user's scoped value override a later workspace unscoped value, violating the design.

Use the approved canonical serialized `env.layers` array described in the design. Lower
native env blocks into one-element sequences before merging; concatenate sequences, never
union/deduplicate them. Each element is one env block; nested `layers` and mixed native fields
plus `layers` are refused. Explicit layer syntax is supported input with the same authority and
validation as native env fields. Preserve original source nodes when moving fields into a layer.

A spike using actual `MergeConfig` reproduced the design's indistinguishable A/B inputs.
Keep that counterexample permanently: actual merge plus nested serialization/reload must
resolve A and B differently. Do not retain a green test asserting information loss as desired
behavior. Test symbolic files both with and without X, no inactive reads, and A,B,A sequences.

Projection is part of this step, not cleanup: nested inheritance strips every private block
and file from every layer, while preflight excludes all env. Custom setup selectors are also dropped because their setup
definitions do not cross that boundary; class, confinement and built-in selectors remain.
Redaction handles layer arrays too.
Serialize paths/inline operations, not hydrated values; changing the nested target must still
select retained class/confinement/built-in blocks correctly. Preserve existing empty-list
and legacy-null reset behavior, removals and source paths through clone/merge/reload. Do not
enable the runtime schema until these representation tests pass.

## 3. Add schema and one resolver

- `internal/config/schema.go`, `readablevalidate.go`, `validationprojection.go`: class blocks
  container/guest/host and `env.for.<target>`; target names derive from `internal/setup` and
  `UserSetups`. Validate inactive tables and variable names, refuse unknown targets with an
  exact `yolo config unset` remedy. Workspace config may refer to user-defined setups.
- `envsources.go`, `envsets.go`, `envsourcescope.go`: anchor every scoped file at declaration,
  validate all workspace file boundaries, read active blocks only, preserve exact table
  paths in `EnvPlace`. Per layer: unscoped, class, confinement, exact setup (deduplicated).
  Preserve both-sets collision detection and unset semantics.
- `envprivateredact.go`, `inherit.go`: redact every scoped private inline value, drop private
  files and values from nested inheritance, exclude all env from preflight inheritance.
- Keep pack `[[env]]` and `jail_only` unchanged.

## 4. Wire production callers and diagnostics

`internal/cli/run/profilechannel.go` passes `Options.Setup`. Host composition in
`internal/cli/host.go` passes the resolved host setup and retains `hostScopedEnvSources`'s
unanchored-file backstop for all active blocks. Check callers in `packs.go`, `entrypoint.go`,
`envoverrides.go` pass the check's resolved setup. `yolo config why` retains exact source
paths and redacts scoped secrets. Inspect every other `ResolveEnv` and `envEntries` reader;
a helper-only test does not prove production wiring.

## 5. Acceptance and verification

Test first: cross-layer precedence (including unset/reassignment), every confinement class,
custom setup names, inactive missing files (no read/warning), invalid inactive blocks, duplicate
matching targets, public/private collisions, path anchoring and workspace escapes, scoped
redaction and nested/preflight metadata filtering. Add source-named production call-site tests
for host, jail and check. Run target packages and matched integration tests, not the full slow
suite or whole-tree gate in this lane. Run `just format` before each coherent commit.

Runtime changes need a dev bundle and a nested throwaway launch. A nested launch cannot
prove real rootless network reachability or macOS behavior; report those gaps explicitly.
The lead owns the combined landing gate and final ticket resolution.

## Verification recorded in the repair branch

- Permanent actual-merge and nested serialization/reload A/B counterexample: red before the
  resolver/layer implementation, green after it; A,B,A operations remain ordered.
- Raw layer TOML delivery/reload, symbolic interleaved files, custom target omission on nested reload/validation,
  coincident target matching, inactive path fences, private stripping and layer redaction pass.
- Production host custom-setup exec, Run native dispatcher, check Packs and entrypoint tests pass.
- Matched bundle nested Podman smoke verifies container scope and later-layer unscoped precedence;
  `yolo config check` passes. The host is rootful, so this proves neither rootless reachability
  nor macOS execution. The lead still owns combined gates and the final census.
- Real Flapboard CLI adoption is not claimed; caller authentication remains enabled and no
  operator config or upstream token transport was changed.

Independent review follow-through pins three consumer boundaries: nested projection must
serialize/reload and validate without custom setup definitions; `yolo host env --setup`
uses the same selector as host exec; and printed inline secret/unsecret remedies preserve
scoped and indexed declarations. Inline moves do not search inactive scoped dotenv files.
