package run

// agentenvfiles.go is the CONTAINER VEHICLE's half of the credential gate
// (docs/reference/providers.md, OQ-CN6): the per-agent env files, written from
// the one gate's answer (packChannel.scope) beside the shared yolo-user-env.sh.
//
// ONE WRITER FOR BOTH CROSSINGS. deliverChannel is what a fresh launch and an attach both
// call, so the shared file and the per-agent files are always written from ONE composition
// and cannot describe two different entries. The shared file gets only what every process
// may see — the unclaimed env_sources, the three wire tables and the ungated pack env — and
// each profiled agent's file gets what only it receives: its selected provider's claimed
// credentials, the gated env its own selection satisfies, and its pack's env derive's output.
//
// HOW IT REACHES THE JAIL. On podman the files live in <wsState>/agent-env/<agent>.sh, a
// directory the launch binds `:ro` at ~/.config/yolo-agent-env (assemble.go); a directory
// bind shows a rewrite to a running jail, so an attach delivers the same way the shared file
// does: write, then exec. Apple Container binds wsState ITSELF at /home/agent and ignores
// `:ro`, so there deliverChannel writes the files straight into <wsState>/.config/yolo-agent-env
// — the jail's own path, live through that bind — on the fresh launch and on every attach
// alike, owner-only like the podman source. The reader is the agent's launcher
// (entrypoint.agentEnvShellFn), and the wire bridge reads a served agent's key from it.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// agentEnvStateDir is the per-agent env directory beneath wsState, the bind source.
const agentEnvStateDir = "agent-env"

// agentEnvFileMode and agentEnvDirMode are owner-only, for userEnvFileMode's reason: the
// files hold provider credentials in plaintext.
const (
	agentEnvFileMode = 0o600
	agentEnvDirMode  = 0o700
)

// deliverChannel writes this entry's channel into both of its crossings under wsState: the
// shared yolo-user-env.sh and one env file per profiled agent. The fresh launch calls it
// after prepareWsState, and deliverChannelOnAttach calls it after its pre-flights.
//
// THE SHARED FILE GETS THE GATE'S SHARED COMPOSITION, never the hydration: a caller that handed
// it channel.userEnv would put every provider credential back in every process, which is the
// leak this whole design closes (TestDeliverChannelScopesCredentialsPerAgent is the pin). Both
// files serialize the one ordered composition (packload's envcompose.go), so a name has one
// winner in a jail shell, in an agent's process, and at every other vehicle.
//
// rt picks where the files land, because the two container backends reach the jail home
// differently. podman binds <wsState>/yolo-user-env.sh and <wsState>/agent-env into it;
// Apple Container binds wsState itself at /home/agent, so the jail reads
// <wsState>/.config/yolo-user-env.sh and <wsState>/.config/yolo-agent-env, and those are
// written HERE, on every entry. They used to be copied only by the fresh launch's argv
// assembly, so an attach rewrote files that jail never reads: a deselecting attach left the
// previous entry's credential in the agent's file, and the copy made the files 0644 in a
// 0755 directory on a host path under the workspace.
//
// THE ENTRY SNAPSHOT (sessionsnapshot.go, docs/reference/per-session-profiles.md, An entry, in order): with a session id,
// the same composition is ALSO written, complete, into that session's snapshot, which the
// session's boot, launchers and shells read instead of the shared files the next entry rewrites.
// The shared files are still written, for a jail and processes with no session id. An error is
// the snapshot's alone, and the caller refuses the entry on it (refuseSnapshotWrite): a session
// without its snapshot would read the shared files and bring the cross-session leak back. No id
// (a jail that cannot name its sessions) writes no snapshot and cannot fail.
//
// The snapshot is written FIRST, so an entry refused for it leaves the shared files as the
// previous entry wrote them, as every other attach refusal does (deliverChannelOnAttach).
func deliverChannel(wsState, rt, sessionID string, channel *packChannel) error {
	_, err := deliverChannelOutcome(wsState, rt, sessionID, channel)
	return err
}

// deliverChannelOutcome is deliverChannel that also reports whether it wrote anything: false is a
// noop, the digest marker showing the channel already on disk (podman only, see channelDeliveryMarker).
func deliverChannelOutcome(wsState, rt, sessionID string, channel *packChannel) (changed bool, err error) {
	if err := writeSessionSnapshot(wsState, rt, sessionID, channel); err != nil {
		return false, err
	}
	shared := filepath.Join(wsState, "yolo-user-env.sh")
	winners := channel.sharedEnvSourceWinners()
	if rt == "container" { // parity: HonoredBy — Apple Container binds wsState at /home/agent, so both files are written at their in-home paths beneath it, live on every entry, instead of bound
		writeUserEnvFile(shared, winners, channel)
		acMaterialize(shared, ".config/yolo-user-env.sh", wsState)
		_ = writeAgentEnvFiles(wsState, entrypoint.AgentEnvDirRel, entrypoint.AgentEnvDirRel, jailHome, channel)
		return true, nil
	}
	sharedBody := userEnvFileBody(winners, channel)
	files := renderAgentEnvFiles(channel, entrypoint.AgentEnvDirRel, jailHome)
	digest := channelDigest(sharedBody, files)
	if channelDeliveryCurrent(wsState, digest, files) {
		return false, nil
	}
	// The marker is cleared BEFORE the writes: a delivery that dies part way must not leave the
	// previous digest standing over files it no longer describes. If the clear itself fails, the
	// entry is refused rather than delivered under a marker that may still claim the old files.
	if err := writeFileBeneathMode(wsState, channelDeliveryMarker, nil, agentEnvFileMode); err != nil {
		return false, fmt.Errorf("could not clear the channel delivery marker: %w", err)
	}
	writeUserEnvFile(shared, winners, channel)
	_ = writeAgentEnvFiles(wsState, agentEnvStateDir, entrypoint.AgentEnvDirRel, jailHome, channel)
	// A marker that fails to write leaves the marker empty, so the next entry delivers again.
	_ = writeFileBeneathMode(wsState, channelDeliveryMarker, []byte(digest), agentEnvFileMode)
	return true, nil
}

// channelDeliveryMarker is the digest of the last complete podman delivery, beside the shared file
// under wsState. Podman binds only the two delivered paths into the jail, so the jail cannot write
// it; Apple Container's home IS the jail's writable home, so it never gates (deliverChannel).
const channelDeliveryMarker = "yolo-channel-delivery.sha256"

// channelDigest is what a delivery writes, by name and bytes: the shared file, then each file of
// renderAgentEnvFiles in its order. Every field is length-prefixed, so no two lists share a digest.
func channelDigest(shared []byte, files []channelFile) string {
	h := sha256.New()
	field := func(b []byte) {
		fmt.Fprintf(h, "%d:", len(b))
		h.Write(b)
	}
	field(shared)
	for _, f := range files {
		field([]byte(f.rel))
		field(f.body)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// channelDeliveryCurrent reports whether the marker under wsState holds digest AND every file the
// delivery names is still a regular file there. Any read error, a missing or different marker, or a
// missing file means deliver: the gate fails open into a rewrite, never into a skip.
func channelDeliveryCurrent(wsState, digest string, files []channelFile) bool {
	r, err := openStateRoot(wsState)
	if err != nil {
		return false
	}
	defer r.Close()
	got, err := r.ReadFile(channelDeliveryMarker)
	if err != nil || string(got) != digest {
		return false
	}
	names := []string{"yolo-user-env.sh"}
	for _, f := range files {
		names = append(names, filepath.Join(agentEnvStateDir, f.rel))
	}
	for _, name := range names {
		if fi, err := r.Lstat(name); err != nil || !fi.Mode().IsRegular() {
			return false
		}
	}
	return true
}

// clearAgentEnvFiles removes every per-agent env file a container jail's entries wrote under
// wsState, where rt reads them (deliverChannel's two places), keeping the directory the next
// launch binds. The jail's teardown calls it (forgetGoneCredentials, ES-D38): the files carry
// provider keys, and nothing else removes them once the jail is gone.
func clearAgentEnvFiles(wsState, rt string) {
	dir := agentEnvStateDir
	if rt == "container" { // parity: HonoredBy — Apple Container's agent files are written in the home it binds, at their in-jail path (deliverChannel)
		dir = entrypoint.AgentEnvDirRel
	}
	if _, err := os.Stat(filepath.Join(wsState, dir)); err != nil {
		return // nothing written, so nothing to make
	}
	_ = writeAgentEnvFiles(wsState, dir, entrypoint.AgentEnvDirRel, "", nil)
}

// writeMacosUserAgentEnvFiles is the macos-user arm's delivery of the per-agent files (OQ-CN9):
// writeAgentEnvFiles, the container vehicle's own writer, into <sidecar>/.config/yolo-agent-env.
// The sidecar IS the sandbox's HOME in both modes (macosuser.LaunchHomes; MMP-D5, MMP-D25), so
// the directory is entrypoint.AgentEnvDirRel beneath it and each agent-file line names its file
// under that HOME. One writer, so the two backends' files cannot differ in grammar, mode or
// revocation.
//
// THE OLD LOCATION IS EMPTIED: before slice 12a the account's ~/.config linked to
// <sidecar>/config, and those files carry provider keys nothing reads any more.
func writeMacosUserAgentEnvFiles(sidecar string, channel *packChannel) {
	_ = writeAgentEnvFiles(sidecar, macosUserAgentEnvDir, entrypoint.AgentEnvDirRel, sidecar, channel)
	if _, err := os.Stat(filepath.Join(sidecar, macosUserLegacyAgentEnvDir)); err == nil {
		_ = writeAgentEnvFiles(sidecar, macosUserLegacyAgentEnvDir, entrypoint.AgentEnvDirRel, sidecar, nil)
	}
}

// macosUserAgentEnvDir is the per-agent env directory beneath the macos-user sidecar, which is the
// sandbox's HOME; macosUserLegacyAgentEnvDir is where the account layout kept it before slice 12a.
var (
	macosUserAgentEnvDir       = entrypoint.AgentEnvDirRel
	macosUserLegacyAgentEnvDir = strings.TrimPrefix(entrypoint.AgentEnvDirRel, ".")
)

// writeAgentEnvFiles rewrites <wsState>/<dir> to hold exactly this entry's per-agent files:
// one per profiled agent with anything of its own, and nothing else. REPLACE, NEVER MERGE —
// an agent the previous entry scoped a credential to and this one does not must lose its
// file, or the attach that deselected its profile would leave the credential in place.
// Best-effort like writeUserEnvFile: a failure leaves the agent without its values (fail
// closed), and podman names a bind source it cannot find.
//
// AN AGENT'S AGENT FILES GO BESIDE ITS ENV FILE (docs/design/model-lists-and-pickers.md MM-D33):
// each one its env derive composed (AgentDelivery.Files) is written as <agent>.<name>, with the
// env file's mode and lifetime, BEFORE the env file, which then points the file's variable at it
// by its path in the jail home, home, where the directory is <home>/.config/yolo-agent-env on
// every backend. A file that cannot be written gets no line, so the agent never names a file that
// is not there and falls back to its environment alone.
//
// The directory is agentEnvDirMode and each file agentEnvFileMode on EVERY write, not only
// on creation: a directory an earlier build or the jail left wider is narrowed again. The
// writes and removals are beneath wsState's os.Root for writeUserEnvFile's reason.
//
// jailDir is where dir is seen in the jail, relative to home: the agent-file lines name a file by
// that path. It is AgentEnvDirRel for the shared files and the snapshot's own directory for an
// entry snapshot (sessionsnapshot.go), whose files are written under a temporary name and
// published by rename, so dir and jailDir differ there on every backend.
//
// THE SNAPSHOTS SURVIVE A REWRITE: an entry's channel keeps the SessionSnapshotsSubdir every
// earlier entry published into, since each is a running session's (SP-D7), and the record of the
// daemons added to the jail (daemonrecord.go). A nil channel, the
// jail's teardown (clearAgentEnvFiles), keeps nothing and removes them with the rest.
//
// The returned error is the first write that failed; the shared files' callers ignore it, as
// they always have (best-effort, fail closed), and the snapshot's writer refuses the entry on it.
func writeAgentEnvFiles(wsState, dir, jailDir, home string, channel *packChannel) error {
	r, err := openStateRoot(wsState)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := agentEnvDirBeneath(r, dir); err != nil {
		return err
	}
	var first error
	note := func(err error) {
		if first == nil && err != nil {
			first = err
		}
	}
	keep := map[string]bool{}
	if channel != nil {
		keep[entrypoint.SessionSnapshotsSubdir] = true
		keep[daemonRecordFile] = true
	}
	keepKeys := map[string]bool{}
	keysDir := filepath.Join(dir, entrypoint.ProviderKeysSubdir)
	keysReady, keysBad := false, false
	for _, f := range renderAgentEnvFiles(channel, jailDir, home) {
		if f.keys {
			if !keysReady {
				keysReady = true
				if err := agentEnvDirBeneath(r, keysDir); err != nil {
					note(err)
					keysBad = true
				}
			}
			if keysBad {
				continue
			}
		}
		if err := writeBeneath(r, filepath.Join(dir, f.rel),
			agentEnvFileMode, agentEnvFileMode, writeBytes(f.body)); err != nil {
			note(err)
			continue
		}
		if f.keys {
			keep[entrypoint.ProviderKeysSubdir] = true
			keepKeys[filepath.Base(f.rel)] = true
		} else {
			keep[f.rel] = true
		}
	}
	if keysReady && !keysBad {
		for _, e := range readDirBeneath(r, keysDir) {
			if !keepKeys[e.Name()] {
				_ = r.RemoveAll(filepath.Join(keysDir, e.Name()))
			}
		}
	}
	for _, e := range readDirBeneath(r, dir) {
		if !keep[e.Name()] {
			_ = r.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
	return first
}

// channelFile is one file the container vehicle's writer places beneath its per-agent directory:
// rel is its path beneath that directory, body its bytes, keys whether it is a provider-keys file
// (rel then names a file inside entrypoint.ProviderKeysSubdir).
type channelFile struct {
	rel  string
	body []byte
	keys bool
}

// renderAgentEnvFiles is every file writeAgentEnvFiles places for channel, as bytes, assuming each
// write succeeds: the agent files, each profiled agent's env file, and the provider-keys files.
// deliverChannel digests this same list, so the digest describes exactly what the writer writes.
// A nil channel renders nothing.
func renderAgentEnvFiles(channel *packChannel, jailDir, home string) []channelFile {
	if channel == nil {
		return nil
	}
	var out []channelFile
	if channel.scope != nil || len(channel.hostKeychainEnv) > 0 {
		for _, agent := range channel.envFileAgents() {
			if !packdecl.ValidBinName(agent) {
				continue
			}
			var files []packload.AgentFile
			for _, f := range channel.scope.Agent(agent).AgentFiles() {
				out = append(out, channelFile{rel: agentFileName(agent, f), body: f.Content})
				files = append(files, f)
			}
			body := ""
			if channel.scope != nil {
				body = agentEnvFileContentWith(channel, agent, agentFileLines(channel, agent, home, jailDir, files))
			}
			body = withHostKeychainLines(body, agent, channel.hostKeychainEnv[agent])
			if body == "" {
				continue
			}
			out = append(out, channelFile{rel: agent + ".sh", body: []byte(body)})
		}
	}
	for _, agent := range channel.providerEnvAgents() {
		body := providerEnvFileContent(channel, agent)
		if body == "" {
			continue
		}
		out = append(out, channelFile{rel: filepath.Join(entrypoint.ProviderKeysSubdir, agent+".sh"),
			body: []byte(body), keys: true})
	}
	return out
}

// agentEnvDirBeneath makes dir below r a real directory of agentEnvDirMode. Its PARENTS are
// made the ordinary way (a link on the way that stays inside the root is followed — on Apple
// Container dir's parent is the jail home's own .config, which is the user's to shape), but
// the directory itself is yolo's: anything else found there, a symbolic link the jail left
// included, is removed rather than written through, so podman never binds a link and a copy
// never lands where a link points.
func agentEnvDirBeneath(r *os.Root, dir string) error {
	if err := mkdirParentBeneath(r, dir); err != nil {
		return err
	}
	if fi, err := r.Lstat(dir); err == nil && !fi.IsDir() {
		if err := r.RemoveAll(dir); err != nil {
			return err
		}
	}
	if err := r.Mkdir(dir, agentEnvDirMode); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return r.Chmod(dir, agentEnvDirMode)
}

// agentsWithOwnValues lists, sorted, the agents this entry's gate scoped anything to. Each gets
// a file of its own when its composition differs from the shared one somewhere
// (agentEnvFileContent), which a scoped value almost always makes it. Empty for a channel with no
// scope.
func (c *packChannel) agentsWithOwnValues() []string {
	if c == nil || c.scope == nil {
		return nil
	}
	var out []string
	for _, agent := range c.scope.Agents() {
		if !c.scope.Agent(agent).Empty() {
			out = append(out, agent)
		}
	}
	sort.Strings(out)
	return out
}

// agentEnvFileContentWith is agentEnvFileContent with extra, lines in the same grammar that the
// writer composed beside the composition (agentFileLines), appended after it.
func agentEnvFileContentWith(channel *packChannel, agent, extra string) string {
	d := channel.scope.Agent(agent)
	if d.Empty() {
		return ""
	}
	view := channel.envView()
	ctxDir := channel.contextDir
	if ctxDir == "" {
		ctxDir = paths.ContainerContextDir
	}
	var lines strings.Builder
	for _, e := range view.agents[agent].Entries() {
		// A derive names its variables in Lua, and this file is bash SOURCE: a key that is
		// not a variable name is not written, rather than spliced into a shell line.
		if !packdecl.ValidEnvName(e.Key) {
			continue
		}
		// THE WIRE TABLES ARE THE LAUNCH'S: the shared file writes them plain-form after the
		// composition, as the host exec and launchEnv write them after it, so no entry of the
		// agent's composition (a pack's env, an env_sources value or null, a shape var) replaces
		// or removes one in the agent's process either.
		if slices.Contains(entrypoint.WireTables(), e.Key) {
			continue
		}
		if view.sharesWinner(e) {
			// THE AGENT'S WINNER IS EVERY PROCESS'S (an unclaimed env_sources value, an env_sources
			// null, a fold winner), so the shared file already answers it and this file writes no
			// line. The slot then holds what the shared file left there, the container's frozen
			// value over a def-form line or a null and the channel's own lines (the wire tables,
			// the caller tokens) included, which is what a jail shell holds too. Two readings were
			// built and withdrawn. Reading a frozen value as a stale default gave the agent a second
			// winner on an attach, the one entry that knows bootEnv. Overriding another agent's
			// value, for an agent started by that one, wrote the shared value into this file, and
			// the macos-user MCP view finds the shared value as the guard value no agent's file
			// sets (internal/entrypoint's sharedValueInAgentFiles), so a server gated on the name
			// left the shared table. An agent started by another agent keeps that agent's value of
			// such a name, as it did before the one composition.
			continue
		}
		boot := true
		if e.Origin == packload.FromProfileEnv && filledRegion(d, e) {
			// THE REGION FILL'S VALUE (packload's regionfill.go, docs/reference/providers.md
			// BR-D23) is a FALLBACK: the gate found no region for this agent anywhere it composes.
			// So it yields to the container's frozen environment, as the fresh launch's default
			// does (a `loopholes.<name>.jail_env` region on the argv), rather than reading that
			// value as a stale yolo default to override on an attach; it still overrides what
			// another agent's file composes, which an agent started by that one inherits.
			boot = false
		}
		inherited := channel.inheritedValues(view, agent, e.Key, boot)
		if e.Unset {
			// The gate's own delivery of the name to this agent is a value yolo set too: a derive
			// that removes it from the process (claude's Bedrock mode at the wire bridge drops
			// AWS_BEARER_TOKEN_BEDROCK) still writes that value def-form here, for the bridge's
			// key channel, which reads a name's first assignment, and unsets it after. The one
			// composition ranks the shape tombstone over the env_sources value, so the value is
			// read off the agent's own delivery (AgentDelivery.EnvSources).
			if own := mapStr(d.EnvSources, e.Key); own != "" {
				own = paths.ExpandContextDir(own, ctxDir)
				lines.WriteString(exportDefault(e.Key, own))
				if !slices.Contains(inherited, own) {
					inherited = append(slices.Clone(inherited), own)
					sort.Strings(inherited)
				}
			}
			if len(inherited) > 0 {
				lines.WriteString("case \"${" + e.Key + "-}\" in " + casePatterns(inherited) +
					") unset " + e.Key + " ;; esac\n")
			}
			continue
		}
		val := paths.ExpandContextDir(e.Value, ctxDir)
		// A value equal to the agent's own needs no pattern: overriding it with itself is a
		// no-op, and leaving it out keeps a name only the agent's value holds def-form.
		others := slices.DeleteFunc(slices.Clone(inherited), func(v string) bool { return v == val })
		lines.WriteString(exportComposed(e.Key, val, others))
	}
	lines.WriteString(extra)
	if lines.Len() == 0 {
		return ""
	}
	return agentEnvFileHeader(agent) + lines.String()
}

// agentEnvFileHeader is the comment every agent env file starts with.
func agentEnvFileHeader(agent string) string {
	return "# Auto-generated by yolo: what this launch scoped to " + agent + " alone\n" +
		"# (providers.md). Rewritten by every entry; sourced by its launcher.\n" +
		"# A value you set yourself wins over the profile's.\n"
}

// envFileAgents is every agent this entry may write an env file for, sorted: the gate's
// profiled agents and the agents a host keychain read filled a variable for (hostKeychainEnv).
func (c *packChannel) envFileAgents() []string {
	seen := map[string]bool{}
	var out []string
	for _, agent := range c.scope.Agents() {
		if !seen[agent] {
			seen[agent] = true
			out = append(out, agent)
		}
	}
	for agent, vals := range c.hostKeychainEnv {
		if len(vals) > 0 && !seen[agent] {
			seen[agent] = true
			out = append(out, agent)
		}
	}
	sort.Strings(out)
	return out
}

// withHostKeychainLines appends to body, agent's env file as composed, one DEF-FORM line per
// variable a host keychain read filled for it (hostkeychainenv.go, keychain-from-a-jail.md
// OQ-KC5), sorted by name. Def-form and last, so a value the user set themselves, or one the
// gate's composition already wrote above, wins (OQ-CN8). A body with no composition of its own
// gains the file's header first.
func withHostKeychainLines(body, agent string, vals map[string]string) string {
	if len(vals) == 0 {
		return body
	}
	keys := make([]string, 0, len(vals))
	for k := range vals {
		if packdecl.ValidEnvName(k) && vals[k] != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return body
	}
	sort.Strings(keys)
	if body == "" {
		body = agentEnvFileHeader(agent)
	}
	var b strings.Builder
	b.WriteString(body)
	b.WriteString("# Your host login, read from your keychain at launch.\n")
	for _, k := range keys {
		b.WriteString(exportDefault(k, vals[k]))
	}
	return b.String()
}

// agentFileName is where agent's agent file f sits in its env directory: <agent>.<name>, beside
// <agent>.sh. packdecl refuses a name ending in ".sh", so the two never meet.
func agentFileName(agent string, f packload.AgentFile) string {
	return agent + "." + f.Name
}

// agentFileLines points each of written, the agent files this entry wrote for agent, at its path
// in the jail home home, under jailDir (writeAgentEnvFiles), in the env file's grammar and
// precedence (agentEnvFileContent): a value the user set themselves for the variable wins, as for
// every composed value.
func agentFileLines(channel *packChannel, agent, home, jailDir string, written []packload.AgentFile) string {
	if len(written) == 0 {
		return ""
	}
	view := channel.envView()
	var b strings.Builder
	for _, f := range written {
		if !packdecl.ValidEnvName(f.Var) {
			continue
		}
		path := filepath.ToSlash(filepath.Join(home, jailDir, agentFileName(agent, f)))
		others := slices.DeleteFunc(channel.inheritedValues(view, agent, f.Var, true),
			func(v string) bool { return v == path })
		b.WriteString(exportComposed(f.Var, path, others))
	}
	return b.String()
}

// filledRegion reports whether e is the region the gate's region fill appended to d's shape vars
// (AgentDelivery.RegionFile): the one shape var whose name no other channel of d's sets, since
// the fill runs only where none does.
func filledRegion(d *packload.AgentDelivery, e packload.EnvEntry) bool {
	l := d.RegionFile
	return l != nil && l.Region != "" && !e.Unset && e.Key == l.Var && e.Value == l.Region
}

// exportComposed renders one composed value against the incoming environment
// (agentEnvFileContent's precedence): def-form when yolo set the name nowhere else, else a
// `case` that overrides only an empty value or one of inherited.
func exportComposed(key, val string, inherited []string) string {
	if len(inherited) == 0 {
		return exportDefault(key, val)
	}
	return "case \"${" + key + "-}\" in ''|" + casePatterns(inherited) + ") export " + key + "='" +
		strings.ReplaceAll(val, "'", `'\''`) + "' ;; esac\n"
}

// casePatterns is values as literal `case` patterns, single-quoted and `|`-joined.
func casePatterns(values []string) string {
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
	}
	return strings.Join(parts, "|")
}

// envView is every composition one delivery reads (packload's envcompose.go), composed once:
// the shared one and each agent's with a delivery of its own, beside the shared file's other
// plain-form values (sharedChannelExports).
type envView struct {
	shared  packload.EnvComposition
	agents  map[string]packload.EnvComposition
	exports map[string]string
}

// envView composes this channel's compositions.
func (c *packChannel) envView() envView {
	v := envView{shared: c.scope.SharedEnv(), agents: map[string]packload.EnvComposition{},
		exports: c.sharedChannelExports()}
	for _, agent := range c.scope.Agents() {
		v.agents[agent] = c.scope.EnvFor(agent)
	}
	return v
}

// inheritedValues is every non-empty value, sorted and deduplicated, that YOLO — not the user —
// may have put in key's slot of agent's launcher's incoming environment this entry, read off
// view (this channel's compositions, composed once): the shared file's own value (its def-form
// env_sources default or its plain pack env line, whichever the shared composition chose, and
// the wire tables and exported caller tokens of its channel section), the container's frozen
// environment (bootEnv, read off the running container on an attach) when boot is set, and the
// value any OTHER agent's composition gives key, which an agent started by that agent inherits
// from its file. OQ-CN8's "names the shared file or the boot set", answered by value: a value
// equal to one of these is inherited, and any other is the user's. The region fill's value
// passes boot false (filledRegion).
func (c *packChannel) inheritedValues(view envView, agent, key string, boot bool) []string {
	seen := map[string]bool{}
	var out []string
	add := func(v string) {
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if v, ok := view.shared.Value(key); ok {
		add(v)
	}
	add(view.exports[key])
	if boot {
		add(c.bootEnv[key])
	}
	for _, v := range c.otherAgentsValues(view, agent, key) {
		add(v)
	}
	sort.Strings(out)
	return out
}

// otherAgentsValues is every non-empty value, sorted and deduplicated, that an agent other than
// agent receives under key from its own composition: what an agent started by that one inherits
// from its file.
func (c *packChannel) otherAgentsValues(view envView, agent, key string) []string {
	seen := map[string]bool{}
	var out []string
	for other, comp := range view.agents {
		if other == agent {
			continue
		}
		if v, ok := comp.Value(key); ok && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

// sharesWinner reports whether e, an entry of one agent's composition, is also the shared
// composition's entry for its name: the same value, or a removal in both.
func (v envView) sharesWinner(e packload.EnvEntry) bool {
	s, ok := v.shared.Lookup(e.Key)
	return ok && s.Unset == e.Unset && s.Value == e.Value
}

// sharedChannelExports is the channel section's plain-form values beyond the pack env, as
// writeUserEnvFile writes them: the wire tables and the exported caller tokens.
func (c *packChannel) sharedChannelExports() map[string]string {
	out := map[string]string{}
	wire := c.wireTableValues()
	for _, k := range entrypoint.WireTables() {
		out[k] = wire[k]
	}
	for k, v := range c.callerTokens {
		if !c.scopedTokenVars[k] {
			out[k] = v
		}
	}
	return out
}
