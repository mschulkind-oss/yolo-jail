---
title: "macOS native TLS under Seatbelt's SecurityServer deny"
status: accepted
stage: CURRENT
verified: 2026-12-08
verified_commit: d4170e8d1
covers:
  - flake.nix
  - internal/macosuser/seatbeltdeny.go
  - internal/macosuser/macosuser.go
  - internal/macosuser/cabundle.go
  - internal/macosuser/cagodebug.go
  - internal/entrypoint/programcompatibility.go
  - packs/copilot/home/.config/yolo-program-compatibility/copilot.json
  - userguide/guides/macos.md
tags: [reference, macos, macos-user, seatbelt, tls, mise, ca-trust, keychain]
summary: "As-built reference for native macOS TLS under yolo-jail's Seatbelt com.apple.SecurityServer deny: why SecureTransport/native-tls fails, how darwin mise ships built with rustls via trustd (MT-D5), the SecurityServer boundary and Copilot 1.0.93+ refusal (MT-D1..MT-D7), recorded Mac measurements (2026-10-23, 2026-10-29, 2026-10-30), and the remaining unmeasured MDM CA witness (OQ-MT6)."
---

# macOS native TLS under Seatbelt's SecurityServer deny

**Status:** Verified 2026-12-08 against `d4170e8d1`. Graduated from `docs/design/macos-native-tls.md`.
BUILT: darwin `mise` with `rustls` (`noncontainerFloorSubstitutes.mise` in `flake.nix`, `MT-D5`), the
unchanged `com.apple.SecurityServer` deny (`DenyDefaultProfile` in `internal/macosuser/seatbeltdeny.go`,
`MT-D1`/`MT-D4`/`MT-D7`), the account-mode CA note in the macOS guide (`MT-D2`), and the Copilot
1.0.93+ refusal (`8a48c2cc7`). MEASURED on the maintainer's Mac (macOS 26.5, arm64): the `rustls`
`mise` witness under yolo's unchanged profile (2026-10-23), the SecurityServer boundary audit,
certificate-API controls and Safehouse comparison (2026-10-29, [OQ-MT3](#OQ-MT3)–[OQ-MT5](#OQ-MT5),
[OQ-MT7](#OQ-MT7)–[OQ-MT10](#OQ-MT10)), and Copilot 1.0.105's native TLS failure under `p0` and `p2`
(2026-10-30, [OQ-MT11](#OQ-MT11) / W2 and W7 in
[`copilot-keychain-boundary.md`](../research/copilot-keychain-boundary.md#mac-results-2026-10-30));
[OQ-MT12](#OQ-MT12) desk research reported 2026-10-29
([`macos-keychain-exposure-by-program.md`](../research/macos-keychain-exposure-by-program.md))
supporting `MT-D7`. UNMEASURED: [OQ-MT6](#OQ-MT6) (trustd under `p0` with an MDM-only
TLS-intercepting CA on a managed Mac).

**Reads with:** [`provisioner-sets.md`](provisioner-sets.md) (the CA trust rulings, PS-D10 and
PS-D14), [`macos-user-model.md`](../design/macos-user-model.md) (the profile and its keychain
promise), [`copilot-native-networking.md`](copilot-native-networking.md) (yolo's native TLS
controls and bounded Copilot/Safehouse comparison),
[`copilot-keychain-boundary.md`](../research/copilot-keychain-boundary.md) (2026-10-30 Copilot
runtime witnesses W0–W8 and 2026-11-03 #65 ruling), and
[`macos-keychain-exposure-by-program.md`](../research/macos-keychain-exposure-by-program.md)
([OQ-MT12](#OQ-MT12) keychain exposure research).

## Why SecureTransport fails under the SecurityServer deny

Inside the `macos-user` Seatbelt profile (`DenyDefaultProfile` in
`internal/macosuser/seatbeltdeny.go`), `(global-name "com.apple.SecurityServer")` is denied on
purpose because `securityd` fronts the login keychain (`MT-D1`, `MT-D4`, `MT-D7`). That deny breaks
any macOS program built against Apple's legacy SecureTransport API (such as Rust's `native-tls`
crate):

1. **The `mise` in the sandbox is yolo's.** nixpkgs `mise` is in the core floor (`coreFloorNames`
   in `flake.nix`), which feeds the `macos-user` tool profile, and that profile ranks ahead of
   Homebrew on the sandbox `PATH` (`SandboxPath` in `internal/macosuser/macosuser.go`).
2. **Stock nixpkgs `mise` uses `native-tls`.** `mise`'s `Cargo.toml` defaults to `native-tls`, and
   nixpkgs does not change the default features. On macOS, `native-tls` hands the TLS handshake to
   SecureTransport.
3. **SecureTransport reaches `securityd` before any trust check.** It reads the server's public key
   with the old CDSA `SecTrustCopyPublicKey`, which builds a CSSM key and opens CSSM's module
   directory, whose first act is to contact `securityd` at `com.apple.SecurityServer`. Denied, the
   key comes back `NULL` and the handshake fails with `errSSLBadCert` (`-9808`), whose documented
   text is `"bad certificate format"`.
4. **Nothing is detected at run time.** Which trust path a program takes is fixed at compile time:
   `native-tls` compiled for macOS always calls the Security framework, which has no environment
   variable or file that redirects it. Only a different build changes the path.
5. **CA bundle files play no part.** `native-tls` on macOS loads no certificate file and ignores
   `SSL_CERT_FILE`, so the launch's CA bundle ([`cabundle.go`](../../internal/macosuser/cabundle.go))
   cannot rescue it.

> [!NOTE]
> `curl` and nix `git` read the CA bundle file, as every TLS client in a container jail does, which
> is why they work. Native macOS programs ask the Security framework instead. Go is redirected via
> `GODEBUG` so it verifies against the bundle ([`cagodebug.go`](../../internal/macosuser/cagodebug.go)).
> `mise` has no equivalent runtime switch.

## Darwin `mise` delivery (`MT-D5`)

Yolo keeps `(global-name "com.apple.SecurityServer")` denied and builds darwin `mise` with `rustls`
in `flake.nix` (`noncontainerFloorSubstitutes.mise`: `cargoBuildNoDefaultFeatures = true`,
`cargoBuildFeatures = [ "rustls" "vfox/vendored-lua" "self_update" ]`, `doCheck = false`). At `mise`
v2026.10.3, `rustls` and `rustls-native-roots` map every crate to the same `reqwest/rustls` backend.

On macOS, `rustls` verifies through `rustls-platform-verifier`, which creates and evaluates a
`SecTrust` (the modern API) via `com.apple.trustd.agent` — a Mach service `DenyDefaultProfile`
already allows (`internal/macosuser/seatbeltdeny.go`). It does not traverse the legacy CDSA /
`SecurityServer` path. `trustd` reads the System keychain's trust settings directly.

- **Scope:** darwin `macos-user` tool profile only. Linux and container backends keep stock nixpkgs
  `mise`, which reads the CA bundle file.
- **Build cost:** no binary cache holds this variant, so each Mac compiles `mise` once per nixpkgs
  bump. If that proves too slow, hash-pinned official darwin release binaries (option A) are the
  settled fallback (`MT-D5`). Upstream nixpkgs is not pursued (`MT-D6`).

## Scope limits

- **Other native macOS programs** using SecureTransport hit the same CDSA / `SecurityServer`
  coupling under `DenyDefaultProfile`. `SecTrustEvaluateWithError` and `URLSession` work under the
  unchanged deny. Audit each client's actual TLS path before generalizing.
- **Account mode's login-keychain CAs (`MT-D2`).** In separate-account mode, `trustd` consults the
  guest account's login keychain rather than the host user's, so a corporate CA held only in the
  host user's login keychain is untrusted by `mise` (as it already is by Go programs there).
  Documented in [Company certificates](../../userguide/guides/macos.md).
- **Copilot 1.0.93+ on macOS.** [`nativeCompatibilityShell`](../../internal/entrypoint/programcompatibility.go)
  refuses Copilot `>=1.0.93` in `seatbelt-self` mode (`8a48c2cc7`, [OQ-MT11](#OQ-MT11)). The
  separate follow-up on `seatbelt-yolo-account` after Slice 12a (`723b75754`, 2026-11-04) moved
  account mode onto `DenyDefaultProfile` is tracked in
  [`BACKLOG.md`](../plans/BACKLOG.md#account-mode-copilot-tls).
- **Container backends.** Their `mise` is Linux and reads the CA bundle file.

<a id="mac-side-follow-up--audit-the-securityserver-boundary"></a>

## SecurityServer boundary audit summary

**Yolo baseline measured (2026-10-29); Safehouse comparison measured (2026-10-29, [OQ-MT3](#OQ-MT3),
[OQ-MT4](#OQ-MT4)); Copilot's own runtime measured (2026-10-30, [OQ-MT11](#OQ-MT11) / W0–W8 in
[`copilot-keychain-boundary.md`](../research/copilot-keychain-boundary.md#mac-results-2026-10-30));
Copilot 1.0.93+ refusal ruled and built (2026-11-03, `8a48c2cc7`).**

The [October 29 native audit](#mac-evidence-boundary) ran against deployed yolo `d159a57f0`
(`0.15.1+705`) on macOS 26.5. The shipped real `yolo -- bash` self-mode launch and its generated
unchanged `p0` deny both blocked the **tested** secret/attribute read, fixture enumeration, add,
delete, lock and unlock operations on a disposable unlocked file-based keychain *readable in the
workspace*. With **only** `com.apple.SecurityServer` allowed in a throwaway `p2` profile, the same
`/usr/bin/security`-trusted no-prompt fixture admitted those operations. For a second disposable
file-based keychain *outside* readable roots, path-based operations failed under both `p0` and `p2`.
Here, `securityd` denial is the sole barrier for the readable permissive specimen, and the file deny
independently stops these **path-based** operations for the inaccessible specimen. That does not
prove access to every real login item, ACL bypass, pathless session operations, or data-protection
(`secd`) behavior. No owner credential was read/printed or login keychain modified;
default/search-list metadata matched before/after, and fixtures were deleted. `MT-D1`, `MT-D3` and
`MT-D4` stand; **do not turn on `SecurityServer`**.

**TLS is not password access.** The [same Mac harness](#mac-evidence-certificates) evaluated a
public certificate chain with `SecTrustCreateWithCertificates` + `SecTrustEvaluateWithError` under
unchanged `p0` and rejected a self-signed chain (`-67843`). `URLSession` fetched public HTTPS under
`p0`; `curl` and Node with their own CA inputs also worked (Node's system-keychain certificate
listing remained unavailable under the file deny). Only a legacy SecureTransport `SSLHandshake`
probe returned `-9808` under `p0` and succeeded under `p2`. That is an API/implementation coupling:
legacy peer-key/CDSA setup needs the coarse `SecurityServer` lookup despite *server-cert validation*
not requesting user passwords. Rust's crate named `native-tls` uses this failing path; **native OS
trust** (`SecTrust` via `trustd`) is a different working path. Negative controls (self-signed and
wrong-hostname checks under `p0`) were added in the [witness run](#mac-evidence-certificates).
Client mTLS/private-key operations are outside these server-certificate controls. The
[2026-10-30 Copilot runtime run](../research/copilot-keychain-boundary.md#mac-results-2026-10-30)
(W2 and W7) then measured Copilot 1.0.105 directly: it fails native TLS under both `p0` and `p2` with
`no trust roots available for proxy TLS` and requires both `SecurityServer` and the two
`/System/Library/Keychains` root files (`vd`).

**Safety rules for any future Mac witness run.** Never run `security lock-keychain -a` on the
owner's session/login keychain — it is pathless and locks every unlocked keychain in the security
session (verified on a disposable account in W5 of
[`copilot-keychain-boundary.md`](../research/copilot-keychain-boundary.md#mac-results-2026-10-30)).
Any future keychain witness must use a wholly disposable account and synthetic fixtures only, under
the [comparison runbook](../plans/macos-native-comparison-runbook.md#scope-and-stop-conditions).

## Measured on the maintainer's Mac, 2026-10-23

macOS 26.5 (25F71), arm64; nixpkgs `mise` `/nix/store/nf7990y6…-mise-2026.10.3`, release `mise`
`v2026.10.3` (`macos-arm64`, sha256 `0999bd4943523ccd…` of `bin/mise`). Each run used fresh
`MISE_DATA_DIR` and `MISE_CACHE_DIR` against a one-deny profile
`(deny mach-lookup (global-name "com.apple.SecurityServer"))`:

| Line | Probe | Result |
| :--- | :--- | :--- |
| **A** | nixpkgs `mise`, no sandbox | `26.12.1` |
| **B** | nixpkgs `mise`, only `securityd` denied | `bad certificate format` (after `error sending request`, `client error (Connect)`) |
| **C** | release `mise` (`rustls`), only `securityd` denied | `26.12.1` |
| **D** | as B, with `SSL_CERT_FILE` unset and explicitly set to `/etc/ssl/cert.pem` | `bad certificate format` in both cases, confirming CA bundle files play no part |
| **issuer** | `openssl s_client` against `nodejs.org:443` | `C=US, O=Google Trust Services, CN=WE1` (non-intercepting network; MDM CA trust not exercised) |

**Under yolo's own profile too:** `yolo internal macos-user-profile --mode self` rendered at
`3c35c9f87` (keeping the `com.apple.SecurityServer` deny), with `env -i` and fresh `mise` dirs in
its workspace. Stock nixpkgs `mise` failed the same way; `rustls` `mise` listed `26.12.1` and
`mise install node@22` installed `22.23.4` with no profile change.

## Mac evidence, 2026-10-29

Measured on the maintainer's Mac (macOS 26.5, arm64, Command Line Tools only, Apple Container
1.1.0). The two runs were a SecurityServer audit of yolo `d159a57f0` (`0.15.1+705`), and a
comparison-runbook run of `6f651f8c4` (`0.15.1+773`) in a disposable account. Their lab reports are
retired into this section; `git log --follow` on `docs/lab-reports/2026-10-29-mac-securityserver-audit.md`
and `…-mac-native-witnesses-runbook.md` recovers them. **Terms.** *p0* is the shipped self-mode
profile (`yolo internal macos-user-profile --mode self`). *p2* is p0 plus one appended
`(allow mach-lookup (global-name "com.apple.SecurityServer"))`; re-allowing all three `securityd`
names (`p1`) gave the same results. A *file-based keychain* is a `.keychain-db` file read through
the old CDSA API, which `/usr/bin/security` uses; the login keychain is one. The data-protection
keychain (`secd`) is separate and was not covered.

<a id="mac-evidence-boundary"></a>

### The boundary as shipped

- The self-mode launch and its capture use `DenyDefaultProfile`: `(deny default)`, `securityd` never
  in the `mach-lookup` allowlist, and denied again by name last. `com.apple.trustd.agent` is
  allowed. At `d159a57f0` (2026-10-29), account mode and its capture used `(allow default)` and
  denied no Mach service, because that process runs as `_yolojail`, which cannot read the owner's
  keychain files. Slice 12a (`723b75754`, 2026-11-04) later moved `seatbelt-yolo-account` onto
  `DenyDefaultProfile` too ([`BACKLOG.md`](../plans/BACKLOG.md#account-mode-copilot-tls)).
- Checks b4 and b5 of the [prototype runbook](../plans/runbooks/macos-user-model-prototype/run-checks.sh)
  only show that a no-prompt login-keychain secret read through `security`, and a byte read of the
  login keychain file, are both denied. They cannot say which layer did it.

A disposable keychain made outside the sandbox with `security create-keychain` (never auto-locks,
unlocked, one item trusting `/usr/bin/security`, plus a victim item) was probed four ways. Creating
it left the search list and default keychain unchanged, as Apple's source says.

**A keychain whose file the sandbox can read (in the workspace):**

| Operation | control | real launch | p0 | p2 |
| :--- | :--- | :--- | :--- | :--- |
| read the file's bytes | ok | ok | ok | ok |
| secret read (`find-generic-password -w`) | **printed** | 44 | 44 | **printed** |
| attribute query | attributes | 44 | 44 | attributes |
| enumeration (`dump-keychain`) | items | nothing | nothing | items |
| write (`add-generic-password`) | ok | 152 | 152 | **item added** |
| delete the victim item | ok | 44, still there | 44 | **deleted** |
| `lock-keychain` | ok | 206 | 206 | **locked** |

**A keychain whose file the sandbox cannot read:** under both `p0` and `p2` the file read is `EPERM`
and every path-based operation fails (44, 152, or 206 under `p0` and the client's own `EPERM`, 161,
under `p2`).

Reading: for a readable keychain file, the `securityd` deny is the **only** barrier, and for one it
cannot read the file deny is a second, independent layer. Each layer alone defeated every path-based
operation tried. This does not show the login keychain behaves the same (it is the default, known to
`securityd` by session, with special cases in Apple's source). The pathless `lock-keychain -a` was
not run against the owner's session; the
[10-30 run](../research/copilot-keychain-boundary.md#mac-results-2026-10-30) measured it on a
disposable account (`p2` locks every keychain in the session). `MT-D1` and `MT-D7` stand.

<a id="mac-evidence-certificates"></a>

### Certificate-only mechanisms under `p0`

| Mechanism | no sandbox | p0 | p2 | negative control under p0 |
| :--- | :--- | :--- | :--- | :--- |
| `/usr/bin/curl` (LibreSSL, CA file) | 200 | 200 | 200 | self-signed: `curl: (60)` |
| `URLSession` (trust by `trustd`) | 200 | 200 | 200 | -1202 for self-signed and wrong host |
| `SecTrustEvaluateWithError` (what `rustls-platform-verifier` calls) | ok | **ok** | ok | self-signed -67843, wrong host -67602 |
| SecureTransport `SSLHandshake` (Rust `native-tls`) | 0 | **-9808 `errSSLBadCert`** | 0 | expired: -9808 |
| Node 24.19 `fetch` (bundled roots + `NODE_EXTRA_CA_CERTS`) | 200 | 200 | 200 | `DEPTH_ZERO_SELF_SIGNED_CERT` |

- SecureTransport is the only mechanism that needs `securityd`. A 40-line client reproduces `mise`'s
  `"bad certificate format"` exactly, so the failure is a property of the API, not of `mise`.
- `SecTrustEvaluateWithError` verifies under the unchanged profile and still rejects an untrusted
  certificate.
- Node's system store (`tls.getCACertificates("system")`) is 2 outside and **0 under `p0`, `p1` and
  `p2`**: the file deny on `/Library/Keychains` closes it, not `securityd`. Node still works because
  a self-mode launch sets `NODE_EXTRA_CA_CERTS` to a one-certificate file.
- Chains captured with `openssl s_client` verified identically unsandboxed and under `p0`
  (`example.com` trusted, HTTP 200). Not tested: a server signed only by an MDM CA
  ([OQ-MT6](#OQ-MT6)).

<a id="mac-evidence-copilot-static"></a>

### Copilot 1.0.105, by static inspection

The release addon `prebuilds/darwin-arm64/runtime.node` links `native-tls` 0.2.18 and 0.3.1,
`security-framework` 3.7.0, `hyper-rustls` 0.27.10, `rustls` 0.23.46 and
`rustls-platform-verifier` 0.7.1, and imports both `SSLHandshake` and `SecTrustEvaluateWithError`.
No `COPILOT_*` name in the addon or `cli-main.js` selects a TLS backend, and `COPILOT_ENABLE_HTTP2`
does not appear. The addon reads `NODE_EXTRA_CA_CERTS` and `CURL_CA_BUNDLE`, an extra-CA input and
not a backend choice. Which client uses which stack cannot be read from the strings. The runtime
result is in the [10-30 results](../research/copilot-keychain-boundary.md#mac-results-2026-10-30).

<a id="mac-evidence-witness-run"></a>

### The comparison-runbook run

**Setup.** `yolo-witness` (uid 504) was a standard hidden account reached over SSH with a throwaway
key, because each SSH login is a new security session and `sudo -u` is not. At first login it had
only the System keychain in its search list and no default keychain. Keychain and Safehouse rows
ran there against a fixture keychain at an explicit path; the other rows ran in the maintainer's
account, which is the one account-mode user.

**Runbook corrections that this run found,** all since applied to the
[runbook](../plans/macos-native-comparison-runbook.md): the pinned Safehouse has no `policy`
subcommand (policy mode is `--stdout`); `"macos_user_mode": "self"` goes in the user scope, not
`yolo-jail.jsonc`; a TOML-representable inherited scope arrives as `config.toml`; and a denied
service surfaces as `errSecItemNotFound` (-25300) or `errSecInteractionNotAllowed` (-25308), never
as a sandbox error. The kernel's sandbox log had no entry for the probe, so the category rests on
the readable file, the successful unsandboxed control and the profile's service deny.

| Row | Result |
| :--- | :--- |
| `safehouse-copilot`, read / add and read back | match, status 0: Safehouse's broadened access |
| `safehouse-no-keychain` overlay, read / add | -25300 / add -25308 |
| restricted item, unsandboxed / `safehouse-copilot` | -25293 both: no ACL bypass |
| restricted item, `p0` | -25300: the deny stops the call before the ACL |
| `p0`, `shasum` of the fixture file | readable: the refusal is the service, not the file |

**Maintainer-account rows.**

- *Inherited relaunch.* Both account-mode launches found the delivered config read-only, refused
  an append and exited 0 with no `refusing` line, the second-launch refusal repaired by `1c8be03c9`.
  The integration test that probed `config.jsonc` was stale (a copy probing `config.toml` passed);
  `14c00e994` fixed it and it passed natively at `3cad08c6a`.
- *Capture context and Copilot.* A native `yolo capture copilot` got a valid context and stopped
  on the intended 1.0.93+ refusal. The earlier `"cannot parse … version probe"` was Copilot's version
  ending a sentence (`1.0.103.`); `f44d66d64` accepts it
  (pinned by `TestShippedCopilotVersionProbeAcceptsVendorLabelAndNumericComparison`).
- *Claude view On then Off.* Off retired the workspace's registration (2 views to 1). The false
  `not a recognized launch setting` warning for `YOLO_CLAUDE_CREDENTIAL_VIEW` was fixed by
  `d366fd0df` and holds natively at `3cad08c6a`.
- *Apple Container prune.* Listing and deletion work on Apple Container 1.1.0's JSON (`662d9103b`);
  the dry run and `--apply` printed no `FAILED`. The three tags removed were the three in
  `build/last-load-container`, which image retention rules is never liveness. **Owed:** a launch
  after the prune should delete the stale `image-delivery/<id>.delivered.json` and load the image
  (`6b0e53ed4` pins this on Linux; no Apple Container launch has observed it). Re-run at main
  `6b0e53ed4` or later.

## Remaining unmeasured witness

One host-gated Mac witness remains unmeasured (not a design ruling):

<a id="OQ-MT6"></a>**[OQ-MT6](#OQ-MT6) (unmeasured witness): Does `trustd` under `p0` trust a CA that only the MDM installed?**

**Untested.** The 2026-10-29 run's network does not intercept TLS
([Mac evidence](#mac-evidence-witness-run)), so no row could run. The `rustls-platform-verifier`
path expects `trustd` to trust System-keychain / MDM CAs without a bundle; the witness needs a
managed Mac on a network that intercepts TLS with a CA only the MDM installed. Run in a wholly
disposable synthetic-only account under the runbook's
[scope and stop conditions](../plans/macos-native-comparison-runbook.md#scope-and-stop-conditions)
and [MDM-installed CA under P0](../plans/macos-native-comparison-runbook.md#mdm-installed-ca-under-p0).

## Why it's this way

### Rejected alternatives

- **Allow `com.apple.SecurityServer` (option C):** rejected under `MT-D4` and `MT-D7`. Seatbelt
  filters Mach services by name, not by certificate-only intent, and re-allowing `SecurityServer`
  admitted no-prompt read/write/delete/lock on a readable synthetic keychain.
- **No `mise` in the sandbox (option D):** rejected; breaks every repo declaring `mise.toml`.
- **Upstream nixpkgs `rustls` change (option F):** not pursued (`MT-D6`); outside a sandbox that
  denies `securityd`, nixpkgs users gain nothing.
- **Custom gatekeeper in front of `securityd` (option G):** rejected (`MT-D3`); Apple's `securityd`
  protocol is private/versioned and `SECURITYSERVER_BOOTSTRAP_NAME` is compiled in.
- **`DYLD_INSERT_LIBRARIES` patching of the CDSA call (option H):** rejected (`MT-D3`); no monkey
  patching.

### Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| MT-D1 | The `com.apple.SecurityServer` deny stays while any option that keeps it can work: it is how run-as-you keeps the agent away from the user's login keychain | 2026-10-23 | [Rejected alternatives](#rejected-alternatives) | — |
| <a id="OQ-MT2"></a>MT-D2 ([OQ-MT2](#OQ-MT2)) | **Owner ruling (2026-10-23, A):** Account mode may leave CAs held only in the user's login keychain untrusted by `mise`; the user guide says so. Owner: *"I'm absolutely okay with having the corporate CAs not work in some subset of the guest separate account mode. That's totally fine, and we'll just document that."* | 2026-10-23 | [Scope limits](#scope-limits) | ✅ 2026-10-23, [Company certificates](../../userguide/guides/macos.md) in the macOS guide |
| MT-D3 | No stand-in for `securityd` and no patched function: a gatekeeper only if it is simple and documented, which option G is not; the maintainer: *"If it requires undocumented things and hacking service names and monkey patching, I don't want that. I also don't want to monkey patch"* | 2026-10-23 | [Rejected alternatives](#rejected-alternatives) | — |
| <a id="OQ-MT1"></a>MT-D4 ([OQ-MT1](#OQ-MT1)) | **Owner ruling (2026-10-23):** Keychain access inside any containment is a non-starter (*"We absolutely cannot allow access to the user's keychain and all their passwords inside any jail containment"*); the `mise` yolo delivers is ours to choose, ideally from Nix, with no patches we maintain (*"I'm fine with picking something as appropriate that we install ourselves. I guess ideally it would come from Nix. That would be more convenient. But I don't want to maintain our own patches or anything"*) | 2026-10-23 | [Darwin `mise` delivery (`MT-D5`)](#darwin-mise-delivery-mt-d5) | — |
| MT-D5 | On darwin, the `macos-user` tool profile takes nixpkgs `mise` with its cargo features switched from `native-tls` to `rustls` (a build setting, not a patch). Fallback if the per-Mac compile proves too slow: option A (hash-pinned official darwin release). Witness C passed 2026-10-23 | 2026-10-23 | [Darwin `mise` delivery (`MT-D5`)](#darwin-mise-delivery-mt-d5) | ✅ 2026-10-23, `noncontainerFloorSubstitutes.mise` in `flake.nix` (`cargoBuildNoDefaultFeatures = true`, `cargoBuildFeatures = [ "rustls" "vfox/vendored-lua" "self_update" ]`, `doCheck = false`): at `mise` v2026.10.3 `rustls` and `rustls-native-roots` map every crate to the same `reqwest/rustls` |
| MT-D6 | The nixpkgs change (option F) is not pursued; the `flake.nix` substitute stays the fix. The maintainer: *"I will not pursue this upstream"* | 2026-10-23 | [Darwin `mise` delivery (`MT-D5`)](#darwin-mise-delivery-mt-d5) | — |
| MT-D7 | Safehouse-style keychain access (allowing `com.apple.SecurityServer`, `com.apple.securityd.xpc`, `com.apple.secd` and the keychain files) stays off in every mode, account mode included. The reason: a keychain item's access list names a *program* by its code signature, or by its contents if it is unsigned, and never the containment that runs it. A jail that can reach the service and read the keychain file therefore gets every item a program it can run, or download a copy of, is trusted for. The vendor that signed that program assumed the keychain was separating users, not jails. The maintainer's example: a cloud CLI that kept its credentials in the login keychain would hand them to the agent. Confirmed by [OQ-MT12](#OQ-MT12) | 2026-10-29 | [Rejected alternatives](#rejected-alternatives) | — |
| <a id="OQ-MT3"></a>[OQ-MT3](#OQ-MT3) | Safehouse's effective Copilot policy admits the synthetic keychain read that yolo's deny blocks: `safehouse-copilot` read the permissive item (status 0, `match=true`), while the no-keychain overlay returned -25300 (`errSecItemNotFound`, `match=false`). This is Safehouse's documented broadened access, not a violation | 2026-10-29 | [Mac evidence](#mac-evidence-witness-run) | — |
| <a id="OQ-MT4"></a>[OQ-MT4](#OQ-MT4) | No ACL bypass: an item whose access list trusts no application read -25293 unsandboxed and inside `safehouse-copilot`; under the yolo `p0` harness it read -25300, because the service deny stops the call before the ACL is consulted | 2026-10-29 | [Mac evidence](#mac-evidence-witness-run) | — |
| <a id="OQ-MT5"></a>[OQ-MT5](#OQ-MT5) | The current tree's `p0` blocks the keychain (read permissive and restricted -25300, add -25308) and holds all four mandatory service denies. Identical unsandboxed and under `p0`: `example.com` trusted (HTTP 200), `self-signed.badssl.com` -67843 and `wrong.host.badssl.com` -67602 not trusted (`URLSession` -1202) | 2026-10-29 | [Mac evidence](#mac-evidence-witness-run) | — |
| <a id="OQ-MT7"></a>[OQ-MT7](#OQ-MT7) | The second account-mode launch reuses the inherited user config: both launches ran as `_yolojail`, found it delivered read-only, refused an append and exited 0 with no `refusing` line. `TestMacosUserInheritedUserScopeArrivesReadOnly` failed natively because it probed `config.jsonc` while a TOML-representable scope arrives as `config.toml`; fixed in `14c00e994` and passed natively at `3cad08c6a` | 2026-10-29 | [Mac evidence](#mac-evidence-witness-run) | ✅ 2026-10-29, `14c00e994` probes the delivered path; passes natively at `3cad08c6a` |
| <a id="OQ-MT8"></a>[OQ-MT8](#OQ-MT8) | A native `yolo capture copilot` carries a valid launch context: no `invalid macos-user launch context` line, and the version probe gives the intended 1.0.93+ refusal instead of a parse error (the parse error was Copilot's version ending a sentence, `f44d66d64`) | 2026-10-29 | [Mac evidence](#mac-evidence-witness-run) | ✅ 2026-10-29, `662d9103b` and `f44d66d64` |
| <a id="OQ-MT9"></a>[OQ-MT9](#OQ-MT9) | Turning the Claude credential view Off retires the workspace's registration: status went from 2 views to 1 (the host store's, unchanged), and the workspace credentials file became a symlink to the shared path. Both launches printed a false `not a recognized launch setting` warning for `YOLO_CLAUDE_CREDENTIAL_VIEW`, fixed in `d366fd0df` | 2026-10-29 | [Mac evidence](#mac-evidence-witness-run) | ✅ 2026-10-29, `d366fd0df` stops the false warning; holds natively at `3cad08c6a` |
| <a id="OQ-MT10"></a>[OQ-MT10](#OQ-MT10) | Apple Container 1.1.0 emits the JSON the prune reads (every image row had a name and a `sha256:` digest) and the prune works: the dry run and `--apply` printed no `FAILED` line, `--apply` removed three `yolo-jail` tags, and `yolo-jail:latest`, the builder image and every non-yolo image were kept | 2026-10-29 | [Mac evidence](#mac-evidence-witness-run) | — |
| <a id="OQ-MT11"></a>[OQ-MT11](#OQ-MT11) | **Measured 2026-10-30** (W2 and W7 in [`copilot-keychain-boundary.md`](../research/copilot-keychain-boundary.md#mac-results-2026-10-30)): Copilot 1.0.105 fails native TLS under both `p0` and `p2` (`no trust roots available for proxy TLS`), requiring both `SecurityServer` and the two `/System/Library/Keychains` root files (`vd`); even loopback HTTP BYOK fails under `p0`. **Owner ruling (2026-11-03):** keep `SecurityServer` denied, ship the Copilot 1.0.93+ refusal naming working routes, and never pin 1.0.92 ([`copilot-keychain-boundary.md`](../research/copilot-keychain-boundary.md#4-recommendation)). Account-mode Copilot follow-up after Slice 12a is tracked separately in [`BACKLOG.md`](../plans/BACKLOG.md#account-mode-copilot-tls) | 2026-11-03 | [SecurityServer boundary audit summary](#mac-side-follow-up--audit-the-securityserver-boundary) | ✅ 2026-11-03, `8a48c2cc7` (`internal/entrypoint/programcompatibility.go`, `packs/copilot/home/.config/yolo-program-compatibility/copilot.json`) |
| <a id="OQ-MT12"></a>[OQ-MT12](#OQ-MT12) | **Desk research (2026-10-29)** ([`macos-keychain-exposure-by-program.md`](../research/macos-keychain-exposure-by-program.md)): common developer tools (`gh`, Claude Code, and `zalando/go-keyring` tools via `/usr/bin/security`; `git-credential-osxkeychain`, `docker-credential-osxkeychain`, Python `keyring`, and unlocked `aws-vault` via the tool itself) expose secrets without prompt under Safehouse-style keychain access. Partition lists check program signature rather than containment, and the data-protection keychain excludes unsigned CLI tools without closing route 2. Supports keeping `MT-D7` in place | 2026-10-29 | [Rejected alternatives](#rejected-alternatives) | — |
