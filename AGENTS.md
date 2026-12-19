# YOLO Jail: Agent Developer Guide

yolo-jail manages the environment a coding agent works in — agents, config, skills, house rules, tools, and credentials — declaratively per workspace, and renders it wherever the agent runs. Confinement is one setting of that description ([`what-yolo-is.md`](docs/reference/what-yolo-is.md#the-one-sentence-answer)).

**Self-bootstrapping:** `/workspace` is bind-mounted live from the host, so edits are visible on the host immediately.

## Architecture & silent-failure traps

- **Agents are packs:** core has no agent registry, `agents` config key, or `YOLO_AGENTS`. Agents are `packs/*/pack.toml` declarations with `[[program]]`; loopholes belong to packs (`rg -l '^\[\[program\]\]' packs/*/pack.toml`).
- **New `cmd/` binaries:** add every new `cmd/` binary to **both** [`flake.nix`](flake.nix) (`shippedBinaries`) and [`scripts/stage-source-bundle.sh`](scripts/stage-source-bundle.sh) (`SHIPPED_BINARIES`), or it silently vanishes from jails/bundles while `go build ./...` stays green.
- **Daemons are subcommands:** host daemons are `yolo internal daemon <name>` and in-jail daemons are `yolo-jaild <name>`, dispatched on `args[0]` (never `argv[0]`/symlink).
- **`goSrc` fileset in [`flake.nix`](flake.nix):** hermetic nix builds see only `go.mod`, `go.sum`, `vendor/`, `cmd/`, `internal/`, and `packs/`. New Go packages outside those dirs silently vanish from the jail.
- **Vendoring:** `vendor/` is committed and nix builds with `-mod=vendor` (no network). Commit `go mod vendor` for any new dependency.
- **The image does not contain `yolo`:** `/opt/yolo-jail` is `:ro` bind-mounted at launch (`bin/` + `share/yolo-jail/`). `cmd/`/`internal/`-only commits do not move the image; `imageIdentity` in `flake.nix` must stay a content hash outside `eachDefaultSystem`.
- **Bundle staging:** `just install` publishes a fresh `flake-bundles/<stamp>/` generation and swaps the `flake-bundle` symlink. Never pass the stable `flake-bundle` path to [`scripts/stage-source-bundle.sh`](scripts/stage-source-bundle.sh) (it deletes PID 1 out from under running jails).
- **Pack cache & attach:** `packload.Embedded()` must never live under `cache/` (mounted RW in jails). An attach never re-stages; it reads `pack-trees/.live`.
- **Reapers:** a reaper that cannot query the runtime declines rather than treating unknown state as unreferenced.
- **Rootless podman image copy:** uses `podman unshare` + store destination, decided from `podman info` before copying (never by retrying a failure).
- **Dynamic linking:** `LD_LIBRARY_PATH` must never name `/lib` or `/usr/lib` (`GLIBC_PRIVATE` crash on nix binaries); FHS libraries reach binaries via `nix-ld`.
- **Workspace skills:** read via [`internal/jailcontent/workspaceskills.go`](internal/jailcontent/workspaceskills.go) (`confinedTree` + `O_NOFOLLOW`), never `hostskills.ComposeInto`.
- **Safety & UX invariants:** use `shquote.Join` (`internal/shquote`) for container `bash -c`; no symlink guessing when moving/converting user files; every stop/refusal names the next step via a CLI verb (`yolo config set`, `yolo pack add`, etc.); launches have no quiet mode (`TestTheLaunchHasNoQuietFlag`).

## Operating principles (the TCB)

The trusted computing base is [`.github/CODEOWNERS`](.github/CODEOWNERS) ([`security-audit-and-operating-principles.md`](docs/reference/security-audit-and-operating-principles.md)).

1. **TCB-Audit trailer:** commits touching any CODEOWNERS path must carry a `TCB-Audit:` trailer naming the invariant or breakout check run (`scripts/check-tcb-audit.py` in CI; no local hook).
2. **Pin call sites, not just helpers:** a test that stays green when its production caller is deleted is not a test.
3. **Fuzz untrusted parsers:** keep checked-in `testdata/fuzz/` seeds (replayed under `just check-ci`).
4. **No silent security drift & no security theatre:** keep refusals, `YOLO_ALLOW_*` hatches, and capability disclosures loud; delete or refuse gates that test an actor already holding greater authority.

## Testing & workflow

1. **Default pre-push / end-of-task check:** commit cleanly, then run `just done` (change-aware, read-only: lints changed packages + importers, runs short tests for changed packages; [`change-aware-completion.md`](docs/reference/change-aware-completion.md)). GitHub CI runs the full `just check-ci` and integration suites as the backstop.
2. **Targeted tests & `TMPDIR` hygiene:** run `go test -short ./<pkg>` during iteration. `just test-fast` runs under [`scripts/tmp-leak-gate.py`](scripts/tmp-leak-gate.py) — use `testtmp.Isolate`, `testtmp.ChildEnv`, and `testtmp.ShortDir()`, never a literal `/tmp`.
3. **Event-driven tests:** wait on readiness lines, channels, closed connections, or injected clocks — never sleeps or tight elapsed-time bounds.
4. **No agent tests:** `--version` probes only (plus the offline `claude plugin validate/test` carve-out).
5. **Darwin symlink class:** reproduce on Linux with `mkdir -p /tmp/real && ln -sfn /tmp/real /tmp/link && TMPDIR=/tmp/link go test -short ./...`; fix with `EvalSymlinks(t.TempDir())` where minted.
6. **Integration (`integration/`):** serial only (never `t.Parallel()`); `git add` before image rebuilds (`nix` sees tracked files only).
7. **Boot/runtime/image changes:** verify with `just build-dev-bundle` and invoke the emitted launcher by absolute path from a throwaway workspace (`just dev -- <args>` — never bare `yolo` or `just install` in-jail). Nested podman-in-podman is blind to **reachability** (`--net=host`) and **rootless-only** paths (`--userns=host`); report `podman info --format '{{.Host.Security.Rootless}}'` with any claim.
8. **Commits & releases:** no pre-commit hooks; fix forward rather than `--amend` a pushed commit. Changelog is written at release time (`cutting-releases` skill), not per commit. Renaming [`scripts/build-site.sh`](scripts/build-site.sh) requires updating Cloudflare's `Workers Builds: yolo-jail-docs` build command.

## Where to look

- **CLI & config keys:** `yolo --help`, `yolo pack --help`, `yolo config-ref`
- **Pack manifest schema:** [`internal/packdecl/packdecl.go`](internal/packdecl/packdecl.go)
- **Subsystem references:** [`docs/reference/`](docs/reference/) (`fd . docs/reference` or `rg`)
- **User guide:** [`userguide/`](userguide/README.md)
