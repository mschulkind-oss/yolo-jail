package loopholes

import "github.com/mschulkind-oss/yolo-jail/internal/config"

// Resolver implements config.LoopholeResolver, backing _validate_config's
// _known_loopholes() with real file-backed discovery (the recorded pack modules,
// include_disabled=True). config.ValidateConfig consults Name + HasHostDaemon and StateDir for the
// selected loopholes, alongside their declared settings and grants.
// This is the integration seam config declared as a stage-14 placeholder: the
// config package owns the interface, this package supplies the implementation.
//
// IT HAD ONE FIELD, `IncludeBundled`, and it always held true. The bundled channel is
// retired (docs/reference/loophole-system.md OQ-BP4), so the switch named a source that
// no longer exists; the struct is kept empty rather than replaced by a bare function
// because it is the type config.LoopholeResolver is satisfied by.
type Resolver struct{}

// NewResolver returns a Resolver matching _known_loopholes()'s call:
// discover_loopholes(include_disabled=True).
func NewResolver() *Resolver {
	return &Resolver{}
}

// discovered with include_disabled=True. Discovery never errors (per-manifest
// and per-dir failures are swallowed), so ok is always true — matching the
// "empty on a truly-empty machine" branch of the OSError-degrades contract.
//
// THE INVARIANT STILL HOLDS after the pack source landed, and it was checked rather than
// assumed: nothing added here returns an error. Fatality for a pack loophole's NAME lives
// in the launch pre-flight (run.PackLoopholeNameConflicts), which is the only place it
// can: Discover's signature has no error channel and seven call sites rely on that
// (docs/reference/loophole-system.md#the-loophole-contribution-kind, which states why
// exclusivity cannot be enforced inside discovery).
//
// It sees the pack modules this process recorded, which is what makes
// docs/reference/loophole-system.md#selection-and-discovery's prerequisite hold: a `loopholes.<name>.enabled`
// entry for a PACK-shipped loophole now resolves to a real LoopholeInfo, so it takes the
// OVERRIDE path instead of the unknown-name fallback that warned "no loophole named 'x'
// is installed on this machine" at every single launch — the same sentence a user gets
// when a pack genuinely failed to stage. RESOLVED BY JOINING THE CONVERGED SET (the first
// of that section's two options), because the alternative — recording a pack loophole's state
// somewhere else — would give the same name two homes.
func (r *Resolver) Known() (map[string]config.LoopholeInfo, bool) {
	loaded := Discover(DiscoverOptions{
		IncludeDisabled: true,
		PackModules:     PackModules(),
	})
	out := make(map[string]config.LoopholeInfo, len(loaded))
	for _, lp := range loaded {
		info := config.LoopholeInfo{
			Name:          lp.Name,
			HasHostDaemon: lp.HostDaemon != nil,
			// The SETTINGS DECLARATIONS travel with the name, which is what turns
			// `loopholes.<name>.settings` from an opaque map into a checked one. They
			// ride this existing seam rather than a second resolver because the two
			// questions have exactly one right answer between them: a validator that
			// learned the name from here and the declarations from somewhere else
			// could accept a key for a loophole that is not the one it is validating.
			Settings: lp.Settings,
			// The `brokered` block arms the mount fence (config/brokerfence.go). Only a
			// loophole a SELECTED pack ships is here, which is BB-D26's "with the pack
			// selected".
			Brokered: lp.Brokered,
			// A canonical call_broker block participates in config metadata and the change gate,
			// but does not activate a broker runtime.
			CallBroker: lp.CallBroker,
			// A declarative http_proxy block participates in config validation and host-daemon
			// settings resolution.
			HTTPProxy: lp.HTTPProxy,
			// The `[[grants]]` declarations, whose legacy keys name the legacy settings the
			// legacy projection reads (config/loopholegrantlegacy.go).
			Grants: lp.Grants,
		}
		if lp.HostDaemon != nil || lp.CallBroker != nil || lp.HTTPProxy != nil {
			info.StateDir = lp.StateDir()
		}
		out[lp.Name] = info
	}
	return out, true
}

// static assertion that Resolver satisfies the config interface.
var _ config.LoopholeResolver = (*Resolver)(nil)
