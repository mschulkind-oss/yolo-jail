// Package loopholedecl is the loophole manifest SCHEMA — what a `manifest.jsonc`
// may say, plus the static validation of it, and nothing about what any of it
// MEANS at runtime.
//
// # Why it is a separate package
//
// docs/reference/loophole-system.md#where-the-schema-lives-and-why-it-is-a-leaf
//
// `internal/packload` cannot import `internal/loopholes`. It is a cycle, and it is
// measured rather than assumed:
//
//	$ go list -f '{{join .Imports "\n"}}' ./internal/loopholes | rg yolo-jail
//	…/internal/config …
//	$ go list -deps ./internal/config | rg packload
//	…/internal/packload
//
// So `loopholes` → `config` → `packload`, and a pack's FOOTPRINT — the one screen
// where the whole trust story lands, which must report the daemon argv a pack
// would run on your machine — would have nothing to decode the payload with. A
// footprint that cannot read the manifest degrades the consent string to a bare
// `loophole <name>`: a string that never changes no matter what the daemon
// becomes. Hence a leaf.
//
// It is dependency-free on the rest of the repo apart from the three measured leaf
// decoders (`json5`, `jsonx`, `pytext`), for the same reason `packdecl`
// (kinds.go) and `pluginpack` (pluginpack.go) are: everything that reads a
// manifest — the host CLI's footprint and install approval, `yolo pack lint`, the
// runtime registry, and the in-jail entrypoint — has to be able to import it, so
// it may import none of them. Verify with:
//
//	$ go list -deps ./internal/loopholedecl | rg yolo-jail
//
// which must show this package plus json5/jsonx/pytext and nothing else.
//
// # What does NOT live here
//
// PARSE + STATIC VALIDATION ONLY. No `exec.LookPath`, no `os.Stat` of anything a
// manifest NAMES, no predicate evaluation, no token substitution against a real
// host path. Those are `internal/loopholes`: `requires` evaluation, state dirs,
// `RuntimeArgsFor`, discovery, `SetEnabled`. Concretely, the fields this package
// returns are RAW — `ca_cert` still says `{state}/ca.crt`, a `host_daemon.cmd`
// still says `{loophole_dir}/srv.py`, a bind-mount host still says
// `${XDG_RUNTIME_DIR}/pulse/native` — because resolving any of them requires
// knowing where yolo keeps state, what the module's real path is, and what the
// environment holds, none of which is a fact about the schema.
//
// The one filesystem touch is LoadDir reading THE MANIFEST ITSELF, which is what
// makes the schema decodable from a directory path by a caller that knows nothing
// about loopholes (the same shape as `pluginpack.Load`). It never stats a
// referent.
package loopholedecl

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/mschulkind-oss/yolo-jail/internal/json5"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/pytext"
)

// ManifestTOMLName is the file a loophole module declares itself in
// (docs/reference/config/rulings.md#RC-D28): the same keys and meaning the legacy JSONC form had,
// in their TOML spellings.
const ManifestTOMLName = "loophole.toml"

// ManifestName is the LEGACY manifest file, still read for the legacy window (third-party
// packs written before loophole.toml; `yolo pack migrate` converts one). A module holding both
// it and ManifestTOMLName is refused by name (readManifestWith), never read as one of them.
const ManifestName = "manifest.jsonc"

// IsManifestName reports whether a file of this name can declare a loophole module: either name
// above, or the older spelling of the legacy one.
func IsManifestName(name string) bool {
	return name == ManifestTOMLName || name == ManifestName || name == "manifest.json"
}

// Error is a manifest that failed to parse or validate.
//
// One error type with a LIST inside, rather than a []string return, because both
// consumers are real: discovery wants one message to warn with (a malformed
// manifest makes the loophole vanish, so the warning carries the reason), and an
// authoring tool wants the problems one per line. Error() joins them; Problems()
// keeps them apart.
type Error struct {
	problems []string
}

// Errorf builds an Error from one formatted problem.
func Errorf(format string, args ...any) *Error {
	return &Error{problems: []string{fmt.Sprintf(format, args...)}}
}

// Error renders every problem, joined by "; ".
func (e *Error) Error() string { return strings.Join(e.problems, "; ") }

// Problems returns one entry per problem found (never empty for a non-nil Error).
func (e *Error) Problems() []string { return append([]string(nil), e.problems...) }

// Intercept is one hostname a loophole terminates TLS for inside the jail.
type Intercept struct {
	// Host is the intercepted hostname, exactly as declared.
	Host string
}

// JailDaemon is a process supervised INSIDE the container.
//
// REQUIREMENT (OQ-HD4, ruled 2026-10-15, docs/reference/host-daemon-ownership.md#OQ-HD4): a jail
// daemon is a REQUEST-SCOPED FORWARDER THAT HOLDS NO UNFLUSHED STATE. Its authoritative state is
// host-side, so interrupting it at any instant loses nothing, and it is stopped without a drain:
// by the in-jail supervisor's SIGTERM, five seconds, SIGKILL teardown, by a container stop, and
// by any reclaim of an orphan. There is no graceful-stop key, by ruling. A daemon that would
// need one (one that buffers writes, or owns state the host does not) does not fit this
// declaration: that is a declaration problem, not a silent data loss. The same property is
// HD-R1's discriminator on the host side, where a credential daemon mid-refresh is its opposite
// and is detached rather than killed (HostDaemon's detach).
type JailDaemon struct {
	// Cmd is the argv, RAW: {jail_loophole_dir} is still a token here. It is
	// refused from carrying {loophole_dir} (the host-side spelling) at load.
	Cmd []string
	// Restart is one of ValidRestarts, defaulted to "on-failure".
	Restart string
	// CallerToken is `jail_daemon.caller_token`: the daemon serves callers on the jail's
	// loopback and demands this launch's CALLER TOKEN of every one of them (coined in
	// docs/reference/wire-bridge.md, WB-D18; the variable is paths.ServiceCallerTokenEnv of
	// the loophole's name). Declaring it is what makes the launcher mint one and hand it to
	// the daemon and its clients (internal/cli/run's callerTokenVars); a daemon whose client
	// cannot carry a secret leaves it false and authenticates some other way, as the Claude
	// OAuth terminator does (docs/plans/notch-convergence.md §2.3). Default false.
	CallerToken bool
	// Listen is `jail_daemon.listen`: the loopback `host:port` the daemon serves its callers at
	// on a jail with a network namespace of its own, and the one place that port is written.
	// Cmd spells it as TokenListen, and a pack `env` contribution `served_by` this loophole
	// spells it the same way, so the launcher composes both from this value: the declared
	// address on a private namespace, and on a SHARED one (`network.mode: host`, a nested
	// podman forced onto `--net=host`) an ephemeral port it picked, so two jails on one
	// loopback do not contend for it (docs/plans/notch-convergence.md §2.4, NC-D41). "" for a
	// daemon that listens on no loopback port. Declared exactly when Cmd names the token.
	Listen string
	// HostCmd is `jail_daemon.host_cmd`: the argv that opens this same DOORWAY on the host
	// instead, for a launch whose agent shares the host's loopback rather than having one of its
	// own (docs/reference/host-notch-services.md HS-D15, the doorway rule; "doorway" is that
	// ruling's word for the thin adapter an agent's client talks to, which checks the launch's
	// caller token and forwards to the loophole's host daemon). Such a launch runs it outside
	// its sandbox as a LAUNCH-OWNED listener (that doc's §1.2 term: a child of the one launch,
	// on a port it picked, stopped when the launched command exits) in place of the jail
	// daemon, which then runs nowhere; macos-user is that launch today. RAW: TokenListen is
	// its one token, resolved to the address the launch picked. It is admitted only from a pack
	// yolo ships and only when it names `yolo` first (internal/launchservice's admission rule);
	// otherwise the jail daemon runs where it would have. nil when not declared. Declaring it
	// needs CallerToken, since the host's loopback is shared with every local process.
	HostCmd []string
}

// HostDaemon is a process spawned on the HOST — the sharpest thing a manifest can
// declare, and the one the footprint reports as "runs code on your machine".
type HostDaemon struct {
	// Cmd is the argv, RAW: {loophole_dir} is still a token, and {socket} /
	// {endpoint} belong to the run pipeline, which substitutes them per launch.
	Cmd []string
	// SettingsCheck is an optional pure, directly executed validator argv. {settings}
	// resolves to a private immutable snapshot for each validation attempt.
	SettingsCheck []string
	// Env is the daemon's environment, in the manifest's key order.
	Env *EnvMap
	// Publishes is what the daemon itself brings up: PublishesEndpoint (the
	// default — it publishes the endpoint file) or PublishesSocket (it binds a
	// plain AF_UNIX socket and yolo fronts it). Always one of the two after a
	// successful decode.
	Publishes string
	// RequestEnd is how a request ends on the daemon's socket: RequestEndFramed
	// (default) or RequestEndEOF (the front half-closes upstream when the
	// client's request direction ends). Always one of the two after a successful
	// decode.
	RequestEnd string
	// Preamble says whether yolo prepends the CONNECTION PREAMBLE — one framed
	// JSON object naming the jail and the service — to every connection it
	// carries to this daemon. DEFAULTS TO TRUE, so a manifest that says nothing
	// gets the framework's own transport, which is what makes the jail identity
	// on the daemon's audit line host-asserted rather than client-claimed.
	//
	// `false` is the DUMB PIPE opt-out: a daemon whose protocol has no room for
	// a frame it never asked for. It is only enforceable under
	// PublishesSocket — under PublishesEndpoint the listener lives inside the
	// daemon's own process, which never reads this manifest, so there is no
	// channel for the flag but argv or env. That is acceptable because
	// packshipped.go forbids a PACK from publishing endpoints, leaving yolo's
	// own daemons as the only endpoint-shaped ones.
	//
	// Spelled positively rather than as `NoPreamble` on purpose: every struct
	// that copies a HostDaemon field-by-field (internal/loopholes' resolve) drops
	// an unlisted bool to its zero value, and for a default-TRUE field that drop
	// is a silent DOWNGRADE. A test pins the round trip; an inverted spelling
	// would have made the drop the safe direction and the bug invisible.
	Preamble bool
	// Scope is who the daemon belongs to, and it has one value left: ScopeJail, one
	// per jail, spawned with it and stopped when it ends. Always ScopeJail after a
	// successful decode. The retired "host" (one daemon per HOST, ensured, fronted per
	// jail, never stopped by a jail's end) is refused by the strict decoder with its
	// migration (retiredScopeHint; docs/reference/host-daemon-ownership.md, HD-R1), and read
	// as ScopeJail, with a skew note, by the tolerant one (readRetiredScopeAsJail). Nothing reads
	// the field to decide anything any more; it survives so a manifest that spells
	// the default decodes, and so the record says what it was told.
	Scope string
	// LaunchCheck is `launch_check`: the daemon answers the LAUNCH CHECK, a term coined
	// in internal/hostservice/launchcheck.go for the one framed request a launch sends a
	// host daemon it has just started or ensured, asking what this launch should be
	// warned about. The launch prints each warning the daemon returns and proceeds; it
	// never refuses on one. It asks only when this launch serves the loophole's
	// jail_daemon, or when the loophole declares none, because a warning about a service
	// no agent of the launch reaches has nobody to warn. DEFAULTS TO FALSE. It needs
	// `request_end: "framed"`, since the check is one framed request, and transport
	// loopback-tls, since the launch sends it through the endpoint it publishes. aws-auth
	// declares it, so a launch says when its SSO session cannot mint
	// (docs/reference/agent-credentials.md SSO-D1).
	LaunchCheck bool
	// LaunchInput selects one core-owned producer for the per-launch file named by
	// TokenLaunchInput. Empty means this daemon receives no generic input. The token
	// is path data: pass it in direct daemon argv (for example --share followed by
	// {launch_input}), or as a positional argument after an exact sh/bash -c script
	// (for example sh -c 'exec daemon "$1"' -- {launch_input}). Substitution into
	// shell script source or an unproven interpreter/wrapper is refused before
	// producing the file; the manifest does not grant script interpolation.
	LaunchInput string
	// StartupReason opts this daemon into one bounded, attempt-specific refusal record over fd 3.
	StartupReason bool
	// Detach is `detach`: how the jail's end stops this daemon. DEFAULTS TO FALSE, which is
	// every daemon's teardown since loopholes existed: SIGTERM to its process group, a grace,
	// then SIGKILL. True says the daemon's in-flight work has an upstream side effect worth
	// completing, so yolo closes the jail's front, sends the daemon alone SIGTERM, and neither
	// waits for it nor kills it. A request already in flight finishes and writes what it was
	// going to write, and the daemon then exits on its own. The term is
	// docs/reference/host-daemon-ownership.md's DETACHED STRAGGLER (Detachment and teardown, "detach, do not drain,
	// do not reap"), ruled with HD-R1 for the credential daemons that used to be one per host:
	// a token refresh cut mid-flight can have redeemed a single-use refresh token upstream and
	// lost its replacement. A daemon that declares it must exit on SIGTERM once its in-flight
	// work is done, and its own upstream deadline is the only bound on that: nothing in yolo
	// waits for it, hunts it or reaps it. The SIGTERM reaches only the daemon, not its group,
	// so a child it runs for that work (aws-auth's `aws` CLI) finishes too.
	Detach bool
}

// HostBindMount is one host path made visible in the container. Readonly
// defaults true.
type HostBindMount struct {
	// Host is the host-side path, RAW: {loophole_dir} and $VAR references are
	// still unresolved (resolving them needs the module's real path and the
	// environment).
	Host string
	// Container is the mount point inside the jail.
	Container string
	// Readonly defaults to true when the key is absent.
	Readonly bool
}

// Requires declares host-side prerequisites. A nil-valued field means absent;
// the *Set booleans distinguish "explicitly set" from "unset". EVALUATING them is
// `internal/loopholes`' job — this package only records what was asked for.
type Requires struct {
	CommandOnPath    string
	CommandOnPathSet bool
	FileExists       string
	FileExistsSet    bool
}

// Manifest is a decoded `manifest.jsonc`, with defaults applied and every value
// still as the author wrote it. The doc comments here ARE the schema reference.
type Manifest struct {
	// Name is the loophole's name; it must equal the module directory's
	// basename.
	Name string
	// Description is the one-line human summary (briefings, `loopholes list`).
	Description string
	// ClientBin is the optional in-jail CLI binary name (e.g. "yolo-journalctl"),
	// validated as a plain command name with no whitespace, '/', or control chars.
	ClientBin string
	// Version is the declared schema version. Recognized so the strict decoder
	// does not report it as a typo — all three bundled manifests declare
	// `"version": 1` — and deliberately NOT enum-checked: a version only a newer
	// build knows is skew, not structure, and refusing it would brick a jail
	// whose baked entrypoint is one `just load` behind. Nothing reads the value.
	Version int
	// VersionSet distinguishes an absent `version` from `"version": 0`.
	VersionSet bool
	// Transport is one of ValidTransports; absent means TransportLoopbackTLS.
	Transport string
	// Lifecycle is one of ValidLifecycles; absent means "external".
	Lifecycle string
	// HostCommandHints are the `[[host_command_hints]]` declarations (hostcommandhint.go), in
	// written order; nil when the manifest declares none.
	HostCommandHints []HostCommandHint
	// Intercepts are the hostnames whose TLS the loophole terminates. Non-nil
	// after a successful decode (possibly empty).
	Intercepts []Intercept
	// BrokerIP is the address intercepted hosts resolve to; absent means
	// DefaultBrokerIP.
	BrokerIP string
	// CACert is the CA certificate path, RAW: it may still say {state} or be
	// relative to the module dir.
	CACert string
	// CACertSet is false when `ca_cert` was absent or empty.
	CACertSet bool
	// JailEnv is the environment injected into the jail, in key order. Non-nil
	// after a successful decode.
	JailEnv *EnvMap
	// DoctorCmd is the health-check argv, RAW ({loophole_dir} unsubstituted).
	// It runs on the HOST, so the footprint counts it as host execution.
	DoctorCmd []string
	// DoctorCmdSet distinguishes an absent key from an empty list.
	DoctorCmdSet bool
	// HostDaemon is the host-side process, or nil.
	HostDaemon *HostDaemon
	// JailDaemon is the in-container process, or nil.
	JailDaemon *JailDaemon
	// HostBindMounts are the host paths made visible in the jail.
	HostBindMounts []HostBindMount
	// HostDevices are host device nodes passed through (`--device`).
	HostDevices []string
	// StateFiles narrows what crosses from the per-loophole state dir into the
	// jail: paths RELATIVE to that dir, cleaned, guaranteed not to escape it.
	// nil/empty means the historical whole-directory mount, so a manifest
	// without the key does not change meaning.
	StateFiles []string
	// Requires is the activation precondition, unevaluated.
	Requires Requires
	// Platforms is WHERE this loophole can run at all: `<goos>` or
	// `<goos>/<goarch>` entries, exactly as Go spells them, validated statically
	// (platforms.go) and evaluated host-side by SupportsPlatform.
	//
	// Distinct from Requires, which is a runtime probe ("the thing I need is
	// present"). A compiled Linux daemon on macOS is not a missing prerequisite —
	// there is nothing to install — and reporting it as one sends the reader after
	// a fix that cannot exist (docs/reference/loophole-system.md#requires-platforms-and-the-difference).
	Platforms []string
	// PlatformsSet is false when `platforms` was absent, which means EVERY
	// platform. It has to be a separate bit rather than len()==0: an empty
	// declared list is refused at load precisely because "supports nothing" and
	// "supports everything" must not share a representation.
	PlatformsSet bool
	// Serves is the list of CAPABILITIES this loophole implements — named jobs, not
	// names for the thing doing the job (docs/reference/pack-system.md §1). A pack
	// that supersedes every capability a loophole serves retires it; see
	// internal/loopholes' supersede.go for the rule and capabilities.go here for the
	// schema.
	//
	// A statement about ITSELF, so it is a bare string list and needs no
	// justification. The other verb is `supersedes` on a PACK manifest
	// (internal/packdecl), which is a claim about somebody else's component and
	// therefore costs a mandatory `because`.
	//
	// NIL AND EMPTY MEAN THE SAME THING — not participating. There is deliberately no
	// ServesSet bit: silence must never read as a default claim, so a manifest without
	// the key (every third-party one written before it existed) behaves exactly as it
	// did.
	Serves []string
	// Settings are the CONFIG KEYS this loophole owns — the mechanism that lets a
	// pack declare a key instead of core naming it by hand
	// (docs/reference/pack-system.md). A user supplies values under
	// `loopholes.<name>.settings.<key>`; core validates them against these
	// declarations and writes the resolved result to the file {settings} names.
	//
	// In DECLARATION order, which the settings file preserves — see settings.go for
	// the type set, the per-key scope rule, and why an undecodable declaration is a
	// refusal rather than a tolerated unknown.
	//
	// NIL AND EMPTY MEAN THE SAME THING: this loophole owns no config keys, which is
	// every manifest written before the block existed.
	Settings []Setting
	// Brokered is the legacy repository-scope declaration, nil for a call broker.
	Brokered *Brokered
	// CallBroker is a call-broker declaration. It does not imply a runnable daemon in this slice.
	CallBroker *CallBroker
	// HTTPProxy is a declarative HTTP/SSE auth-proxy declaration (`[http_proxy]`).
	HTTPProxy *HTTPProxy
	// Grants are the `[[grants]]` declarations (grants.go), in written order: the grant kinds a
	// project can be granted at the config-change gate. nil means the loophole is ungated.
	Grants []Grant
	// Access is the top-level `access` line, what the loophole reaches ("read the host's
	// journal"), which every grant refusal prints. Set exactly when Grants is.
	Access string
	// LegacyDefaultOff is a LEGACY manifest's `default_enabled: false` (keys.go, the legacy
	// window; docs/reference/config/rulings.md LC-D10): the loophole crosses nothing and starts
	// nothing until its launch holds one of its grant kinds, as v0.15.1 ran it only where a config
	// switched it on. Grants then holds LegacyRunGrantKind when the manifest declared none. Never
	// set by a loophole.toml, which refuses the key.
	LegacyDefaultOff bool
	// InheritFromParentJail is the `inherit_from_parent_jail` block (parentjail.go), or nil: a
	// nested launch sharing the launching jail's loopback may take this loophole's credential
	// pointer from the launching jail instead of starting its daemons.
	InheritFromParentJail *ParentJailInheritance
	// Binaries are the `binaries` declarations (binaries.go): executables this loophole ships
	// as downloads pinned by sha256, in declaration order. nil when absent.
	Binaries []Binary
	// BinaryRefs is which of them the argvs name, and on which side — decoded from the RAW
	// fields, because a resolved record has substituted the tokens away. Zero when no token
	// is written.
	BinaryRefs BinaryRefs
}

// Decode parses and validates manifest bytes STRICTLY: an unknown key is
// reported.
//
// Strict is right for AUTHORING — `yolo pack lint`, `pack init`, a host-side
// validator. A misspelled key is otherwise a declaration that silently does
// nothing, and the author gets no signal at all: today's loader has no
// unknown-key rejection whatsoever, so `"host_deamon"` reads as a loophole with
// no daemon and the symptom surfaces later as a missing endpoint.
//
// Use DecodeTolerant instead when reading a manifest some OTHER build wrote —
// see its doc for why the strictness has to stop at the version boundary.
//
// dir is the module DIRECTORY. It supplies the error prefix
// (<dir>/manifest.jsonc) and the basename `name` must equal; Decode never
// touches the filesystem, so dir is read purely as a string.
//
// On any problem the manifest is nil and err (an *Error) carries the lot: either
// a valid manifest or a refusal, so no caller has to decide whether a
// half-validated one is usable.
//
// Unknown keys are reported ALL AT ONCE, one problem per key, which is the
// authoring win — a reader fixing three typos should not need three
// edit-check cycles. The STRUCTURAL half still stops at the first problem, which
// is inherited from the loader this replaced and is narrower than
// packdecl.Decode's every-problem contract; widening it means restructuring the
// walk, and doing that in the same change as the extraction would have made
// "behaviour is identical" unverifiable.
func Decode(data []byte, dir string) (*Manifest, error) {
	m, unknown, err := decode(data, dir, true)
	if err != nil {
		return nil, err
	}
	if len(unknown) > 0 {
		return nil, &Error{problems: unknown}
	}
	return m, nil
}

// DecodeTolerant parses and validates manifest bytes, IGNORING keys this build
// does not know and reporting them in skipped.
//
// The strictness in Decode is right for authoring and wrong across a VERSION
// BOUNDARY, and a pack-shipped loophole crosses one: the host CLI and the
// baked-in-the-image `yolo-entrypoint` come from different places (the CLI is
// `go install`ed or freshly built; the entrypoint is frozen at the last
// `just load`), so a newer CLI staging a manifest that uses a newer key is a
// NORMAL state, not a corruption.
//
// This repo learned it the hard way one level up, with packs: adding a `tier`
// field made every jail refuse to start against an older baked image, with no
// route to recovery except rebuilding it, because the failing manifest was one
// yolo SHIPS. A key the reader cannot use is a feature it cannot render, which is
// a degraded loophole; a key it refuses to read is no jail at all. The first is
// recoverable and the second is not, so the version boundary reads tolerantly.
//
// Structural validation still runs over everything KEPT, so a manifest malformed
// in a way BOTH builds understand — a missing `name`, a `transport` outside the
// enum, a `state_files` entry escaping the state dir — still fails loudly here.
func DecodeTolerant(data []byte, dir string) (m *Manifest, skipped []string, err error) {
	return decode(data, dir, false)
}

// LoadDir reads <dir>/manifest.jsonc and decodes it STRICTLY (see Decode).
//
// This is the seam a caller that knows nothing about loopholes uses: a directory
// path in, a schema out, no runtime vocabulary anywhere in the signature.
func LoadDir(dir string) (*Manifest, error) {
	data, err := readManifest(dir)
	if err != nil {
		return nil, err
	}
	return Decode(data, dir)
}

// LoadDirTolerant reads <dir>/manifest.jsonc and decodes it TOLERANTLY (see
// DecodeTolerant).
func LoadDirTolerant(dir string) (m *Manifest, skipped []string, err error) {
	data, err := readManifest(dir)
	if err != nil {
		return nil, nil, err
	}
	return DecodeTolerant(data, dir)
}

func readManifest(dir string) ([]byte, error) {
	join := func(a, b string) string { return filepath.Join(a, b) }
	return readManifestWith(dir, os.Stat, os.ReadFile, ManifestPath(dir), dir, join)
}

// readManifestWith is the shared filename selection for path and fs.FS readers.
//
// loophole.toml wins; manifest.jsonc, then manifest.json, are the legacy window. A module
// holding loophole.toml AND a legacy file is refused naming the legacy file to delete (RC-D19's
// rule for pack.json beside pack.toml): reading one of two files that may disagree is a choice
// nobody made.
func readManifestWith(dir string, stat func(string) (fs.FileInfo, error), readFile func(string) ([]byte, error), manifestPath, diagnosticDir string, join func(string, string) string) ([]byte, error) {
	regular := func(name string) bool {
		fi, err := stat(join(dir, name))
		return err == nil && fi.Mode().IsRegular()
	}
	if regular(ManifestTOMLName) {
		for _, legacy := range []string{ManifestName, "manifest.json"} {
			if regular(legacy) {
				return nil, Errorf("%s holds both %s and %s; delete %s (a yolo that reads %s ignores it), "+
					"or delete %s to stay on the legacy form",
					diagnosticDir, ManifestTOMLName, legacy, legacy, ManifestTOMLName, ManifestTOMLName)
			}
		}
	}
	diagnosticPath := filepath.Join(diagnosticDir, filepath.Base(manifestPath))
	if fi, err := stat(manifestPath); err == nil && fi.Mode().IsRegular() {
		raw, err := readFile(manifestPath)
		if err != nil {
			return nil, Errorf("%s: %s", diagnosticPath, err)
		}
		return raw, nil
	}
	altPath := join(dir, "manifest.json")
	altDiagnosticPath := filepath.Join(diagnosticDir, "manifest.json")
	if fi, err := stat(altPath); err == nil && fi.Mode().IsRegular() {
		raw, err := readFile(altPath)
		if err != nil {
			return nil, Errorf("%s: %s", altDiagnosticPath, err)
		}
		return raw, nil
	}
	return nil, Errorf("%s not found (a loophole module holds %s, or the legacy %s)", diagnosticPath, ManifestTOMLName, ManifestName)
}

func manifestPathWith(dir string, join func(string, string) string, stat func(string) (fs.FileInfo, error)) string {
	for _, name := range []string{ManifestTOMLName, ManifestName, "manifest.json"} {
		if _, err := stat(join(dir, name)); err == nil {
			return join(dir, name)
		}
	}
	return join(dir, ManifestTOMLName)
}

// ManifestPath returns where a module directory's manifest lives.
func ManifestPath(dir string) string {
	return manifestPathWith(dir, func(a, b string) string { return filepath.Join(a, b) }, os.Stat)
}

// ManifestPathFS is ManifestPath for an immutable filesystem.
func ManifestPathFS(fsys fs.FS, dir string) string {
	return manifestPathWith(dir, func(a, b string) string { return path.Join(a, b) }, func(name string) (fs.FileInfo, error) { return fs.Stat(fsys, name) })
}

// LoadDirTolerantFS reads and decodes a module manifest from an fs.FS using the
// same tolerant decoder and filename selection as LoadDirTolerant.
func LoadDirTolerantFS(fsys fs.FS, dir, diagnosticDir string) (m *Manifest, skipped []string, err error) {
	manifestPath := ManifestPathFS(fsys, dir)
	join := func(a, b string) string { return path.Join(a, b) }
	data, err := readManifestWith(dir, func(name string) (fs.FileInfo, error) { return fs.Stat(fsys, name) }, func(name string) ([]byte, error) { return fs.ReadFile(fsys, name) }, manifestPath, diagnosticDir, join)
	if err != nil {
		return nil, nil, err
	}
	diagnosticPath := filepath.Join(diagnosticDir, filepath.Base(manifestPath))
	return decodeAt(data, diagnosticDir, diagnosticPath, false, true)
}

// decode is the shared walk. strict routes unknown keys into the returned
// problems; tolerant returns them as skipped notes.
func decode(data []byte, dir string, strict bool) (*Manifest, []string, error) {
	return decodeMode(data, dir, strict, !strict)
}

// decodeMode is decode with the retired-scope read separated from strictness: readRetiredScope
// rewrites `host_daemon.scope: "host"` to ScopeJail before the walk, and its note is kept only
// when the decode is tolerant.
func decodeMode(data []byte, dir string, strict, readRetiredScope bool) (*Manifest, []string, error) {
	return decodeAt(data, dir, ManifestPath(dir), strict, readRetiredScope)
}

// decodeAt is decodeMode with the already-resolved manifest path, used by filesystem readers.
func decodeAt(data []byte, dir, manifestPath string, strict, readRetiredScope bool) (*Manifest, []string, error) {
	var decoded any
	var err error
	if !looksLikeTOML(data) {
		if duplicate, ok := callBrokerDuplicateKey(data); ok {
			return nil, nil, Errorf("%s: duplicate key %q in 'call_broker'; declaration keys must occur once", manifestPath, duplicate)
		}
	}
	if looksLikeTOML(data) {
		decoded, err = decodeTOML(data)
	} else {
		decoded, err = json5.Decode(data)
	}
	if err != nil {
		// The decoder's exception text is not stable, but only the prefix
		// matters here: discovery skips malformed manifests with a warning.
		return nil, nil, Errorf("%s: %s", manifestPath, err)
	}
	data0, ok := decoded.(*jsonx.OrderedMap)
	if !ok {
		// A non-object manifest is unreachable for authored manifests.
		// We degrade to a skippable Error rather than crashing.
		return nil, nil, Errorf("%s: manifest must be a JSON object", manifestPath)
	}

	var notes []string
	if readRetiredScope {
		if note := readRetiredScopeAsJail(data0, manifestPath); note != "" && !strict {
			notes = append(notes, note)
		}
	}
	m, err := walk(data0, manifestPath, filepath.Base(dir), !looksLikeTOML(data))
	if err != nil {
		return nil, nil, err
	}
	return m, append(notes, unknownKeyNotes(data0, manifestPath, strict)...), nil
}

// readRetiredScopeAsJail is the TOLERANT read of the retired `host_daemon.scope: "host"`: it
// rewrites the value to ScopeJail in data (decode's own freshly decoded copy) and returns the
// skew note saying so, or "" when the manifest does not declare it. The strict decoder never
// calls it, so authoring (`yolo pack lint`) still refuses the value in parseHostDaemon.
//
// WHY THE VERSION BOUNDARY READS IT. Every jail an older yolo launched booted shipped manifests
// declaring it, and an attach to that jail reads the jail's own frozen pack tree for every
// host-side reader. Refused there, the jail's credential loopholes vanished from the records its
// briefing is refreshed from, and the warning told the user to edit a shipped manifest inside a
// running jail's tree. Unlike a retired top-level key (walk's `enabled` refusal), reading this
// one as the new default keeps what the manifest asked for — a host daemon its jail can reach —
// and changes only the daemon's lifetime, which HD-R1 ruled is the same for every daemon.
func readRetiredScopeAsJail(data *jsonx.OrderedMap, manifestPath string) string {
	hd, ok := getOrNil(data, keyHostDaemon).(*jsonx.OrderedMap)
	if !ok {
		return ""
	}
	if sv, ok := hd.Get(keyScope); !ok || Str(sv) != RetiredScopeHost {
		return ""
	}
	hd.Set(keyScope, ScopeJail)
	return fmt.Sprintf("%s: 'host_daemon.scope' = %s is no longer accepted, and yolo reads it as one daemon per "+
		"jail. If an older yolo launched this jail, this is its shipped manifest, and "+
		"launching the jail again with this yolo replaces it. In a manifest of yours, delete "+
		"'scope' (`yolo pack lint` refuses it). If the daemon must finish its work after its "+
		"jail ends, add 'detach': true.",
		manifestPath, pytext.Repr(RetiredScopeHost))
}

// walk validates and lowers the decoded object. Every check here is STATIC: type
// checks, enum membership, the name/directory agreement, the control-character
// refusal, the wrong-half token refusals, and the state_files containment rule.
//
// legacy says data is the legacy form (manifest.jsonc, manifest.json), which the legacy window
// reads (keys.go, docs/reference/config/rulings.md LC-D10).
func walk(data *jsonx.OrderedMap, manifestPath, dirName string, legacy bool) (*Manifest, error) {
	nameV, _ := data.Get(keyName)
	name, nameIsStr := nameV.(string)
	if !nameIsStr || name == "" {
		return nil, Errorf("%s: 'name' is required", manifestPath)
	}
	if err := refuseControlChars(manifestPath, "'name'", name); err != nil {
		return nil, err
	}
	if name != dirName {
		return nil, Errorf(
			"%s: name='%s' disagrees with directory '%s' — they must match",
			manifestPath, name, dirName)
	}

	// A RETIRED top-level key is refused BY NAME, here in the structural walk, and
	// both halves of that placement are load-bearing.
	//
	// IN THE WALK, so BOTH decoders refuse it — strict (authoring) and tolerant (the
	// version boundary) alike. Every other cross-version tolerance in this package
	// exists because a key only a NEWER build knows must not make a loophole vanish;
	// a REMOVED key is the opposite case, and tolerating it means silently applying
	// the new default to a manifest that explicitly asked for the old one.
	//
	// EARLY, before every other structural check, so the reader of a manifest written
	// against the old schema is told about the rename rather than about whatever
	// unrelated thing the walk would have tripped over next.
	//
	// The cost, named rather than discovered: an already-shipped third-party manifest
	// carrying `enabled` now FAILS TO LOAD, so its loophole vanishes with a warning
	// (loadModuleDirs) instead of quietly changing meaning. That is the fail-CLOSED
	// direction in both readings — `enabled: true` wanted on and gets off, `enabled:
	// false` wanted off and gets off — which is what makes a refusal affordable here
	// where R3's `requires` deletion could not have one.
	for _, k := range data.Keys() {
		if msg := retiredTopKeyRefusal(k, legacy); msg != "" {
			return nil, Errorf("%s: %s", manifestPath, msg)
		}
	}
	// The legacy window reads `default_enabled` (keys.go). Taken out of data once read, so the
	// unknown-key census, which runs over the same copy after the walk, never reports it.
	legacyDefaultOff := false
	if legacy {
		off, err := readLegacyDefaultEnabled(data, manifestPath)
		if err != nil {
			return nil, err
		}
		legacyDefaultOff = off
		data.Delete(RetiredKeyDefaultEnabled)
	}

	description := ""
	if dv, ok := data.Get(keyDescription); ok {
		s, isStr := dv.(string)
		if !isStr {
			return nil, Errorf("%s: 'description' must be a string", manifestPath)
		}
		description = s
	}

	clientBin, err := parseClientBin(manifestPath, data)
	if err != nil {
		return nil, err
	}

	// `version` is RECOGNIZED and not type-checked. Recognized so the strict
	// decoder does not report the key all three bundled manifests declare as a
	// typo; not type-checked because nothing reads the value, and a manifest must
	// not VANISH (loadModuleDirs warns and moves on) over a field no consumer has.
	version, versionSet := 0, false
	if vv, ok := data.Get(keyVersion); ok && vv != nil {
		if lit, isInt := jsonx.AsIntLiteral(vv); isInt {
			version, versionSet = atoiOr(lit, 0), true
		}
	}

	// An absent `transport` means loopback-tls: there is one transport, so the
	// default is it. The old default was "tls-intercept", which was never a
	// transport at all — a manifest that said nothing about transports got a value
	// implying it intercepted TLS.
	transport := TransportLoopbackTLS
	if tv, ok := data.Get(keyTransport); ok {
		transport = Str(tv)
	}
	if !inList(transport, validTransports) {
		return nil, Errorf("%s: transport=%s not in %s%s",
			manifestPath, pytext.Repr(transport), sortedListRepr(validTransports),
			retiredTransportHint(transport))
	}

	lifecycle := "external"
	if lv, ok := data.Get(keyLifecycle); ok {
		lifecycle = Str(lv)
	}
	if !inList(lifecycle, validLifecycles) {
		return nil, Errorf("%s: lifecycle=%s not in %s",
			manifestPath, pytext.Repr(lifecycle), sortedListRepr(validLifecycles))
	}

	intercepts, err := parseIntercepts(manifestPath, orEmptyList(data, keyIntercepts))
	if err != nil {
		return nil, err
	}

	caCert, caCertSet := "", false
	if cv, ok := data.Get(keyCACert); ok {
		if s, isStr := cv.(string); isStr && s != "" {
			if err := refuseControlChars(manifestPath, "'ca_cert'", s); err != nil {
				return nil, err
			}
			caCert, caCertSet = s, true
		}
	}

	jailEnv, err := parseEnvMap(manifestPath, orEmptyMap(data, keyJailEnv), "'jail_env' must be a mapping")
	if err != nil {
		return nil, err
	}

	doctorCmd, doctorCmdSet := []string(nil), false
	if dcv, ok := data.Get(keyDoctorCmd); ok && dcv != nil {
		list, listOK := dcv.([]any)
		if !listOK || !AllStrings(list) {
			return nil, Errorf("%s: 'doctor_cmd' must be a list of strings", manifestPath)
		}
		doctorCmd = StringSlice(list)
		doctorCmdSet = true
		if err := refuseControlCharsIn(manifestPath, "'doctor_cmd'", doctorCmd); err != nil {
			return nil, err
		}
		if err := refuseJailTokenInHostField(manifestPath, "'doctor_cmd'", doctorCmd); err != nil {
			return nil, err
		}
	}

	hostDaemon, err := parseHostDaemon(manifestPath, getOrNil(data, keyHostDaemon))
	if err != nil {
		return nil, err
	}
	// The launch sends the launch check through the endpoint file it publishes for the
	// daemon, and only a loopback-tls loophole has one.
	if hostDaemon != nil && hostDaemon.LaunchCheck && transport != TransportLoopbackTLS {
		return nil, Errorf("%s: 'host_daemon.launch_check' needs transport %s (got %s) — the "+
			"launch asks through the endpoint it publishes for the daemon", manifestPath,
			pytext.Repr(TransportLoopbackTLS), pytext.Repr(transport))
	}
	jailDaemon, err := parseJailDaemon(manifestPath, getOrNil(data, keyJailDaemon))
	if err != nil {
		return nil, err
	}
	hostBindMounts, err := parseHostBindMounts(manifestPath, getOrNil(data, keyHostBindMounts))
	if err != nil {
		return nil, err
	}
	hostDevices, err := parseHostDevices(manifestPath, getOrNil(data, keyHostDevices))
	if err != nil {
		return nil, err
	}
	stateFiles, err := parseStateFiles(manifestPath, getOrNil(data, keyStateFiles))
	if err != nil {
		return nil, err
	}
	requires, err := parseRequires(manifestPath, getOrNil(data, keyRequires))
	if err != nil {
		return nil, err
	}
	platforms, platformsSet, err := platformsFrom(manifestPath, data)
	if err != nil {
		return nil, err
	}
	serves, err := parseServes(manifestPath, getOrNil(data, keyServes))
	if err != nil {
		return nil, err
	}
	settings, err := parseSettings(manifestPath, getOrNil(data, keySettings), legacy)
	if err != nil {
		return nil, err
	}
	if hostDaemon != nil && len(hostDaemon.SettingsCheck) > 0 && len(settings) == 0 {
		return nil, Errorf("%s: 'host_daemon.settings_check' requires at least one declared 'settings' entry", manifestPath)
	}
	brokered, err := parseBrokered(manifestPath, getOrNil(data, keyBrokered), legacy)
	if err != nil {
		return nil, err
	}
	callBroker, err := parseCallBroker(manifestPath, getOrNil(data, keyCallBroker), legacy)
	if err != nil {
		return nil, err
	}
	if callBroker != nil {
		if hostDaemon != nil || brokered != nil {
			return nil, Errorf("%s: 'call_broker' replaces 'host_daemon' and the legacy 'brokered' block for this loophole; remove both keys", manifestPath)
		}
		if transport != TransportLoopbackTLS {
			return nil, Errorf("%s: 'call_broker' requires transport %q so the core front can reach its host daemon", manifestPath, TransportLoopbackTLS)
		}
	}
	httpProxy, err := parseHTTPProxy(manifestPath, getOrNil(data, keyHTTPProxy))
	if err != nil {
		return nil, err
	}
	if httpProxy != nil {
		if hostDaemon != nil || callBroker != nil || brokered != nil {
			return nil, Errorf("%s: 'http_proxy' is mutually exclusive with 'host_daemon', 'call_broker', and 'brokered'; remove the other block(s)", manifestPath)
		}
		if transport != TransportLoopbackTLS {
			return nil, Errorf("%s: 'http_proxy' requires transport %q so the core front can reach its host daemon", manifestPath, TransportLoopbackTLS)
		}
		if err := validateHTTPProxySettings(manifestPath, httpProxy, settings); err != nil {
			return nil, err
		}
	}
	grants, err := parseGrants(manifestPath, getOrNil(data, keyGrants))
	if err != nil {
		return nil, err
	}
	hostHints, err := parseHostCommandHints(manifestPath, getOrNil(data, keyHostCommandHints),
		clientBin, brokered != nil || callBroker != nil)
	if err != nil {
		return nil, err
	}
	if httpProxy != nil && httpProxy.ClientEnv != nil && len(grants) == 0 {
		return nil, Errorf("%s: http_proxy.client_env requires a declared grant; add [[grants]] or remove client_env", manifestPath)
	}
	if brokered != nil && len(grants) > 0 {
		return nil, Errorf("%s: this manifest declares both 'brokered' and [[grants]]; a broker's grant "+
			"kinds are 'brokered.grants', so declare its kinds there and drop the [[grants]] tables",
			manifestPath)
	}
	access, err := parseAccess(manifestPath, getOrNil(data, keyAccess), grants)
	if err != nil {
		return nil, err
	}
	// A broker or a call broker answers every call against its own grants, so its legacy
	// `default_enabled: false` asks nothing the grant model does not already: it reads as nothing.
	if brokered != nil || callBroker != nil {
		legacyDefaultOff = false
	}
	binaries, err := parseBinaries(manifestPath, getOrNil(data, keyBinaries))
	if err != nil {
		return nil, err
	}
	inherit, err := parseParentJailInheritance(manifestPath, getOrNil(data, keyInheritFromParentJail), jailDaemon)
	if err != nil {
		return nil, err
	}
	binaryRefs, err := resolveBinaryRefs(manifestPath, binaries, binaryRefFields(doctorCmd,
		hostDaemon, jailDaemon, jailEnv, caCert, hostBindMounts, requires, stateFiles, hostDevices))
	if err != nil {
		return nil, err
	}
	var jailCmd []string
	if jailDaemon != nil {
		jailCmd = jailDaemon.Cmd
	}
	if err := refuseLaunchInputTokenOutsideDaemon(manifestPath, data); err != nil {
		return nil, err
	}
	if err := refuseRepositoryScopeTokenMismatch(manifestPath, brokered, hostDaemon, doctorCmd, jailCmd); err != nil {
		return nil, err
	}

	// The {settings} PLACEMENT rules, applied here rather than inside each field's
	// parser because they need a fact no single field has: how many settings the
	// manifest declared. Same shape as the two dir-token refusals — this field
	// resolves on the host, that one inside the container, and a token in the wrong
	// half is refused at load naming the fix.
	if err := refuseSettingsTokenWithoutDeclaration(
		manifestPath, "'doctor_cmd'", doctorCmd, len(settings)+len(grants)); err != nil {
		return nil, err
	}
	if hostDaemon != nil {
		if err := refuseSettingsTokenWithoutDeclaration(
			manifestPath, "'host_daemon.cmd'", hostDaemon.Cmd, len(settings)+len(grants)); err != nil {
			return nil, err
		}
	}
	if jailDaemon != nil {
		if err := refuseSettingsTokenInJailField(
			manifestPath, "'jail_daemon.cmd'", jailDaemon.Cmd); err != nil {
			return nil, err
		}
	}
	// The settings FILE is held to the same host/container split as the token that
	// names it, and this is the half a token check cannot see: the file crosses
	// through the STATE MOUNT rather than through an argv. Placed after the token
	// refusals so a manifest doing both is told about the token first — that is the
	// mistake the author actually made.
	if err := refuseSettingsFileCrossingIntoTheJail(
		manifestPath, len(settings)+len(grants), jailDaemon != nil, stateFiles); err != nil {
		return nil, err
	}

	// The window's grant kind is declared after the {settings} placement checks above, which
	// count the AUTHOR's declarations: a manifest written for v0.15.1 declared none, and a token
	// rule it met then must not refuse it now for a kind it never wrote.
	if legacyDefaultOff && len(grants) == 0 {
		grants = []Grant{legacyRunGrant(name)}
		access = legacyRunAccess(name, description)
	}

	brokerIP := DefaultBrokerIP
	if bv, ok := data.Get(keyBrokerIP); ok && Truthy(bv) {
		brokerIP = Str(bv)
	}

	return &Manifest{
		Name:                  name,
		Description:           description,
		ClientBin:             clientBin,
		Version:               version,
		VersionSet:            versionSet,
		Transport:             transport,
		Lifecycle:             lifecycle,
		Intercepts:            intercepts,
		HostCommandHints:      hostHints,
		BrokerIP:              brokerIP,
		CACert:                caCert,
		CACertSet:             caCertSet,
		JailEnv:               jailEnv,
		DoctorCmd:             doctorCmd,
		DoctorCmdSet:          doctorCmdSet,
		HostDaemon:            hostDaemon,
		JailDaemon:            jailDaemon,
		HostBindMounts:        hostBindMounts,
		HostDevices:           hostDevices,
		StateFiles:            stateFiles,
		Requires:              requires,
		Platforms:             platforms,
		PlatformsSet:          platformsSet,
		Serves:                serves,
		Settings:              settings,
		Brokered:              brokered,
		CallBroker:            callBroker,
		HTTPProxy:             httpProxy,
		Grants:                grants,
		Access:                access,
		LegacyDefaultOff:      legacyDefaultOff,
		Binaries:              binaries,
		BinaryRefs:            binaryRefs,
		InheritFromParentJail: inherit,
	}, nil
}

func parseClientBin(manifestPath string, data *jsonx.OrderedMap) (string, error) {
	v, ok := data.Get(keyClientBin)
	if !ok {
		return "", nil
	}
	s, isStr := v.(string)
	if !isStr {
		return "", Errorf("%s: '%s' must be a string", manifestPath, keyClientBin)
	}
	if s == "" {
		return "", Errorf("%s: '%s' must be non-empty", manifestPath, keyClientBin)
	}
	if err := refuseControlChars(manifestPath, "'"+keyClientBin+"'", s); err != nil {
		return "", err
	}
	if strings.ContainsRune(s, '/') {
		return "", Errorf("%s: '%s' must be a plain command name without '/' (%q)", manifestPath, keyClientBin, s)
	}
	for _, r := range s {
		if unicode.IsSpace(r) {
			return "", Errorf("%s: '%s' must be a plain command name without whitespace (%q)", manifestPath, keyClientBin, s)
		}
	}
	return s, nil
}

func parseIntercepts(manifestPath string, raw any) ([]Intercept, error) {
	list, ok := raw.([]any)
	if !ok {
		return nil, Errorf("%s: 'intercepts' must be a list", manifestPath)
	}
	out := []Intercept{}
	for _, entry := range list {
		m, isMap := entry.(*jsonx.OrderedMap)
		if !isMap {
			return nil, Errorf("%s: each intercept needs a string 'host'", manifestPath)
		}
		hv, _ := m.Get(keyHost)
		host, isStr := hv.(string)
		if !isStr {
			return nil, Errorf("%s: each intercept needs a string 'host'", manifestPath)
		}
		if err := refuseControlChars(manifestPath, "intercepts[].host", host); err != nil {
			return nil, err
		}
		out = append(out, Intercept{Host: host})
	}
	return out, nil
}

func parseRequires(manifestPath string, raw any) (Requires, error) {
	if raw == nil {
		return Requires{}, nil
	}
	m, ok := raw.(*jsonx.OrderedMap)
	if !ok {
		return Requires{}, Errorf("%s: 'requires' must be a mapping", manifestPath)
	}
	var req Requires
	if cv, ok := m.Get(keyCommandOnPath); ok && cv != nil {
		s, isStr := cv.(string)
		if !isStr {
			return Requires{}, Errorf("%s: 'requires.command_on_path' must be a string", manifestPath)
		}
		req.CommandOnPath = s
		req.CommandOnPathSet = true
	}
	if fv, ok := m.Get(keyFileExists); ok && fv != nil {
		s, isStr := fv.(string)
		if !isStr {
			return Requires{}, Errorf("%s: 'requires.file_exists' must be a string", manifestPath)
		}
		req.FileExists = s
		req.FileExistsSet = true
	}
	return req, nil
}

func parseHostBindMounts(manifestPath string, raw any) ([]HostBindMount, error) {
	if raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, Errorf("%s: 'host_bind_mounts' must be a list", manifestPath)
	}
	out := []HostBindMount{}
	for i, entry := range list {
		m, isMap := entry.(*jsonx.OrderedMap)
		if !isMap {
			return nil, Errorf("%s: host_bind_mounts[%d] must be a mapping", manifestPath, i)
		}
		hostV, _ := m.Get(keyHost)
		hostRaw, hostIsStr := hostV.(string)
		if !hostIsStr || hostRaw == "" {
			return nil, Errorf("%s: host_bind_mounts[%d].host must be a non-empty string", manifestPath, i)
		}
		containerV, _ := m.Get(keyContainer)
		container, contIsStr := containerV.(string)
		if !contIsStr || container == "" {
			return nil, Errorf("%s: host_bind_mounts[%d].container must be a non-empty string", manifestPath, i)
		}
		readonly := true
		if rv, ok := m.Get(keyReadonly); ok {
			b, isBool := rv.(bool)
			if !isBool {
				return nil, Errorf("%s: host_bind_mounts[%d].readonly must be a boolean", manifestPath, i)
			}
			readonly = b
		}
		if err := refuseControlChars(manifestPath,
			fmt.Sprintf("host_bind_mounts[%d].host", i), hostRaw); err != nil {
			return nil, err
		}
		if err := refuseControlChars(manifestPath,
			fmt.Sprintf("host_bind_mounts[%d].container", i), container); err != nil {
			return nil, err
		}
		if err := refuseJailTokenInHostField(manifestPath,
			fmt.Sprintf("host_bind_mounts[%d].host", i), []string{hostRaw}); err != nil {
			return nil, err
		}
		out = append(out, HostBindMount{
			Host:      hostRaw,
			Container: container,
			Readonly:  readonly,
		})
	}
	return out, nil
}

func parseHostDevices(manifestPath string, raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, Errorf("%s: 'host_devices' must be a list", manifestPath)
	}
	out := []string{}
	for i, entry := range list {
		s, isStr := entry.(string)
		if !isStr || s == "" {
			return nil, Errorf("%s: host_devices[%d] must be a non-empty string", manifestPath, i)
		}
		if err := refuseControlChars(manifestPath, fmt.Sprintf("host_devices[%d]", i), s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// parseStateFiles parses the optional `state_files` list: the subset of the
// per-loophole state dir that is allowed to cross into the jail. ABSENT (or an
// empty list) means the whole state dir is mounted — the historical behavior,
// preserved deliberately so an external manifest without the key keeps its
// meaning.
//
// Entries are paths RELATIVE to the state dir. Absolute paths and any ".."
// escape are rejected here, at load time, so the key can only ever narrow the
// existing mount and never reach outside the directory it is narrowing. The
// check is lexical (filepath.Clean), which is why it belongs in this package:
// nothing about it needs the state dir to exist.
func parseStateFiles(manifestPath string, raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, Errorf("%s: 'state_files' must be a list", manifestPath)
	}
	out := []string{}
	for i, entry := range list {
		s, isStr := entry.(string)
		if !isStr || s == "" {
			return nil, Errorf("%s: state_files[%d] must be a non-empty string", manifestPath, i)
		}
		if err := refuseControlChars(manifestPath, fmt.Sprintf("state_files[%d]", i), s); err != nil {
			return nil, err
		}
		if filepath.IsAbs(s) {
			return nil, Errorf("%s: state_files[%d]=%s must be relative to the state dir",
				manifestPath, i, pytext.Repr(s))
		}
		clean := filepath.Clean(s)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return nil, Errorf("%s: state_files[%d]=%s must stay inside the state dir",
				manifestPath, i, pytext.Repr(s))
		}
		out = append(out, clean)
	}
	return out, nil
}

func parseHostDaemon(manifestPath string, raw any) (*HostDaemon, error) {
	if raw == nil {
		return nil, nil
	}
	m, ok := raw.(*jsonx.OrderedMap)
	if !ok {
		return nil, Errorf("%s: 'host_daemon' must be a mapping", manifestPath)
	}
	cmdV, _ := m.Get(keyCmd)
	cmdList, isList := cmdV.([]any)
	if !isList || len(cmdList) == 0 || !AllStrings(cmdList) {
		return nil, Errorf("%s: 'host_daemon.cmd' must be a non-empty list of strings", manifestPath)
	}
	var settingsCheck []string
	if checkV, present := m.Get(keySettingsCheck); present {
		checkList, isList := checkV.([]any)
		if !isList || len(checkList) == 0 || !AllStrings(checkList) {
			return nil, Errorf("%s: 'host_daemon.settings_check' must be a non-empty list of strings", manifestPath)
		}
		settingsCheck = StringSlice(checkList)
		if err := refuseControlCharsIn(manifestPath, "'host_daemon.settings_check'", settingsCheck); err != nil {
			return nil, err
		}
		if err := refuseJailTokenInHostField(manifestPath, "'host_daemon.settings_check'", settingsCheck); err != nil {
			return nil, err
		}
		hasSettingsToken := false
		for _, arg := range settingsCheck {
			hasSettingsToken = hasSettingsToken || strings.Contains(arg, TokenSettings)
		}
		if !hasSettingsToken {
			return nil, Errorf("%s: 'host_daemon.settings_check' must name the private snapshot with '%s'", manifestPath, TokenSettings)
		}
		daemonUsesSettings := false
		for _, arg := range StringSlice(cmdList) {
			daemonUsesSettings = daemonUsesSettings || strings.Contains(arg, TokenSettings)
		}
		if !daemonUsesSettings {
			return nil, Errorf("%s: 'host_daemon.settings_check' requires 'host_daemon.cmd' to consume '%s'", manifestPath, TokenSettings)
		}
	}
	env, err := parseEnvMap(manifestPath, orEmptyMapValue(getOrNil(m, keyEnv)), "'host_daemon.env' must be a mapping")
	if err != nil {
		return nil, err
	}
	publishes := PublishesEndpoint
	if pv, ok := m.Get(keyPublishes); ok {
		publishes = Str(pv)
	}
	if !inList(publishes, validPublishes) {
		return nil, Errorf("%s: 'host_daemon.publishes' = %s not in %s",
			manifestPath, pytext.Repr(publishes), sortedListRepr(validPublishes))
	}
	// Defaulted HERE, in the decoder, rather than at any of the places that read
	// it: that is what makes "no manifest declares anything to keep working"
	// literally true — every already-shipped manifest decodes with the preamble
	// ON, and the only way to get it off is to say so.
	//
	// TYPE-CHECKED, NOT COERCED WITH Truthy, and the asymmetry with `enabled` is
	// deliberate rather than an oversight. Truthy("false") is TRUE (a non-empty
	// string), so `"preamble": "false"` — the one slip a human writing this key is
	// actually likely to make, and the one internal/config's validateInlineService
	// already guards the config spelling against — would turn the OPT-OUT into the
	// opt-in. There is no diagnostic anywhere downstream for that: `yolo pack
	// lint`'s strict decode reports unknown KEYS, not wrong types, and the
	// consequence lands inside a third-party daemon as a frame it never asked for
	// (for the common one-frame-per-request shape, its first read consumes the
	// preamble AS the request and it then blocks forever on a request already
	// spent — see hostservice.ServeFrontedUnix's "the one mismatch nothing in this
	// tree can detect"). host_bind_mounts.readonly above is the precedent: a
	// default-TRUE bool whose wrong value is silent gets a type check.
	//
	// Tightening is free here and only here: `preamble` is new in this change, so
	// no shipped manifest can be relying on the loose coercion. `enabled` cannot
	// be given the same treatment for exactly that reason.
	preamble := true
	if pv, ok := m.Get(keyPreamble); ok {
		b, isBool := pv.(bool)
		if !isBool {
			return nil, Errorf("%s: 'host_daemon.preamble' must be a boolean — write "+
				"false (not %s) to opt a dumb-pipe daemon out of the connection preamble",
				manifestPath, pytext.Repr(Str(pv)))
		}
		preamble = b
	}
	requestEnd := RequestEndFramed
	if rv, ok := m.Get(keyRequestEnd); ok {
		requestEnd = Str(rv)
	}
	if !inList(requestEnd, validRequestEnds) {
		return nil, Errorf("%s: 'host_daemon.request_end' = %s not in %s",
			manifestPath, pytext.Repr(requestEnd), sortedListRepr(validRequestEnds))
	}
	// TYPE-CHECKED like `preamble`, and for the same reason: Truthy("false") is true, so
	// a quoted `"false"` would ask every launch to send a request the daemon never offered
	// to answer. Default OFF, since a daemon answers the launch check only if it was
	// written to.
	launchCheck := false
	if lv, ok := m.Get(keyLaunchCheck); ok {
		b, isBool := lv.(bool)
		if !isBool {
			return nil, Errorf("%s: 'host_daemon.launch_check' must be a boolean (got %s)",
				manifestPath, pytext.Repr(Str(lv)))
		}
		launchCheck = b
	}
	// The launch check is ONE FRAMED REQUEST (internal/hostservice/launchcheck.go), so a
	// daemon whose requests end at EOF cannot answer it. Refused here rather than left to
	// fail at every launch, where the failure would read as a daemon fault.
	if launchCheck && requestEnd != RequestEndFramed {
		return nil, Errorf("%s: 'host_daemon.launch_check' needs 'request_end': %s (got %s) — "+
			"the launch check is one framed request", manifestPath,
			pytext.Repr(RequestEndFramed), pytext.Repr(requestEnd))
	}
	startupReason := false
	if rv, ok := m.Get(keyStartupReason); ok {
		b, isBool := rv.(bool)
		if !isBool {
			return nil, Errorf("%s: 'host_daemon.startup_reason' must be a boolean", manifestPath)
		}
		startupReason = b
	}
	// TYPE-CHECKED for `launch_check`'s reason: Truthy("false") is true, and a quoted
	// "false" would leave a daemon running past its jail that nothing ever reaps.
	detach := false
	if dv, ok := m.Get(keyDetach); ok {
		b, isBool := dv.(bool)
		if !isBool {
			return nil, Errorf("%s: 'host_daemon.detach' must be a boolean (got %s)",
				manifestPath, pytext.Repr(Str(dv)))
		}
		detach = b
	}
	scope := ScopeJail
	if sv, ok := m.Get(keyScope); ok {
		scope = Str(sv)
	}
	// 'host' is RETIRED, and refused with the migration rather than as an unknown value: the
	// reader wrote what the docs told them to (retiredTransportHint's argument, one key over).
	// Only the STRICT decoder gets here with it: the tolerant one has already read it as
	// ScopeJail (readRetiredScopeAsJail), so a jail an older yolo launched keeps its loopholes.
	if scope == RetiredScopeHost {
		return nil, Errorf("%s: 'host_daemon.scope' = %s is no longer accepted%s",
			manifestPath, pytext.Repr(scope), retiredScopeHint())
	}
	if !inList(scope, validScopes) {
		return nil, Errorf("%s: 'host_daemon.scope' = %s not in %s",
			manifestPath, pytext.Repr(scope), sortedListRepr(validScopes))
	}
	launchInput := ""
	if v, present := m.Get(keyLaunchInput); present {
		var ok bool
		launchInput, ok = v.(string)
		if !ok || !validLaunchInputName(launchInput) {
			return nil, Errorf("%s: 'host_daemon.launch_input' must be a lowercase producer name such as \"mcp-auth-share\"", manifestPath)
		}
	}
	cmd := StringSlice(cmdList)
	if err := refuseControlCharsIn(manifestPath, "'host_daemon.cmd'", cmd); err != nil {
		return nil, err
	}
	if err := refuseJailTokenInHostField(manifestPath, "'host_daemon.cmd'", cmd); err != nil {
		return nil, err
	}
	if err := refuseLaunchInputTokenMismatch(manifestPath, launchInput, cmd, settingsCheck, env); err != nil {
		return nil, err
	}
	// Under publishes:"socket" the two tokens DIVERGE: {socket} is the upstream
	// AF_UNIX path the daemon binds, {endpoint} is the file yolo's front
	// publishes. An argv naming {endpoint} there would silently publish nothing
	// while yolo publishes over it, so it is an author error refused with the fix.
	if publishes == PublishesSocket {
		for _, s := range cmd {
			if strings.Contains(s, "{endpoint}") {
				return nil, Errorf(
					"%s: 'host_daemon.cmd' names '{endpoint}' but publishes='socket' —"+
						" under that mode the daemon binds an AF_UNIX socket at the path"+
						" yolo substitutes into '{socket}', and yolo publishes the endpoint"+
						" file in front of it; write '{socket}'", manifestPath)
			}
		}
	}
	return &HostDaemon{
		Cmd: cmd, SettingsCheck: settingsCheck, Env: env, Publishes: publishes, RequestEnd: requestEnd,
		Preamble: preamble, Scope: scope, LaunchCheck: launchCheck,
		StartupReason: startupReason, Detach: detach, LaunchInput: launchInput,
	}, nil
}

func parseJailDaemon(manifestPath string, raw any) (*JailDaemon, error) {
	if raw == nil {
		return nil, nil
	}
	m, ok := raw.(*jsonx.OrderedMap)
	if !ok {
		return nil, Errorf("%s: 'jail_daemon' must be a mapping", manifestPath)
	}
	cmdV, _ := m.Get(keyCmd)
	cmdList, isList := cmdV.([]any)
	if !isList || len(cmdList) == 0 || !AllStrings(cmdList) {
		return nil, Errorf("%s: 'jail_daemon.cmd' must be a non-empty list of strings", manifestPath)
	}
	restart := "on-failure"
	if rv, ok := m.Get(keyRestart); ok {
		restart = Str(rv)
	}
	if !inList(restart, validRestarts) {
		return nil, Errorf("%s: 'jail_daemon.restart' not in %s", manifestPath, sortedListRepr(validRestarts))
	}
	cmd := StringSlice(cmdList)
	if err := refuseControlCharsIn(manifestPath, "'jail_daemon.cmd'", cmd); err != nil {
		return nil, err
	}
	if err := refuseHostTokenInJailField(manifestPath, "'jail_daemon.cmd'", cmd); err != nil {
		return nil, err
	}
	callerToken := false
	if cv, ok := m.Get(keyCallerToken); ok {
		b, isBool := cv.(bool)
		if !isBool {
			return nil, Errorf("%s: 'jail_daemon.caller_token' must be a boolean, not %s",
				manifestPath, pytext.Repr(Str(cv)))
		}
		callerToken = b
	}
	listen := ""
	if lv, ok := m.Get(keyListen); ok && lv != nil {
		s, isStr := lv.(string)
		if !isStr {
			return nil, Errorf("%s: 'jail_daemon.listen' must be a string, not %s",
				manifestPath, pytext.Repr(Str(lv)))
		}
		if why := ListenAddressProblem(s); why != "" {
			return nil, Errorf("%s: 'jail_daemon.listen' %s %s", manifestPath, pytext.Repr(s), why)
		}
		listen = s
	}
	if err := refuseListenTokenMismatch(manifestPath, cmd, listen); err != nil {
		return nil, err
	}
	hostCmd, err := parseJailDaemonHostCmd(manifestPath, m, callerToken, listen)
	if err != nil {
		return nil, err
	}
	return &JailDaemon{Cmd: cmd, Restart: restart, CallerToken: callerToken, Listen: listen,
		HostCmd: hostCmd}, nil
}

// parseJailDaemonHostCmd reads `jail_daemon.host_cmd` (JailDaemon.HostCmd), nil when absent. It
// must be a non-empty list of strings. It must name TokenListen exactly when `listen` is declared,
// because the doorway it opens answers at the port the launch picked for that address. It may
// carry no other token, since nothing else is resolved for it. And the daemon must declare
// `caller_token`: the host's loopback is every local process's, so a doorway there that answered
// callers without this launch's token would answer anyone (host-notch-services.md HS-P3).
func parseJailDaemonHostCmd(manifestPath string, m *jsonx.OrderedMap, callerToken bool,
	listen string) ([]string, error) {
	raw, ok := m.Get(keyHostCmd)
	if !ok || raw == nil {
		return nil, nil
	}
	list, isList := raw.([]any)
	if !isList || len(list) == 0 || !AllStrings(list) {
		return nil, Errorf("%s: 'jail_daemon.host_cmd' must be a non-empty list of strings", manifestPath)
	}
	cmd := StringSlice(list)
	if err := refuseControlCharsIn(manifestPath, "'jail_daemon.host_cmd'", cmd); err != nil {
		return nil, err
	}
	if !callerToken {
		return nil, Errorf("%s: 'jail_daemon.host_cmd' is declared but 'jail_daemon.caller_token' "+
			"is not true — the connection it opens listens on the HOST's loopback, which every local "+
			"process shares, so it must demand this launch's caller token; declare "+
			"caller_token = true", manifestPath)
	}
	for _, s := range cmd {
		for _, tok := range []string{TokenJailLoopholeDir, TokenLoopholeDir, TokenState,
			TokenSettings, TokenCallerToken, "{socket}", "{endpoint}"} {
			if strings.Contains(s, tok) {
				return nil, Errorf("%s: 'jail_daemon.host_cmd' names '%s', which nothing resolves "+
					"there — the launch resolves only '%s' in it; the connection gets the rest of its "+
					"input from the launch, never on its argv", manifestPath, tok, TokenListen)
			}
		}
	}
	if listen == "" {
		return nil, Errorf("%s: 'jail_daemon.host_cmd' is declared but 'jail_daemon.listen' is not — "+
			"a connection answers its clients at an address, and the launch picks the port for the "+
			"one 'listen' declares", manifestPath)
	}
	named := false
	for _, s := range cmd {
		if strings.Contains(s, TokenListen) {
			named = true
		}
	}
	if !named {
		return nil, Errorf("%s: 'jail_daemon.host_cmd' never names '%s' — its clients are pointed "+
			"at the port the launch picked for 'jail_daemon.listen', so the connection must be handed "+
			"it", manifestPath, TokenListen)
	}
	return cmd, nil
}

// parseEnvMap builds an insertion-ordered EnvMap from a JSON object, coercing
// each key and value to a string. raw must already be resolved to a value that
// is either an *jsonx.OrderedMap or an empty-map sentinel.
func parseEnvMap(manifestPath string, raw any, mappingErr string) (*EnvMap, error) {
	m, ok := raw.(*jsonx.OrderedMap)
	if !ok {
		return nil, Errorf("%s: %s", manifestPath, mappingErr)
	}
	out := NewEnvMap()
	for _, k := range m.Keys() {
		v, _ := m.Get(k)
		out.Set(k, Str(v))
	}
	return out, nil
}
