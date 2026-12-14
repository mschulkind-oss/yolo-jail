# Renewable OpenAI subscription access for host daemons

A host daemon can borrow the machine's existing OpenAI subscription sign-in without
installing or signing into Codex, reading credential files, or receiving refresh tokens.
This is an environment capability of an explicitly granted `yolo host` launch, not a
new login store. It uses the same canonical OpenAI broker state and refresh lock as Pi.

## Supported consumer interface

On the host, select the subscription pack once in your user config, if it is not already selected:

```sh
yolo pack add codex-auth
yolo config check
```

Launch the consumer with an explicit provider grant:

```sh
yolo host --credentials-only --with-credentials openai-codex -- tokenbadger
```

`codex-auth` installs no agent. Its provider identity is `openai-codex`; `codex` is
the profile alias, not the spelling of this grant. The grant does not select a
profile or start an agent. `--with-credentials all` grants all configured authentication
sources through their supported native mechanisms: configured API keys still reach the
child as environment values, and configured `openai-codex` supplies renewable access-token
acquisition. This applies to ordinary `yolo host --with-credentials all -- <command>`
execution too; `--credentials-only` only skips environment preparation. Sources configured
later are included on the next launch. Use explicit source names for narrower access.
The historical `all,openai-codex` spelling is accepted and deduplicated, but is redundant.

`yolo host env` only serializes environment values. It starts no broker and cannot provide
a renewable capability to an eval'ing shell. Launch the consumer with `yolo host` instead.

Inside that process or its children, run:

```sh
yolo openai-auth token
```

On success, stdout contains exactly one sensitive JSON object with these fields:

| Field | Type | Meaning |
| --- | --- | --- |
| `access_token` | string | Short-lived bearer credential; keep only in memory. |
| `token_type` | string | `Bearer`. |
| `expires_at` | integer | Absolute expiry, Unix epoch **milliseconds**, not seconds. |
| `account_id` | string | Subscription account identity, for the appropriate account header. |

Use `Authorization: Bearer <access_token>` and, where the subscription endpoint
requires it, `ChatGPT-Account-Id: <account_id>`. This grants subscription access,
not a platform API key or permission to use otherwise unsupported endpoints.
No refresh token, ID token, refresh-generation marker, or credential file path is
returned. Token values must not be copied into command arguments, logs, audit
records, or persistent caches. Capture the helper's stdout through a pipe, not a
shell command that echoes or records the result.

## Renewal and errors

1. Acquire on startup using the public helper above; parse JSON only on exit 0.
2. Keep the access token and expiry in memory. Acquire again before expiry
   (for example, within five minutes), or after an unauthorized response.
3. Each acquisition asks the canonical broker for a current access-only view.
   A sufficiently fresh token is reused. A due token is refreshed under the same
   cross-process lock as Pi's broker; simultaneous consumers do not rotate the
   single-use refresh token independently.
4. After renewal, replace the in-memory token and expiry. A repeated call can
   return the same token; it does not force rotation merely because an upstream
   endpoint rejected a request. Bound retries and report persistent failures.

Exit 0 means one JSON result. Exit 1 means no usable token/capability, a broker
failure, missing account metadata, or an unavailable sign-in. Exit 2 means a usage
error. Failure stdout is empty; stderr gives a safe next step. The helper never
starts interactive login. Check `yolo openai-auth status` on the host and restore
the existing shared OpenAI subscription sign-in through Pi if required. No
standalone Codex login is needed. Restart a launch whose broker has ended.

## Authority and lifetime

The host launch starts its own broker process with `--access-only`, using the
existing canonical state directory and refresh lock. Both sockets of that daemon
accept only `ping` and `token` with the access view. They reject `login`, `import`,
`logout`, `status`, Codex views, and native refresh operations. The consumer never
receives the private operator socket of a more privileged broker.

Only `YOLO_OPENAI_ACCESS_SOCKET`, a socket pointer rather than a token, is added to
the child's environment. `yolo openai-auth token` uses that restricted socket and
reads no credential file. The capability is inherited by the daemon's children.
A fresh `yolo host` launch clears an inherited pointer and needs its own explicit
grant. The broker ends with the original consumer process and removes its sockets;
a refresh already in flight can finish safely. No background agent or login is
started, and the launch prints the access capability by name, never its values.

This is an unconfined host path: mode-0600 Unix sockets exclude other users, not
host processes already running as the same user. The explicit grant is a launch
contract, not a sandbox against that user, who already owns the credential store.
The supported consumer API does not require or authorize credential-file reads.
Claude and Copilot have declared brokers for their native agent routes, but no supported
access-token-only interface for arbitrary host daemons. This grant does not export their
credential stores or add such an interface. Jail grants still use their declared in-jail
service routes; this host daemon capability is not published by a jail grant.

## Implementation and verification

- `internal/cli/hostopenaitoken.go`: explicit host grant and launch-owned lifecycle.
- `internal/openauthclient/token.go`: public JSON interface and secret-safe failures.
- `internal/openaiauthdaemon/handler.go`: restricted access-only action/view gate.
- `internal/cli/openaiauthtoken_test.go`: real daemon/public CLI, synthetic canonical
  sign-in with no Codex files, cached acquisition, expiry-driven renewal,
  cross-broker concurrency, denied operations, and secret-free diagnostics.
- `internal/cli/hostopenaitoken_test.go`: public host launch grants, inherited
  capability clearing, and refusal without a capability.

These tests use synthetic credentials and a local fake OAuth endpoint. They do not
claim a live Tokenbadger deployment or a live OpenAI API verification.
