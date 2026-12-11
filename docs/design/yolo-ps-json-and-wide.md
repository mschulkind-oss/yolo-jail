---
title: "Untruncated command lines and JSON output for yolo-ps"
date: 2026-12-10
status: accepted
stage: DECIDED
next: "Implement YP-D1 through YP-D4 in cmd/yolo-ps and internal/hostprocesses with unit and black-box tests"
tags: [loopholes, host-processes, yolo-ps, cli, json, protocol]
summary: "Settled design for adding --format json and --wide / -w to yolo-ps and internal/hostprocesses: backward-compatible optional fields on the v1 frame-protocol request, a stable JSON schema narrowed by settings.fields, -ww with args moved last for --wide table output, and unambiguous multi-query ps collection across GNU procps and BSD ps."
vantage:
  status-chip: true
---

# Untruncated command lines and JSON output for yolo-ps

**Status:** 2026-12-11. Built; the reference and user guide document it. Evidence verified against `7ebac43d8`.

> **In short.** `yolo-ps` truncates command lines because `DefaultFields` places `args` in the
> middle of `ps -o` and never passes `-ww`. Adding optional `format` and `wide` keys to the v1
> request lets the daemon return either an untruncated wide table or a structured JSON payload
> collected via unambiguous `ps` queries, while keeping default `yolo-ps` output unchanged.

**Why it matters.** When multiple instances of an allowlisted host binary run with different
subcommands or flags, the ~27-character truncation in default table output hides which instance is
which from agents and scripts inside the jail.

**The shape.** `cmd/yolo-ps` adds `--format <table|json>` and `--wide` / `-w`, forwarding them as
optional keys on the existing v1 JSON request; `internal/hostprocesses` keeps `ps` as its data
source across both GNU procps and BSD `ps`, reordering `args` last with `-ww` for wide tables and
joining whitespace-safe `ps` queries for JSON.

**Cost.** `--format json` runs two to three short `ps` queries per request instead of one (sharing
the existing per-request deadline) so `comm` and `args` containing spaces are never ambiguously
split. Custom `ps -o` keywords outside the canonical JSON field map are omitted in JSON mode.

**Start at [§2](#2-design-decisions)** — the four decisions (`YP-D1`–`YP-D4`). Everything else
follows from them.

**Needs your ruling:** None. `YP-D1`–`YP-D4` are designer decisions grounded in the consumer
request and reversible by the owner; no standing ruling is contradicted.

**Reads with:** [`loophole-protocol.md`](../reference/loophole-protocol.md) (the v1 frame
protocol contract that `yolo-ps` and `internal/hostprocesses` speak),
[`loophole.toml`](../../packs/host-processes/loopholes/host-processes/loophole.toml) (the
`host-processes` manifest declaring `settings.fields` and the `view` grant).

---

## 1. Problem and root cause

In [`internal/hostprocesses/hostprocesses.go`](../../internal/hostprocesses/hostprocesses.go),
`DefaultFields` is defined as:

```go
var DefaultFields = []string{"pid", "comm", "args", "etime", "%cpu", "%mem", "rss"}
```

Two properties of the current `ps` invocations cause the command-line truncation reported by
consumers:

1. **`args` sits in the middle of `ps -o`.** Both GNU procps (Linux) and BSD `ps` (macOS) allow
   only the *final* column of `-o` to expand past its default column width; any variable-width
   column before another column is truncated to a fixed width. Measured on GNU procps on
   2026-12-10:
   - `ps -o pid,comm,args,etime,%cpu,%mem,rss -p $$` truncated `args` to 27 characters.
   - `ps -ww -o pid,comm,args,etime,%cpu,%mem,rss -p $$` still truncated `args` to 27 characters.
   - `ps -ww -o pid,comm,etime,%cpu,%mem,rss,args -p $$` printed the full, untruncated command line.
2. **Neither `handleList`, `handleListBSD`, `handlePid`, nor `handleTree`/`handleTreeBSD` passes
   `-ww`.** Because the daemon captures `ps` over a pipe (non-TTY), `ps` wraps or truncates even a
   trailing `args` column at 80 columns unless `-ww` is passed.

Meanwhile, [`cmd/yolo-ps/main.go`](../../cmd/yolo-ps/main.go) (`runArgs` and `buildRequest`)
exposes only `-t`/`--tree`, `--pid`, and `--endpoint`/`--socket`, sending `{"mode": ...}` (plus
`"pid"` in PID mode) and streaming raw `ps` text to stdout.

---

## 2. Design decisions

All four decisions below are designer decisions derived from the consumer request, reversible by
the owner.

### 2.1 CLI surface (`YP-D1`)

Add two flags to [`cmd/yolo-ps/main.go`](../../cmd/yolo-ps/main.go) (`runArgs`):

- `--format <table|json>` (string, default `"table"`): selects output encoding. Any value other
  than `"table"` or `"json"` fails locally before dialing the daemon, printing an error to stderr
  that names the accepted values and the next step (for example,
  `yolo-ps: unknown --format "yaml" (expected "table" or "json"). Run yolo-ps --format json or yolo-ps --format table.`)
  and exiting `2`.
- `--wide` and short alias `-w` (boolean, default `false`): disables command-line truncation in
  table output. When combined with `--format json`, `--wide` / `-w` is accepted as a harmless
  no-op because JSON output always includes the full untruncated `args`.

Both flags compose with all three existing selection modes: default list mode, `--pid <N>`, and
`-t`/`--tree`. Default `yolo-ps` (neither `--format json` nor `--wide`/`-w`) keeps its exact
existing behavior and output.

**Rejected alternatives:**

- *Boolean `--json` flag instead of `--format <table|json>`.* A boolean flag invites mutually
  exclusive format flags if another encoding (such as CSV or TSV) is ever added, and the consumer
  request explicitly asks for `--format json`.
- *Unconditionally moving `args` last and passing `-ww` in default table mode.* Changing default
  column order and line width would silently break existing human expectations, scripts, and
  golden tests that rely on `DefaultFields` ordering.
- *Naming the width flag `--no-truncate`.* `-w` / `--wide` matches `ps -w` and `kubectl -o wide`
  muscle memory and provides a standard short flag.

### 2.2 Wire protocol (`YP-D2`)

Extend the existing v1 [frame protocol](../reference/loophole-protocol.md#request) JSON request
body emitted by `buildRequest` in [`cmd/yolo-ps/main.go`](../../cmd/yolo-ps/main.go) and read by
`BuildHandler` in [`internal/hostprocesses/hostprocesses.go`](../../internal/hostprocesses/hostprocesses.go)
with two optional daemon-specific keys:

- `"format"` (string, optional): `"table"` or `"json"`. `yolo-ps` omits `"format"` when it is
  `"table"` (the default) so default requests remain byte-identical to today (`{"mode":"list"}`,
  `{"mode":"tree"}`, `{"mode":"pid","pid":N}`). The daemon treats an absent, null, or empty
  `"format"` as `"table"`, and rejects any other value (including non-strings) with stderr naming
  the valid values and exit `2`.
- `"wide"` (boolean, optional): `true` or `false`. `yolo-ps` omits `"wide"` when `false`. The
  daemon treats an absent or null `"wide"` as `false`, and rejects non-boolean values with stderr
  and exit `2`.

`frameproto.ProtocolVersion` stays `1`, and `requestBody` continues to send no `jail_id`. Older
`yolo-ps` binaries that omit `format` and `wide` continue to work identically against a newer
daemon.

**Rejected alternatives:**

- *Bumping `frameproto.ProtocolVersion` to v2.* The v1 contract in
  [`loophole-protocol.md`](../reference/loophole-protocol.md#request) explicitly reserves
  daemon-specific keys alongside `mode`; bumping the transport/frame version would add version
  negotiation complexity with no wire-framing benefit.
- *Encoding format and width inside `"mode"` (for example `"list-json"`, `"pid-wide"`).* Folding
  presentation into `"mode"` turns three selection modes into a twelve-way combinatorial matrix
  instead of keeping selection orthogonal to formatting.
- *Parsing `ps` table stdout into JSON inside `cmd/yolo-ps`.* Table output is whitespace-delimited
  and already truncates `args` in the middle of `DefaultFields`, so client-side parsing cannot
  recover untruncated `args` or reliably separate `comm` values that contain spaces.

### 2.3 JSON schema, field mapping, and `settings.fields` narrowing (`YP-D3`)

Under `--format json`, the daemon maps canonical `ps -o` column keywords to stable snake_case JSON
keys:

| `ps -o` keyword (header suffix stripped) | JSON key | JSON type | Notes |
| :--- | :--- | :--- | :--- |
| `pid` | `pid` | integer | Process ID |
| `ppid` | `ppid` | integer | Parent PID (always present in `tree` mode; present in `list`/`pid` when configured) |
| `comm`, `ucomm` | `comm` | string | Kernel process name (`/proc/<pid>/comm` on Linux, `ucomm` on macOS) |
| `args`, `command` | `args` | string | Full, untruncated command line |
| `etime` | `elapsed` | string | Elapsed time as reported by `ps` (for example `"01:26"`, `"2-02:05:46"`) |
| `%cpu`, `pcpu` | `cpu_pct` | number (`float64`) | CPU percentage |
| `%mem`, `pmem` | `mem_pct` | number (`float64`) | Memory percentage |
| `rss` | `rss_kb` | integer (`int64`) | Resident set size in KiB |

**Output shapes by mode:**

- `list` mode (`--format json`): a JSON array of process objects (`[...]`) sorted by `pid`
  ascending, terminated by a single newline. When no allowlisted processes are running, stdout is
  `[]\n` and exit status is `1` (preserving table list mode's exit `1` on no match while keeping
  stdout valid JSON).
- `pid` mode (`--pid <N> --format json`): a single JSON object (`{...}\n`) with exit `0`. An
  absent PID writes nothing to stdout, writes `pid <N> not found\n` to stderr, and exits `1`. An
  ungranted PID writes nothing to stdout, writes the standard grant refusal to stderr, and exits
  `64` (`loopholegrant.RefusedExit`).
- `tree` mode (`--tree --format json`): a JSON array of process objects (`[...]`) in `pid`
  ascending order covering the same allowlisted-root-plus-descendants set as table tree mode,
  with keys `pid`, `ppid`, `comm`, and `args` (untruncated). When no processes match, stdout is
  `[]\n` and exit status is `0` (matching table tree mode).

**`settings.fields` narrowing:**

In `list` and `pid` modes, `settings.fields` (declared in
[`loophole.toml`](../../packs/host-processes/loopholes/host-processes/loophole.toml)) is a
host-approved ceiling on what the jail may inspect. Under `--format json`, the daemon emits only
the JSON keys whose corresponding `ps -o` keyword appears in `settings.fields` (after stripping any
`=header` suffix, such as `comm=NAME` → `comm`). With `DefaultFields`, all seven requested keys
(`pid`, `comm`, `args`, `elapsed`, `cpu_pct`, `mem_pct`, `rss_kb`) are emitted. Unrecognized
custom `ps -o` keywords outside the canonical table above are omitted from JSON objects; operators
needing arbitrary custom `ps -o` columns continue to use table mode. In `tree` mode, the fixed
four-field set (`pid`, `ppid`, `comm`, `args`) is emitted, matching table tree mode which already
ignores `settings.fields`.

**Encoding:** Encode JSON with `encoding/json`'s `Encoder` and `SetEscapeHTML(false)` so command
lines containing `<`, `>`, or `&` are emitted verbatim rather than as `\u003c` / `\u0026`.

**Rejected alternatives:**

- *NDJSON (one JSON object per line).* A single JSON value (array for `list`/`tree`, object for
  `pid`) works directly with `jq`, `json.Unmarshal`, and Python `json.loads`, and represents an
  empty result as `[]` rather than empty stdout.
- *Using raw `ps -o` column names (`etime`, `%cpu`, `%mem`, `rss`) as JSON keys.* Keys containing
  `%` require quoted indexing in `jq` (`.["%cpu"]`), and the consumer request explicitly specifies
  `pid`, `comm`, `args`, `elapsed`, `cpu_pct`, `mem_pct`, `rss_kb`.
- *Ignoring `settings.fields` in JSON mode and always emitting all seven default keys.* That would
  let a jail bypass a narrowed `settings.fields` policy simply by passing `--format json`.
- *Nested `children: [...]` trees for `--tree --format json`.* A flat array with `pid` and `ppid`
  avoids arbitrary recursion depth, stays safe if a racy snapshot contains a parent cycle (the
  same property `renderForest` in [`internal/hostprocesses/tree.go`](../../internal/hostprocesses/tree.go)
  preserves), and lets scripts filter every process with a single `.[]` pass.

### 2.4 Multi-query `ps` collection for `--format json` and `--wide` (`YP-D4`)

Two terms used in this section:

- **ps dialect** — whether the host runs GNU procps (`gnuPS`, Linux) or BSD `ps` (`bsdPS`, macOS),
  selected once at handler construction by `dialectFor(hostOS)` in
  [`internal/hostprocesses/hostprocesses.go`](../../internal/hostprocesses/hostprocesses.go).
- **forged-row protection** *(coined here)* — the two-rule defense implemented by `bsdSnapshot` in
  [`internal/hostprocesses/hostprocesses.go`](../../internal/hostprocesses/hostprocesses.go)
  against a macOS/BSD process whose executable filename contains a newline injecting a fake row
  into `ps -ax -o pid=,ucomm=`: every parsed PID is cross-checked against a name-free
  `ps -ax -o pid=` listing (`bsdPidListArgv`) taken immediately before the snapshot, and any PID
  appearing on more than one row is dropped completely.

**`--wide` in table mode (`format == "table"`, `wide == true`):**

- In `list` and `pid` modes (both dialects), pass `-ww` to `ps` and move any `args` (or `args=...`
  / `command`) entry in the `ps -o` field list to the **last** position so `ps` does not truncate
  it to a fixed mid-row column width. Add `"-ww"` to the `Session.ExecAllowlisted` allowlist set
  alongside the other server-constructed tokens.
- In `tree` mode, pass `-ww` to GNU `ps` (`gnuTreeArgv` already puts `args` last) and to BSD's
  second query (`ps -ww -o pid=,args= -p <pids>` in `handleTreeBSD`).

**Multi-query collection for `--format json`:**

Because both `comm`/`ucomm` and `args` can contain arbitrary spaces, placing them together in one
whitespace-delimited `ps -o` line makes column boundaries ambiguous. JSON mode therefore collects
fields in up to three bounded queries sharing one per-request deadline (`psDeadlineSeconds` = 30s
for `list`/`pid`, `treeDeadlineSeconds` = 15s for `tree`):

1. **Allowlist selection and process identity (`pid`, `ppid`, `comm`):**
   - *GNU `list`:* run `ps -o pid= -C <comm>...` with the sorted granted names (preserving GNU
     `-C` 15-byte prefix matching), then read `comm` for each PID from `/proc/<pid>/comm` (falling
     back to `ps -ww -o pid=,comm= -p <pids>` if `/proc/<pid>/comm` is unavailable in a test fake).
   - *BSD `list`:* run `bsdSnapshot` with `bsdListSnapshotArgv`, so the existing forged-row
     protection and 15-byte `listName` matching hold unchanged.
   - *GNU and BSD `pid`:* validate the integer PID and verify `commOf(d, pid)` against the granted
     `visible` set, unchanged from table mode.
   - *GNU `tree`:* run `ps -eo pid=,ppid=`, resolve each PID's `comm` via `/proc/<pid>/comm`, and
     compute the allowlisted roots plus descendants with the same parent-link walk as `keptPids`
     in [`internal/hostprocesses/tree.go`](../../internal/hostprocesses/tree.go).
   - *BSD `tree`:* run `bsdSnapshot` with `bsdTreeSnapshotArgv` and `keptPids` (preserving
     forged-row protection).
2. **Untruncated `args` (run only when `args` is in the emitted field set and matching PIDs are
   non-empty):**
   - Run `ps -ww -o pid=,args= -p <pids>` (the same two-column pattern `handleTreeBSD` already
     uses). Because `args=` is the final column, everything after the first whitespace-delimited
     PID token is the exact untruncated command line.
3. **Scalar metrics (run only when any of `etime`, `%cpu`, `%mem`, `rss`, or `ppid` is in the
   emitted field set and matching PIDs are non-empty):**
   - Run `ps -ww -o pid=,<requested scalar keywords with '='> -p <pids>` (for example
     `ps -ww -o pid=,etime=,%cpu=,%mem=,rss= -p <pids>`). Every scalar column is strictly
     whitespace-free on both GNU procps and BSD `ps`, so splitting on whitespace is unambiguous.

If a PID selected in Step 1 exits before Step 2 or Step 3 returns it, omit that PID from `list` or
`tree` JSON output rather than emitting a partial record; in `pid` mode, treat a vanished PID as
not found (stderr `pid <N> not found\n`, exit `1`).

**Rejected alternatives:**

- *Single-query `ps -ww -o pid=,comm=,etime=,%cpu=,%mem=,rss=,args=`.* Even with `args` last,
  `comm` / `ucomm` can contain spaces (such as `Google Chrome He` on macOS or Linux thread names
  with spaces), making column boundaries in a single whitespace-delimited row unrecoverable.
- *Reading `/proc/<pid>/cmdline` and `/proc/<pid>/stat` directly in Go.* macOS has no `/proc`,
  computing `etime`/`%cpu`/`%mem` from raw kernel ticks duplicates `ps` logic that can drift from
  table mode, and `SelfCheck` verifies `ps` rather than procfs stat parsing.

---

## 3. Edge cases, failure paths, and invariants

- **No grant / ungranted PID:** Checked before any `ps` runs, identical to table mode. Refusals
  write nothing to stdout, write the standard `loopholegrant.Refusal` text to stderr, and exit
  `64` (`loopholegrant.RefusedExit`).
- **Invalid `format` or `wide`:** Both `cmd/yolo-ps` (flag parsing) and `internal/hostprocesses`
  (wire decoding) fail closed with exit `2` and a stderr message naming the valid values.
- **No matching processes:** `list --format json` writes `[]\n` and exits `1`; `tree --format json`
  writes `[]\n` and exits `0`; `pid --format json` writes nothing to stdout, writes
  `pid <N> not found\n` to stderr, and exits `1`.
- **Subprocess failure or timeout:** Writes the error plus `checkHostPS` (except frozen tree
  timeout stderr) to stderr, writes nothing to stdout, and exits `1`.
- **Concurrency and state:** Every request is stateless beyond re-reading the grant file per
  request; no new shared state or background goroutines are introduced.
- **What done looks like:**
  - Inside a jail with `[requests.host-processes] view = [...]`, `yolo-ps --format json` prints a
    valid JSON array with full untruncated `args` and typed `pid`, `comm`, `args`, `elapsed`,
    `cpu_pct`, `mem_pct`, and `rss_kb` fields.
  - `yolo-ps --wide` and `yolo-ps -w` print the full untruncated command line in table output for
    `list`, `--pid`, and `--tree`.
  - `yolo-ps --pid <N> --format json` prints a single JSON object; `yolo-ps --tree --format json`
    prints a flat JSON array with `pid`, `ppid`, `comm`, and untruncated `args`.
  - Narrowing `settings.fields` narrows the keys emitted by `--format json` in `list` and `pid`
    modes.
  - Bare `yolo-ps`, `yolo-ps --pid <N>`, and `yolo-ps --tree` produce unchanged output and wire
    requests.

---

## 4. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| `YP-D1` | Add `--format <table\|json>` (default `table`) and `--wide` / `-w` (default `false`) to `yolo-ps`, composing with list, `--pid`, and `--tree` while leaving default output unchanged *(designer decision from consumer request, reversible by owner)*. | 2026-12-10 | [§2.1](#21-cli-surface-yp-d1) | Yes |
| `YP-D2` | Extend the v1 frame-protocol JSON request with optional `"format"` and `"wide"` keys (omitted at defaults), keeping `ProtocolVersion = 1` and backward compatibility with older clients *(designer decision, reversible by owner)*. | 2026-12-10 | [§2.2](#22-wire-protocol-yp-d2) | Yes |
| `YP-D3` | Emit a single JSON value (array for `list`/`tree`, object for `pid`) with canonical snake_case keys (`pid`, `ppid`, `comm`, `args`, `elapsed`, `cpu_pct`, `mem_pct`, `rss_kb`), narrowed by `settings.fields` in `list`/`pid` modes and encoded with `SetEscapeHTML(false)` *(designer decision from consumer request, reversible by owner)*. | 2026-12-10 | [§2.3](#23-json-schema-field-mapping-and-settingsfields-narrowing-yp-d3) | Yes |
| `YP-D4` | Implement `--wide` by passing `-ww` and moving `args` last in `ps -o`; implement `--format json` via bounded multi-query `ps` collection across GNU procps and BSD `ps`, preserving BSD forged-row protection and 15-byte `listName` matching *(designer decision, reversible by owner)*. | 2026-12-10 | [§2.4](#24-multi-query-ps-collection-for---format-json-and---wide-yp-d4) | Yes |
