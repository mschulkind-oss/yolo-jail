package run

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// refuseUnsafeContextAttach does not use the overridable compatibility-skew gate:
// an old, frozen entrypoint cannot perform the kernel check on session entry.
func (o *Options) refuseUnsafeContextAttach(rt, cname string, envLines []string, mountsJSON string, mountsKnown, envKnown bool) bool {
	if envKnown {
		if raw, present := envLineLookup(envLines, paths.ReadOnlyContextMountsEnv); present {
			if _, err := paths.ParseReadOnlyContextMounts(raw); err == nil {
				return false
			}
		} else if mountsKnown && contextFreeLegacyMounts(mountsJSON) {
			return false
		}
	}
	fmt.Fprintf(o.Stderr, "Refusing to attach: this jail has no valid read-only context safety contract, so the launcher cannot establish that its frozen entrypoint verifies inherited writable host mounts. Run %s, then repeat this launch to recreate the jail with the updated binaries.\n", stopRemedy(rt, cname))
	return true
}

// Only a complete mount listing without potentially read-only host binds proves
// an unmarked legacy jail safe. Custom context destinations need not be under /ctx;
// do not guess that an arbitrary read-only bind is merely infrastructure.
func contextFreeLegacyMounts(raw string) bool {
	var mounts []struct {
		Type        string
		Destination string
		RW          *bool
	}
	if !strings.HasPrefix(strings.TrimSpace(raw), "[") || json.Unmarshal([]byte(raw), &mounts) != nil {
		return false
	}
	for _, m := range mounts {
		if !path.IsAbs(m.Destination) || path.Clean(m.Destination) != m.Destination || m.Type == "" {
			return false
		}
		switch m.Type {
		case "bind":
			if m.RW == nil || !*m.RW || m.Destination == paths.ContainerContextDir || strings.HasPrefix(m.Destination, paths.ContainerContextDir+"/") {
				return false
			}
		case "tmpfs": // no host source to expose
		default:
			return false
		}
	}
	return true
}

// readOnlyContextMountEnv derives the boot's assertion from the actual argv. Include
// pack context binds as well as config mounts, and config's custom destinations
// outside /ctx. The /ctx tmpfs itself is NOT a read-only tree contract: explicitly
// writable context mounts are allowed beneath it.
func readOnlyContextMountEnv(argv []string, configured []configCtxMount) []string {
	roots := []string{}
	add := func(dest string) {
		if !slices.Contains(roots, dest) {
			roots = append(roots, dest)
		}
	}
	for _, m := range argvMounts(argv) {
		if strings.HasPrefix(m.Dest, paths.ContainerContextDir+"/") && strings.HasPrefix(m.Source, "/") && !m.Writable {
			add(m.Dest)
		}
	}
	for _, m := range configured {
		if !m.rw {
			add(m.dest)
		}
	}
	encoded, _ := json.Marshal(roots) // a slice of strings cannot fail JSON encoding
	return []string{"-e", paths.ReadOnlyContextMountsEnv + "=" + string(encoded)}
}
