package callbroker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

type snapshotTransactionKey struct{}

func snapshotTransactionContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, snapshotTransactionKey{}, true)
}

func snapshotTransactionHeld(ctx context.Context) bool {
	held, _ := ctx.Value(snapshotTransactionKey{}).(bool)
	return held
}

// Snapshot reads keep current roots/source floor and the supported read's send in
// one source transaction. Store revalidation marks only callbacks already under it.
func (h *CLIHandler) snapshotReadTransaction(ctx context.Context, effect func(context.Context) error) error {
	if h.input.Version != callbrokerinput.SnapshotLaunchVersion || snapshotTransactionHeld(ctx) {
		return effect(ctx)
	}
	return brokerlock.WithTransactionContext(ctx, h.store.Dir, func() error {
		return effect(snapshotTransactionContext(ctx))
	})
}

func (h *CLIHandler) validateSnapshotReadRoots(call Classification) error {
	if h.input.Version != callbrokerinput.SnapshotLaunchVersion {
		return nil
	}
	sf, _, err := h.currentAuthority()
	if err != nil {
		return err
	}
	for _, chain := range call.Reads {
		if len(chain) == 0 || !slices.Contains(sf.Repos, chain[len(chain)-1].ID) {
			return errors.New("This read would go outside what this workspace may use, so nothing ran. If it should be allowed, ask the human to run yolo config apply on the host, then run the command again.")
		}
	}
	return nil
}

func (h *CLIHandler) prevalidate(q brokerstore.Request) (brokerstore.Policy, error) {
	if h.input.Version != callbrokerinput.SnapshotLaunchVersion {
		return h.revalidate(q)
	}
	var policy brokerstore.Policy
	err := h.snapshotReadTransaction(q.ExecutionContext(), func(ctx context.Context) error {
		var err error
		policy, err = h.revalidate(q.WithExecutionContext(ctx))
		return err
	})
	return policy, err
}

func snapshotInputDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// currentSnapshot reads and validates the complete committed snapshot, legacy/1 or
// scoped/1, against the immutable delivered declaration and input. Every ask it carries
// (source read, requests, request-layer scopes) is judged by the live policy seam; none
// is ignored as a narrowing. This adapter produces NO consumer proof.
func (h *CLIHandler) currentSnapshot(sf brokerscope.File) (brokerscope.PolicySnapshot, error) {
	return brokerscope.ReadPolicy(sf, h.input.DeclarationHash, snapshotInputDigest(h.original))
}

// snapshotPolicy is the live decision seam of a snapshot launch: the committed asks
// resolved with one fresh host user-scope read, policy and routing from one generation.
func (h *CLIHandler) snapshotPolicy() (brokerpolicy.Policy, config.BrokerRouting, error) {
	sf, _, err := h.currentAuthority()
	if err != nil {
		return brokerpolicy.Policy{}, config.BrokerRouting{}, err
	}
	p, err := h.currentSnapshot(sf)
	if err != nil {
		return brokerpolicy.Policy{}, config.BrokerRouting{}, err
	}
	return config.CurrentSnapshotPolicy(h.input.Source, p.Asks)
}

// policyIsLive reports that the decision leaf is the live policy (a snapshot launch or a
// test override), so the frozen per-cell withdrawal checks do not apply.
func (h *CLIHandler) policyIsLive() bool {
	return h.livePolicy != nil || h.input.Version == callbrokerinput.SnapshotLaunchVersion
}

// cellsFromAuthority is the frozen per-cell view of a pre-snapshot launch. A snapshot
// launch carries none: its decisions come from snapshotPolicy, so it returns none after
// proving the snapshot is still readable.
func (h *CLIHandler) cellsFromAuthority(sf brokerscope.File, user *jsonx.OrderedMap) (map[string]config.CallBrokerCellPolicy, error) {
	if h.input.Version != callbrokerinput.SnapshotLaunchVersion {
		return h.input.EffectiveCells, nil
	}
	if _, err := h.currentSnapshot(sf); err != nil {
		return nil, err
	}
	return map[string]config.CallBrokerCellPolicy{}, nil
}

func (h *CLIHandler) currentCellPolicies() (map[string]config.CallBrokerCellPolicy, error) {
	if h.input.Version != callbrokerinput.SnapshotLaunchVersion {
		return h.input.EffectiveCells, nil
	}
	sf, user, err := h.currentAuthority()
	if err != nil {
		return nil, err
	}
	return h.cellsFromAuthority(sf, user)
}
