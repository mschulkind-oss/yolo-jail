# Local CLI broker fixture pack

An independently loadable fixture pack for the call-broker mechanism. It declares two CLI
loopholes over the synthetic service in [`tools/broker-fixture`](../../../tools/broker-fixture):

- `fixture-cli`: core runs the host `fixturectl` program (the fixture's own client).
- `fixture-cli-signed`: a pack executor, `signer`, receives the canonical call as JSON on stdin,
  signs the argv with the per-run synthetic signing key, and runs the same call.

Both use the pack's `classifier`. The `classifier` and `signer` scripts are two-line wrappers that
exec `tools/broker-fixture` beside them; the test harness builds that binary from source and
delivers it into a staged copy of this pack, so no binary is committed. The classifier takes the
argv without the program name (`get ITEM`, `update ITEM STATE`, `whoami`) and refuses any option
or host path.

[`fixture-cases.v1.json`](fixture-cases.v1.json) are conformance cases (`yolo pack conformance
--root alpha <pack>`); `integration/packbroker_test.go` drives the same pack through the real
daemon, front, approvals and audit.
