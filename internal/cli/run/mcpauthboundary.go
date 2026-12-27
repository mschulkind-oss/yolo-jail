package run

// mcpauthboundary.go is the one-sign-in tier (MA-D17, docs/design/mcp-auth-sharing.md §9.3) on a
// backend where no mcp-auth broker runs for the launch: Apple Container and podman on macOS,
// whose host daemon is not admitted (§10, *Daemon admitted*), and macos-user, which starts no
// such daemon. The launcher is the tier's refresher there itself, with the daemon's own code
// (mcpauthdaemon.BoundaryPass, ServeOnce), its canonical store and its audit log:
//
//   - LAUNCH-BOUNDARY (ID-19), on the two container backends: one pass when a fresh jail starts,
//     before the container does, and one in the keeper once the container is gone (§8.5). A
//     lock over the VM file share is unmeasured, so nothing runs while the jail does.
//   - SESSION-LONG (ID-20), on macos-user: one kernel, so Claude's lock directory holds between
//     the host and the agent (§10, *Live sync*); the launcher lives exactly as long as the
//     session, and runs the daemon's poll for that long, then one last pass. `yolo host` on
//     Linux runs the same session (OnceSession, HostOnceSession; ID-21) on the real home's store.
//
// The composition is the launch's frozen one (frozenLaunchMCP), with the same provenance rule a
// broker's share has: only a server the user's own config declares, not one a workspace
// redefined, is ever refreshed, so a workspace cannot steer the refresh token to a URL of its
// own (onceShare).

import (
	"context"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/claudesecurity"
	"github.com/mschulkind-oss/yolo-jail/internal/claudeview"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauthdaemon"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

const (
	onceModeBoundary = "boundary"
	onceModeSession  = "session"

	onceAtStart = "start"
	onceAtExit  = "exit"
)

// onceTierGOOS is the host OS the mode reads, a variable so a test can stand in for a Mac.
var onceTierGOOS = runtime.GOOS

// SetOnceTierGOOSForTest overrides onceTierGOOS for a test and returns a restore function.
func SetOnceTierGOOSForTest(goos string) func() {
	prev := onceTierGOOS
	onceTierGOOS = goos
	return func() { onceTierGOOS = prev }
}

// hostOnceKeychainRunSecurity overrides KeychainSourceStore.RunSecurity for HostOnceSession's
// initial probe in tests.
var hostOnceKeychainRunSecurity func(ctx context.Context, args []string, stdin io.Reader) ([]byte, int, error)

// SetHostOnceKeychainRunnerForTest overrides the Keychain security command runner used by
// HostOnceSession's initial probe and returns a restore function.
func SetHostOnceKeychainRunnerForTest(fn func(ctx context.Context, args []string, stdin io.Reader) ([]byte, int, error)) func() {
	prev := hostOnceKeychainRunSecurity
	hostOnceKeychainRunSecurity = fn
	return func() { hostOnceKeychainRunSecurity = prev }
}

// onceTierMode is how a jail launcher itself keeps a sign_in = "once" server on backend rt, or
// "" where a broker does (Linux podman). `yolo host` is no backend here: on Linux it keeps the
// tier through HostOnceSession (ID-21).
func onceTierMode(rt string) string {
	switch {
	case rt == "container", rt == "podman" && onceTierGOOS != "linux": // parity: HonoredBy — no broker is admitted, so the launcher keeps the tier at the launch boundary (ID-19)
		return onceModeBoundary
	case rt == "macos-user": // parity: HonoredBy — no broker runs, so the launcher keeps the tier for the session (ID-20)
		return onceModeSession
	}
	return ""
}

// onceTierWhen is the mode in the launch line's words.
func onceTierWhen(rt string) string {
	if onceTierMode(rt) == onceModeSession {
		return "while each session runs, and once more when it ends"
	}
	return "when a jail starts and again when it ends"
}

// The launcher's halves of the tier, seams so a launch test can observe the call without an
// authorization server; production runs the daemon's own code.
var (
	onceBoundaryPass = mcpauthdaemon.BoundaryPass
	onceServeWake    = mcpauthdaemon.ServeOnceWake
)

// onceBoundaryBudget bounds one launcher pass: a failure guard, so an authorization server
// that never answers cannot hold a launch, not a deadline a healthy pass has to beat.
var onceBoundaryBudget = 30 * time.Second

// hasOnceServer reports whether cfg declares any sign_in = "once" server. Only the user's own
// config can (config.mcpSignInProjectRefusal), so this reads no provenance; onceShare does.
func hasOnceServer(cfg *jsonx.OrderedMap) bool {
	return len(OnceServerNames(cfg)) > 0
}

// OnceServerNames is the sign_in = "once" servers cfg declares, in config order: what `yolo host`
// on a Mac names when it says it does not keep them (OQ-MA10).
func OnceServerNames(cfg *jsonx.OrderedMap) []string {
	servers := cfgMap(cfg, "mcp_servers")
	if servers == nil {
		return nil
	}
	var names []string
	for _, name := range servers.Keys() {
		raw, _ := servers.Get(name)
		if server, ok := jsonx.Plain(raw).(map[string]any); ok {
			authSvc, _ := server["auth_service"].(string)
			if server["sign_in"] == "once" || authSvc != "" {
				names = append(names, name)
			}
		}
	}
	return names
}

// onceLaunchShare is the tier's share for this launch from its frozen composition: the user's
// own one-sign-in servers and the machine-wide store their sign-ins are adopted from. false
// when there is nothing for the launcher to do.
func (o *Options) onceLaunchShare(cname string, packs []*packload.Pack) (mcpauth.Share, bool) {
	frozen := o.launchInputMCP
	if !frozen.Proven || frozen.SharedCredentialDir == "" {
		return mcpauth.Share{}, false
	}
	effective, effectiveErr := jsonx.Decode([]byte(frozen.EffectiveJSON))
	userOnly, userErr := jsonx.Decode([]byte(frozen.UserOnlyJSON))
	effectiveMap, _ := effective.(*jsonx.OrderedMap)
	userMap, _ := userOnly.(*jsonx.OrderedMap)
	if effectiveErr != nil || userErr != nil || effectiveMap == nil || userMap == nil {
		o.pr(o.Stderr).print("MCP one sign-in: this launch's composition could not be read back, so yolo did not refresh its sign-ins. Relaunch; if it repeats, run yolo check.")
		return mcpauth.Share{}, false
	}
	in := LaunchInputContext{Workspace: o.Workspace, Container: cname, EffectiveMCPServers: effectiveMap,
		UserOnlyMCPServers: userMap, MCPScopes: packload.MCPServerScopes(effectiveMap, userMap), MCPProven: true,
		GrantedAuthServices: o.resolvedAuthServiceGrants().Granted, GrantedMCPServers: o.resolvedMCPServerGrants(),
		SharedCredentialDir: frozen.SharedCredentialDir, SharedCredentialHome: frozen.SharedCredentialHome}
	once, sources, err := onceShare(in, packs)
	if err != nil {
		o.pr(o.Stderr).print("MCP one sign-in: " + richtext.Escape(err.Error()))
		return mcpauth.Share{}, false
	}
	if len(once) == 0 {
		return mcpauth.Share{}, false
	}
	share := mcpauth.Share{Version: 1, Jail: cname, Workspace: o.Workspace, WrittenAt: time.Now().UTC(),
		Replicas: []mcpauth.Replica{}, Once: once, Sources: sources, SignIn: frozen.SignIn}
	if err := share.Validate(); err != nil {
		o.pr(o.Stderr).print("MCP one sign-in: " + richtext.Escape(err.Error()))
		return mcpauth.Share{}, false
	}
	return share, true
}

func onceNames(share mcpauth.Share) string {
	names := make([]string, 0, len(share.Once))
	for _, server := range share.Once {
		names = append(names, server.Name)
	}
	return strings.Join(names, ", ")
}

// runOnceBoundary is one launch-boundary pass (ID-19) at phase: before a fresh jail's container
// starts, or in its keeper once the container is gone. A no-op on any other backend.
func (o *Options) runOnceBoundary(rt, cname, phase string, packs []*packload.Pack) {
	if o.DryRun || onceTierMode(rt) != onceModeBoundary {
		return
	}
	share, ok := o.onceLaunchShare(cname, packs)
	if !ok {
		return
	}
	out := o.pr(o.Stderr)
	if phase == onceAtStart {
		out.print("MCP one sign-in: " + onceNames(share) + " signs in once for every jail on this machine. No broker runs on " +
			backendLabel(rt) + ", so yolo takes its sign-in over and refreshes it " + onceTierWhen(rt) +
			"; a sign-in made while a jail runs is taken over at the next start or end. Follow it with yolo audit --service mcp-auth.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), onceBoundaryBudget)
	defer cancel()
	err := onceBoundaryPass(ctx, loopholes.StateDirFor(selectedMCPHostService), share, func(line string) {
		out.print("mcp-auth: " + richtext.Escape(line))
	})
	if err != nil {
		out.print("MCP one sign-in: the pass at this jail's " + phase + " did not finish (" + richtext.Escape(err.Error()) +
			"); the agent keeps the sign-in it has, and the next start or end tries again. yolo audit --service mcp-auth shows what was done.")
	}
}

// startOnceSession runs the tier for one macos-user session (ID-20): the daemon's poll from now
// until the returned stop, which ends the poll, runs one last pass, and returns. Its lines go to
// the launch log while the session runs, never to the terminal the agent holds.
func (o *Options) startOnceSession(rt, cname string, packs []*packload.Pack) (stop func()) {
	if o.DryRun || onceTierMode(rt) != onceModeSession {
		return func() {}
	}
	share, ok := o.onceLaunchShare(cname, packs)
	if !ok {
		return func() {}
	}
	o.pr(o.Stderr).print("MCP one sign-in: " + onceNames(share) + " signs in once for every session on this machine. yolo refreshes its sign-in itself " +
		onceTierWhen(rt) + ". Follow it with yolo audit --service mcp-auth.")
	session := &OnceSession{share: share, log: func(line string) { o.logRecord("mcp-auth: %s", line) },
		endFailed: func(err error) {
			o.pr(o.Stderr).print("MCP one sign-in: the pass at this session's end did not finish (" + richtext.Escape(err.Error()) +
				"); the next session tries again. yolo audit --service mcp-auth shows what was done.")
		}}
	return session.Start()
}

// OnceSession is the one-sign-in tier kept for the length of one session by the process that
// lives exactly as long as it: a macos-user launcher (ID-20) or `yolo host` on Linux (ID-21). Both
// run the one poll below, the daemon's own (mcpauthdaemon.ServeOnce), never a second loop.
type OnceSession struct {
	share mcpauth.Share
	// log takes the lines of the poll and of the last pass, which must never reach the terminal
	// the agent holds; endFailed says, on the terminal once the agent is gone, that the last pass
	// did not finish.
	log       func(string)
	endFailed func(error)
	// wake is the session's per-launch wake socket (OQ-HMA1, HMA-D5), bound by Start; nil when the
	// session runs without one (a start failure is logged, and an expired token waits for the poll).
	wake *mcpauthdaemon.WakeListener
}

// Environ adds the wake socket's name and caller token to environ, the child agent's environment,
// once Start has bound them; without a wake socket it returns environ unchanged.
func (s *OnceSession) Environ(environ []string) []string {
	if s.wake == nil {
		return environ
	}
	return append(environ, mcpauthdaemon.WakeSocketEnv+"="+s.wake.Socket(), mcpauthdaemon.WakeTokenEnv+"="+s.wake.Token())
}

// Names is the session's one-sign-in servers, comma-separated, for its launch line.
func (s *OnceSession) Names() string { return onceNames(s.share) }

// Stores is the store locations the session adopts from and writes back to, for its launch line.
func (s *OnceSession) Stores() []string {
	out := make([]string, 0, len(s.share.Sources))
	for _, src := range s.share.Sources {
		out = append(out, src.SourceStore(0).DisplayPath())
	}
	return out
}

// Start runs the daemon's poll from now until the returned stop, which ends the poll, runs one
// last pass, and returns.
func (s *OnceSession) Start() (stop func()) {
	var mu sync.Mutex
	logLine := func(line string) {
		mu.Lock()
		defer mu.Unlock()
		if s.log != nil {
			s.log(line)
		}
	}
	state := loopholes.StateDirFor(selectedMCPHostService)
	quit, done := make(chan struct{}), make(chan struct{})
	wake, err := mcpauthdaemon.ListenWake(logLine)
	if err != nil {
		logLine("the session's wake socket did not start (" + err.Error() + "); an expired token waits for the next poll pass")
	} else {
		s.wake = wake
	}
	go func() {
		defer close(done)
		ready := func(renew mcpauthdaemon.Renewer) {
			if wake != nil {
				wake.SetRenewer(renew)
			}
		}
		if err := onceServeWake(state, s.share, logLine, quit, ready); err != nil {
			logLine("the session's one-sign-in poll did not start: " + err.Error())
		}
	}()
	return func() {
		close(quit)
		<-done
		if wake != nil {
			wake.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), onceBoundaryBudget)
		defer cancel()
		if err := onceBoundaryPass(ctx, state, s.share, logLine); err != nil && s.endFailed != nil {
			s.endFailed(err)
		}
	}
}

// HostOnceJail is the jail name a `yolo host` session's share and audit events carry: it runs in
// no jail, and the name says so.
const HostOnceJail = "host"

// HostKeychainUnavailableError reports that the initial Keychain probe in HostOnceSession
// failed with SourceUnavailable (locked Keychain, dialog denied, or headless session), so no
// 30-second poll starts for this session.
type HostKeychainUnavailableError struct {
	Service string
	Err     error
}

func (e *HostKeychainUnavailableError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("macOS did not unlock your login keychain (%s)", e.Service)
	}
	return fmt.Sprintf("macOS did not unlock your login keychain (%s): %v", e.Service, e.Err)
}

func (e *HostKeychainUnavailableError) Unwrap() error { return e.Err }

var claudeKeychainAccountPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

func claudeKeychainIdentity(environ []string, home string) (storageDir, service, account string) {
	defaultHome := environValue(environ, "HOME")
	if defaultHome == "" {
		defaultHome = home
	}
	switch {
	case environValue(environ, claudeview.SecureStorageEnv) != "":
		raw := environValue(environ, claudeview.SecureStorageEnv)
		storageDir = filepath.Clean(raw)
		service = claudesecurity.ViewService(raw)
	case environValue(environ, "CLAUDE_CONFIG_DIR") != "":
		raw := environValue(environ, "CLAUDE_CONFIG_DIR")
		storageDir = filepath.Clean(raw)
		service = claudesecurity.ViewService(raw)
	default:
		storageDir = filepath.Clean(filepath.Join(defaultHome, ".claude"))
		service = "Claude Code-credentials"
	}
	user := environValue(environ, "USER")
	if claudeKeychainAccountPattern.MatchString(user) {
		account = user
	} else {
		account = "claude-code-user"
	}
	return storageDir, service, account
}

func environValue(environ []string, name string) string {
	value := ""
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			value = v
		}
	}
	return value
}

// HostOnceSession is the tier for one `yolo host` session (ID-21, OQ-MA10): the user's
// own sign_in = "once" servers, adopted from and written back to the real home's store of the
// launched program's own pack (agent; ~/.claude/.credentials.json on Linux, or Claude's login
// Keychain item on macOS), so the record's source_dir names that store (ID-18). cfg and packs are
// the host launch's user-scope config and selection: at `yolo host` every server composed is the
// user's (mcp-auth-sharing.md §6). nil, nil when there is nothing to keep: no such server, or a
// pack whose store is not a supported JSON store under proper-lockfile. log and endFailed are
// OnceSession's.
func HostOnceSession(cfg *jsonx.OrderedMap, packs []*packload.Pack, agent *packload.Pack, home, workspace string,
	environ []string, log func(string), endFailed func(error)) (*OnceSession, error) {
	if agent == nil || !hasOnceServer(cfg) {
		return nil, nil
	}
	if onceTierGOOS == "darwin" && agent.Name != "claude" {
		return nil, nil
	}
	servers := packload.ComposeMCPServers(cfgMap(cfg, "mcp_servers"), packs, home)
	in := LaunchInputContext{Workspace: workspace, Container: HostOnceJail, EffectiveMCPServers: servers,
		UserOnlyMCPServers: servers, MCPScopes: packload.MCPServerScopes(servers, servers), MCPProven: true,
		GrantedMCPServers: mcpServerGrantsIn(cfg, workspace)}
	once, sources, err := onceShareFrom(in, packs, func(pack *packload.Pack, store string) string {
		if pack != agent {
			return ""
		}
		return filepath.Join(home, filepath.FromSlash(path.Dir(store)))
	})
	if err != nil || len(once) == 0 {
		return nil, err
	}
	if onceTierGOOS == "darwin" && agent.Name == "claude" {
		storageDir, service, account := claudeKeychainIdentity(environ, home)
		for i := range sources {
			if sources[i].Pack == agent.Name {
				sources[i].Dir = storageDir
				sources[i].Store = ""
				sources[i].Keychain = &mcpauth.KeychainSource{Service: service, Account: account}
			}
		}
	}
	share := mcpauth.Share{Version: 1, Jail: HostOnceJail, Workspace: workspace, WrittenAt: time.Now().UTC(),
		Replicas: []mcpauth.Replica{}, Once: once, Sources: sources, SignIn: hostDeliveredMCPSignIn(once, packs, home, sources)}
	if err := share.Validate(); err != nil {
		return nil, err
	}
	if onceTierGOOS == "darwin" && agent.Name == "claude" {
		for _, src := range share.Sources {
			if src.Keychain == nil {
				continue
			}
			if ks, ok := src.SourceStore(0).(*mcpauth.KeychainSourceStore); ok {
				if hostOnceKeychainRunSecurity != nil {
					ks.RunSecurity = hostOnceKeychainRunSecurity
				}
				if snap := ks.Snapshot(); snap.State == mcpauth.SourceUnavailable {
					return nil, &HostKeychainUnavailableError{Service: ks.Service, Err: snap.Err}
				}
			}
		}
	}
	return &OnceSession{share: share, log: log, endFailed: endFailed}, nil
}

// HostOnceHeaderSession is the canonical-only tier for one `yolo host` session (HMA-D2): a
// header consumer such as pi, which has no native store to adopt from, or a source agent whose
// native store is uncapturable (credential view, locked macOS Keychain). Its share has no sources,
// so it refreshes the user's existing canonical records without ever opening an agent's native
// store (ID-21). nil, nil when there is no sign_in = "once" server this launch shares.
func HostOnceHeaderSession(cfg *jsonx.OrderedMap, packs []*packload.Pack, home, workspace string,
	log func(string), endFailed func(error)) (*OnceSession, error) {
	if !hasOnceServer(cfg) {
		return nil, nil
	}
	servers := packload.ComposeMCPServers(cfgMap(cfg, "mcp_servers"), packs, home)
	in := LaunchInputContext{Workspace: workspace, Container: HostOnceJail, EffectiveMCPServers: servers,
		UserOnlyMCPServers: servers, MCPScopes: packload.MCPServerScopes(servers, servers), MCPProven: true,
		GrantedMCPServers: mcpServerGrantsIn(cfg, workspace)}
	once, err := onceServersOf(in)
	if err != nil || len(once) == 0 {
		return nil, err
	}
	share := mcpauth.Share{Version: 1, Jail: HostOnceJail, Workspace: workspace, WrittenAt: time.Now().UTC(),
		Replicas: []mcpauth.Replica{}, Once: once, SignIn: hostDeliveredMCPSignIn(once, packs, home, nil)}
	if err := share.Validate(); err != nil {
		return nil, err
	}
	return &OnceSession{share: share, log: log, endFailed: endFailed}, nil
}

// backendLabel is a backend's name in a launch line.
func backendLabel(rt string) string {
	switch rt {
	case "container":
		return "Apple Container"
	case "podman":
		if onceTierGOOS != "linux" {
			return "podman on macOS"
		}
	}
	return rt
}
