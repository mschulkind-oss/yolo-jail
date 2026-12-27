package run

// liveapplyartifacts.go is the shared-artifact broker's part of the live doorway: the one host
// service a keeper starts that no pack declares. `yolo config apply` starts it for a changed
// `artifacts` or `artifact_catalogs` key, and it reads both keys again on every request
// (internal/internaldaemon/sharedartifacts.go), so one running broker serves every later edit.

import (
	"errors"
	"strings"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/changetiming"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

const (
	// noArtifactFolder is why a jail launched without artifacts waits: the store is mounted only
	// where artifacts were declared, because it holds other workspaces' data.
	noArtifactFolder = "the shared artifact folder is mounted only when a jail starts, and this jail started without it"
	artifactsRide    = "the one artifact broker reads both keys"
)

// artifactKeys are the workspace keys the shared-artifact broker reads, in plan order.
var artifactKeys = []string{"artifacts", "artifact_catalogs"}

func isArtifactKey(k string) bool { return k == artifactKeys[0] || k == artifactKeys[1] }

// namesArtifacts says m has an entry under either artifact key.
func namesArtifacts(m *jsonx.OrderedMap) bool {
	for _, k := range artifactKeys {
		if v, ok := applyMapGet(m, k); ok {
			if l, isList := v.([]any); !isList || len(l) > 0 {
				return true
			}
		}
	}
	return false
}

// artifactBrokerRecorded is brokerRecorded for the shared-artifact broker, whose record is either
// artifact key in the effective-config record. Artifacts only the user config declares never reach
// that record, so there a broker the merged config still asks for counts as recorded too.
func artifactBrokerRecorded(boot, workspace *jsonx.OrderedMap, declared bool) bool {
	return namesArtifacts(boot) || (declared && !namesArtifacts(workspace))
}

// artifactChanges is one change per changed artifact key. The first carries the broker's step and
// the second rides on it, so both fold or neither does.
func artifactChanges(in applyPlanInput, keys []string) []applyChange {
	var changed []string
	for _, k := range artifactKeys {
		for _, have := range keys {
			if have == k {
				changed = append(changed, k)
			}
		}
	}
	a, live := in.doorway.active(sharedartifacts.BrokerName)
	fromLaunch := in.brokerFacts != nil && in.brokerFacts(sharedartifacts.BrokerName).fromLaunch
	proved := in.artifactFolder && in.doorway.ready && !fromLaunch
	var out []applyChange
	for i, k := range changed {
		c := applyChange{kind: changeKey, sign: keySign(in.boot, in.current, k), key: k,
			label: strings.Join(changedPaths(in.boot, in.current, k), ", ")}
		row, err := changetiming.Classify(k, changetiming.Context{Backend: timingBackend(in.rt), LiveArtifacts: proved})
		if err != nil {
			c.outcome, c.reason = outcomeNextRestart, "yolo does not know when this key takes effect, so it assumes the next restart"
			out = append(out, c)
			continue
		}
		c.outcome, c.reason = applyOutcomeForTiming(row.Outcome), row.Reason
		switch {
		case c.outcome != outcomeAppliedNow:
			if in.rt != "podman" { // parity: Warned — Apple Container and macos-user have no doorway, so the shared timing row says why the key waits
				break
			}
			switch {
			case !in.artifactFolder:
				c.reason = noArtifactFolder
			case !in.doorway.ready && in.doorway.reason != "":
				c.reason = in.doorway.reason
			case fromLaunch:
				c.reason = "a host service of the same name started with this jail"
			}
		case !in.artifactsDeclared && !live:
			c.reason = "no artifact broker is running in this jail"
		case i > 0:
			c.kind, c.broker, c.reason = changeBrokerRide, sharedartifacts.BrokerName, artifactsRide
		case !in.artifactsDeclared:
			c.kind, c.broker, c.activationID = changeBrokerOff, sharedartifacts.BrokerName, endingActivationID(a)
		default:
			c.kind, c.broker = changeBrokerOn, sharedartifacts.BrokerName
		}
		out = append(out, c)
	}
	return out
}

// endingArtifactChange is endingChanges' line for the shared-artifact broker: its unproved stop is
// finished, and it starts again when the config still declares artifacts. It folds nothing.
func endingArtifactChange(in applyPlanInput, a liveBrokerStatus) applyChange {
	c := applyChange{kind: changeBrokerOff, sign: "-", broker: a.Name, outcome: outcomeAppliedNow,
		label: "host service " + a.Name, activationID: a.ActivationID, requestID: a.RequestID,
		reason: "an earlier apply's stop of it is not confirmed"}
	if in.artifactsDeclared {
		c.kind, c.sign, c.activationID, c.requestID = changeBrokerOn, "+", "", ""
		c.reason += ", so it starts again"
	}
	return c
}

// startSharedArtifacts starts the shared-artifact broker for this keeper's jail, through the same
// supervised, fronted spawn as a pack's host daemon. The command is fixed here and names the
// keeper's own workspace and jail: nothing in it comes from the activation.
func (k *keeper) startSharedArtifacts(o *Options, stagingDir string) ([]loopholeDaemon, error) {
	p := k.plan
	// The launch's own config, only for the network mode it launched with.
	decoded, err := jsonx.Decode(p.Config)
	if err != nil {
		return nil, errors.New("the launch's config does not decode: " + err.Error())
	}
	cfg, _ := decoded.(*jsonx.OrderedMap)
	o.loopholeMu, o.stderrMu = &sync.Mutex{}, &sync.Mutex{}
	o.crossingLabel = crossingLabelFor(p.Cname, p.Runtime)
	spec := jsonx.NewOrderedMap()
	// --flag=value, so the placement rule reads the workspace as a flag's value, not a program.
	spec.Set("command", []any{"yolo", "internal", "daemon", sharedartifacts.BrokerName,
		"--socket={socket}", "--workspace=" + p.Workspace, "--cname=" + p.Cname})
	h, ok := o.startExternalService(sharedartifacts.BrokerName, spec, stagingDir, loopholes.TransportLoopbackTLS,
		o.advertiseHostFor(p.Runtime, cfg), &loopholes.HostDaemon{Publishes: loopholes.PublishesSocket})
	if !ok {
		return nil, nil
	}
	return []loopholeDaemon{h}, nil
}

// mechanicsLiveArtifactsFromArgv marks both artifact keys live in a fresh jail's guidance when its
// own argv proves what the plan will ask for: the artifact folder, the live doorway, and a route to
// the host's loopback.
func mechanicsLiveArtifactsFromArgv(facts *jailcontent.FactSheet, argv []string, rt string) {
	var env []string
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "-e" {
			env = append(env, argv[i+1])
		}
	}
	loopback := facts.HostLoopback == paths.HostLoopbackRequested || facts.HostLoopback == paths.HostLoopbackShared
	if rt != "podman" || !loopback || envLineValue(env, paths.SharedArtifactsDirEnv) == "" || // parity: Dropped — only podman has the live doorway; elsewhere the timing row already says when the keys apply
		envLineValue(env, entrypoint.ContractTagsEnv) == "" || !jailHasLiveHostBrokers(env) {
		return
	}
	for i, row := range facts.Timing {
		if !isArtifactKey(row.Key) || row.Outcome == changetiming.UserScopeOnly {
			continue
		}
		if live, err := changetiming.Classify(row.Key, changetiming.Context{Backend: row.Backend, LiveArtifacts: true}); err == nil {
			facts.Timing[i] = live
		}
	}
}

// reportedArtifactBrokerRecorded is artifactBrokerRecorded read from disk, for `yolo check`.
func reportedArtifactBrokerRecorded(workspace string, boot *jsonx.OrderedMap) bool {
	ws, err := config.LoadWorkspaceConfig(workspace, false, func(string) {})
	if err != nil {
		return namesArtifacts(boot)
	}
	merged, err := config.LoadConfig(workspace, false, func(string) {})
	return artifactBrokerRecorded(boot, ws, err == nil && hasConfiguredSharedArtifacts(merged))
}
