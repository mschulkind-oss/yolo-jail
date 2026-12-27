package run

// keeperlivespawn.go joins the doorway (keeperlive.go) to a real jail: the read-only mount a launch
// gives it, the keeper's opening and closing of it, and the spawner that starts one broker through
// the same path a launch starts its own (startLoopholesMatching).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// liveBrokersMounted says which launches get the live endpoint directory: podman's, unless sealed
// (seal.go), which reach no host service at all.
func liveBrokersMounted(rt string, sealed bool) bool {
	return rt == "podman" && !sealed // parity: Dropped — Apple Container's shares are fixed when its VM boots and macos-user has no running jail to activate into; both report a loophole change at its next launch or session
}

// liveBrokersMountArgs binds the live endpoint directory READ-ONLY: what is in it is the host's word
// for where a broker is, so nothing in the jail may write one.
func liveBrokersMountArgs(rt, cname string, sealed bool) []string {
	if !liveBrokersMounted(rt, sealed) {
		return nil
	}
	return []string{"-v", paths.LiveBrokersDir(cname) + ":" + paths.JailLiveBrokersDir + ":ro"}
}

// hasLiveBrokersMount says whether runCmd binds the live endpoint directory. It matches the mount by
// its container target, not its source: resolveRunCmdBindSources rewrites a symlinked source to its
// real path, and the keeper must find the mount whichever spelling the launch carries.
func hasLiveBrokersMount(runCmd []string) bool {
	return slices.IndexFunc(runCmd, isLiveBrokersVolume) >= 0
}

// isLiveBrokersVolume is the `-v` value that binds the live endpoint directory read-only into a jail,
// whatever its source is. The `-v` flag itself is a separate argument, so it is matched by the pair.
func isLiveBrokersVolume(arg string) bool {
	return strings.HasSuffix(arg, ":"+paths.JailLiveBrokersDir+":ro")
}

// withoutLiveBrokers is runCmd with the mount and the tag taken out together.
func withoutLiveBrokers(runCmd []string) []string {
	var out []string
	for i := 0; i < len(runCmd); i++ {
		if runCmd[i] == "-v" && i+1 < len(runCmd) && isLiveBrokersVolume(runCmd[i+1]) {
			i++
			continue
		}
		arg := runCmd[i]
		if strings.HasPrefix(arg, entrypoint.ContractTagsEnv+"=") {
			arg = strings.Replace(arg, ","+contractLiveHostBrokers, "", 1) // the tag is never first: launchContractTagsFor appends it
		}
		out = append(out, arg)
	}
	return out
}

// openLiveBrokers empties the jail's live endpoint directory and starts the control socket, BEFORE
// the host services start: one that reads a launch input resolves every folder the jail will mount,
// and the launch refuses a mount that changed since (launchInputMountArgv). When the doorway cannot
// open it says so and takes the mount and its tag out of the launch, so the jail starts without it
// and never advertises a doorway nothing answers.
func (k *keeper) openLiveBrokers() {
	p := k.plan
	if p.Notch != "" || liveBrokersMountArgs(p.Runtime, p.Cname, p.Sealed) == nil || !hasLiveBrokersMount(p.RunCmd) {
		return
	}
	dir := paths.LiveBrokersDir(p.Cname)
	err := resetLiveBrokersDir(dir)
	if err == nil {
		// A staging directory is a dead keeper's: this one holds the jail's liveness lock.
		_ = os.RemoveAll(filepath.Dir(filepath.Dir(paths.LiveBrokerStagingDir(p.Cname, "x"))))
		live := newKeeperLive(dir, k.spawnLiveBroker)
		var control *keeperControl
		if control, err = listenKeeperControl(paths.KeeperControlSocket(p.Cname), live); err == nil {
			k.live, k.control = live, control
			go control.run()
			return
		}
	}
	p.RunCmd = withoutLiveBrokers(p.RunCmd)
	k.o.launchInputMountArgv = slices.Clone(p.RunCmd)
	k.sink.logf("Warning: yolo cannot start or stop host services in this jail while it runs (%v). "+
		"Every loophole change will wait for a restart: run %s, then yolo.", err, stopRemedy(p.Runtime, p.Cname))
}

// resetLiveBrokersDir makes dir this user's own, 0700 and empty.
func resetLiveBrokersDir(dir string) error {
	if err := ensureOwnPrivateDir(dir); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// closeLiveBrokers ends the doorway with the jail: no new request, then every live broker's stop. The
// returned channel closes when that is done or its bound has passed.
func (k *keeper) closeLiveBrokers() <-chan struct{} {
	done := make(chan struct{})
	if k.live == nil {
		close(done)
		return done
	}
	k.live.beginStopping()
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), liveKeeperStopBudget)
		defer cancel()
		if err := k.live.shutdown(ctx); err != nil {
			k.sink.logf("A host service started while %s ran did not stop in time: %v.", k.plan.Cname, err)
		}
		k.control.close()
	}()
	return done
}

// removeLiveBrokersDir removes the live directory once no container can mount it.
func (k *keeper) removeLiveBrokersDir() {
	if k.live != nil {
		_ = os.RemoveAll(k.live.dir)
	}
}

// liveSpawn is one activation's hold on the processes its spawn starts (Options.liveSpawn).
type liveSpawn struct {
	ctx        context.Context
	stagingDir string

	mu     sync.Mutex
	exits  []<-chan struct{}
	unhook []func() bool
}

// track records a started process. A first spawn is killed, with its group, when the activation is
// canceled; a supervisor's restart is ended by the broker's stop instead. A nil receiver is a
// launch's own spawn.
func (s *liveSpawn) track(cmd *exec.Cmd, exited <-chan struct{}, killOnCancel bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.exits = append(s.exits, exited)
	if killOnCancel {
		s.unhook = append(s.unhook, context.AfterFunc(s.ctx, func() {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}))
	}
}

// release ends the cancellation's hold on the processes, once the activation has one to commit. It
// is false when the cancellation came first.
func (s *liveSpawn) release() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ok := true
	for _, stop := range s.unhook {
		ok = stop() && ok
	}
	return ok
}

// waitExited waits until every process the spawn started has been reaped.
func (s *liveSpawn) waitExited(ctx context.Context) error {
	s.mu.Lock()
	exits := slices.Clone(s.exits)
	s.mu.Unlock()
	for _, exited := range exits {
		select {
		case <-exited:
		case <-ctx.Done():
			return errors.New("its process has not exited yet")
		}
	}
	return nil
}

// liveBrokerIneligible is why lp cannot be started or stopped in a running jail, "" when it can: only
// a host daemon the jail reaches in one loopback-TLS hop has nothing else fixed at the jail's start.
func liveBrokerIneligible(lp *loopholes.Loophole) string {
	switch {
	case lp == nil:
		return "this jail was launched without the pack that declares it"
	case len(lp.Intercepts) > 0:
		return "the addresses it intercepts are fixed when the jail starts"
	case len(lp.HostBindMount) > 0 || len(lp.HostDevices) > 0:
		return "its folders and devices are bound when the jail starts"
	case lp.HTTPProxy != nil:
		return "its HTTP adapter is set up when the jail starts"
	case lp.JailDaemon != nil:
		return "it runs a daemon inside the jail, which starts with the jail"
	case lp.JailEnv != nil && len(lp.JailEnv.Keys()) > 0:
		return "it sets environment variables when the jail starts"
	case lp.Transport != loopholes.TransportLoopbackTLS:
		return "the jail does not reach it over loopback TLS"
	case lp.CallBroker != nil:
		return ""
	case lp.HostDaemon == nil || lp.HostDaemon.Publishes != loopholes.PublishesSocket:
		return "yolo does not publish its endpoint"
	case lp.HostDaemon.Detach:
		return "it keeps credentials that must outlive a stop, so it starts and ends with the jail"
	}
	return ""
}

// cappedBuffer keeps the first bytes written to it, for a reason line.
type cappedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if room := 2048 - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Join(strings.Fields(b.buf.String()), " ")
}

// liveBrokerTermGrace is how long a live broker has to end after SIGTERM: a stop inside
// liveKeeperStopBudget, and longer than a launch's teardown gives, because no one waits at a prompt.
const liveBrokerTermGrace = 5 * time.Second

// spawnLiveBroker is the production liveBrokerSpawner.
func (k *keeper) spawnLiveBroker(ctx context.Context, requestID string, spec liveBrokerSpec) (*liveBrokerInstance, error) {
	p := k.plan
	// THE ONE BUILT-IN: yolo's own broker, which no loophole declares. Its command is fixed
	// (startSharedArtifacts), and nothing else in the spec is read.
	builtin := spec.Name == sharedartifacts.BrokerName
	var cfg *jsonx.OrderedMap
	if !builtin {
		decoded, err := jsonx.Decode(spec.Config)
		if err != nil {
			return nil, fmt.Errorf("the activation's config does not decode: %w", err)
		}
		var ok bool
		if cfg, ok = decoded.(*jsonx.OrderedMap); !ok {
			return nil, errors.New("the activation's config is not an object")
		}
	}
	for _, h := range k.handles {
		if h.name == spec.Name {
			return nil, errors.New("it has run since this jail started")
		}
	}
	o := keeperOptions(p, KeeperSeams{}, k.sink)
	if !builtin {
		o.approvedScopes, o.approvedDefaultRoots = spec.Scopes, spec.DefaultRoots
		o.callBrokerCells, o.callBrokerDelivered = spec.Cells, spec.Delivered
		o.approvedHTTPBindings = spec.HTTPBindings
		o.approvedGrants, o.approvedLoopholeGrants = spec.Grants, spec.LoopholeGrants
		o.readWithoutScope = spec.ReadNoScope
	}
	o.settingsPrepared, o.settingsFrozen = false, nil
	// What the spawn prints goes to the launch log as ever, and to the reply when it fails.
	var said cappedBuffer
	o.Color = false
	o.ServiceTermGrace = liveBrokerTermGrace
	o.Stderr = teeLog{w: keeperStream{k.sink, frameStderr}, log: &said}

	var set loopholes.Set
	if !builtin {
		set = o.hostLoopholeSet(cfg)
		var lp *loopholes.Loophole
		for _, have := range set.Enabled() {
			if have.Name == spec.Name {
				lp = have
			}
		}
		if why := liveBrokerIneligible(lp); why != "" {
			return nil, errors.New(why)
		}
	}
	staging := paths.LiveBrokerStagingDir(p.Cname, requestID)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return nil, err
	}
	dropStaging := func() { _ = os.RemoveAll(filepath.Dir(staging)) }
	ls := &liveSpawn{ctx: ctx, stagingDir: staging}
	o.liveSpawn = ls
	var handles []loopholeDaemon
	if builtin {
		started, err := k.startSharedArtifacts(o, staging)
		if err != nil {
			dropStaging()
			return nil, err
		}
		handles = started
	} else {
		base := o.loopholeAllow(p.Runtime, cfg)
		starts := func(name string) bool { return name == spec.Name && base(name) }
		// The host-execution disclosure comes before the spawn it describes, from the same pack set
		// and the same predicate the spawn uses: a live activation runs pack code on the host just as
		// a launch does, so it discloses the same way (the guard in packhostdisclosure_test.go).
		var packs []*packload.Pack
		if p.PackTree != "" {
			loaded, lerr := loadKeeperPackTree(p.PackTree)
			if lerr != nil {
				dropStaging()
				return nil, fmt.Errorf("its pack tree %s does not load: %w", p.PackTree, lerr)
			}
			packs = loaded
		}
		o.notePackHostExec(packs, starts)
		handles = o.startLoopholesMatching(set, p.Cname, p.Runtime, cfg, starts)
	}

	var once sync.Once
	stopped := make(chan struct{})
	stop := func(stopCtx context.Context) error {
		once.Do(func() {
			go func() {
				defer close(stopped)
				o.stopLoopholeProcesses(handles)
				// THE STOP SIGNALS; the reap is what proves it.
				_ = ls.waitExited(context.Background())
				dropStaging()
			}()
		})
		select {
		case <-stopped:
			return nil
		case <-stopCtx.Done():
			return fmt.Errorf("host service %s has not exited yet", spec.Name)
		}
	}
	fail := func(err error) (*liveBrokerInstance, error) {
		_ = stop(context.Background())
		return nil, err
	}
	if len(handles) != 1 {
		why := said.String()
		if o.startupRefusal != nil {
			why = strings.TrimSpace(o.startupRefusal.reason + " " + o.startupRefusal.remedy)
		}
		if why == "" {
			why = "it has nothing to start here (no grant or a missing setting)"
		}
		return fail(fmt.Errorf("host service %s did not start: %s", spec.Name, why))
	}
	ep, err := svcendpoint.Read(handles[0].hostPath)
	if err != nil {
		return fail(err)
	}
	if !ls.release() {
		return fail(errors.New(liveReasonCanceled))
	}
	k.watchLiveBroker(handles[0])
	return &liveBrokerInstance{endpoint: ep, stop: stop}, nil
}

// watchLiveBroker logs a live broker its supervisor gave up on. Its own stop is not a death.
func (k *keeper) watchLiveBroker(h loopholeDaemon) {
	if h.end.done == nil {
		return
	}
	go func() {
		<-h.end.done
		if how := h.end.how(); how != stoppedByTeardown {
			k.sink.logf("host service '%s', started while %s ran, went down: %s. Run `yolo config apply` to see its state.",
				h.name, k.plan.Cname, how)
		}
	}()
}
