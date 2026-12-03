---
status: current
stage: DECIDED
next: "When the credential-view measures pass (docs/plans/runbooks/claude-credential-view-measures.md, Parts A to D and H), make the view the default for yolo host -- claude, notch-convergence.md row 31; the view itself is built behind YOLO_CLAUDE_CREDENTIAL_VIEW=1 (CL-D27, CL-D28)"
verified: 2026-09-23
verified_commit: 7ad8358c
covers:
  - internal/oauthterminator/
  - internal/oauthbroker/
  - internal/broker/brokerlifecycle.go
  - internal/cli/check/reporter.go
  - internal/loopholes/runtime.go
  - internal/entrypoint/catrust.go
  - internal/entrypoint/packhooks.go
  - internal/cli/run/loopholesruntime.go
  - internal/cli/run/jaildaemondecline.go
  - internal/cli/run/loopholeinert.go
  - internal/cli/run/assemble_parts.go
  - packs/claude-auth/loopholes/claude-oauth-broker/
  - packs/claude/pack.json
  - internal/claudeview/
  - internal/cli/run/claudecredentialview.go
  - internal/cli/claudeauth.go
  - internal/cli/hostclaudeview.go
tags: [credentials, oauth, interception, broker, tls, claude, nested-jails]
summary: "What yolo interposes on for Claude OAuth and what it leaves alone: exactly one hostname is
  routed to loopback, exactly one grant on it is terminated, everything else on that host is proxied,
  and model traffic is never touched. How the broker's CA is minted in-process and why its private key
  never touches disk, and why a nested jail runs its own broker. Then the question the mechanism keeps
  provoking — why a credential FILE is involved at all — answered by enumerating every channel Claude
  Code 2.1.278 will accept a credential on and what each one cannot do."
---

# Claude OAuth interposition — one hostname, one grant, and why there is still a file

**Status:** verified 2026-09-23 against `7ad8358c`. [OQ-CI1](#OQ-CI1) was ruled on 2026-10-05: one
Claude login per machine, which `yolo host -- claude` joins through a credential view once the
view's measures pass. That is not built yet.

> **In short.** yolo interposes on **one hostname** (`platform.claude.com`), and on that hostname it
> terminates **one grant** (`grant_type=refresh_token`) and proxies everything else. Model traffic to
> `api.anthropic.com` is never intercepted, proxied or rewritten — there is no man-in-the-middle on
> inference, and there never was one. The credential still lives in a **file** because the vendor owns
> the storage: Claude Code will only re-read a rotating, refreshable credential from its own
> credentials store, every other channel it accepts carries a bare frozen string, and an environment
> variable is fixed at exec time. The broker exists because yolo moved that file out from under the
> vendor's own locks, and it is **host-side** for backend independence rather than for one-ness.

> [!IMPORTANT]
> **A second delivery exists behind a switch, and it is meant to replace everything below.** With
> `YOLO_CLAUDE_CREDENTIAL_VIEW` on, a launch installs none of the interception this doc describes
> and the host broker writes the workspace a **credential view** instead: the access token and
> its expiry, with no refresh token, so Claude never calls the token endpoint. It is off by default
> on every backend until its measures pass. What it changes is in
> [the credential view](#the-credential-view-behind-a-switch); the design is
> [`claude-login-without-interception.md`](../design/claude-login-without-interception.md), and the
> interception is deleted once its measures pass
> ([OQ-CL1](../design/claude-login-without-interception.md#11-decision-ledger)).

Two things make this doc necessary rather than a restatement. First, the mechanism reads far more
invasive than it is, and the scope is checkable in one command. Second, "why is a file involved?" has a
long answer that lives in the vendor binary, not in this tree.

| Component | Lives in |
| :--- | :--- |
| The interception declaration | `packs/claude-auth/loopholes/claude-oauth-broker/loophole.toml` (`intercepts`, `broker_ip`, `ca_cert`, `state_files`) |
| `--add-host` emission, state-file mounts, the CA env var | `internal/loopholes/runtime.go` (`runtimeArgsWith`) |
| The in-jail TLS terminator | `internal/oauthterminator` (`makeHandler`, `IsRefreshGrant`, `Refresh`, `ProxyUpstream`) |
| The host daemon: refresh, proxy, mirror | `internal/oauthbroker` (`DoRefresh`, `DoProxy`, `maybePropagateTokenResponse`) |
| The broker's CA and leaf: mint, serialization, legacy sweep | `internal/oauthbroker` (`EnsureCAAndLeaf`, `withCertLock`, `caAndLeafAreCurrent`) |
| The failed-spawn warning | `internal/broker` (`BrokerSpawn`, `reportFailedSpawn`, `brokerWaitForSocketUntil`) |
| `yolo check`'s `[SKIP]` level | `internal/cli/check` (`reporter.skip`, `reporter.hostFact`) |
| The shared-credentials symlink | `internal/entrypoint/packhooks.go` (`linkSharedCredential`); `packs/claude/pack.json` |
| The OpenSSL-family CA bundle | `internal/entrypoint/catrust.go` (`applyCATrust`), `shell.go`; the host half in `internal/cli/run/hostcatrust.go` |
| Backend scope | `internal/loopholes/runtime.go` (`admitsJailSideEffects`); `internal/cli/run` (`startLoopholes`, `promisedEndpointIsUnpublishable`, `jaildaemondecline.go`) |

**Reads with:** [`agent-credentials.md`](agent-credentials.md) — the enumeration of every credential
channel across the jail boundary, of which this is one; it owns the broker's *rulings*, the 90/300
threshold defect and the per-backend credential table. This doc owns what is and is not on the wire.
This doc does not re-derive those; it records the *interposition surface*, the channel enumeration
behind "why a file", and, under [Why it's this way](#why-its-this-way), the three protections an
interception jail relies on, why the background refresh loop stays, and what is still unmeasured.
[`loophole-transport.md`](loophole-transport.md) owns the endpoint file, the front and the wire format.

**Every vendor fact below is measured against Claude Code 2.1.278** and is marked where it appears.
Vendor internals are not a contract; a minor release can move any of them, and the byte offsets are
given so a re-measurement is cheap rather than as a claim that they are stable.

---

## What is intercepted, and what is not

**Model traffic is never intercepted.** Claude Code's inference endpoint is
`BASE_API_URL:"https://api.anthropic.com"` (2.1.278, bundle offset 189496381), and nothing in yolo
touches that hostname: no `--add-host`, no `/etc/hosts` entry, no proxy. Measured in this jail on
2026-09-21, `api.anthropic.com` resolves to the real internet (`160.79.104.10`), as do `claude.ai`,
`claude.com` and `console.anthropic.com`. The broker's effect on model calls is entirely indirect — it
keeps the access token in the credentials file fresh and un-burnt, and Claude reads the bearer from
that file itself.

yolo declares exactly **one** interception, and it is checkable in one command:

```console
$ rg -n '"intercepts"' packs/ internal/ --glob '!*_test.go'
```

That returns the manifest declaration at
[`intercepts` in `loophole.toml`](../../packs/claude-auth/loopholes/claude-oauth-broker/loophole.toml) —
`intercepts = [{ host = "platform.claude.com" }]`, a one-element list — plus the schema key at
[`keys.go:30`](../../internal/loopholedecl/keys.go). No other shipped loophole manifest declares the
key at all. The routing is emitted from that list alone, with the manifest's `broker_ip`
(`127.0.0.1`):

```go
// internal/loopholes/runtime.go:328-330
for _, intercept := range m.Intercepts {
    args = append(args, "--add-host", intercept.Host+":"+m.BrokerIP)
}
```

Live, in this jail: `/etc/hosts` carries `127.0.0.1 platform.claude.com` plus the ordinary
`localhost`/`host.containers.internal` lines and nothing else, and `getaddrinfo` confirms
`platform.claude.com -> 127.0.0.1` while the four hostnames above go to the internet.

> [!NOTE]
> **State the scope as a declaration count, not as a string absence.** The literal text
> `api.anthropic.com` *does* occur in this tree — in comments
> ([`packs/claude/derive.lua:167`](../../packs/claude/derive.lua)) and in test fixtures — so
> "it appears nowhere" is false and will drift further. The load-bearing and re-verifiable claim is
> the one above: **one `intercepts` entry, for `platform.claude.com`**, and the OAuth token endpoint
> is the only credential hop on that host.

The vendor speaks to four hostnames, and yolo interposes on one of them. From the same constants block
(2.1.278, offset 189496381): `api.anthropic.com` carries inference plus
`/api/oauth/claude_cli/create_api_key`, `/api/oauth/claude_cli/roles` and the WebFetch domain-info
lookup; `claude.com` carries the subscription authorize URL; `claude.ai` is the origin;
`platform.claude.com` carries `TOKEN_URL`, the console authorize URL and the manual redirect
callback. Only the last is routed to loopback.

**Interception is DNS-wide; service is port-443-only.** The terminator binds one port —
`host` defaults to `127.0.0.1` and `port` to `443`
([`oauthterminatorcmd.go:36-37`](../../internal/oauthterminator/oauthterminatorcmd.go)) — so plain
HTTP to the intercepted name is a hard connection refusal inside a jail rather than a pass-through.
Measured 2026-09-21: `curl http://platform.claude.com/robots.txt` fails with
`Failed to connect to platform.claude.com:80`, and `ss -ltn` shows a single listener on
`127.0.0.1:443` for this loophole.

## What is terminated, and what is proxied

Within that one host, the split is one grant wide. The terminator classifies, then dispatches:

```go
// internal/oauthterminator/oauthterminatorcmd.go:109-110
isToken := r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/oauth/token")
isRefresh := isToken && IsRefreshGrant(body)
```

`isRefresh` takes `Refresh(hostEndpoint)`; everything else takes
`ProxyUpstream(hostEndpoint, r.Method, r.URL.RequestURI(), flattenHeaders(r.Header), body)`
(`oauthterminatorcmd.go:120-127`).
[`IsRefreshGrant`](../../internal/oauthterminator/handler.go) (`handler.go:13-31`) returns true only
for a JSON **object** whose `grant_type` is exactly `"refresh_token"`; its docstring names the excluded
cases — *"Anything else (authorization_code from /login, unparseable, empty) is proxied untouched."*

**The refresh branch forwards one field, and spends nothing the caller sent.** Since 2026-09-28
`Refresh` sends one frame carrying the refresh token Claude presented, and nothing else of the body
(`PresentedRefreshToken`, `Refresh` in
[`handler.go`](../../internal/oauthterminator/handler.go)). The broker uses that token only to
**authenticate the caller** (`DoRefreshAsCaller`, [`refresh.go`](../../internal/oauthbroker/refresh.go)):
under the refresh `flock` it must be the shared file's current refresh token, or one of the last few
the broker replaced, or the caller gets `401 caller_unauthenticated`. The refresh itself is still made
from the shared file (`doRefreshLocked` reads the token out of it), so a jail still cannot spend a stale
one — the token it presents is compared, never sent upstream. The check exists because the terminator's
`127.0.0.1:443` is reachable from outside the jail wherever the jail shares a loopback
([notch convergence §2.3](../plans/notch-convergence.md#23-the-fix-every-service-authenticates-its-caller-at-every-notch)).
A frame with no presented-token field comes from a terminator older than the check, in a jail still
running the binaries it booted with, and is served as before, so a host upgrade logs no running jail
out.

**The proxy branch makes no outbound connection from the jail.** `ProxyUpstream`
(`handler.go:45-103`) builds a `{action:"proxy", method, path, headers, body_b64}` frame and hands it
to `AskHostBroker`, which dials **this jail's endpoint file** —
`svcendpoint.Dial(endpointPath, 30*time.Second)`
([`client.go:62-63`](../../internal/oauthterminator/client.go)) at the path named by
`BrokerEndpointEnv` (`client.go:41`; live value
`YOLO_SERVICE_CLAUDE_OAUTH_BROKER_ENDPOINT=/run/yolo-services/claude-oauth-broker.endpoint`). Egress
happens host-side: the daemon routes `action=proxy` to `DoProxy`
([`handler.go:102-111`](../../internal/oauthbroker/handler.go)), which builds the destination as

```go
// internal/oauthbroker/http.go:141
url := "https://" + UpstreamHost + path
```

with `UpstreamHost` a constant — `platform.claude.com`
([`oauthbroker.go:39`](../../internal/oauthbroker/oauthbroker.go)). Headers are forwarded minus
`hopByHop` (`http.go:40-44`), `Accept-Encoding` is forced to `identity` (`:175`), the caller's UA is
preserved or replaced with `yolo-jail-oauth-broker` (`:144-155`, and `:29-35` for why a generic UA is
refused by Cloudflare), and the reply returns as `{status, headers, body_b64}`. On the way back out the
terminator drops `Content-Length`, writes header names verbatim and adds `Connection: close`
(`oauthterminatorcmd.go:144-167`).

> [!WARNING]
> **The listener is not name-scoped; the destination is fixed.** The terminator inspects neither SNI
> nor `Host` — anything that completes TLS on `127.0.0.1:443` is proxied to `platform.claude.com`.
> Measured 2026-09-21 from this jail: `curl https://localhost/robots.txt` returned HTTP 200 with
> platform.claude.com's robots.txt (the leaf's SAN includes `localhost` —
> [`cert.go:258-264`](../../internal/oauthbroker/cert.go)), and adding `-H 'Host: example.com'`
> returned the same bytes. So the loophole README's *"terminates TLS for `platform.claude.com`"*
> ([`README.md:35-36`](../../packs/claude-auth/loopholes/claude-oauth-broker/README.md)) describes an
> intent, not a check: `intercepts` is a DNS-routing declaration and nothing enforces it at the
> listener. The upside is the shape this gives — a **fixed single-host egress**, not an open proxy.
> The `Host` header cannot redirect it: net/http moves `Host` out of `r.Header`, and `hopByHop`
> strips `host` anyway (`http.go:41`).

### How the handshake is trusted

Interception only works because the jail trusts a yolo-minted leaf, and that trust arrives through two
independent paths.

- **The anchor crosses as a narrowed per-file mount.** The manifest declares
  `ca_cert = "{state}/ca.crt"` and
  `state_files = ["ca.crt", "server.crt", "server.key"]`; `runtime.go:341-358` emits one
  `-v <src>:/var/lib/yolo-jail/loopholes/<name>/<rel>:ro` per declared file and `:366-386` collects
  the CA path. The CA's **private** key never crosses, because it never exists on disk at all — see
  [the broker's CA](#the-brokers-ca-minting-rotation-and-a-nested-host). Verified live: that directory holds `ca.crt`, `server.crt` and `server.key` (mode `0600`) and
  nothing else. The served leaf is `CN=platform.claude.com` with
  `SAN DNS:platform.claude.com, DNS:localhost`, issued by
  `O=yolo-jail, OU=local, CN=yolo-jail-claude-oauth-broker`.
- **Node/Bun clients** get it through `NODE_EXTRA_CA_CERTS` on the container argv
  (`runtime.go:419-421`). The vendor really reads it: 2.1.278's `node:tls` compat layer (offset
  22158845) does `if (process.env.NODE_EXTRA_CA_CERTS) { let extra = cacheExtraCACertificates(); … }`
  and pushes the result onto its bundled roots — which is why `axios/1.15.2` completes a handshake
  against a self-signed leaf.
- **The OpenSSL family** gets a concatenated bundle. The `generate_ca_bundle` boot step
  ([`catrust.go`](../../internal/entrypoint/catrust.go), `applyCATrust`) joins the image baseline
  `$SSL_CERT_FILE` (nixpkgs cacert), the host's CAs the launcher handed over, and every
  de-duplicated `NODE_EXTRA_CA_CERTS` path into `$HOME/.yolo-ca-bundle.crt`, and exports the five
  bundle variables at it before any child spawns, unless the user's env layers name a bundle of
  their own; `.bashrc` sources the same decision. The file is per-workspace state, bound from the
  workspace ([`assemble_parts.go`](../../internal/cli/run/assemble_parts.go)). See
  [PS-D16](../design/provisioner-sets.md#PS-D16).

> [!NOTE]
> **`NODE_EXTRA_CA_CERTS` is a single path, not a list.** The loophole launcher still joins several
> CA paths with `os.PathListSeparator` (`internal/loopholes/runtime.go`), and Claude Code treats the
> whole value as one filename (2.1.278's `maybeWarnAboutExtraCACerts`, offset 22159500). Since
> [PS-D16](../design/provisioner-sets.md#PS-D16) the jail's boot reads that list as input and points
> `NODE_EXTRA_CA_CERTS` at ONE file, `~/.config/yolo-extra-ca.pem`, holding every CA beyond the
> public roots, so a second loophole CA no longer drops both. A file the user's own
> `NODE_EXTRA_CA_CERTS` names is appended to it, never put in place of the loophole CAs.

Two further notes for a threat model. The anchor is read **once per process** —
`NODE_EXTRA_CA_CERTS` is in 2.1.278's startup-env list and `cacheExtraCACertificates` memoizes — so a
CA re-minted while Claude runs is not picked up until restart. And **DNS-plus-a-CA is not a stylistic
choice**: the vendor offers no supported way to repoint `TOKEN_URL`. `CLAUDE_CODE_CUSTOM_OAUTH_URL` is
checked against a hardcoded allowlist and a non-member throws
`CLAUDE_CODE_CUSTOM_OAUTH_URL is not an approved endpoint.` (offset 189498422), and the
`CLAUDE_LOCAL_OAUTH_*` variables only select a localhost dev config.

### The broker's CA: minting, rotation, and a nested host

The trust anchor every jail on a host installs is a CA the host-side broker mints for itself. Two
properties of that mint are load-bearing, and both are easy to undo by accident: it needs **no
external tool**, and it leaves **no CA private key** anywhere a process can read it back.

#### How the CA and leaf are minted

`EnsureCAAndLeaf` in `internal/oauthbroker` mints both halves **in-process with `crypto/x509`**. It
runs on every daemon start and on a hand-run `--init-ca` / `--force-init-ca`, and it is idempotent:
if the three files a jail mounts are present and no legacy CA key is (see
[below](#upgrade-and-rotation)), it returns without touching anything. Otherwise it generates the CA
key, self-signs the CA, generates the leaf key, signs the leaf with the CA, and writes three files —
`ca.crt`, `server.crt` (the leaf alone, no chain: the client holds the anchor out of band) and
`server.key`. The CA key is then dropped with the function's stack.

**Both keys are ECDSA P-256**, for two reasons. Every verifier in the picture accepts it — Node through
`NODE_EXTRA_CA_CERTS`, the OpenSSL-family clients through the jail's CA bundle, and Go's
`tls.LoadX509KeyPair` in the terminator. And it is fast: RSA keygen in Go has a tail long enough to
threaten the spawn deadline, and a slow mint surfaces as a daemon that did not bind its socket,
which reads as a lifecycle bug rather than a crypto one.

The certificate shapes carry three deliberate details, each with a reason that outlives the values:

- **The leaf's SAN set is the load-bearing part** — the intercepted hostname (what Claude asks for)
  and `localhost` (what a hand-run `curl` asks for). Modern clients ignore `CommonName`, so dropping
  either SAN breaks the handshake with a hostname mismatch and nothing else changes.
- **`NotBefore` is backdated**, because the verifier sits in a container that may be behind a
  podman-machine VM's clock, and a not-yet-valid certificate fails with an error that looks nothing
  like a clock problem. `internal/svcendpoint` backdates by the same slack for the same reason.
- **The lifetime is long and expiry buys nothing.** The pair is local, regenerable and reachable only
  from this machine's own jails, and an expired broker CA costs a debugging session that starts nowhere
  near a clock. Serials are random, so no counter file is needed, and the CA subject is kept
  byte-identical to what the retired `openssl` path emitted, so an upgraded host's CA looks like the
  one a human already learned.

**The two private keys are not in the same position, and the asymmetry is the design:**

| Key | On disk? | Why |
| :--- | :--- | :--- |
| The **CA** private key | **Never** | Nothing ever reads it back. It is the anchor every jail on the host trusts, so on disk it would be a standing authority to impersonate any hostname to every jail — the defect issue #33 was about |
| The **leaf** private key | **Yes, necessarily** | `server.key` is bind-mounted into the jail because `yolo-jaild oauth-terminator` — a different process in a different namespace — serves TLS with it. Keeping it off disk would mean the jail minting its own leaf, which is a redesign of the loophole, not a property of the mint |

`TestEnsureCAAndLeafKeepsTheCAPrivateKeyOffDisk` pins the first row, `TestNoOpensslInThisPackage`
pins the absence of any `openssl` exec in the package, and `TestOpensslAcceptsTheGoMintedChain` runs
`openssl verify` over a Go-minted chain wherever an `openssl` binary is present (it skips otherwise).

> [!WARNING]
> **Do not reuse this code for `internal/svcendpoint`, and do not make this CA that transport's trust
> anchor.** `svcendpoint` mints an ephemeral certificate whose key never leaves process memory and is
> never mounted anywhere — the property that stops a jail impersonating the listener. The broker's
> leaf key *is* mounted into every jail, so it cannot provide that property. `svcendpoint`'s own
> `mintCert` comment says the same from its side.

#### One mint at a time, and never a mixed trio

**A mixed trio must never exist** — a `ca.crt` from one mint beside a `server.crt`/`server.key` from
another. A launch binds the three files by inode, so a jail gets the mixture whole and its terminator
serves a leaf that chains to nothing: a TLS failure that presents nowhere near the state directory.

Ordering the three writes inside one function does not prevent that, because it says nothing about two
processes. So the whole mint runs under an **exclusive `flock` on `cert.lock`** in `BrokerDir()`, and
the currency check is re-run *inside* the lock: the loser of a race adopts the winner's complete trio
instead of minting a second one over it — the same shape `DoRefresh`'s in-lock cache check has. The
lock is a deliberate sibling of `refresh.lock`, keyed on the same `BrokerDir()`, so every broker
process in one home contends on the same inode however its socket is spelled. It is host-side
bookkeeping, outside the manifest's `state_files`, and never crosses into a jail. A lock that cannot be
taken is a **hard error**, never a reason to mint unlocked (`withCertLock`, the same stance as
`withRefreshLock`). `TestConcurrentEnsureCAAndLeafNeverLeavesAMixedTrio` pins it.

> [!WARNING]
> **The spawn flock in `internal/broker` is not the cert mutex, even though it happens to be held on
> the daemon path.** A hand-run `--init-ca` takes no socket lock at all, and a lock about socket
> ownership doing unasked duty as a cert mutex is exactly what `cert.lock` replaced. Do not remove
> `withCertLock` on the grounds that the daemon is already serialized.

Each file is written **atomically on its own** — a temp file in the same directory, `chmod`, then
`rename` — so a launch racing a re-mint binds either the old file or the new one, never a torn one. The
three renames are **not** atomic as a set. Minters are serialized by the lock, but a launch *reading*
the trio takes no lock, so a microseconds-wide window remains in which it could bind one new file
beside two old ones. Closing it would take a generation directory.

#### Upgrade and rotation

**An upgrading host re-mints.** The retired `openssl` path left four files behind — `ca.key`,
`ca.srl`, `leaf.cnf`, `server.csr` — and `ca.key` is the one that matters: it is the private key of the
anchor that host's jails already trust. `caAndLeafAreCurrent` treats a surviving `ca.key` as
**not current**, so the first run after an upgrade mints a fresh P-256 pair instead of keeping the old
RSA CA in service forever, and the four leftovers are **removed** rather than ignored. The sweep runs
*after* the three writes, so a failed mint leaves the old material intact and consistent. Without the
`ca.key` clause the port would retire the defect only on machines that never had it
(`TestEnsureCAAndLeafRetiresALegacyOpensslCAKey`).

**Rotation is safe for running jails.** `--force-init-ca` regenerates both halves together. Each of the
three files is bind-mounted **by inode**, so a running jail keeps the complete old trio it launched
with while the next launch binds a complete new one. What a running jail does *not* do is pick up the
new CA: Node reads `NODE_EXTRA_CA_CERTS` once per process, so the re-minted anchor takes effect for
Claude only at its next start (see [above](#how-the-handshake-is-trusted)).

#### Why the image still bakes openssl

`openssl` sits on the image's core package floor (`coreFloorNames` in `flake.nix`) although nothing in
`internal/oauthbroker` or `internal/svcendpoint` execs it any more. It was added when the broker minted
by shelling out to it, and it stays for **two other consumers**: `internal/macosuser` runs
`openssl rand` to mint the sandbox identity's password, and the generated `sha256sum` shim in
`internal/entrypoint` falls back to `openssl dgst`. Neither appears in the image's argv, so a closure
audit reads the entry as unused. It is not, and the `flake.nix` comment on the entry says so.

> [!WARNING]
> **An invisible dependency on a host tool is the failure class to watch for here.** When the broker
> shelled out to `openssl`, every launch whose *host was itself a jail* killed the singleton at
> startup — socket never bound, no endpoint file, and once the reachability witness became fatal a
> **refused** launch of the very nested jail `AGENTS.md` makes mandatory for verifying Go changes. On a
> real host `openssl` is simply always there, so the dependency hid for months. A host daemon
> must not assume the host has a general-purpose userland: a nested launch's host is a jail.

#### A nested jail runs its own broker

**A launcher that is itself inside a jail is an ordinary launcher.** It spawns the nested jail's own
broker, as every launch does since [`HD-R1`](../design/host-daemon-ownership.md#HD-R1), with the outer
jail playing "the host": that broker mints its own CA in the outer jail's `BrokerDir()`, the launch
mounts that trio into the nested jail, and publishes the endpoint. Nothing borrows the outer launcher's
broker, and nothing on the nested path is special-cased
([`OQ-2`](#oq-2)): the principle is that **nesting earns affordances, not exemptions**, because a jail
that behaves differently cannot test the thing it is nested inside. Where nesting genuinely forces a
difference the repo names it and keeps it small (`--userns=host`, `--net=host`; see `AGENTS.md`).

Measured 2026-09-18, not re-run for this stamp: a nested launch minted its own P-256 CA, mounted the
trio, and published `/run/yolo-services/claude-oauth-broker.endpoint`, and `openssl verify
-verify_hostname platform.claude.com` returned OK against the real mounted files. The record lives in
`promisedEndpointIsUnpublishable`'s doc comment in `internal/cli/run`.

So `promisedEndpointIsUnpublishable` withholds a host-scoped endpoint variable on **one** launch
shape only — Apple Container, which has no publisher for anything but the OpenAI service (see
[where the interposition exists](#where-the-interposition-exists-at-all)). It has no nested-jail arm,
and it reads no socket. `TestBrokerEnvEmittedInANestedJailWithNoSingleton` pins the nested case:
the variable is emitted whether or not a broker socket is present yet, which is the same treatment a
real host gets.

> [!WARNING]
> **Do not reintroduce a "nested launcher with no broker" gate.** It existed briefly as containment,
> and both of its justifications are spent — the mint needs no tool, and a nested launcher has CA state
> of its own. A gate keyed on nesting would also make "no Claude auth in a nested jail" permanent by
> design.

#### A failed spawn reports itself

`BrokerSpawn` in `internal/broker` waits for the new daemon's socket with `brokerWaitForSocketUntil`, which
tells a **dead** child from a **slow** one in milliseconds and returns whether the socket appeared.
When it did not, `reportFailedSpawn` prints a warning into the launch output naming the loophole, the
fault class, the socket path it expected and the log that holds the reason. The two classes send the
reader to different places: an exit means the log's tail *is* the reason, while a timeout means the
process is alive and stuck and the log may hold nothing.

The warning is **deliberately not fatal**, and `BrokerSpawn`'s return value is unchanged. A jail
without Claude auth is degraded, not unlaunchable, and the reachability witness is already the gate
that refuses (see [`loopback-tls-reachability.md`](loopback-tls-reachability.md#which-fault-classes-escalate)).
This line is the diagnostic that names *why* that gate is about to fire, emitted at the moment the
fact is known. `TestBrokerSpawnWarnsOnDeadChild`, `TestBrokerSpawnWarnsOnBindTimeout` and
`TestRealDepsDeliversTheFailedSpawnWarning` pin it, the last through the production `Deps`.

> [!WARNING]
> **The daemon's own log has no reader.** Nothing in the tree parses a
> `host-service-<name>.log`; `yolo check` and the broker's self-check only tell a human to tail it.
> That is why the spawn warning has to be printed where the launch is watched. A detector whose answer
> is discarded is how a broker that died at every nested start stayed invisible for months.

#### `yolo check` does not count a skip as a pass

**A check that did not look must not be counted as a pass** ([`OQ-3`](#oq-3)). Inside a jail,
several `yolo check` sections step aside because the area they probe is the host's — loopholes, the
image, host-service liveness, device nodes and others — and each now reports that through
`reporter.skip`: a `[SKIP]` line with a note saying where to check instead, counted in its own bucket,
**excluded from the pass tally**, and recorded in `--format json`. The summary shows the skip count only
when it is non-zero, so a host run, where nothing skips, reads as it always did. A skip never touches
the exit code, which is decided by failures alone.

`reporter.hostFact` covers the opposite direction: a section that would otherwise grade an invisible
host fact as `[FAIL]` — the NVIDIA and AMD GPU checks — and tell an in-jail reader their setup is broken
when it is merely not visible from there. It is the same `[SKIP]` badge with a mandatory "where to
check" note, because the reader's action is the same in both cases: none. `skiplevel_test.go` pins the
level, and `TestNoSectionReportsASkippedAreaAsAPass` scans every section file for an "I did not look"
message still routed through `r.ok`.

> [!NOTE]
> **The broker section's own grade is unchanged.** Run on a host, a dead broker daemon is still an
> `r.warn` (*"loophole claude-oauth-broker: daemon not running"*), not a failure. The skip level is
> about what an in-jail run claims to have checked, and it does not license probing host loopholes
> from inside a jail.

### The `/login` flow is not terminated — it is the enrollment path

A login spans four hosts and only one is intercepted. The authorize hop goes to
`CLAUDE_AI_AUTHORIZE_URL` on `claude.com` for a subscription login (2.1.278, offset 192044025) —
unintercepted, not even in `/etc/hosts`. The **token exchange** posts
`{grant_type:"authorization_code", code, redirect_uri, client_id, code_verifier, state}` to
`TOKEN_URL` (offset 192044595), which *is* intercepted — and `IsRefreshGrant` returns false for it,
so it is **proxied**. Measured twice in one jail's terminator log, 2026-08-05 and 2026-09-04, both as
`POST /v1/oauth/token body_len=325 is_refresh=false ua='axios/1.15.2'` → `-> 200 body_len=695`. The
tail (`create_api_key`, `roles`) is on `api.anthropic.com` and unintercepted.

That proxied 200 is what **seeds** the shared credentials file. `maybePropagateTokenResponse`
(`oauthbroker/handler.go:177-197`) gates on `POST`, the `/v1/oauth/token` path prefix, no `{error}`,
status 200, the Claude Code client id (`:194-196`; the constant at `oauthbroker.go:41` is byte-identical
to the vendor's `CLIENT_ID`) and inference scopes (`:221-229`), then `propagate` (`:241-263`) writes
under the same `flock` a refresh takes. Both logins are visible host-side as
`proxy mirror: wrote shared creds` — the 2026-08-05 line records the first-ever seeding
(`rt (none) -> …`). So `/login` is not merely tolerated by the interception; it is how a machine
enrolls, and the 2026-09-04 pair shows the intended recovery end to end: a refresh fails with
`invalid_grant`, a human re-runs `/login`, the authorization-code exchange is proxied, and the mirror
re-seeds the shared file.

One consequence for anyone debugging a jail login: the browser hop **cannot close inside a jail**. The
vendor's `redirect_uri` is `http://localhost:${port}/callback`, which names the *jail's* loopback — a
host browser in the default bridge mode cannot reach it — so a jail login must take the manual-paste
path through `platform.claude.com/oauth/code/callback` in the human's host browser, where `/etc/hosts`
is unmodified and nothing is intercepted.

### The documentation collision

`platform.claude.com` serves both the token endpoint and the public docs site, so yolo cannot
intercept the credential hop without interposing on ordinary doc reads. This is routine, not exotic —
the vendor bundle points Claude at `platform.claude.com/llms.txt` and several `/docs/en/…` pages. One
jail's terminator log has `GET /docs/en/agent-sdk/overview` and siblings proxied at 200 with the
WebFetch UA (`Claude-User (claude-code/2.1.220; …)`), and a live `curl
https://platform.claude.com/robots.txt` on 2026-09-21 returned 200 with genuine Cloudflare response
headers. Four consequences, each measured or code-certain:

- **Doc fetches are logged by path**, jail-side and host-side, and the host line carries a
  host-asserted `jail_id`.
- **They are coupled to broker health.** When the front was down, `GET /api/oauth/whoami` returned
  `502` with `proxy failed: relay unreachable` (jail log, 2026-08-17) — a dead front breaks unrelated
  reads of that host.
- **Whole bodies are base64'd through a framed exchange** with a 30s deadline on each side
  (`client.go:93`, `http.go:22-27`). A ~300 KB doc fetch is fine; the ceiling is real.
- **Duplicate response headers collapse to the last value** (`http.go:190-194`, which names multiple
  `Set-Cookie` explicitly), so a cookie-driven flow on that host would break in a way a single
  robots.txt fetch cannot reveal.

Non-Claude clients are caught too: the same log has `GET /v2/` probes with
`ua='containers/5.39.2 (github.com/containers/image)'` — podman registry lookups against the
intercepted name, answered 404.

### Two fragilities in the split, and one missing check

> [!WARNING]
> **`IsRefreshGrant` parses JSON only.** 2.1.278's first-party refresh sends JSON —
> `O={grant_type:"refresh_token",refresh_token:e,client_id:…}` with
> `headers:{"Content-Type":"application/json"}` (offset 192045344) — but the same binary already has a
> **form-encoded** refresh path for gateway auth (offset 192069853,
> `new URLSearchParams({grant_type:"refresh_token",…})` with `application/x-www-form-urlencoded`). If
> the first-party refresh ever switched encodings, `IsRefreshGrant` returns false, the grant is
> **proxied**, and the jail's own refresh token goes upstream unserialized — the exact race the
> loophole exists to prevent, with no error anywhere. The proxy mirror would still write the result,
> so it would half-work.

The path test is a **prefix** and not an equality (`oauthterminatorcmd.go:109`), so
`/v1/oauth/tokenfoo` also counts as the token endpoint. Harmless today; worth knowing it is not a
match on the endpoint.

> [!WARNING]
> **The refresh endpoint authenticates by refresh-token match, and the proxy endpoint not at all.**
> Until 2026-09-28 the presented token was discarded and any process that reached `127.0.0.1:443` —
> in the jail, or on the host itself wherever the jail shares its loopback — could POST
> `{"grant_type":"refresh_token"}` and receive the machine-wide `access_token` **and**
> `refresh_token`. Now a refresh is answered only for a caller presenting the shared file's current
> refresh token or one the broker just replaced, so a caller must already be able to read the file.
> Inside the jail that is no barrier (the agent runs as UID 0 and `~/.claude/.credentials.json` is a
> live symlink to the shared file); outside it, it is the whole difference. **The proxy branch is
> still unauthenticated**: Claude's `/login` exchange carries no secret the jail holds and a stranger
> does not, so a caller that reaches the port can complete its own login and have the proxy mirror
> write it to the shared file. That residual is recorded against
> [OQ-NC2](../plans/notch-convergence.md#7-decision-ledger), the terminator on a shared namespace, which is the
> only place a stranger reaches the port.

## Why there is a file on disk at all

This is the question the mechanism keeps provoking, and the short answer is that **the vendor owns the
storage**. Claude Code will accept a credential on several channels, but the credential yolo needs to
share is a *rotating* one, and an environment variable is fixed at exec time. The table below is every
channel 2.1.278 will take a credential on, and what each one cannot do.

| Channel (2.1.278) | What it carries | Why it cannot be yolo's channel |
| :--- | :--- | :--- |
| `.credentials.json` — the credentials store | `accessToken`, `refreshToken`, `expiresAt`, `scopes` | Nothing: **this is the one.** It is re-read after an external change, and the check follows a symlink |
| `CLAUDE_CODE_OAUTH_TOKEN` | one static access token, `refreshToken:null` | Frozen at exec, and it **vetoes** the file's rotation for that session |
| `CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR` and its three siblings | one string, read once | An inherited descriptor is drained to EOF, the read is memoized, and the variable is then deleted |
| `/home/claude/.claude/remote/.oauth_token` | one string | Anthropic's own remote-runner handoff, read through the same memo; its rotation story is process replacement |
| `CLAUDE_BG_AUTH_SNAPSHOT_PATH` | one credential snapshot | Consumed once and `unlink`ed; and it **refuses a symlink** unless the session is host-managed |
| SDK control protocol (`oauth_token_refresh`) | a fresh access token, on demand | The only genuine in-process rotation channel — and it requires yolo to *become* the agent host |
| `CLAUDE_CODE_HOST_CREDS_FILE` | an env map with expiry and writer liveness | The vendor's own host-owned rotating channel — **and it is still a file**; two blockers below |
| `apiKeyHelper` | a bare string, re-invoked on a TTL | It *does* rotate. The objection is **shape and precedence**, not rotation |
| `CLAUDE_CODE_OAUTH_REFRESH_TOKEN` | a refresh token, at `claude login` only | A **bootstrap** channel that terminates in the file |
| `ANTHROPIC_UNIX_SOCKET` + a placeholder token | no credential at all | Works, and is the rejected alternative — see [below](#the-rejected-alternative-no-credential-in-the-jail-at-all) |

Read down that column and two narrow claims survive, both of which hold:

1. **The credentials file is the only channel that re-delivers a credential to a plain interactive
   `claude`** — one that is not an SDK subprocess with a control-protocol host on stdio, and whose
   provider is not host-managed.
2. **The credentials store is the only channel that can carry a *refreshable* credential** —
   `accessToken` + `refreshToken` + `expiresAt` + `scopes` together. Every other channel carries a
   bare string, so the process holding it can be handed a replacement but can never mint one.

The mechanical confirmation is on the write path: the vendor **refuses to persist a credential it
cannot refresh**. `if(!e.refreshToken||!e.expiresAt) return i("tengu_oauth_tokens_inference_only",{}),
{success:!0}` (offset 192105507). So an injected static token can never bootstrap the shared file, no
matter how it arrives.

The detail worth the most is the one that answers the design question directly: **Anthropic, solving
exactly yolo's problem for its own host-managed sessions, also chose a file.**
`CLAUDE_CODE_HOST_CREDS_FILE` is rejected unless absolute, capped at 65536 bytes, refused for
group/other-readable mode or the wrong owner, schema'd as `{env, expiresAt, pid, procStart}`, and
re-read on a 401 through an installed refresh callback — a `0600`, uid-checked, expiry-stamped,
liveness-stamped **file**, with a re-read bolted onto 401. Two things block reusing it from a jail:
`isProcessRunning(pid)` plus a ±2s start-time match are evaluated in the **reader's** PID namespace,
so a host pid cannot be vouched for from inside a container; and it demands
`CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST`, which also strips the session's settings-level provider
routing.

Three channels deserve their corrections spelled out, because each has been described wrongly:

- **`CLAUDE_CODE_OAUTH_TOKEN` does not merely fail to rotate — it actively vetoes rotation.** On a
  401, `Boolean(a.CLAUDE_CODE_OAUTH_TOKEN) && !…` makes the CLI *refuse* to adopt the stored
  credential: *"OAuth 401: keeping the user-supplied CLAUDE_CODE_OAUTH_TOKEN instead of adopting the
  stored credential. Mint a fresh token with `claude setup-token` and restart with it, or unset the
  variable and run /login."* A jail launched with that variable would ignore every refresh the broker
  writes, and the only exit is a process restart. The vendor even warns about it at `/login` time.
- **`apiKeyHelper` rotates.** Its invocation is TTL-cached per host with JWT-expiry awareness, and its
  output becomes a **bearer**, not only an api-key header. So "it cannot carry a rotating credential"
  is wrong. The real objection is that a helper returns a bare string — no `refreshToken`,
  `expiresAt` or `scopes` travel with it and nothing persists it — and that naming one changes which
  auth source **wins**, routing the session around the claude.ai OAuth branch entirely. A helper can
  keep a jail's bearer fresh only by taking the session off the stored credential, which is the thing
  yolo is sharing. One experiment is unrun and would settle whether that door is really closed:
  whether a helper-supplied claude.ai access token is accepted on `/v1/messages`, since the OAuth
  branch pairs the bearer with `anthropic-beta: oauth-2025-04-20` and the helper branch does not.
- **The FD channel degenerates into a file by design.** Having drained the descriptor, the vendor
  *persists* the value to a well-known path for children — *"Persisted ${r} to ${e} for subprocess
  access"*. The vendor's own answer to "the child needs this too" is a file.

### The SDK control protocol — the one genuine alternative, and what it costs

There *is* an in-process rotation channel, and it is out of reach for a plain jail. It is gated on
`Boolean(a.CLAUDE_CODE_SDK_HAS_OAUTH_REFRESH) && pio.has(a.CLAUDE_CODE_ENTRYPOINT ?? "")` where `pio`
is `new Set(["claude-desktop","local-agent","claude-vscode"])` (offset 192081833). The variable is set
by the SDK host, not by a user, and the host must supply a `getOAuthToken` callback; delivery is a
`{subtype:"oauth_token_refresh"}` message on the stdio control channel, and the CLI installs the answer
by writing its own `process.env`. To use it, yolo would have to **become the agent host** — run
`claude` as an SDK subprocess speaking stream-json on stdio and claim one of three entrypoint
identities — instead of being the environment a normal interactive `claude` runs in. That is a
different product, and it would cost the interactive TUI.

### The rejected alternative: no credential in the jail at all

The sharpest answer to *"why don't we just proxy everything?"* is that **the vendor already built that
door.** `ANTHROPIC_UNIX_SOCKET` routes Anthropic API traffic over a unix socket
(`if(e.forAnthropicAPI){let i=a.ANTHROPIC_UNIX_SOCKET;if(i)return{...o,unix:i}}`, offset 190912537),
and the login-required check is satisfied by a literal placeholder — `var z_e="ssh-placeholder"`
(offset 190970207) — which the env scrubber deliberately passes to children. Such a session is
classed as host-managed. It needs **no TLS interception and no CA**: one unix socket, a placeholder
token, and zero credential bytes inside the jail.

It is recorded here as a **rejected alternative with a real cost**, not as something the vendor
forbids: every model request, streaming included, would traverse a host proxy that yolo would then own
and have to keep correct — which is precisely the man-in-the-middle on inference that today's design
does not have.

### Where the file actually is, and how Claude finds it

The canonical location is `CLAUDE_SECURESTORAGE_CONFIG_DIR ?? CLAUDE_CONFIG_DIR ?? ~/.claude`, joined
with `.credentials.json` (`function Wb()`, offset 191037919; `ev()` in 2.1.284, found by searching
`CLAUDE_SECURESTORAGE_CONFIG_DIR;`). An empty value falls back to `~/.claude`, and `~` is not
expanded.

**yolo sets `CLAUDE_SECURESTORAGE_CONFIG_DIR`, and only that one**
([CL-D22](../design/claude-login-without-interception.md#CL-D22), built by
[CL-D23](../design/claude-login-without-interception.md#CL-D23)). Every jail launch whose packs
link Claude's credential into the machine-scope directory, the claude pack's, sets it to that
directory under the jail home, on every backend: `/home/agent/.claude-shared-credentials` on podman
and Apple Container, the sandbox account's `~/.claude-shared-credentials` on `macos-user`. So Claude
opens the real shared file, and keeps both its locks beside it. A credential-view launch does not
set it, since Claude must read its view instead, and `yolo host` never does, since host Claude keeps
the user's own login. `CLAUDE_CONFIG_DIR` stays unset, so `~/.claude` is still Claude's config
directory.

The symlink is still there, and now nothing in Claude's store reads through it:
[`packs/claude/pack.toml`](../../packs/claude/pack.toml) declares `.claude` as
`{"kind":"state","scope":"workspace"}` and `.claude-shared-credentials` as `scope: "machine"`,
joined by the `shared_credentials` hook, which `linkSharedCredential` in
[`internal/entrypoint`](../../internal/entrypoint/packhooks.go) renders as a **relative** symlink
(`filepath.Rel`, in the shared `linkIntoSharedDir`) into a directory the pack declared shared
(`declaresSharedDir`):
`~/.claude/.credentials.json -> ../.claude-shared-credentials/.credentials.json`. It keeps that old
path naming the one file ([CL-D24](../design/claude-login-without-interception.md#CL-D24)). The
broker's own default target is the same file under the global home
([`oauthbrokercmd.go:15-21`](../../internal/oauthbroker/oauthbrokercmd.go)).

The re-read that makes an external write visible is an **mtime sentinel** that resolves symlinks:
`let{mtimeMs:r}=await iE(lE(Wb(),".credentials.json")); if(r!==e.lastCredentialsMtimeMs) …` (offset
192110644), where `iE` is `fs/promises.stat` — not `lstat`. On a stat failure it falls back to
comparing the stored `accessToken`. The same sentinel existed in 2.1.143 under another minified
name and survived into 2.1.278 unchanged in substance. Claude re-reads the file through it on the
refresh path, immediately before its refresh `POST`, which is why the refresh token a jail presents
is the shared file's current one unless another refresher rotated it in between.

**The file's metadata is load-bearing, not only its tokens** (since Claude Code 2.1.200). A file
carrying only the token trio (`accessToken`, `refreshToken`, `expiresAt`) reads as *not logged in*
even when the tokens are valid; the subscription lives in `subscriptionType` and `rateLimitTier`.
It was A/B proven on 2.1.201 on 2026-07-03: the same trio failed alone and worked with `scopes`,
`subscriptionType` and `rateLimitTier` grafted on. Whether `scopes` alone is enough is untested,
since the three were grafted together. So no writer of the file may strip it to the trio: the
broker preserves every key the previous record carried across a refresh
([`entitlement_metadata_test.go`](../../internal/oauthbroker/entitlement_metadata_test.go) pins it).

> [!NOTE]
> **The 401 handler adopts the disk through two branches, not one.** In 2.1.143 its disk-adopting
> branch ran on every 401 and adopted whatever the disk had. In 2.1.278 there are **two**
> branches: the `CLAUDE_CODE_OAUTH_TOKEN`/FD disk-adoption block sits inside `if(!h?.refreshToken)`
> and therefore only fires for injected static tokens (telemetry
> `tengu_oauth_401_recovered_from_disk`), while a normal claude.ai login adopts disk through an
> `h.accessToken !== e` comparison instead (`tengu_oauth_401_recovered_from_keychain`). Either
> way a fresh token written to disk is adopted on the next 401, which is what the
> [background refresh loop](#the-background-refresh-loop-stays-on) relies on.

> [!WARNING]
> **A risk that stood until [CL-D22](../design/claude-login-without-interception.md#CL-D22): a
> symlink-refusing store is already shipped, just not constructed.** The live backend reads the
> credential with a plain `readFileSync`. But the same binary contains a store that opens with
> `O_RDONLY|O_NOFOLLOW`, maps `ELOOP` to `{kind:"refused-symlink"}`, and `lstat`s the path —
> returning `{state:"read-failed",code:"ELOOP"}` for a symlink. It is unreachable only because
> nothing constructs it: `function Qkn(){if(!F())return;return}` — exported as
> `tryCreateV5Backend` — returns `undefined` unconditionally (offset 200212086), behind a
> server-side gate. The day that returns a real backend, a symlinked `.credentials.json` reads as
> absent, flipped by a vendor gate rather than a yolo change. **Mitigated since CL-D22:** Claude's
> store is pointed at the machine-scope directory itself, so the file it opens is a regular file
> and no symlink sits in its credential path. The trade, taken knowingly, is that the variable moves
> the whole secure-storage directory rather than that one file, and on macOS the Keychain service
> name is derived from that directory too, so a login a Mac's Claude kept in a Keychain rather than
> in the file would not be found under the new name.

## Why a broker exists

**We shared the file and not the vendor's locks** — and there are two of them, not one.

The vendor **co-locates** the lock and the credential in one directory. The credential is
`join(Wb(), ".credentials.json")`; the refresh lock is

```js
// Claude Code 2.1.278, offset 192117058
function Jar(e,n){return{lockfilePath:lE(e,".oauth_refresh.lock"),realpath:!1,stale:60000,update:5000,…}}
```

with the directory argument being `Wb()` — the config dir. yolo redirects only the **leaf** out of
that directory, which is exactly what splits the pair: the credentials file becomes machine-scope while
both locks stay per-workspace. The broker is what puts serialization back, host-side.

> [!NOTE]
> **Since [CL-D22](../design/claude-login-without-interception.md#CL-D22) the pair is whole again.**
> `Wb()` is `CLAUDE_SECURESTORAGE_CONFIG_DIR` first, and yolo now sets it to the machine-scope
> directory on every jail launch but a view launch, so the file and both locks sit together there,
> and every workspace's Claude takes the same `.oauth_refresh.lock` and `.storage-write.lock`. The
> rest of this section describes the split as it stood, which still holds for any jail launched
> before the change. On podman the broker still runs, and it now also writes the shared file under
> `.storage-write.lock`, replacing only `claudeAiOauth`
> ([CL-D25](../design/claude-login-without-interception.md#CL-D25)).

> [!IMPORTANT]
> **Two corrections to what [`agent-credentials.md`](agent-credentials.md#the-claude-oauth-broker)
> said of that lock before CL-D22**, both about characterization rather than conclusion; that
> section now points here for both.
>
> First, `realpath:!1` is **not** the load-bearing character, as that section said. The bundled
> locker is proper-lockfile, and
> two of its functions settle it: `function ne(e,r){return r.lockfilePath||`${e}.lock`}` — an explicit
> `lockfilePath` short-circuits, so the option cannot influence the lock path — and
> `function Pe(e,r,n){if(!r.realpath)return n(null,bt.resolve(e));r.fs.realpath(e,n)}`, where
> `realpath` resolves the **target** argument, here the config *directory*. With the default
> `realpath:!0` the lock path would be byte-identical. A third, independent reason: the credentials
> path is not an input to the lock path at all — yolo symlinks the leaf while the lock is a *sibling*
> named `.oauth_refresh.lock`, so there is no symlink on the lock path to follow. What is load-bearing
> is `lockfilePath: lE(e, ".oauth_refresh.lock")` — **the lock is derived from the config directory**,
> which that section said correctly one sentence earlier.
>
> Second, the vendor does **not** "disable symlink resolution outright", as that section also said.
> It takes **two** locks, and the second one
> applies `realpath`: `y=`${await RTe(e).catch(()=>e)}.lock`` (offset 192117521), where `RTe` is
> `fs/promises.realpath`. `ELOCKED` on that legacy lock throws after releasing the first, under
> telemetry `tengu_oauth_refresh_legacy_lock_contended`. The conclusion is unaffected — it realpaths
> the *config dir*, which yolo keeps per-workspace, so that lock is per-jail too — but both locks
> derive from the config directory, one by `join` and one by `realpath`.

There is also a **second per-jail lock on the write path**, which the broker does not replace. Every
read-modify-write of the credential goes through `<configDir>/.storage-write` (offset 191041435,
`realpath:!1`, ten retries, 15s stale), derived from the same `Wb()` and therefore equally
per-workspace under yolo's scoping, while the file it protects is the machine-scoped one.

> [!WARNING]
> **A residual, not a measured failure: two writer classes, one of which takes no yolo lock.** The
> broker serializes its own writes against each other — `refresh.go:54` and
> `oauthbroker/handler.go:249` are the only non-test `WriteTokens` callers and both are inside
> `withRefreshLock` — and `WriteTokens` uses tmp+rename precisely because *"in-jail readers take no
> flock; an in-place O_TRUNC would expose a torn file"*
> ([`oauthbroker.go:295-300`](../../internal/oauthbroker/oauthbroker.go)). That prevents a **torn
> read**. It does not prevent a **lost update** between a broker write and an in-jail Claude write
> taken under `.storage-write` — a `/login` write racing the proxy mirror, for instance. No resulting
> failure has been measured; it is recorded because "we shared the file and not the lock" is true of
> *two* vendor locks and the broker replaces one.

Finally, the reason the broker is needed at all is upstream, not local. The vendor's post-refresh save
is a **compare-and-swap** with up to three attempts, and *"a sibling won"* is a designed, named
outcome (`tengu_oauth_refresh_save_adopted_newer_write`, returning `"adopted_sibling"`). So the file's
*consistency* is already the vendor's own cross-process business. What the CAS cannot undo is that each
losing jail has already **spent** a single-use refresh token upstream before the CAS runs. That is the
race, and it is a property of Anthropic's service rather than of yolo's architecture.

## Why it is host-side

The property the broker is bought for is **backend independence**, not one-ness — and not a credential
boundary.

**The flock does not need a singleton.** `RefreshLockPath` is set once, to `refresh.lock` under
`BrokerDir()` ([`oauthbrokercmd.go:80`](../../internal/oauthbroker/oauthbrokercmd.go)), and
`BrokerDir()` ([`cert.go:22-31`](../../internal/oauthbroker/cert.go)) takes **no argument** — not the
loophole name, not the socket path, not the pid, not the creds file. So N brokers in one home contend
on the same inode however their sockets are spelled. Two supporting properties, checked rather than
assumed: every broker-side write is inside that lock (above), and the **loser re-reads from disk with
no memoization** — `cachedAbove` calls `oauthFromCreds`, which is `os.ReadFile`
(`oauthbroker.go:207-219` → `:122-127`) — so it returns the winner's token. The lock inode is stable:
`withRefreshLock` opens `O_WRONLY|O_CREATE|O_TRUNC` and never unlinks, and `WriteTokens`' tmp+rename
targets a different directory.

> [!NOTE]
> **Two source comments overstate this.** `cert.go:51-53` and
> `singletondeps_test.go:32-34` (since deleted, with the singleton) both said `BrokerDir()`
> *"is a function of `$HOME` alone"*; `cert.go:23` checks `YOLO_BROKER_STATE_DIR` first. That
> override has no production writer, so the conclusion holds —
> [`host-daemon-ownership.md:121`](../design/host-daemon-ownership.md) already carries the right
> phrasing, *"(or the test-only `YOLO_BROKER_STATE_DIR`)"*, and copying it into those two comments is
> the fix. One residual caveat the phrase "one home" quietly assumes: `flock` over a network home is
> not reliably coherent.

**Backend dependence is what host-side buys, and it rests on one unverified backend.**
[`agent-credentials.md`](agent-credentials.md#the-claude-oauth-broker) argued, before
[CL-D22](../design/claude-login-without-interception.md#CL-D22) machine-scoped the lock directory
as a bridge, that doing so would work "on podman … and only there", citing Apple Container *and*
`macos-user`. The `macos-user` half did not follow: that backend has **no bind mounts at all**
([`macos.md:556`](../../userguide/guides/macos.md)), which means every sandbox writes the **real** host filesystem
under the **host** kernel — `HOME` never moves, so the `scope: machine` directory never moves either
and the hook's output is byte-identical there
([`macos-user-nix-and-features.md:545`](macos-user-nix-and-features.md)), while each `scope: workspace`
directory is a symlink into `<workspace>/.yolo/home` (`:305-310`). Every sandbox would therefore open
the same inode and `flock` would contend correctly — arguably more reliably than podman, with no mount
in between; `macos.md:562` independently notes that reaching these needs no bind mount, *"which is why
this backend can carry them at all"*. The Apple Container half stands — one lightweight VM per
container ([`macos.md:52`](../../userguide/guides/macos.md)), so a lock is guest kernel state over virtiofs — and
that doc already marks the cross-VM reasoning architectural and **UNVERIFIED**. So the conclusion
survives with one backend behind it rather than two, which is how that section now states it.

### Where the interposition exists at all

**Interception is a podman/Linux mechanism, and both macOS backends are uncovered.**

- **Apple Container** drops the record **whole**: `admitsJailSideEffects` ends with
  `return !(runtime == "container" && len(m.Intercepts) > 0)`
  ([`runtime.go:281`](../../internal/loopholes/runtime.go)), so there is no `--add-host`, no `:ro`
  module mount, no `state_files` and no jail-daemon payload entry. `startLoopholes` narrows the
  host-daemon allow list to the OpenAI service on that runtime
  ([`loopholesruntime.go:170-175`](../../internal/cli/run/loopholesruntime.go)) and
  `promisedEndpointIsUnpublishable` suppresses the endpoint variable for every other host-scoped
  loophole ([`assemble_parts.go:612-617`](../../internal/cli/run/assemble_parts.go)).
- **`macos-user`** declines the terminator **permanently**, by name, at every launch: its default port
  is 443 and its interception needs an `--add-host` this backend cannot emit, and `yolo-jaild` is not
  built for darwin at all ([`jaildaemondecline.go:36-43`](../../internal/cli/run/jaildaemondecline.go)).

On both, the agent talks straight to `platform.claude.com` with the file-based token it shares with
every other jail on the machine, and no broker serializes the refresh. Since
[CL-D22](../design/claude-login-without-interception.md#CL-D22) Claude's own refresh lock sits in the
same machine-scope directory as that file, which is one real directory on `macos-user`, so it
contends there (INFERRED); across Apple Container VMs, which reach it over virtiofs, that is
unmeasured ([`agent-credentials.md`](agent-credentials.md#the-claude-oauth-broker)).

**With the credential view on**, both macOS backends do get serialization: the host broker is the
only refresher, and every jail reads a view ([below](#the-credential-view-behind-a-switch)). It is
opt-in on both, as everywhere, until measured; on Apple Container the jail's broker starts only for a
launch that turns it on
([CL-D11](../design/claude-login-without-interception.md#CL-D11)).

`backendInertReason` ([`loopholeinert.go`](../../internal/cli/run/loopholeinert.go)) reports every
loophole inert on Apple Container, the admitted OpenAI service included: its daemon starts and writes
its endpoint file, and the jail still cannot dial it.

## The credential view, behind a switch

Everything above is what a launch does with `YOLO_CLAUDE_CREDENTIAL_VIEW` off, which is the
default on every backend. With it set to `1`, a launch changes
five things:

- **No interception.** Every loophole record that declares `intercepts` puts nothing in the jail:
  no `--add-host`, no CA or state mounts, no `NODE_EXTRA_CA_CERTS`, no terminator
  (`Set.WithCredentialView`, `admitsJailSideEffects`). `platform.claude.com` resolves to the
  internet, and Claude's login, refresh and revocation calls go upstream directly. The broker's
  HOST daemon still starts; it writes the views.
- **The canonical login leaves the shared file.** The broker's one refresh-token-holding record
  is `claude-credentials.json` under `BrokerDir()`, which no launch mounts, adopted from the shared
  file on first use. The shared file is still written in full after every refresh, for the jails
  still on the interception, and a newer login or sign-out written there is followed
  ([CL-D9](../design/claude-login-without-interception.md#CL-D9)).
- **The jail's `~/.claude/.credentials.json` is a regular file the broker writes**, not the
  `shared_credentials` symlink: the launch registers the workspace and writes its view before the
  container starts, the hook links nothing, and the broker rewrites the view first after every
  refresh, replacing `claudeAiOauth` only, under Claude's own `.storage-write` lock
  ([CL-D12](../design/claude-login-without-interception.md#CL-D12),
  [CL-D13](../design/claude-login-without-interception.md#CL-D13)).
- **`/login` and `/logout` change meaning.** A jail's `/login` still enrolls the machine: the view
  shows up carrying a refresh token, which the broker redeems once and adopts. A jail's `/logout`
  signs out only that workspace, until its next launch, which says so. Signing the machine out is
  `yolo claude-auth logout` ([OQ-CL2](../design/claude-login-without-interception.md#11-decision-ledger)).
- **Four hazards above do not arise**: the unauthenticated proxy branch, the `invalid_grant`
  blank of the machine-wide file, the doc-fetch coupling and the symlink in the credential path.
  One remains until the deletion: the machine-scope `.claude-shared-credentials` directory is
  still bound, so a process in the jail that looks for the refresh token can still read it
  ([CL-D20](../design/claude-login-without-interception.md#CL-D20)).

What the view relies on is read from the vendor's code and not yet run; the
[measures runbook](../plans/runbooks/claude-credential-view-measures.md) is the procedure that
settles it.

### Retiring a workspace view when a launch selects Off

Every jail launch (`internal/cli/run/run.go` for `macos-user`, `internal/cli/run/keeper.go` for
unsealed container launches) calls `Options.registerClaudeCredentialView`
(`internal/cli/run/claudecredentialview.go`), which resolves the exact runtime/mode
`claudeview.Location` (workspace, home state, and `subdir`: `claude` for podman, `.claude` for
Apple Container and both `macos-user` modes) before branching on `claudeCredentialView`. When the
launch selects Off — because `YOLO_CLAUDE_CREDENTIAL_VIEW` resolves off or `claude-oauth-broker` is
inactive — it retires that location's broker registration via `oauthbroker.RetireViewRegistration`
(`internal/oauthbroker/viewretirement.go`) so broker ticks stop writing the view or refusing the
interception layout's symlink:

- **Exact-location and metadata-only, under `refresh.lock`.** `RetireViewRegistration` rejects
  invalid or host locations (`loc.IsHost()`), inspects `registrationFile(loc)` with `os.Lstat`
  without creating absent broker state, and removes only that registration file under `lockedErr`
  so a concurrent broker publication cannot rewrite the view after retirement. It never reads,
  modifies, creates, or unlinks credential files, never follows symlinks, and never sweeps sibling
  registrations (including dotted vs. undotted subdirs). Unsafe jail-writable links remain refused
  by existing broker reads and writes.
- **Idempotent and nonfatal.** A missing registration is a silent no-op (`(false, nil)`). Removing
  an existing registration discloses the change on stderr (`Claude: disabled this workspace's
  credential view; the broker will no longer maintain its view.`) and the workspace disappears from
  `yolo claude-auth status` (`DescribeStore`). A lock or removal error retains the registration and
  prints a nonfatal warning naming `yolo claude-auth status` and instructing the user to correct
  the failure and relaunch, never claiming revocation.
- **Host views stay untouched.** `yolo host -- claude` (`internal/cli/hostclaudeview.go`) does not
  retire its managed host view when launched with the switch off, because that managed store may
  serve concurrent host sessions.

**Verification** (checked against `a364a8c74`): unit tests in
`internal/oauthbroker/viewretirement_test.go` and `internal/cli/run/claudeviewretirement_test.go`
cover the production keeper caller, the runtime/mode location matrix, idempotence, sibling
preservation, unsafe links, and lock/removal failures. Measured natively on macOS on 2026-10-29
([`OQ-MT9`](../design/macos-native-tls.md#OQ-MT9),
[Mac evidence](../design/macos-native-tls.md#mac-evidence-witness-run)): an On→Off sequence retired
the workspace's registration (status dropped from 2 views to 1, leaving the host store unchanged)
and returned the workspace credentials file to the shared-path symlink; `d366fd0df` cleared a
spurious `YOLO_CLAUDE_CREDENTIAL_VIEW` warning (`3cad08c6a`). Two minor unit-test gaps remain from
review: separate production-caller cases for switch-off with the broker selected vs. switch-on with
the broker deselected, and a live non-logged-out selected-view post-retirement publication case.

## What it does not buy

Three beliefs about the broker were measured false.
[`agent-credentials.md`](agent-credentials.md#what-the-broker-does-not-buy) states them; what this doc adds is the
precision each one needed.

- **It is not what stops a jail spending a stale token — and the reason is structural, not
  defensive.** The terminator and the broker do that, independently of serialization: the presented
  refresh token is only **compared** (to authenticate the caller) and never sent upstream, so it is
  not an input to the refresh. This would hold with zero serialization and no flock at all.
- **It does not need to be a singleton**, per the trace above: the flock derives from `$HOME`, every
  broker-side write is inside it, and the loser re-reads disk. Two source comments overstate the
  derivation; the conclusion is unaffected.
- **It does not trigger the vendor's dead-token disk clear, and cannot surface a real one either — and
  the margin is one string.** The classifier is
  `function _ne(e){… let n=e.response.status; if(n!==400&&n!==401)return!1; return
  jd(e.response.data).code==="invalid_grant" && ZEt(e.response.data)===null}` (offset 192054308), and
  it gates the clear at both call sites; the clear itself blanks `refreshToken`, `accessToken` and
  `expiresAt` in the file. Two refinements to how that has been described. It is **not** "by the
  top-level `error` string, not the status code"
  ([`agent-credentials.md`](agent-credentials.md#what-the-broker-does-not-buy)):
  the status **is** checked — it must be 400 or 401 — and `ZEt(data)===null` is required too; the
  status is necessary but not sufficient. And `jd` accepts an **object** form as well
  (`error.type === "invalid_grant"` matches), so "the error string" understates the surface. yolo is
  safe only because `errResult` always sets `error` to one of five plain strings —
  `creds_unreadable`, `no_refresh_token`, `upstream_http`, `upstream_bad_response`,
  `upstream_unreachable` (`refresh.go:28`, `:35`, `:67`, `:75`, `:91`, `:100`, `:103`, `:111`) — and a
  genuine upstream `invalid_grant` is wrapped at `refresh.go:91` with the real text buried in `body`
  (truncated at `:83-86`).

> [!WARNING]
> **The terminator returns broker errors at HTTP 400** (`oauthterminator/handler.go:118`), which
> **satisfies** the classifier's status gate. The string value of `error` is therefore the only thing
> standing between yolo and a clear that would blank the machine-wide shared credentials file for
> every workspace. Anyone "improving" the broker to pass upstream's error through verbatim fires it.

### What the CA work does not license

The in-process mint, the nested-host ruling and the `[SKIP]` level are each bounded, and each is
easy to over-read:

- **Not** a redesign of the broker, its ownership model or its transport. Moving the leaf key off disk
  would mean the jail minting its own leaf — a redesign of the loophole, which none of this licenses.
- **Not** a change to the reachability witness's severity rulings. It behaved correctly: an enabled
  service the jail could not use is exactly what it reported
  ([`loopback-tls-reachability.md`](loopback-tls-reachability.md#why-its-this-way)).
- **Not** a general "audit every discarded return value" project. The failed-spawn warning is one call
  site with a known consequence; a tree-wide sweep is a different proposal with a different cost.
- **Not** licence to make `yolo check` probe host loopholes from inside a jail. The `[SKIP]` level is
  about the *reporting level* of a skip, not about removing it.

## Sharing the login: what each choice keeps and pays

[OQ-CI1](#OQ-CI1) asks whether every jail on a machine should share one Claude login, because
every mechanism above exists to share it. Two things have moved since it was first asked: a ruling
changed what sharing costs, and a measurement changed how often anyone pays for a login.

**What [OQ-CL1](../design/claude-login-without-interception.md#11-decision-ledger) already removes.** The
ruling deletes the interception at every notch once the credential view passes its measures. Most
of the costs this question was first asked about go with it: the CA, the terminator, the
unauthenticated proxy branch, the doc-fetch coupling, the symlink in the credential path and the
`invalid_grant` blank of a machine-wide file
([its §5.3](../design/claude-login-without-interception.md#53-what-it-removes-along-the-way)).
The split between the shared file and Claude's own locks was closed earlier still, by
[CL-D22](../design/claude-login-without-interception.md#CL-D22). That design's
[§8](../design/claude-login-without-interception.md#8-what-this-does-not-cover) says that by
keeping the login shared it answers the reason this question was asked. That is the design's
inference: neither of its rulings was put to the maintainer as this question. The maintainer
ruled this question itself on 2026-10-05: one login per machine ([OQ-CI1](#OQ-CI1)).

**What sharing still costs once the view lands.** The broker stays, as the only refresher, so a
jail cannot refresh while it is down. It writes into a directory each jail can write, which is
why its writes are confined ([CL-D3](../design/claude-login-without-interception.md#CL-D3)). And
the view rests on four vendor behaviors read from Claude's code and not yet run
([§6](../design/claude-login-without-interception.md#6-costs-and-risks)).

**What a per-workspace login costs instead.** Each workspace would run Claude's own refresh, with
its own locks, over its own file, which is what the vendor built; the broker, the view and the
machine-scope directory would go. In exchange, every login is made in a jail, where in the
default bridge mode the browser callback cannot close, so each one is a manual paste
([above](#the-login-flow-is-not-terminated--it-is-the-enrollment-path)). And every jail holds a
refresh token, a standing grant on the same account, which the view keeps out of all of them.

### Two logins each lived about four weeks, however often they were refreshed

MEASURED from the host broker's log, read 2026-10-02 (times EDT):

| `/login`, proxied and mirrored | Last successful rotation | First `Refresh token expired` | Life |
| :--- | :--- | :--- | :--- |
| 2026-08-05 21:37 | 2026-09-03 20:00 | 2026-09-04 03:59 | about 29 days |
| 2026-09-04 08:46 | 2026-10-02 08:55 | 2026-10-02 16:25 | about 28 days |

Each refusal is `400 invalid_grant`, `"error_description": "Refresh token expired"`, for the
refresh token minted by the rotation in the same row, hours after it was minted. So the deadline
appears to belong to the login, not to the refresh token in hand (INFERRED). These are two
observations, not a documented rule.

On 2026-10-02 the access token from the 08:55 rotation expired at 16:55. From 16:50 to 17:09,
Claude in three jails asked the broker for a refresh and was refused with the same
`Refresh token expired` (MEASURED: three jail ids in the same log). Every jail reads the one file,
so none had a login of its own to fall back on; the jails' own errors are not in this log. Nothing
surfaced the refusal in the thirty minutes before, since the broker's log has no reader
([above](#a-failed-spawn-reports-itself)). After the `/login` made at 17:12 that day, the shared
file records `refreshTokenExpiresAt`, the field in which Claude keeps that deadline:
2026-10-30 13:45, about 28 days on (MEASURED, that field read alone). So the next deadline is known
in advance. The broker carries a stored deadline forward only within one login
([the rule](agent-credentials.md#login-fields)), and nothing in yolo prints it or warns from it
yet.

What that does to each choice:

- **Shared:** one `/login` per machine about every four weeks, and every jail goes down together
  until it is made. The outage is total but single, one login ends it, and its date is in the
  file.
- **Per workspace:** one `/login` per workspace about every four weeks, each a manual paste, spread
  over the month instead of at once. A workspace returned to after four weeks starts with one.

### The host

[OQ-NC7](../plans/notch-convergence.md#7-decision-ledger) keeps host claude on its own login until this
question is ruled, because a shared store without interception would race the broker. It was
ruled on 2026-10-05: host claude joins through a view once the view's measures pass
([OQ-CI1](#OQ-CI1)). A view
carries no refresh token, so a host view races nothing: the design calls host claude on a view
*"a second refresher of nothing, which is safe"*
([§8](../design/claude-login-without-interception.md#8-what-this-does-not-cover)). The OpenAI
precedent is [OQ-OA3](agent-credentials.md#oq-oa3): `yolo host -- codex` shares the login through
a managed home, and a host Codex yolo did not launch is untouched. Whether host Claude on macOS
would read such a view or its Keychain is unmeasured, as measure M11 is for `macos-user`.

**Behind the switch, built 2026-10-04** ([CL-D27](../design/claude-login-without-interception.md#CL-D27),
an implementation decision under the maintainer's delegation, reversible): with
`YOLO_CLAUDE_CREDENTIAL_VIEW=1` in the shell, `yolo host -- claude` starts a broker of its own that ends
with the agent ([`HD-R1`](../design/host-daemon-ownership.md#HD-R1)), registers a view in a directory yolo manages, `~/.local/share/yolo-jail/host-agents/claude`, and
points Claude's store at it with `CLAUDE_SECURESTORAGE_CONFIG_DIR`. The user's own `~/.claude` is
never written, and nothing in it is copied in, so an MCP server's OAuth login is asked for again in
such a session. A `/login` there enrolls the machine, as a jail's does. Because that broker is the
running yolo's own, it always keeps the view current; the refusal of a broker too old to do so
([CL-D28](../design/claude-login-without-interception.md#CL-D28)) went with the machine-wide broker.
Without the switch nothing
changes, which is [OQ-NC7](../plans/notch-convergence.md#7-decision-ledger)'s ruling for every default user; making the view host Claude's default is
this question's answer to give.

### The maintainer's words, and one phrase that is not theirs

- On [OQ-CL2](../design/claude-login-without-interception.md#11-decision-ledger), whose leaning has `/login`
  in any jail still enroll the machine: *"all of that sounds right"* (2026-09-28). The text it
  approved assumes one login per machine: a jail's `/login` enrolls the machine, a jail's
  `/logout` signs out only that workspace, and `yolo claude-auth logout` on the host signs the
  machine out. Whether approving it was also a ruling on sharing is this question's to say.
- On [OQ-CL1](../design/claude-login-without-interception.md#11-decision-ledger): *"we can just write the new
  one in there and it just picks it up. If that's the case, then yes, we should do that."*
  (2026-09-28). That approves the mechanism that shares the grant. It does not rule on sharing.
- On the host: *"host is supposed to act like everywhere else"* (2026-09-27,
  [notch convergence §1](../plans/notch-convergence.md#1-the-thesis)); and on 2026-10-02, a
  question rather than a ruling: *"and the [host] doesn't share auth with the jails yet?"*
- On machine-wide state in general, the ruling behind
  [the pack system's Ruling 2](pack-system.md#open-rulings-2): *"We need to generalize
  shared-across-jail state, to be specified by the pack."* (2026-07-26, recorded in a plan since
  retired; `git show 43b221cbe`).
- About a different store, `env_sources`:
  *"this is the credential store and it needs to be able to be shared because I don't want to put
  it in multiple places"* ([OQ-ES1](../design/credential-sources-separation.md#10-decision-ledger)).

**Not the maintainer's:** the phrase this question used to cite as yolo's ruling against a login
per workspace, that re-authenticating in every workspace is *"wrong behavior, not an
inconvenience"* (`linkSharedCredential` in [`packhooks.go`](../../internal/entrypoint/packhooks.go)).
It entered on 2026-07-27 as a commit's own reasoning: `0ed497207`, which made the machine tier a
per-agent registry field, wrote that it *"would be the wrong behavior rather than merely
inconvenient"*, and `bbe84f1dd` gave the comment its present wording when the hook moved into the
pack system later that day. No maintainer words behind it were found, so the leaning does not rest
on it. Nor does an italic, unattributed *"we maintain claude auth across workspaces and jails"* in
the plan that restored the machine tier the day before (`ae32c78e9`): nothing records whose words
those are.

### The scripted seed does not change the arithmetic

`CLAUDE_CODE_OAUTH_REFRESH_TOKEN` is read in exactly one place, the `claude login` subcommand,
where it exchanges a handed-in refresh token and saves the result to the credentials store,
requiring `CLAUDE_CODE_OAUTH_SCOPES` alongside it (2.1.278, offset 213747814). Driving it from a
yolo verb is still untried. But the exchange spends the token it is handed, and a refresh token is
single-use, so seeding a workspace from the machine's login would move that login rather than copy
it (INFERRED). The moved lineage would also keep its four-week deadline (INFERRED). It cannot turn
one login per workspace into one per machine.

## Open question

> [!NOTE]
> **Two reference docs define a `CI1` anchor, in different case.** [This doc's](#OQ-CI1) asks whether the Claude
> credential should be shared at all. [`agent-install-in-ci.md#oq-ci1`](agent-install-in-ci.md#oq-ci1)
> is an unrelated CI-pinning ruling. Cite either one as a file-qualified link, never as bare text.

### <a id="OQ-CI1"></a>✅ [`OQ-CI1`](#OQ-CI1) — should the credential be shared at all?

Should every jail on a machine share one Claude login, or should each workspace keep its own?
Evidence: [above](#sharing-the-login-what-each-choice-keeps-and-pays).

- **A — Shared by the jails**, through the ruled credential view. Keeps one `/login` per machine
  about every four weeks; pays an outage of every jail at once when it dies.
- **B — A, plus `yolo host -- claude`** through a view of its own. Keeps one login for the host
  too; pays the host's yolo-launched claude joining that outage, and reopens
  [OQ-NC7](../plans/notch-convergence.md#7-decision-ledger).
- **C — One login per workspace.** Keeps Claude's own refresh path and deletes the broker; pays a
  manual-paste `/login` per workspace about every four weeks, and a refresh token in every jail.

_Leaning:_ **B, on the view's schedule.** Keep one login per machine, and let
`yolo host -- claude` read a view of it once the view's measures pass, as `yolo host -- codex`
already shares the OpenAI login; a host claude that yolo did not launch keeps its own. The
maintainer approved a jail's `/login` enrolling the machine, and on 2026-10-02 asked whether the
host shares it yet. **Cost:** a dead login stops every jail and the host's yolo-launched claude
together, and nothing warns ahead of it until something reads `refreshTokenExpiresAt`.

**Answer:**
> **Ruled in review 2026-10-05, B, as leaned**, which the walkthrough showed as its option A (the
> maintainer chose A there). One Claude login per machine. `yolo host -- claude` joins it through a
> credential view, a copy of the login with no refresh token that the host broker keeps fresh, the
> way `yolo host -- codex` shares the OpenAI login ([OQ-OA3](agent-credentials.md#oq-oa3)), once the
> view's measures pass. A host claude that yolo did not start keeps its own login. This settles what
> [OQ-NC7](../plans/notch-convergence.md#7-decision-ledger) waited on, and its build is row 31 of
> [the plan's build list](../plans/notch-convergence.md#4-the-ordered-build-list), which waits on a human running
> [the view's measures](../plans/runbooks/claude-credential-view-measures.md). Whether a macOS host
> claude reads the view or its Keychain is still unmeasured. Not built yet.

## Why it's this way

| Ruling | Why it holds |
| :--- | :--- |
| **Exactly one hostname is intercepted, and it carries no inference traffic** | The credential hop and the model hop are on different hosts, so the narrow interception is available at no cost. Widening it would create the man-in-the-middle on inference that this design does not have. |
| **Exactly one grant is terminated; everything else on that host is proxied** | The `/login` exchange must reach upstream to *mint* a credential, and the proxied 200 is what seeds the shared file. Terminating more would break enrollment; terminating less would leak the refresh race. |
| **DNS plus a private CA, rather than an endpoint override** | Not a stylistic choice: `CLAUDE_CODE_CUSTOM_OAUTH_URL` is allowlisted to three vendor endpoints and throws otherwise (2.1.278), so this is the only channel the vendor leaves open for moving the token endpoint. |
| **The credential lives in a file** | The vendor owns the storage. Its store is the only channel that carries a refreshable credential and the only one a plain interactive `claude` re-reads — and the vendor's own host-managed channel is *also* a file. |
| **The refresh token a jail presents is discarded at the jail edge** | Structural rather than defensive: `Refresh` forwards no body and `DoRefresh` takes only a path, so a jail cannot spend a stale token even with serialization switched off entirely. |
| **The flock is taken host-side, not in a singleton** | Host-side is where every backend agrees on the inode. The daemon being one process is not required — the lock derives from `$HOME` — and a shared-file lock would be backend-dependent. |
| **yolo's broker errors are never the string `invalid_grant`** | The vendor's dead-token classifier fires on that string at status 400/401, and the terminator already answers 400. Passing the upstream error through verbatim would blank the machine-wide credential file. |
| [**`OQ-CI1`**](#OQ-CI1) — **one Claude login per machine, which `yolo host -- claude` joins through a credential view once the view's measures pass; a host claude yolo did not start keeps its own.** Ruled in review 2026-10-05. **Built: pending**, waiting on [the view's measures](../plans/runbooks/claude-credential-view-measures.md) | One `/login` about every four weeks serves every jail and the host's yolo-started claude, and a view carries no refresh token, so the host races nothing. It is how `yolo host -- codex` already shares the OpenAI login ([OQ-OA3](agent-credentials.md#oq-oa3)), and a host behaving like every other notch is the plan's thesis ([notch convergence §1](../plans/notch-convergence.md#1-the-thesis)) |
| <a id="oq-1"></a>[**`OQ-1`**](#oq-1) (broker-ca) — **bake `openssl` *and* port the mint to `crypto/x509`, both** | The bake is not a substitute for retiring the dependency: a host-wide daemon that shells out to a tool fails on any host lacking it, and a nested launch's host is a jail. The port also takes the CA private key off disk. The bake stays regardless, for two consumers this ruling was never about ([why](#why-the-image-still-bakes-openssl)). |
| <a id="oq-2"></a>[**`OQ-2`**](#oq-2) (broker-ca) — **a nested jail runs its own broker**, like any other host (a singleton until [`HD-R1`](../design/host-daemon-ownership.md#HD-R1) gave every jail its own) | Nesting earns affordances, not exemptions: a jail that behaves differently cannot test the thing it is nested inside, and a special case here is one carried forever. So the endpoint-withholding gate has no nested arm ([how](#a-nested-jail-runs-its-own-broker)). |
| <a id="oq-3"></a>[**`OQ-3`**](#oq-3) (broker-ca) — **a check that did not look must not be counted as a pass** | The principle is the ruling and the token was delegated: `[SKIP]` with its own counter, excluded from the pass tally, plus `hostFact` for a fact about the host rather than the reader. An all-green in-jail run that includes areas nobody examined offers them as evidence ([how](#yolo-check-does-not-count-a-skip-as-a-pass)). |
| **The broker's refresh reply carries no `scope`** | It is what keeps the broker the shared file's only writer ([P3](#three-protections-an-interception-jail-has-p1-to-p3)). Echoing `scope` "for symmetry" makes the in-jail Claude a second writer, under its own lock rather than the broker's flock. |
| **The background refresh loop stays, always on** | A recommendation of the 2026-09-20 analysis against Claude Code 2.1.278, not a maintainer ruling. Dropping it regresses suspend/resume, a recorded incident; making it conditional adds a second thing to get wrong for no measured benefit ([why](#the-background-refresh-loop-stays-on)). |
| **Turning the credential view Off retires only that workspace's registration metadata, under `refresh.lock`** | Leaving the registration behind causes broker ticks to keep writing the view or refusing the interception symlink. Serializing removal under `refresh.lock` prevents a concurrent publication race; keeping retirement metadata-only leaves canonical, shared, sibling and host bytes untouched and preserves unsafe-link refusals; excluding host views avoids disrupting concurrent `yolo host -- claude` sessions; and failing nonfatally with `yolo claude-auth status` keeps a launch recoverable ([how](#retiring-a-workspace-view-when-a-launch-selects-off)). |

### Three protections an interception jail has, P1 to P3

These names *(coined in the 2026-09-20 analysis of Claude Code 2.1.278, and cited by these labels
from `internal/oauthbroker` and `internal/oauthterminator`)* are the three reasons an in-jail
Claude cannot take part in the refresh race on an interception launch. None of them is the
background refresher, and each was accidental and undocumented when it was found: one change
that looks like an improvement removes it, the tree stays green, and nothing fails until two jails
and an expiry line up.

- **P1: the broker discards the refresh token the client presented.** The terminator routes every
  refresh grant to `action=refresh`, and the refresh is made from the shared file under the
  broker's flock, never from the request body. A stale or burnt token a jail holds never reaches
  upstream. It is half of the ssh-agent property (the consumer never holds the renewable secret):
  `AsOAuthResponse` still returns the real `refresh_token`, so Claude holds one it can never
  usefully spend. *Dies if* refresh grants are routed through `action=proxy`, or the refresh honors
  a client-supplied token. Since caller authentication the presented token is compared, never
  spent, so P1 still holds.
- **P2: no broker reply can trigger Claude's dead-token wipe.** Claude's classifier fires only on a
  top-level `error` of exactly `"invalid_grant"`, and the broker's error codes never are; a genuine
  upstream `invalid_grant` arrives one level down, in the reply's `body` string. So the
  machine-wide credential file is never blanked by a jail. *Dies if* the terminator "passes the
  upstream error through faithfully".
- **P3: the broker is the shared file's sole writer, because its reply omits `scope`.** With no
  `scope`, Claude parses an empty scope list, and both its compare-and-swap save and its legacy
  save return success without writing; Claude then re-reads the disk, where the broker has already
  written. *Dies if* `scope` is echoed in the reply.

P2 has a **cost**: the terminator answers every broker failure with HTTP 400, so a DNS failure
after resume, an upstream `429`, a malformed body and a dead grant are indistinguishable to the
client. The diagnostic loss is certain. The behavioral loss is unverified: on the claude.ai path
Claude classifies a refresh failure by body content rather than status, so the flattening may cost
nothing there, or it may spend Claude's bounded retry budget on a transient failure
([unmeasured item 2](#what-is-still-unmeasured)).

### The background refresh loop stays on

**Keep it, do not make it conditional, and state its job accurately.** The 2026-09-20 analysis
asked whether the broker could refresh only on demand, when a jail asks. Its reasoning, stated so a
reader can disagree with a premise rather than the conclusion:

- **Dropping it regresses exactly one thing, and that thing is already a recorded incident.** On
  suspend and resume the token expires during sleep, and the first refresh after wake fails because
  DNS is not up yet. The loop's fast retry gets the disk correct *before* Claude asks; on demand
  only, Claude's first request after wake spends its bounded retry budget against a network that
  is not up, and P2's flattening means it cannot tell that failure from a terminal one.
- **It buys less than "an architectural fix" claims.** Against 2.1.278 the loop does not close the
  dead-token or cross-jail race paths; P2 and P1 do. The loop is a **latency and availability**
  device, not a correctness one: it keeps the post-idle 401 rare and, when one happens, Claude
  adopts a fresh token from disk with no HTTP at all, instead of running the whole chain (its own
  lock, the terminator, the broker's flock, upstream, the write, the re-read) on the user's first
  keystroke after a gap.
- **Conditional is the worst of the three.** A loop that runs only under some predicate adds a
  second thing to get wrong, and a second thing to explain in a refusal, for no measured benefit
  over always on. The loop is one goroutine and one `stat` a minute.
- **On demand would also wake P3.** Claude's write path would run on every expiry instead of almost
  never, so the missing `scope` would stop being a curiosity and become the only thing between the
  design and a second writer of the shared file.

| Failure path, as the analysis named them | What closes it today | If the loop were dropped |
| :--- | :--- | :--- |
| A: Claude idles past expiry, then 401s | the loop keeping the disk ahead, plus Claude's 401 fall-through to the disk | **worse**: suspend and resume loses its fast retry, and every expiry runs the full chain on a keystroke |
| B: a dead-refresh-token set poisoned by a transient error | P2 | unchanged: more asks, none of which can poison it |
| C: two jails race one single-use refresh token | P1 | unchanged: more round trips, same outcome |
| D: a second writer of the shared file | P3 | latent becomes live |

**Changes to refuse**, each of which reads as an improvement:

| Tempting change | Why it is a regression |
| :--- | :--- |
| Warn and proceed on a flock failure, to avoid a hang | Concurrent jails burn the token, and a revoked grant ([OAuth 2.1 §4.3.1](https://www.ietf.org/archive/id/draft-ietf-oauth-v2-1-15.txt)) means `/login` in every jail. Of the tools surveyed, only MSAL .NET also fails closed; `gh` and msal-python fail open and say so in their source. |
| Unlink the lock file on release, or move to a lock-file library | flock has no stale-lock class, because the kernel releases it when the holder dies, `SIGKILL` included. Lock-file artifacts do, and heartbeat libraries import lock **theft**, which is why Claude's own lock needs a handler that aborts the in-flight request. |
| Derive the lock path per process, per `TMPDIR`, or from a socket name | The rendezvous is an **inode**: two spellings are two locks. |
| Assume Anthropic has a grace window for a just-rotated refresh token | Nothing documents one and nobody has measured one ([item 1](#what-is-still-unmeasured)). |
| Pass the upstream error through faithfully | Destroys P2: one jail can then blank the machine-wide credential. |
| Echo `scope` in the refresh reply for symmetry | Destroys P3: it adds a second writer that does not hold the broker's flock. |

**Follow-ups the analysis recommended**, in order of the regression each prevents. As of
2026-10-16: the lead-time comment beside `BackgroundRefreshLeadSeconds` is written (the lead is now
thirty minutes, above Claude's five-minute threshold, [CL-D5](../design/claude-login-without-interception.md#CL-D5));
the caller-authentication refusal is pinned never to be `invalid_grant`; and a search found no test
pinning P1's routing, the broker's refresh error codes against `invalid_grant`, or P3's missing
`scope`, and the flock wait is still unbounded.

1. **Pin P1, P2 and P3 with tests**: refresh grants route to `action=refresh`, never `action=proxy`;
   no refresh error's top-level `error` is `invalid_grant`, and the terminator never hoists an
   upstream code to the top level; the refresh reply carries no `scope`, or a change that adds it
   writes the second-writer consequence down.
2. **Stop flattening every failure to 400**, at least for diagnosability: give
   `upstream_unreachable` and upstream `429` or `5xx` a status that carries the difference, keeping
   400 for the terminal cases. Change the **status only**, never the top-level `error` (P2), and
   measure the behavioral benefit first ([item 2](#what-is-still-unmeasured)). It is a precondition
   for anyone revisiting on-demand-only refresh.
3. **Bound the flock wait, and record the holder.** `LOCK_EX` blocks with no deadline. A dead
   holder is no risk, since the kernel releases its lock; a live holder wedged in an upstream call
   is, and the 30 s HTTP timeout bounds only the common case. Add a deadline that **reports** a
   distinct error, and write `pid argv0` into the lock file so a waiter can name the holder (MSAL
   .NET writes its process id and name for this reason; the broker opens the file `O_TRUNC` and
   writes nothing). ⚠ A deadline must never become a fail-open: the refusal is the feature.
4. **Consider withholding the real `refresh_token` from the reply, as a separate question.** It
   would turn P1 from "cannot usefully spend it" into "never had it". No path above needs it, and it
   carries real regression risk: Claude persists whatever it receives, the broker's own
   `no_refresh_token` guard keys on a non-empty refresh token, and `/login` mirroring and the
   metadata-shape requirement touch the same file. Verify against a live jail first. (The
   credential view, [behind its switch](#the-credential-view-behind-a-switch), already carries no
   refresh token.)

### What is still unmeasured

Open items from the same analysis. None is a question awaiting a ruling; each needs a
measurement.

1. **Does Anthropic have a reuse or grace interval for a just-rotated refresh token?** Unmeasured by
   anyone. The test is small and destructive if wrong, so it wants a throwaway identity: refresh
   once, then replay the *previous* refresh token at T+1 s, T+15 s and T+45 s, and record whether
   each is accepted and whether the winner's token survives. Until someone runs it, assume zero; a
   favorable answer would change nothing yolo can configure.
2. **Does the 400 flattening cause user-visible dead ends today?** The broker logs the real
   classification; Claude sees a 400. A soak that counts `upstream_unreachable` replies against
   Claude's retry exhaustion would settle whether follow-up 2 above is urgent or merely correct.
3. **Does Claude's own refresh lock ever contend inside one jail?** It serializes sibling Claude
   processes sharing a storage directory, a real configuration here. Nobody has measured how often
   it exhausts its five-retry budget, or what a jail does when it returns `lock_busy`. A stress run
   with eight concurrent jails, whose contenders are the broker's flock, Claude's lock and its
   compare-and-swap save, has never been run.
4. **What happens on a backend without the `/etc/hosts` pin?** P1 and P2 both depend on the pin
   routing the refresh into the terminator; a jail without it reaches the real endpoint directly and
   inherits every failure above. Worth a `yolo check` finding, and worth confirming on `macos-user`,
   where the terminator is declined ([backends carrying the interception](#current-values)).
5. **Is the daemon-auth worker ever live in a jail?** Claude Code's 240 s proactive scheduler belongs
   to Remote Control's daemon. If that daemon ever runs in a jail, it is a *third* refresh authority
   on one credential, with a lead shorter than both yolo's and the CLI's.

## Current values

Every row names where its value is defined, so a row is checkable against that file rather than
against a commit stamp. Vendor rows are measured against **Claude Code 2.1.278** and carry a byte
offset for re-measurement.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Intercepted host | `platform.claude.com`, mapped to `broker_ip` `127.0.0.1` via `--add-host` | `packs/claude-auth/loopholes/claude-oauth-broker/loophole.toml` (`intercepts`, `broker_ip`); emitted by `internal/loopholes/runtime.go` (`runtimeArgsWith`) |
| Terminator listener | `127.0.0.1:443`, HTTP/1.1 pinned, keep-alives disabled | `internal/oauthterminator/oauthterminatorcmd.go` (flag defaults, `srv`) |
| Terminated request shape | `POST` + path prefix `/v1/oauth/token` + JSON `grant_type == "refresh_token"` | `internal/oauthterminator` (`makeHandler`, `IsRefreshGrant`) |
| Proxy destination | `https://` + `UpstreamHost` + path — a constant, not the request's `Host` | `internal/oauthbroker/oauthbroker.go` (`UpstreamHost`); `internal/oauthbroker/http.go` (`DoProxy`) |
| Jail→host hop | the `0600` endpoint file named by `YOLO_SERVICE_CLAUDE_OAUTH_BROKER_ENDPOINT`, re-read on every dial | `internal/oauthterminator/client.go` (`BrokerEndpointEnv`, `AskHostBroker`); `internal/svcendpoint` |
| Per-hop deadline | 30s on each side | `internal/oauthterminator/client.go`; `internal/oauthbroker/http.go` (`httpClient`) |
| Jail-side trust files | `ca.crt`, `server.crt`, `server.key` under `/var/lib/yolo-jail/loopholes/<name>/`, each `:ro` per file; the CA **key** never crosses | `loophole.toml` (`state_files`, `ca_cert`); `internal/loopholes/runtime.go`; `internal/oauthbroker/cert.go` |
| Served leaf | `CN=platform.claude.com`, `SAN DNS:platform.claude.com, DNS:localhost` | `internal/oauthbroker/cert.go` (leaf template) |
| CA and leaf key algorithm | ECDSA P-256, minted in-process; the CA key is never written | `internal/oauthbroker/cert.go` (`mintCAAndLeaf`) |
| CA and leaf lifetime | 10 years (`10 * 365 * 24h`), matching the retired `-days 3650` | `internal/oauthbroker/cert.go` (`certLifetime`) |
| `NotBefore` backdate | 1h, the same slack `internal/svcendpoint` uses | `internal/oauthbroker/cert.go` (`certSkewSlack`) |
| Serials, CA subject | 128-bit random; `O=yolo-jail, OU=local, CN=yolo-jail-claude-oauth-broker` | `internal/oauthbroker/cert.go` (`randomSerial`, `caCommonName`) |
| Mint lock | `cert.lock` under `BrokerDir()`, exclusive `flock`; never mounted into a jail | `internal/oauthbroker/cert.go` (`certLockPath`, `withCertLock`) |
| Swept legacy artifacts | `ca.key`, `ca.srl`, `leaf.cnf`, `server.csr`; a surviving `ca.key` forces a re-mint | `internal/oauthbroker/cert.go` (`legacyOpensslArtifacts`, `caAndLeafAreCurrent`) |
| Mint entry points | a launch, before its argv names the mounts (`mintBrokerCertificates`); daemon start; `--init-ca` (idempotent), `--force-init-ca` (rotates both halves) | `internal/cli/run/brokercerts.go`; `internal/oauthbroker/oauthbrokercmd.go` |
| Spawn deadline | 5s for a jail's just-spawned broker to bind its socket, then the failed-spawn warning (it was a host-wide singleton's until [`HD-R1`](../design/host-daemon-ownership.md#HD-R1)) | `internal/cli/run/loopholesruntime.go` (`serviceReadyTimeoutDefault`) |
| Node/Bun trust var | `NODE_EXTRA_CA_CERTS`, one path — joined as a list by the loophole launcher, then replaced by the boot with one file ([why that matters](#how-the-handshake-is-trusted)) | `internal/loopholes/runtime.go`, `internal/entrypoint/catrust.go`; Claude Code 2.1.278 (`node:tls` compat, offset 22158845) |
| OpenSSL-family trust vars | `NIX_SSL_CERT_FILE`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`, `GIT_SSL_CAINFO` → `$HOME/.yolo-ca-bundle.crt`, unless the user names their own | `internal/entrypoint/catrust.go` (`applyCATrust`), `shell.go`; bound from the workspace in `internal/cli/run/assemble_parts.go` |
| Vendor credential path | `CLAUDE_SECURESTORAGE_CONFIG_DIR ?? CLAUDE_CONFIG_DIR ?? ~/.claude` + `.credentials.json`; yolo sets `CLAUDE_SECURESTORAGE_CONFIG_DIR` to the machine-scope directory on every jail launch but a view launch, and never `CLAUDE_CONFIG_DIR` | Claude Code 2.1.278 (`Wb()`, offset 191037919), 2.1.284 (`ev()`); `packs/claude/pack.json`, `internal/cli/run/claudesecurestorage.go` |
| Shared-credentials join | relative symlink from `.claude/.credentials.json` into the `scope: machine` `.claude-shared-credentials`; still written, and outside Claude's store path since [CL-D22](../design/claude-login-without-interception.md#CL-D22) ([CL-D24](../design/claude-login-without-interception.md#CL-D24)) | `packs/claude/pack.json`; `internal/entrypoint/packhooks.go` (`linkSharedCredential`) |
| Vendor refresh lock | `<storage dir>/.oauth_refresh.lock`, the storage dir being the credential path's directory above; `realpath:false`, stale `60000`, update `5000`. **In the machine-scope directory** since CL-D22, on every jail launch but a view launch, whose lock stays in the workspace's `~/.claude`; whether it contends across Apple Container VMs is unmeasured | Claude Code 2.1.278 (offset 192117058), 2.1.284 (called with `ev()`) |
| Vendor **legacy** refresh lock | `realpath(<storage dir>) + ".lock"` — a second lock, taken after the first, BESIDE the storage directory rather than in it, so CL-D22 does not move it into the machine tier: it lands in the jail home, which is read-only on podman. Any failure to take it but contention is logged and the refresh goes on under the first lock alone | Claude Code 2.1.278 (offset 192117521), 2.1.284 (search `legacy-lock acquire failed`) |
| Vendor credential **write** lock | `<storage dir>/.storage-write`, a lock directory `.storage-write.lock`; `realpath:false`, 10 retries, stale `15000`. In the machine-scope directory since CL-D22, like the refresh lock. The broker takes the same lock for every view write ([CL-D13](../design/claude-login-without-interception.md#CL-D13)) and every write of the shared file ([CL-D25](../design/claude-login-without-interception.md#CL-D25)), waiting at most 2 s and breaking one older than 15 s | Claude Code 2.1.278 (offset 191041435), 2.1.284 (search `.storage-write`); `internal/claudeview/claudeview.go` (`acquireStorageLock`) |
| Broker refresh lock | `refresh.lock` under `BrokerDir()`, which takes no name, socket or pid | `internal/oauthbroker/oauthbrokercmd.go`, `internal/oauthbroker/cert.go` (`BrokerDir`) |
| Broker error codes | `creds_unreadable`, `no_refresh_token`, `upstream_http`, `upstream_bad_response`, `upstream_unreachable` — **never** `invalid_grant` | `internal/oauthbroker/refresh.go` (`DoRefresh`) |
| Client id, beta header | `9d1c250a-e61b-44d9-88ed-5944d1962f5e`; `oauth-2025-04-20` — byte-identical to the vendor's | `internal/oauthbroker/oauthbroker.go` (`ClientID`, `OAuthBetaHeader`); Claude Code 2.1.278 (offset 189496381) |
| Backends carrying the interception | podman only, and only with the credential view off — Apple Container drops the record whole, `macos-user` declines the terminator by name | `internal/loopholes/runtime.go` (`admitsJailSideEffects`); `internal/cli/run/jaildaemondecline.go` |
| Credential-view switch | `YOLO_CLAUDE_CREDENTIAL_VIEW`: off on every backend and at `yolo host --`; `1` turns it on. At the host it registers a view in `~/.local/share/yolo-jail/host-agents/<pack>` under runtime `host` and sets `CLAUDE_SECURESTORAGE_CONFIG_DIR` there ([CL-D27](../design/claude-login-without-interception.md#CL-D27)) | `internal/claudeview/claudeview.go` (`SwitchEnv`, `DefaultOn`, `HostLocation`); `internal/cli/hostclaudeview.go` |
| Canonical login and view registrations | `claude-credentials.json` and `claude-views/` under `BrokerDir()`, never mounted | `internal/oauthbroker/store.go`, `internal/oauthbroker/views.go` |
| View retirement on Off | exact-location metadata-only removal under `refresh.lock` on every Off jail launch; host views excluded; nonfatal warning naming `yolo claude-auth status` on error | `internal/oauthbroker/viewretirement.go` (`RetireViewRegistration`), `internal/cli/run/claudecredentialview.go` (`registerClaudeCredentialView`) |
| Refresh floors and cadence | the two-floor pair and the background refresher | owned by [`agent-credentials.md`](agent-credentials.md#current-values), not restated here |
