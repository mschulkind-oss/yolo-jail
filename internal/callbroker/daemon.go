package callbroker

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokercore"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerhook"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func sameRoots(a, b []string) bool { return slices.Equal(a, b) }

// Main is the core-owned host daemon's hidden entry. The selected pack's
// launch orders it with a private input and a live host scope. A pack write
// takes Allow once or a timed answer (BX-D17); there is no permanent answer.
func Main(args []string) int {
	return MainWithServiceTokenProvider(args, nil)
}

// MainWithServiceTokenProvider is Main with the host-only [auth_services.<name>] token source
// that an auth_service HTTP binding reads after its live allow decision (GS-D4). The provider
// lives in the host daemon wiring so this package never imports the auth-service owner.
func MainWithServiceTokenProvider(args []string, provider func(ctx context.Context, service string) (string, error)) int {
	defer packload.ReleaseEmbedded()
	fs := flag.NewFlagSet("call-broker", flag.ContinueOnError)
	socket := fs.String("socket", "", "host socket behind the authenticated service front")
	input := fs.String("launch-input", "", "private gate-approved per-launch input")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *socket == "" || *input == "" || fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "The pack's broker did not start because yolo gave it no socket or settings file. This is a yolo bug. Start the jail again and report it at the issues page with yolo --version.")
		return 2
	}
	// Its approval authority fetches a selected pack the pack store lacks, in line, and skips it
	// only when that fetch fails (config.EnableMissingPackFetch).
	config.EnableMissingPackFetch(os.Stderr)
	config.EnableLiveUserConfigFallback(os.Stderr)
	workspace, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "The pack's broker did not start because it cannot tell which workspace it serves. Start the jail again.")
		return 1
	}
	data, err := readPrivateInput(*input)
	var identity struct {
		Source    string `json:"source"`
		ScopeFile string `json:"scope_file"`
		Front     string `json:"front"`
	}
	if err == nil {
		err = json.Unmarshal(data, &identity)
	}
	if err != nil || !loopholedecl.ValidBrokerSourceName(identity.Source) || identity.ScopeFile == "" {
		fmt.Fprintln(os.Stderr, "The pack's broker did not start because this jail's pack settings are not valid. Start the jail again with the pack selected.")
		return 1
	}
	store := &brokerstore.Store{Dir: paths.BrokerSourceDir(identity.Source), Source: identity.Source}
	if err := os.MkdirAll(store.Dir, 0700); err != nil {
		fmt.Fprintln(os.Stderr, "The pack's broker did not start because it cannot create its private folder on the host. Check that the host's yolo state folder is writable, then start the jail again.")
		return 1
	}
	if _, err := store.Working(); err != nil {
		fmt.Fprintln(os.Stderr, "The pack's broker did not start because it cannot open its private folder on the host. Check that the host's yolo state folder is writable, then start the jail again.")
		return 1
	}
	log := brokeraudit.Open(paths.BrokerAuditLog(), nil)
	var h *CLIHandler
	var httpHandler *HTTPHandler
	if identity.Front == "http" {
		httpHandler, err = newHTTPHandler(*input, workspace, store, log)
		if err == nil {
			h = httpHandler.CLIHandler
		}
	} else {
		h, err = newCLIHandler(*input, workspace, store, log)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "The pack's broker did not start because this jail's pack settings are missing. Start the jail again.")
		return 1
	}
	if h.input.ScopeFile == "" {
		fmt.Fprintln(os.Stderr, "The pack's broker did not start because the host has no scope file for this jail. Start the jail again.")
		return 1
	}
	sf, err := brokerscope.ReadFile(h.input.ScopeFile)
	if err != nil || sf.Form != brokerscope.FormCallRoot || sf.CallInput != *input || sf.Source != h.input.Source || sf.Workspace != workspace || (h.input.Version != callbrokerinput.SnapshotLaunchVersion && (!sameRoots(sf.Repos, h.input.Roots) || !sameRoots(sf.DefaultReadOnlyRoots, h.input.DefaultReadOnlyRoots))) {
		fmt.Fprintln(os.Stderr, "The pack's broker did not start because the jail's scope and pack settings do not match. Start the jail again.")
		return 1
	}
	start, err := h.lifetimeStart(sf)
	if err != nil {
		fmt.Fprintln(os.Stderr, "The pack's broker did not start because it could not tie itself to this jail. Start the jail again.")
		return 1
	}
	bound, lease, err := brokercore.BindLease(h.input.Source, h.input.ScopeFile, sf, start)
	if err != nil {
		fmt.Fprintln(os.Stderr, "The pack's broker did not start because it could not read this jail's scope. Start the jail again.")
		return 1
	}
	defer brokercore.CloseLease(h.input.Source, lease)
	if identity.Front == "cli" {
		if err = brokerscope.BindCallCLI(h.input.ScopeFile, bound, h.program.path, h.program.sha256); err != nil {
			fmt.Fprintln(os.Stderr, "The pack's broker did not start because it could not fix which host program to run. Check that the program is installed on the host, then start the jail again.")
			return 1
		}
		bound.CallCLIHash = h.program.sha256
		bound.CallCLIPath = h.program.path
	}
	h.scopePath, h.bound, h.start = h.input.ScopeFile, bound, start
	h.serviceToken = provider
	if h.input.Version == callbrokerinput.SnapshotLaunchVersion {
		if _, err := h.currentSnapshot(bound); err != nil {
			fmt.Fprintln(os.Stderr, "The pack's broker did not start because this jail's saved access policy is not valid ("+err.Error()+"). Start the jail again.")
			return 1
		}
		if err := h.publishSnapshotConsumer(bound, start); err != nil {
			fmt.Fprintln(os.Stderr, "The pack's broker did not start because it could not record its access policy ("+err.Error()+"). Start the jail again.")
			return 1
		}
	}
	if httpHandler != nil {
		store.Revalidate = httpHandler.revalidateHTTP
	} else {
		store.Revalidate = h.revalidate
	}
	store.PublishRecords = true
	store.Audit = StoreAudit(log, h.input.Source)
	// A record the jail's `yolo wait` could not be given is reported, never authoritative.
	store.PublishFailed = func(q brokerstore.Request, err error) {
		fmt.Fprintln(os.Stderr, daemonName(h.input.Source)+": could not write the jail's record of request", q.ID+" (`yolo wait` there will not see its answer):", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.shutdown = ctx
	// The user's on_request hook runs once per request this broker lifetime files, as for the
	// native brokers (brokercore.StartOnRequest); a join notifies nobody.
	hookDone := brokercore.StartOnRequest(ctx, daemonName(h.input.Source), store, start, config.OnRequestCommand, os.Stderr)
	stop := make(chan struct{})
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	go func() {
		select {
		case <-signals:
			// WITHDRAW BEFORE CANCEL: no selected-front call begins a send after this, and one
			// that already began is neither refunded nor retried (slice 3.3).
			if httpHandler != nil {
				httpHandler.withdrawFront()
			}
			cancel()
			close(stop)
		case <-ctx.Done():
		}
	}()
	serve := hostservice.ServeFrontedUnix
	handle := hostservice.Handler(h.Handle)
	if httpHandler != nil {
		serve = func(handler hostservice.Handler, socket string, stop <-chan struct{}) error {
			return hostservice.ServeHTTPBrokerFrontedUnix(handler, socket, stop, validateHTTPBrokerFrame)
		}
		handle = httpHandler.Handle
	}
	err = serve(handle, *socket, stop)
	cancel()
	// The jails this broker served have no call waiting on their pending requests any more:
	// close them, so a waiter wakes with "closed". No grant ends; a workspace holds its own.
	h.lifetimes.EndAll(brokercore.LifetimeOwner{Name: daemonName(h.input.Source), Start: start, Store: store, Log: os.Stderr})
	// A hook runs in its own process group, which the launcher's stop signal does not reach, so
	// wait for the runner to stop what it started.
	select {
	case <-hookDone:
	case <-time.After(brokerhook.StopGrace + brokerhook.KillWait + time.Second):
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "The pack's broker stopped because the host service it runs in failed. Start the jail again.")
		return 1
	}
	return 0
}

// daemonName is the name this daemon's log lines and hook notices carry.
func daemonName(source string) string { return source + "-broker" }

// lifetimeStart is the broker lifetime start: the one the launch's delivered baseline
// binds when one exists, otherwise a fresh random one.
func (h *CLIHandler) lifetimeStart(sf brokerscope.File) (string, error) {
	start, err := brokerstore.NewStartID()
	if _, statErr := os.Lstat(brokerscope.DeliveredBaselinePath(sf)); statErr == nil || !errors.Is(statErr, os.ErrNotExist) {
		var delivered brokerscope.DeliveredBaseline
		delivered, err = brokerscope.ReadDelivered(sf, h.input.DeclarationHash, snapshotInputDigest(h.original))
		if err == nil {
			start = delivered.Start
		}
	}
	return start, err
}

// publishSnapshotConsumer writes the daemon's proof that it reads the policy snapshot.
func (h *CLIHandler) publishSnapshotConsumer(bound brokerscope.File, start string) error {
	proof := brokerscope.SnapshotConsumer{
		Version: brokerscope.SnapshotConsumerVersion,
		Binding: brokerscope.PolicyBinding{
			Source:          h.input.Source,
			Workspace:       bound.Workspace,
			LaunchID:        bound.LaunchID,
			DeclarationHash: h.input.DeclarationHash,
			InputDigest:     brokerscope.InputDigest(h.original),
		},
		Start:                 start,
		BrokerPID:             bound.BrokerPID,
		SupportedReaderPolicy: brokerscope.PolicySnapshotVersion,
	}
	return brokerscope.PublishSnapshotConsumer(bound, proof)
}
