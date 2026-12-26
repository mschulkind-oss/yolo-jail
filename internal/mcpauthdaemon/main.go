// Package mcpauthdaemon owns one launch's host-only MCP replica seed and exit harvest.
package mcpauthdaemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/helperpin"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

var lockWait = 10 * time.Second

// Startup has one absolute budget across every replica's adoption and seed.
// The selected host service allows 45 seconds before declaring readiness failure.
var startupBudget = 40 * time.Second

type broker struct {
	share     mcpauth.Share
	session   ShareSessionBinding
	canonical *mcpauth.CanonicalStore
	audit     *brokeraudit.Log
	// The seed's generation fences an exit sign-out against another jail's newer sign-in.
	seeded map[string]uint64
	// Match the seed's native entry too: sign-out then sign-in can reuse generation 1.
	seededEntry map[string]json.RawMessage
	// Immutable selected pack scripts are read before the jail/pack tree can retire.
	scripts map[string]string
	// sourcesUnreadable is set when a host route could not read the pack derives; the
	// sources then match nothing, exactly as ReadHostStatus answers with none.
	sourcesUnreadable bool
	startupDeadline   time.Time
	// warn, when set, takes the one-sign-in tier's lines instead of stderr (onceWarn).
	warn func(string)
	poll *oncePoll // fixed before the daemon listener starts

	// Live replica sync seams (nil uses production defaults).
	syncNow       func() time.Time
	newSyncTicks  func() (<-chan time.Time, func())
	newRetryTimer func(time.Duration) (<-chan time.Time, func())
	propLockWait  time.Duration
	afterSyncPass func()
	onWatchReady  func()
	syncLog       func(string)
}

func Main(args []string) int {
	hostservice.ProtectStartupReason()
	flags := flag.NewFlagSet("mcp-auth-broker", flag.ContinueOnError)
	socket := flags.String("socket", "", "fronted Unix socket")
	state := flags.String("state-dir", "", "private broker state directory")
	sharePath := flags.String("share", "", "host-private launch input")
	check := flags.Bool("self-check", false, "check canonical state")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *state == "" || !filepath.IsAbs(*state) {
		refuseStartup("internal", "--state-dir must be absolute", "Retry with a valid host state directory.",
			"mcp-auth-broker: --state-dir must be absolute; retry with a valid host state directory")
		return 2
	}
	canonical, err := mcpauth.NewCanonicalStore(*state)
	if err != nil {
		refuseStartup("permission", fmt.Sprintf("cannot open host state: %v", err), "Repair the host state directory permissions and retry.",
			"mcp-auth-broker: cannot open host state; repair its directory permissions and retry: "+err.Error())
		return 1
	}
	if *check {
		entries, err := os.ReadDir(*state)
		if err != nil {
			fmt.Fprintln(os.Stdout, "FAIL: mcp-auth host state is unreadable; repair its directory permissions and rerun yolo check:", err)
			return 1
		}
		recordCount := 0
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			pack := strings.TrimSuffix(entry.Name(), ".json")
			store := *canonical
			store.Filename, store.LockName = entry.Name(), pack+".lock"
			file, err := store.Read()
			if err != nil {
				fmt.Fprintf(os.Stdout, "FAIL: mcp-auth canonical state cannot be read; restore a private backup of %s and rerun yolo check: %v\n", filepath.Join(*state, entry.Name()), err)
				return 1
			}
			recordCount += len(file.Records)
		}
		if fi, err := os.Lstat(filepath.Join(*state, "once")); err == nil && fi.IsDir() {
			store, err := mcpauth.NewOnceStore(filepath.Join(*state, "once"))
			var file mcpauth.CanonicalFile
			if err == nil {
				file, err = store.Read()
			}
			if err != nil {
				fmt.Fprintf(os.Stdout, "FAIL: mcp-auth one-sign-in state cannot be read; restore a private backup of %s and rerun yolo check: %v\n", filepath.Join(*state, "once", "records.json"), err)
				return 1
			}
			recordCount += len(file.Records)
		}
		if recordCount == 0 {
			fmt.Fprintln(os.Stdout, "NOTE: no MCP sign-ins have been shared yet; sign in to a user-level server with your selected agent, then relaunch its jail")
			return 0
		}
		fmt.Fprintf(os.Stdout, "OK: mcp-auth canonical state has %d records\n", recordCount)
		return 0
	}
	if *socket == "" || *sharePath == "" || filepath.Clean(*sharePath) != filepath.Join(*state, "replicas", filepath.Base(*sharePath)) {
		refuseStartup("internal", "--socket and a private --share inside state/replicas are required", "Retry the launch.",
			"mcp-auth-broker: --socket and a private --share inside state/replicas are required; retry the launch")
		return 2
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	replicas, err := paths.OpenStateDirRoot(filepath.Join(*state, "replicas"))
	if err != nil {
		refuseStartup("permission", fmt.Sprintf("cannot open private launch directory: %v", err), "Repair host state permissions and retry.",
			"mcp-auth-broker: cannot open private launch directory; repair host state permissions and retry: "+err.Error())
		return 1
	}
	data, err := paths.ReadRegularFileBeneath(replicas, filepath.Base(*sharePath))
	replicas.Close()
	if err != nil {
		refuseStartup("internal", fmt.Sprintf("cannot read private launch input: %v", err), "Retry the launch.",
			"mcp-auth-broker: cannot read private launch input; retry the launch: "+err.Error())
		return 1
	}
	share, err := mcpauth.DecodeShare(data)
	if err != nil {
		refuseStartup("internal", fmt.Sprintf("invalid private launch input: %v", err), "Retry the launch.",
			"mcp-auth-broker: invalid private launch input; retry the launch: "+err.Error())
		return 1
	}
	if share.Jail+".json" != filepath.Base(*sharePath) {
		refuseStartup("internal", "launch identity differs from private share filename", "Retry the launch.",
			"mcp-auth-broker: launch identity differs from private share filename; retry the launch")
		return 1
	}
	// Keep this file's lock until the FINAL harvest and socket shutdown. The keeper
	// removes the input only after the supervisor observes our real process exit.
	lockRoot, err := paths.OpenStateDirRoot(filepath.Join(*state, "replicas"))
	if err != nil {
		refuseStartup("permission", fmt.Sprintf("cannot lock private launch input: %v", err), "Retry the launch.",
			"mcp-auth-broker: cannot lock private launch input; retry: "+err.Error())
		return 1
	}
	lockName := share.Jail + ".lock"
	lockFile, err := paths.OpenLockFileBeneath(lockRoot, lockName)
	if err != nil {
		lockRoot.Close()
		refuseStartup("permission", fmt.Sprintf("cannot lock launch replica: %v", err), "Repair host state permissions and retry.",
			"mcp-auth-broker: cannot lock launch replica; repair host state permissions and retry: "+err.Error())
		return 1
	}
	if err = acquireLiveOwnerLock(lockFile.Fd()); err != nil {
		lockFile.Close()
		lockRoot.Close()
		refuseStartup("internal", "replica already has a live owner", "Retry after the existing jail exits.",
			"mcp-auth-broker: replica already has a live owner; retry after the existing jail exits")
		return 1
	}
	defer func() {
		_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
		_ = lockFile.Close()
		_ = lockRoot.Close()
	}()
	b := broker{share: share, canonical: canonical, audit: brokeraudit.Open(filepath.Join(paths.BrokerDir(), "audit.jsonl"), func(message string) { fmt.Fprintln(os.Stderr, "mcp-auth-broker: audit warning:", message) }), seeded: map[string]uint64{}}
	b.session = BindShareSession(share, os.Getenv(helperpin.EnvJail), os.Getenv(hostservice.PublicationPathEnv))
	b.startupDeadline = time.Now().Add(startupBudget)
	if err := b.loadScripts(); err != nil {
		refuseStartup("internal", fmt.Sprintf("selected pack script is unavailable: %v", err), "Retry with a readable staged pack.",
			"mcp-auth-broker: selected pack script is unavailable; retry with a readable staged pack: "+err.Error())
		return 1
	}
	if err = b.adoptAtStart(); err != nil {
		refuseStartup("internal", fmt.Sprintf("existing sign-in could not be adopted before readiness: %v", err), "Repair the named workspace store or lock and retry.",
			"mcp-auth-broker: existing sign-in could not be adopted before readiness; repair the named workspace store or lock and retry: "+err.Error())
		return 1
	}
	if err = b.seed(); err != nil {
		refuseStartup("internal", fmt.Sprintf("seed failed before readiness: %v", err), "Repair the named workspace store or lock and retry.",
			"mcp-auth-broker: seed failed before readiness; repair the named workspace store or lock and retry: "+err.Error())
		return 1
	}
	if err := b.startupRemaining(); err != nil {
		refuseStartup("internal", fmt.Sprintf("startup budget exhausted before readiness: %v", err), "Inspect the workspace store and retry.",
			"mcp-auth-broker: startup budget exhausted before readiness; inspect the workspace store and retry: "+err.Error())
		return 1
	}
	hostservice.ReleaseStartupReason()
	b.startupDeadline = time.Time{}
	stop := make(chan struct{})
	select {
	case <-signals:
		if err := b.harvest(); err != nil {
			fmt.Fprintln(os.Stderr, "mcp-auth-broker: final harvest failed; repair the workspace store before retrying:", err)
			return 1
		}
		return 0
	default:
	}
	finished := make(chan struct{})
	go func() {
		select {
		case <-signals:
			close(stop)
		case <-finished:
		}
	}()
	err = b.serve(*socket, stop)
	close(finished)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcp-auth-broker: fronted socket stopped; retry the launch:", err)
	}
	if harvestErr := b.harvest(); harvestErr != nil {
		fmt.Fprintln(os.Stderr, "mcp-auth-broker: final harvest failed; the canonical record was not replaced by an unreadable replica. Repair its store or lock before retrying:", harvestErr)
		return 1
	}
	if err != nil {
		return 1
	}
	return 0
}

func refuseStartup(class, reason, remedy, logMsg string) {
	_ = hostservice.WriteStartupReasonFromEnv(hostservice.StartupReason{
		Class:  class,
		Reason: reason,
		Remedy: remedy,
	})
	fmt.Fprintln(os.Stderr, logMsg)
}

// serve answers status on socket until stop closes, with the one-sign-in poll and
// live replica sync running beside it after readiness; both are stopped and waited for
// before serve returns, so the final harvest never races them (MA-D17).
func (b *broker) serve(socket string, stop <-chan struct{}) error {
	onceStop, onceDone := make(chan struct{}), make(chan struct{})
	syncStop, syncDone := make(chan struct{}), make(chan struct{})
	b.poll = newOncePoll(len(b.share.Once))
	go func() { b.runOnce(onceStop); close(onceDone) }()
	go func() { b.runSync(syncStop); close(syncDone) }()
	err := hostservice.ServeFrontedUnix(b.handleStatus, socket, stop)
	close(onceStop)
	close(syncStop)
	<-onceDone
	<-syncDone
	return err
}

func (b *broker) handleStatus(s *hostservice.Session) {
	op, _ := s.Get("op")
	if op == "header" && b.session.accepts(b.share, s) {
		b.handleHeader(s)
		return
	}
	if op != "status" || !b.session.accepts(b.share, s) {
		s.Stderr("mcp-auth: unsupported request or jail; inspect the selected pack and retry\n")
		s.Exit(2)
		return
	}
	StatusHandlerForShare(b.canonical.Dir, b.share, b.session, b.onceSources)(s)
}

func (b *broker) auditEvents(events []mcpauth.Event) {
	if b.audit == nil {
		return
	}
	for _, e := range events {
		b.audit.Append(brokeraudit.Event{Service: "mcp-auth", Event: e.Action, Server: e.Server, Generation: int(e.Generation), Jail: b.share.Jail, Workspace: b.share.Workspace})
	}
}

// replicaBase is the directory a replica's store and lock paths are relative to: the host's own
// home for a `{ "root": { "dir" } }` replica, else the launch's state slice.
func (b *broker) replicaBase(replica mcpauth.Replica) string {
	if replica.RootDir != nil {
		return replica.RootDir.Dir
	}
	return filepath.Join(paths.WorkspaceStateDir(b.share.Workspace), b.share.HomeRel(), replica.Root[1])
}

func (b *broker) root(replica mcpauth.Replica) (*os.Root, error) {
	if replica.RootDir != nil {
		return os.OpenRoot(replica.RootDir.Dir)
	}
	// The launch's home (Share.HomeRel: the selected setup's, or the legacy one), opened refusing a
	// link at every component below .yolo (docs/reference/named-setups.md#state-per-setup).
	homePath := filepath.Join(paths.WorkspaceStateDir(b.share.Workspace), b.share.HomeRel())
	home, err := paths.OpenWorkspaceHomeRoot(b.share.Workspace, homePath)
	if err != nil {
		return nil, err
	}
	defer home.Close()
	return paths.OpenStateSubdirRoot(home, replica.Root[1], filepath.Join(homePath, replica.Root[1]))
}

type replicaRootSet struct {
	sliceRoot       *os.Root
	storeRoot       *os.Root
	lockRoot        *os.Root
	lockDisplayBase string
	unifiedRoot     *os.Root
}

func (r replicaRootSet) close() {
	if r.unifiedRoot != nil {
		_ = r.unifiedRoot.Close()
	}
	if r.sliceRoot != nil {
		_ = r.sliceRoot.Close()
	}
}

// replicaRoots opens the slice root for replica and, when unified-home composition replaced the
// slice's store or lock parent with a link to /workspace/.yolo/unified-home/<dir>/..., opens the
// real unified-home directory through no-link descriptors instead of following the symlink.
func (b *broker) replicaRoots(replica mcpauth.Replica) (replicaRootSet, error) {
	sliceRoot, err := b.root(replica)
	if err != nil {
		return replicaRootSet{}, err
	}
	res := replicaRootSet{
		sliceRoot:       sliceRoot,
		storeRoot:       sliceRoot,
		lockRoot:        sliceRoot,
		lockDisplayBase: b.replicaBase(replica),
	}
	unifiedDir := path.Dir(filepath.ToSlash(replica.Decl.Store))
	if unifiedDir == "" || unifiedDir == "." {
		return res, nil
	}
	unifiedPrefix := "/workspace/.yolo/" + paths.UnifiedHomeName + "/" + unifiedDir + "/"
	openUnified := func() (*os.Root, error) {
		if res.unifiedRoot != nil {
			return res.unifiedRoot, nil
		}
		unified, err := paths.OpenUnifiedHomeRoot(b.share.Workspace)
		if err != nil {
			return nil, err
		}
		defer unified.Close()
		sub, err := paths.OpenStateSubdirRoot(unified, unifiedDir, filepath.Join(paths.UnifiedHome(b.share.Workspace), unifiedDir))
		if err != nil {
			return nil, err
		}
		res.unifiedRoot = sub
		return sub, nil
	}
	isUnifiedLink := func(rel string) bool {
		info, err := sliceRoot.Lstat(rel)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			return false
		}
		target, err := sliceRoot.Readlink(rel)
		return err == nil && target == unifiedPrefix+filepath.ToSlash(rel)
	}
	if isUnifiedLink(replica.Store) {
		uRoot, err := openUnified()
		if err != nil {
			res.close()
			return replicaRootSet{}, err
		}
		res.storeRoot = uRoot
	}
	if replica.Lock.Protocol == "flock" && replica.Lock.Path != "" {
		first := strings.Split(filepath.ToSlash(replica.Lock.Path), "/")[0]
		if first != "" && first != "." && isUnifiedLink(first) {
			uRoot, err := openUnified()
			if err != nil {
				res.close()
				return replicaRootSet{}, err
			}
			res.lockRoot = uRoot
			res.lockDisplayBase = filepath.Join(paths.UnifiedHome(b.share.Workspace), unifiedDir)
		}
	}
	return res, nil
}

func (b *broker) prepareLockParent(root *os.Root, displayBase string, replica mcpauth.Replica) error {
	parent := root
	var opened []*os.Root
	defer func() {
		for _, dir := range opened {
			_ = dir.Close()
		}
	}()
	components := strings.Split(filepath.ToSlash(filepath.Dir(replica.Lock.Path)), "/")
	for _, component := range components {
		if component == "." {
			continue
		}
		if err := parent.Mkdir(component, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		next, err := paths.OpenStateSubdirRoot(parent, component, filepath.Join(displayBase, component))
		if err != nil {
			return err
		}
		opened = append(opened, next)
		parent = next
		displayBase = filepath.Join(displayBase, component)
	}
	return nil
}

func (b *broker) loadScripts() error {
	b.scripts = make(map[string]string)
	for _, replica := range b.share.Replicas {
		if len(replica.Shared) == 0 {
			continue
		}
		script, err := os.ReadFile(replica.DeriveFile)
		if err != nil {
			return fmt.Errorf("%s: cannot read selected pack derive", replica.Pack)
		}
		b.scripts[replica.Pack] = string(script)
	}
	if len(b.share.Once) == 0 {
		return nil
	}
	for _, source := range b.share.Sources {
		script, err := os.ReadFile(source.DeriveFile)
		if err != nil {
			return fmt.Errorf("%s: cannot read selected pack derive", source.Pack)
		}
		if source.Adapter != "" && !luahook.MCPAuthRegistered(string(script), source.AdapterName()) {
			return fmt.Errorf("%s: selected source has no declared MCP adapter; restore the selected pack and relaunch", source.Pack)
		}
		b.scripts[source.Pack] = string(script)
	}
	return nil
}

func (b *broker) matchSharedEntry(replica mcpauth.Replica, server mcpauth.SharedServer, raw json.RawMessage) error {
	var entry map[string]any
	if err := json.Unmarshal(raw, &entry); err != nil || entry == nil {
		return fmt.Errorf("mcp-auth: %s: shared entry is malformed; repair the agent's store and retry", server.Server)
	}
	script, ok := b.scripts[replica.Pack]
	if !ok || script == "" {
		return fmt.Errorf("mcp-auth: %s: selected pack derive was not pinned at startup; retry with a readable staged pack", replica.Pack)
	}
	matched, err := luahook.MCPAuthMatch(script, replica.Pack, server.Key, entry)
	if err != nil || matched == nil || matched.Name != strings.TrimPrefix(server.Server, "local:") || matched.URL != server.URL {
		return fmt.Errorf("mcp-auth: %s: native store key does not match its composed server URL; repair the selected pack's match function or remove the stale entry, then retry", server.Server)
	}
	if server.ClientID != "" {
		var native struct {
			ClientID string `json:"client_id"`
		}
		if json.Unmarshal(raw, &native) != nil || native.ClientID != server.ClientID {
			return fmt.Errorf("mcp-auth: %s: native OAuth client ID differs from approved identity; leave the native entry untouched and retry with matching settings", server.Server)
		}
	}
	return nil
}

func (b *broker) startupRemaining() error {
	if !b.startupDeadline.IsZero() && !time.Now().Before(b.startupDeadline) {
		return fmt.Errorf("mcp-auth: startup exceeded %s; release the store lock and retry", startupBudget)
	}
	return nil
}

func (b *broker) waitForStore() (time.Duration, error) {
	if err := b.startupRemaining(); err != nil {
		return 0, err
	}
	if b.startupDeadline.IsZero() {
		return lockWait, nil
	}
	return min(lockWait, time.Until(b.startupDeadline)), nil
}

func (b *broker) canonicalFor(replica mcpauth.Replica) *mcpauth.CanonicalStore {
	store := *b.canonical
	store.Filename = replica.Pack + ".json"
	store.LockName = replica.Pack + ".lock"
	if !b.startupDeadline.IsZero() {
		store.Wait = min(store.Wait, max(time.Until(b.startupDeadline), time.Nanosecond))
	}
	return &store
}

func (b *broker) seed() error {
	for _, replica := range b.share.Replicas {
		if len(replica.Shared) == 0 {
			continue
		}
		if err := b.startupRemaining(); err != nil {
			return err
		}
		if err := b.canonicalFor(replica).WithReadLock(func(file *mcpauth.CanonicalFile) error { return b.seedReplica(file, replica) }); err != nil {
			return err
		}
	}
	return nil
}

func (b *broker) seedReplica(file *mcpauth.CanonicalFile, replica mcpauth.Replica) error {
	wait, waitErr := b.waitForStore()
	if waitErr != nil {
		return waitErr
	}
	return b.seedReplicaWithOptions(file, replica, wait, true, true)
}

func (b *broker) seedReplicaWithOptions(file *mcpauth.CanonicalFile, replica mcpauth.Replica, wait time.Duration, launchBoundary, warnUnproved bool) error {
	if err := b.startupRemaining(); err != nil {
		return err
	}
	if b.seeded == nil {
		b.seeded = map[string]uint64{}
	}
	if b.seededEntry == nil {
		b.seededEntry = map[string]json.RawMessage{}
	}

	roots, err := b.replicaRoots(replica)
	if err != nil {
		return err
	}
	if err = b.prepareLockParent(roots.lockRoot, roots.lockDisplayBase, replica); err != nil {
		roots.close()
		return fmt.Errorf("%s: cannot prepare the declared store lock; retry after repairing the workspace: %w", replica.Pack, err)
	}
	adapter, err := mcpauth.AdapterFor(&replica.Decl)
	if err == nil {
		var events []mcpauth.Event
		var managedUpdates = map[string]json.RawMessage{}
		seededKeys := map[string]bool{}
		err = adapter.SeedFileWithLockRoot(roots.storeRoot, roots.lockRoot, replica.Store, wait, launchBoundary, func(store mcpauth.Store) (mcpauth.Store, error) {
			var eligible []mcpauth.SharedServer
			for _, server := range replica.Servers() {
				var record *mcpauth.Record
				for i := range file.Records {
					if file.Records[i].Server == server.Server && file.Records[i].Identity == server.Identity {
						record = &file.Records[i]
						if record.URL != server.URL {
							return store, fmt.Errorf("mcp-auth: %s: canonical identity URL changed; inspect the selected server and retry", server.Server)
						}
						if err := b.matchSharedEntry(replica, server, record.Entry); err != nil {
							return store, err
						}
					}
				}
				current, exists := store.Entries[server.Key]
				managed, err := b.readManaged(replica, server)
				if err != nil {
					return store, err
				}
				if managed != nil && managed.Identity != server.Identity {
					// A scoped ledger associates this native key with the old identity
					// whether or not the new identity has canonical credentials.
					// Retire only the exact old copy; changed bytes remain unproved.
					if exists {
						if !sameNativeJSON(current, managed.Entry) {
							return store, fmt.Errorf("mcp-auth: %s: old managed identity has changed native bytes; leave the unknown entry untouched and repair this workspace's native sign-in before relaunching", server.Server)
						}
						if err := b.matchSharedEntry(replica, server, current); err != nil {
							return store, err
						}
					}
				}
				// A name/URL/key match is not proof of a native login's headers.
				// Only an absent entry or an exact previously broker-written copy
				// may be replaced or removed.
				if exists && (managed == nil || !sameNativeJSON(current, managed.Entry)) {
					if warnUnproved {
						fmt.Fprintf(os.Stderr, "mcp-auth-broker: server %q has an unproved native sign-in; it was not seeded from canonical or shared. Keep this workspace's sign-in private; repair the native entry before relaunching if the user-level credential is needed.\n", server.Server)
					}
					continue
				}
				if exists {
					if err := b.matchSharedEntry(replica, server, current); err != nil {
						return store, err
					}
				}
				if record != nil || managed != nil {
					eligible = append(eligible, server)
				}
			}
			next, wrote := mcpauth.PlanSeed(file.Records, store, eligible)
			events = wrote
			for _, server := range eligible {
				found := false
				for _, record := range file.Records {
					if record.Server == server.Server && record.Identity == server.Identity {
						found = true
						break
					}
				}
				if !found {
					if _, exists := next.Entries[server.Key]; exists {
						delete(next.Entries, server.Key)
						events = append(events, mcpauth.Event{Action: "seed-remove", Server: server.Server})
					}
				}
			}
			if len(next.Entries) == 0 && next.EmptyStore == "delete" {
				next.Deleted = true
			}
			for _, server := range eligible {
				current, exists := next.Entries[server.Key]
				if exists {
					seededKeys[server.Key] = true
				}
				if !exists {
					managedUpdates[server.Key] = nil
				} else if _, before := store.Entries[server.Key]; !before || !sameNativeJSON(store.Entries[server.Key], current) {
					managedUpdates[server.Key] = append(json.RawMessage(nil), current...)
				}
			}
			return next, b.startupRemaining()
		})
		if err == nil {
			for _, server := range replica.Servers() {
				if entry, update := managedUpdates[server.Key]; update {
					if err = b.writeManaged(replica, server, entry); err != nil {
						break
					}
				}
			}
		}
		if err == nil {
			for _, record := range file.Records {
				for _, server := range replica.Servers() {
					if record.Server != server.Server || record.Identity != server.Identity || !seededKeys[server.Key] {
						continue
					}
					managed, readErr := b.readManaged(replica, server)
					if readErr != nil {
						err = readErr
						break
					}
					if managed != nil {
						key := replica.Pack + "|" + record.Server + "|" + record.Identity
						b.seeded[key] = record.Generation
						b.seededEntry[key] = append(json.RawMessage(nil), record.Entry...)
					}
				}
				if err != nil {
					break
				}
			}
		}
		if err == nil {
			b.auditEvents(events)
		}
	}
	roots.close()
	if err != nil {
		return fmt.Errorf("%s: %w", replica.Pack, err)
	}
	return nil
}

func (b *broker) harvest() error {
	_, err := b.observeEvents(true, true)
	return err
}

func (b *broker) adoptAtStart() error {
	_, err := b.observeEvents(false, false)
	return err
}

func (b *broker) observeEvents(allowSignOut, isHarvest bool) ([]mcpauth.Event, error) {
	var problems []error
	var allEvents []mcpauth.Event
	if b.seeded == nil {
		b.seeded = map[string]uint64{}
	}
	if b.seededEntry == nil {
		b.seededEntry = map[string]json.RawMessage{}
	}
	for _, replica := range b.share.Replicas {
		if len(replica.Shared) == 0 {
			continue
		}
		roots, err := b.replicaRoots(replica)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if !allowSignOut {
			if err = b.prepareLockParent(roots.lockRoot, roots.lockDisplayBase, replica); err != nil {
				roots.close()
				problems = append(problems, fmt.Errorf("%s: cannot prepare native store lock: %w", replica.Pack, err))
				continue
			}
		}
		adapter, err := mcpauth.AdapterFor(&replica.Decl)
		if err != nil {
			roots.close()
			problems = append(problems, err)
			continue
		}
		var events []mcpauth.Event
		// Observe beneath the native lock. Canonical is committed before any replica
		// refresh token is stripped. A failed canonical write leaves its original intact.
		var adopted map[string]json.RawMessage
		var signedOut []mcpauth.SharedServer
		err = b.canonicalFor(replica).WithLock(func(file *mcpauth.CanonicalFile) error {
			wait, waitErr := b.waitForStore()
			if waitErr != nil {
				return waitErr
			}
			return adapter.InspectFileWithLockRoot(roots.storeRoot, roots.lockRoot, replica.Store, wait, func(store mcpauth.Store) error {
				shared := make([]mcpauth.SharedServer, 0, len(replica.Shared))
				for _, server := range replica.Servers() {
					managed, readErr := b.readManaged(replica, server)
					if readErr != nil {
						return readErr
					}
					if raw, present := store.Entries[server.Key]; present {
						// The native entry does not attest the sign-in headers. A
						// changed token is not proof it retained the seed identity.
						if managed != nil && managed.Identity == server.Identity && sameNativeJSON(raw, managed.Entry) {
							if err := b.matchSharedEntry(replica, server, raw); err != nil {
								return err
							}
							key := replica.Pack + "|" + server.Server + "|" + server.Identity
							for _, r := range file.Records {
								if r.Server == server.Server && r.Identity == server.Identity {
									if stripped, stripErr := mcpauth.StripRefresh(r.Entry, server.RefreshTokenPath); stripErr == nil && sameNativeJSON(stripped, managed.Entry) {
										b.seeded[key] = r.Generation
										b.seededEntry[key] = append(json.RawMessage(nil), r.Entry...)
									}
									break
								}
							}
						}
						continue
					}
					if !allowSignOut || managed == nil || managed.Identity != server.Identity {
						continue
					}
					key := replica.Pack + "|" + server.Server + "|" + server.Identity
					generation, seeded := b.seeded[key]
					current := uint64(0)
					var currentEntry json.RawMessage
					for _, r := range file.Records {
						if r.Server == server.Server && r.Identity == server.Identity {
							current, currentEntry = r.Generation, r.Entry
						}
					}
					if seeded && generation == current && bytes.Equal(b.seededEntry[key], currentEntry) {
						shared = append(shared, server)
					}
				}
				next, _, planned := mcpauth.PlanAdopt(file.Records, store, true, shared, b.share.Workspace)
				file.Records = next
				events = planned
				adopted = map[string]json.RawMessage{}
				signedOut = nil
				for _, e := range events {
					if e.Action == "adopt" {
						for _, server := range shared {
							if server.Server == e.Server {
								adopted[server.Key] = append(json.RawMessage(nil), store.Entries[server.Key]...)
							}
						}
					} else if e.Action == "sign-out" {
						for _, server := range shared {
							if server.Server == e.Server {
								signedOut = append(signedOut, server)
							}
						}
					}
				}
				return b.startupRemaining()
			})
		})
		if err == nil {
			b.auditEvents(events)
			allEvents = append(allEvents, events...)
			for _, server := range signedOut {
				_ = b.writeManaged(replica, server, nil)
				key := replica.Pack + "|" + server.Server + "|" + server.Identity
				delete(b.seeded, key)
				delete(b.seededEntry, key)
			}
			// If an agent wrote a *different* sign-in while canonical committed, do not
			// strip that new token: it will be harvested on the next launch.
			if len(adopted) > 0 {
				err = adapter.UpdateFileWithLockRoot(roots.storeRoot, roots.lockRoot, replica.Store, lockWait, true, func(store mcpauth.Store) (mcpauth.Store, error) {
					for _, server := range replica.Servers() {
						old, ok := adopted[server.Key]
						if !ok || !bytes.Equal(old, store.Entries[server.Key]) {
							continue
						}
						fresh, stripErr := mcpauth.StripRefresh(old, server.RefreshTokenPath)
						if stripErr != nil {
							return store, stripErr
						}
						store.Entries[server.Key] = fresh
					}
					return store, nil
				})
			}
			if err == nil && isHarvest {
				for _, event := range events {
					if allowSignOut && (event.Action == "adopt" || event.Action == "sign-out") {
						b.auditEvents([]mcpauth.Event{{Action: "harvest", Server: event.Server, Generation: event.Generation}})
					}
				}
			}
		}
		roots.close()
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", replica.Pack, err))
		}
	}
	return allEvents, errors.Join(problems...)
}
