# Local HTTP broker fixture pack

An independently loadable fixture pack for the call-broker mechanism's HTTP front, over the finite
`/graphql` service in [`tools/broker-fixture`](../../../tools/broker-fixture). It declares two HTTP
loopholes:

- `fixture-http`: core's HTTP executor, which dials an HTTPS DNS origin.
- `fixture-signed-call`: names a custom pack executor, `signer`, which core refuses to run for an
  HTTP front (there is no approved HTTP signer protocol), so the program exits 70 if it ever starts. [`executor-input.v1.json`](loopholes/fixture-signed-call/executor-input.v1.json)
  stays `pending` for that reason; the signing executor that does run is `fixture-cli-signed` in the CLI pack.

The classifier is a wrapper around `tools/broker-fixture classify http`, delivered by the test
harness. It selects the named operation of a multi-operation document, classifies a query as
reads, a mutation as one write per `updateWorkItem` field, and refuses unknown fields,
subscriptions and ambiguous documents.

The fixture service is plain loopback HTTP, so core's HTTPS-only executor cannot reach it. The
host-selected `lookup-failure`, `redirect`, `credential-echo` and `oversize` scenarios are
therefore proven only against the service itself (`tools/broker-fixture` tests); proving them
through core waits on the real HTTP client work in
[`pack-brokers-http-plan.md`](../../../docs/design/pack-brokers-http-plan.md).
