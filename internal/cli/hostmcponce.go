package cli

// hostmcponce.go is the one-sign-in tier at `yolo host` (docs/design/mcp-auth-sharing.md §10,
// OQ-MA10; the plan's ID-21).
//
//   - ON LINUX it is kept by default, as on every jail backend: host Claude keeps its MCP
//     sign-ins in the real home's ~/.claude/.credentials.json, so this launch, which then stays
//     resident for the program's life instead of exec'ing it, runs the daemon's own poll on that
//     file while the program runs and one last pass when it ends (run.HostOnceSession, the session
//     macos-user runs, ID-20). It adopts a sign-in's refresh token into the canonical record and
//     writes fresh access tokens back to the one mcpOAuth entry under Claude's own
//     .storage-write.lock (ID-12): the one write yolo makes into the user's own ~/.claude, which
//     OQ-NC7 otherwise leaves alone, ruled so that a host Claude and the broker are never two
//     refreshers of one grant (MA-D10). The record names ~/.claude as its source store (ID-18).
//   - ON A MAC it is not kept: host Claude keeps its sign-ins in the Keychain, which yolo cannot
//     read or write, and the launch says so and names the jail launch that keeps it.
//   - UNDER THE CLAUDE CREDENTIAL VIEW (hostclaudeview.go, CL-D27) the program's store is the
//     managed view directory, not ~/.claude, so it is not kept there either, as in a jail's
//     credential-view mode (ID-16), and the launch says so.

import (
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/claudeview"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// hostOnceGOOS is the host OS the tier reads, a variable so a test can stand in for a Mac.
var hostOnceGOOS = runtime.GOOS

// hostOnceStart starts the session's poll and returns its stop, the last pass: a seam so a launch
// test can observe the call without an authorization server.
var hostOnceStart = func(s *run.OnceSession) (stop func()) { return s.Start() }

// hostOnceSignIn is the tier for this launch: the session to run while the program does, or nil
// when nothing is kept, having said why on errw where a sign_in = "once" server is configured.
// environ is the program's environment as composed so far (the credential view's variable
// included); log takes the session's lines while the program holds the terminal.
func hostOnceSignIn(launch *hostComposition, environ []string, log *run.HostLaunchLog, errw io.Writer) *run.OnceSession {
	if config.InJail() {
		return nil
	}
	pack := hostInstallingPack(launch.packs, launch.agent)
	if pack == nil || pack.Decl == nil {
		return nil
	}
	names := run.OnceServerNames(launch.cfg)
	if len(names) == 0 {
		return nil
	}
	// HMA-D2: a header consumer (mcp_header_form) keeps a canonical-only session even without a
	// native store; a source agent whose native store is uncapturable falls back to one.
	form, _ := packload.MCPConsumerFor(launch.packs, launch.agent)
	hasStore := pack.Decl.MCPAuth != nil
	if !hasStore && form == "" {
		return nil
	}
	onFail := func(err error) {
		fmt.Fprintf(errw, "yolo host: MCP one sign-in: the pass at this session's end did not finish (%v); "+
			"the next session tries again. `yolo audit --service mcp-auth` shows what was done\n", err)
	}
	capture := "" // why a source agent's native store is not captured this launch, said on errw
	if hasStore {
		if dir := hostEnvironValue(environ, claudeview.SecureStorageEnv); dir != "" {
			capture = fmt.Sprintf("%s keeps its MCP sign-ins in %s here (%s), not in your ~/.claude; "+
				"launch without %s=1 and with %s unset to capture them", launch.agent, homeTilde(dir),
				claudeview.SecureStorageEnv, claudeview.SwitchEnv, claudeview.SecureStorageEnv)
		} else if hostOnceGOOS == "darwin" && pack.Name != "claude" {
			if form == "" {
				fmt.Fprintf(errw, "yolo host: MCP one sign-in is not kept at yolo host on macOS: %s signs in on its own here, "+
					"because %s keeps its MCP sign-ins in the macOS Keychain, which yolo cannot read or write. "+
					"To use the one sign-in every jail shares, run %s in a jail with `yolo -- %s`\n",
					strings.Join(names, ", "), launch.agent, launch.agent, launch.agent)
				return nil
			}
			capture = fmt.Sprintf("%s keeps its MCP sign-ins in the macOS Keychain, which yolo cannot read or write", launch.agent)
		}
	}
	if hasStore && capture == "" {
		session, err := run.HostOnceSession(launch.cfg, launch.packs, pack, paths.Home(), launch.workspace, environ,
			func(line string) { log.Record("mcp-auth: " + line) }, onFail)
		if err == nil {
			if session == nil {
				// no capturable source for this pack: the canonical-only tier still applies below
				capture = ""
			} else {
				stores := session.Stores()
				for i, s := range stores {
					stores[i] = homeTilde(s)
				}
				fmt.Fprintf(errw, "yolo host: MCP one sign-in: %s signs in once for every jail and host session on this machine. "+
					"yolo takes %s's sign-in over from %s and refreshes it while %s runs, and once more when it ends, "+
					"writing only that server's entry, under %s's own lock; so this launch stays resident instead of exec'ing %s. "+
					"Follow it with `yolo audit --service mcp-auth`\n",
					session.Names(), launch.agent, strings.Join(stores, ", "), launch.agent, launch.agent, launch.agent)
				return session
			}
		} else {
			var unavail *run.HostKeychainUnavailableError
			if !errors.As(err, &unavail) {
				fmt.Fprintf(errw, "yolo host: MCP one sign-in is not kept for this launch (%v), so %s signs in on its own; "+
					"fix what it names and launch again\n", err, strings.Join(names, ", "))
				return nil
			}
			capture = fmt.Sprintf("macOS did not unlock your login keychain (%s)", unavail.Service)
		}
	}
	if form == "" {
		// HMA-D2 §3.1: a source agent with no header route has nothing to refresh for; the
		// canonical-only session is for header consumers alone.
		return nil
	}
	session, err := run.HostOnceHeaderSession(launch.cfg, launch.packs, paths.Home(), launch.workspace,
		func(line string) { log.Record("mcp-auth: " + line) }, onFail)
	if err != nil {
		fmt.Fprintf(errw, "yolo host: MCP one sign-in is not kept for this launch (%v); fix what it names and launch again\n", err)
		return nil
	}
	if session == nil {
		return nil
	}
	if capture != "" {
		fmt.Fprintf(errw, "yolo host: MCP one sign-in: native-store capture is off for this launch (%s), so %s does not "+
			"adopt its own sign-in; the existing shared sign-ins for %s are still refreshed for its header command\n",
			capture, launch.agent, session.Names())
	}
	fmt.Fprintf(errw, "yolo host: MCP one sign-in: %s is refreshed in the shared store while %s runs, without touching %s's "+
		"own sign-in; so this launch stays resident instead of exec'ing %s. Follow it with `yolo audit --service mcp-auth`\n",
		session.Names(), launch.agent, launch.agent, launch.agent)
	return session
}

// hostOnceDeadNotice names the servers whose refresh a definitive refusal marked dead. With
// host_apply_on_launch on, the launch's apply gate renders the plain sign-in point itself, so it
// says nothing; off, the gate leaves the old header helper in place and the user must restore it.
func hostOnceDeadNotice(errw io.Writer, dead []string, applyOnLaunch bool) {
	if len(dead) == 0 || applyOnLaunch {
		return
	}
	fmt.Fprintf(errw, "yolo host: MCP one sign-in: %s refused the saved sign-in and must be signed in again. "+
		"Run `yolo host apply --assert` (or `yolo config set host_apply_on_launch true --user`) to restore the plain sign-in point, then sign in. "+
		"`yolo mcp-auth status` shows it\n", strings.Join(dead, ", "))
}

// hostEnvironValue is name's value in environ, "" when unset.
func hostEnvironValue(environ []string, name string) string {
	value := ""
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			value = v
		}
	}
	return value
}

// hostMCPAuthStart spawns this launch's mcp-auth-broker (Linux, mcp_sign_in_store = "file"); a
// seam so a launch test can observe the call without starting the daemon.
var hostMCPAuthStart = run.StartHostMCPAuthBroker

func hostMCPAuthBroker(launch *hostComposition, errw io.Writer) func() {
	if config.InJail() {
		return nil
	}
	home := paths.Home()
	if notice := run.HostMCPAuthBrokerNotice(launch.cfg, launch.packs, launch.agent, home, launch.workspace); notice != "" {
		fmt.Fprintf(errw, "yolo host: %s\n", notice)
		return nil
	}
	stop, err := hostMCPAuthStart(launch.cfg, launch.packs, launch.agent, home, launch.workspace, errw)
	if err != nil {
		fmt.Fprintf(errw, "yolo host: MCP sign-in sharing is not active for this launch (%v)\n", err)
		return nil
	}
	return stop
}
