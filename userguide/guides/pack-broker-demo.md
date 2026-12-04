---
title: "Local pack-broker fixture: run it, check a pack, and approve a brokered call"
date: 2026-12-04
status: in-review
tags: [pack-broker, local-testing, synthetic]
summary: "Run the private synthetic CLI/HTTP fixture on the host, check its two fixture packs with `yolo pack conformance`, and walk a brokered write through predict, ask, approve, deny with a note, and audit. Every command here is exercised by integration/packbroker_test.go."
---

# Local pack-broker fixture: run it, check a pack, and approve a brokered call

This guide runs the host fixture in `tools/broker-fixture`, checks the two fixture packs against it,
and walks a brokered call through approval. The service uses synthetic state and per-run synthetic
credentials; it never signs in to CircleCI, Linear, or another public service. The credential files
live in the private state directory and are not printed by `start` or `inspect`.

> [!IMPORTANT]
> **What is verified, and what is not.** `integration/packbroker_test.go` runs every command below
> against the real `call-broker` daemon, front, classifier process and `yolo approve`, with the jail's
> forwarder function called in-process. It starts no container, so **no step here was run inside a
> launched jail**: the generated `fixturectl` shim and the jail's reach to the endpoint are not
> proven by it. The HTTP pack is proven only up to a refused or failed send: core's HTTP executor
> dials an HTTPS DNS origin and the fixture is plain loopback HTTP, so no HTTP call can write to the
> fixture (real HTTP client proofs belong to
> [`pack-brokers-http-plan.md`](../../docs/design/pack-brokers-http-plan.md)).

## Build and start

Build the developer fixture tool, create a fresh private state directory, and start its host-loopback
listener:

```bash
fixture_bin="${XDG_CACHE_HOME:-$HOME/.cache}/yolo-pack-broker/fixture"
mkdir -p "$(dirname "$fixture_bin")"
go build -o "$fixture_bin" ./tools/broker-fixture
state_dir="$(mktemp -d "${TMPDIR:-/tmp}/yolo-pack-broker-demo.XXXXXX")"
"$fixture_bin" start --state-dir "$state_dir"
```

`start` prints the loopback endpoint, the `synthetic-pack-broker-fixture-v1` identity, and the state
directory only after an authenticated readiness probe succeeds; it does not print synthetic client or
host-admin tokens, or the signing key. The listener is pinned to `127.0.0.1`; no
endpoint or credential-destination flag is available on the fixture client. Choose an empty state
directory. A private `state.lock` reserves that directory through the service lifetime, so a second
`start` or direct `serve` cannot replace its endpoint metadata while it is active. The lock is released
by the operating system if the service exits; existing fixture state is never overwritten on restart.
Host controls and the direct client have a finite request timeout, and `stop` waits only a bounded time
for that listener to close.

## Seed, read, change, and inspect

The fixture has two stable projects (`alpha`, `beta`) and two work items (`a1`, `b1`). Host controls
use a distinct private admin token. The direct CLI client uses only the fixture's synthetic client
token; it is a local service client, not a brokered jail client.

```bash
"$fixture_bin" seed --state-dir "$state_dir"
"$fixture_bin" inspect --state-dir "$state_dir"
"$fixture_bin" client --state-dir "$state_dir" list
"$fixture_bin" client --state-dir "$state_dir" get a1
"$fixture_bin" client --state-dir "$state_dir" update a1 done
"$fixture_bin" change --state-dir "$state_dir" a1 reviewed
"$fixture_bin" inspect --state-dir "$state_dir"
```

`inspect` shows the synthetic state and write log, not credentials. A host `change` can affect only
`a1` or `b1`; the example leaves beta's `b1` untouched. `reset` empties only this fixture's projects,
items, and write log. It does not remove the private synthetic credentials or touch yolo approval
state.

## Check the fixture packs

`yolo pack conformance` runs a pack's real classifier over its fixture cases twice (to prove it is
deterministic), compares the `evaluate` and `act` verdicts, and checks that every declared lookup
classifies as a read. The fixture packs ship two-line wrapper scripts; deliver the binary they exec
into a copy of the pack first:

```bash
pack_dir="$(mktemp -d "${TMPDIR:-/tmp}/yolo-pack-broker-pack.XXXXXX")/fixture-cli"
cp -r integration/testdata/pack-broker-cli "$pack_dir"
cp "$fixture_bin" "$pack_dir/tools/broker-fixture"
yolo pack conformance --root alpha "$pack_dir"
```

Expect one `✓` line per loophole: `fixture-cli` (core runs the host `fixturectl`) and
`fixture-cli-signed` (a pack executor signs each call). The same command on
`integration/testdata/pack-broker-http` checks the GraphQL classifier: it picks the named operation
of a multi-operation document, counts one write per `updateWorkItem` field, and refuses unknown
fields, subscriptions, ambiguous documents and a write that reaches outside the root.

## Approve a brokered call

Select the staged pack and give the source a ceiling. The ceiling lets the human be asked about a
write; without it the write is refused outright:

```toml
# ~/.config/yolo-jail/config.toml
packs = ["local/fixture-cli"]

[allow.local-tasks-cli]
on_request = ["all.update_items", "working_set.update_items"]
```

With the pack selected and its broker running, the jail calls the fixture as `fixturectl get a1`,
`fixturectl update a1 done` or `fixturectl whoami`. What happens, in the order the test checks it:

| Jail call | Result | Fixture write log |
| :--- | :--- | :--- |
| `fixturectl get a1` | runs and prints the item | unchanged |
| `fixturectl get b1` | refused: outside the declared root `alpha` | unchanged |
| `fixturectl get a1 --output /tmp/x`, `fixturectl list` | refused by the classifier | unchanged |
| `fixturectl whoami` | runs; the host credential it prints reads `[redacted]` | unchanged |
| `yolo access -- fixturectl update a1 done` | predicts `asks`, files nothing | unchanged |
| `fixturectl update a1 done` | files a request and holds for the human's answer | unchanged |

While a call is held, the human answers on the host:

```bash
yolo approve --json
yolo approve r-<id>
yolo approve r-<id> --deny --note "use the review state instead"
```

`approve --json` lists the request with the exact command it covers. A plain `approve` is an Allow
once: the held call continues in place, runs one write, and the allowance is spent, so the same call
asks again. `--deny --note` ends the held call with the note in its output and writes nothing.

To see the result, run `"$fixture_bin" inspect --state-dir "$state_dir"`: the write log has one entry
per approved write and none for a refused, predicted or denied call. The host audit log names each
call by source and never holds the synthetic credential.

For the signing executor, select `fixture-cli-signed` (source `local-tasks-signed`) the same way. A
read prints the item and then `signed:<hex>`, the HMAC-SHA256 of the canonical argv under the
private signing key, which stays on the host and never reaches the classifier or the jail.

## Select a synthetic failure and stop

The host can select the service's fixed synthetic `lookup-failure`, `redirect`, `credential-echo`, or
`oversize` response scenario. The selector is a host-only control; it cannot be supplied by a brokerable
client as an endpoint or credential redirect.

```bash
"$fixture_bin" scenario --state-dir "$state_dir" lookup-failure
"$fixture_bin" inspect --state-dir "$state_dir"
"$fixture_bin" scenario --state-dir "$state_dir" none
"$fixture_bin" reset --state-dir "$state_dir"
"$fixture_bin" stop --state-dir "$state_dir"
rm -rf -- "$state_dir"
```

Run `stop` for the corresponding state directory before removing that private directory. It asks that
fixture listener to shut itself down; it does not signal a PID read from fixture state. A second
fixture run has its own listener, state, and synthetic credentials.
