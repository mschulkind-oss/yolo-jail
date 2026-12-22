package storagetiers

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// Enrolled is one admitted tier as the launch and plan see it: its name, canonical root,
// the marker ID recorded at admission (used for disk admission only, never for mount sources),
// and the capabilities probed at init.
type Enrolled struct {
	Name string
	Root string
	ID   string
	Caps Capabilities
}

// Capabilities are what the filesystem of an admitted tier supports (BS-D10).
type Capabilities struct {
	Links bool // symbolic links can be created
	Exec  bool // the mount is not noexec
}

// Mount is one bind the jail gets for a tier part. Source comes from the trusted root and the
// workspace identity only, never from a link target (BS-D5).
type Mount struct {
	Source string
	Dest   string
}

// jailPaths are destinations a mirror-path mount may never land on or under (design §3.3).
var jailPaths = []string{"/workspace", "/home/agent", "/nix", "/opt", "/mise", "/ctx", "/tmp", "/var",
	"/run", "/etc", "/bin", "/usr", "/lib", "/lib64", "/proc", "/sys", "/dev"}

// TierDir is <root>/yolo-tiers/<workspace-id>: this workspace's directory on one tier. The
// workspace identity, not the tier's marker ID, names it, so two workspaces on one tier get
// distinct directories.
func TierDir(e Enrolled, workspaceID string) string {
	return path.Join(e.Root, "yolo-tiers", workspaceID)
}

// ValidWorkspaceID returns "" for a workspace identity usable as one directory name under
// yolo-tiers/, else the reason it is refused.
func ValidWorkspaceID(id string) string {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return fmt.Sprintf("workspace identity %q must be one directory name", id)
	}
	return ""
}

// MountPlan turns the effective plan into binds for the workspace identified by workspaceID. A shared tier is one read-write mirror-path
// mount of <tier dir>/shared at its own absolute path; a jail-only part is a bind of
// <tier dir>/jail/<rel> onto /workspace/<rel>. Parts on the workspace tier get no mount. A part
// whose tier is not enrolled, or a jail-only part on a tier without links or exec, is a problem
// and gets no mount; the launch caller refuses on any problem.
func MountPlan(plan Plan, tiers map[string]Enrolled, workspaceID string) (mounts []Mount, problems []string) {
	if msg := ValidWorkspaceID(workspaceID); msg != "" {
		return nil, []string{msg}
	}
	sharedSeen := map[string]bool{}
	for _, p := range plan.Parts {
		if p.Tier == WorkspaceTier {
			continue
		}
		e, ok := tiers[p.Tier]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: tier %q is not enrolled; run the tier init step for it", p.Rel, p.Tier))
			continue
		}
		if p.JailOnly {
			if !e.Caps.Links || !e.Caps.Exec {
				problems = append(problems, fmt.Sprintf("%s: tier %q cannot hold a jail-only part (needs links and exec)", p.Rel, p.Tier))
				continue
			}
			dest := path.Join("/workspace", p.Rel)
			mounts = append(mounts, Mount{Source: path.Join(TierDir(e, workspaceID), "jail", p.Rel), Dest: dest})
			continue
		}
		shared := path.Join(TierDir(e, workspaceID), "shared")
		if msg := mirrorCollision(shared); msg != "" {
			problems = append(problems, fmt.Sprintf("%s: %s", p.Rel, msg))
			continue
		}
		if !sharedSeen[shared] {
			sharedSeen[shared] = true
			mounts = append(mounts, Mount{Source: shared, Dest: shared})
		}
	}
	sort.SliceStable(mounts, func(i, j int) bool { return mounts[i].Dest < mounts[j].Dest })
	return mounts, problems
}

// mirrorCollision returns "" when a mirror-path destination is safe, else the reason.
func mirrorCollision(dest string) string {
	for _, p := range jailPaths {
		if dest == p || strings.HasPrefix(dest, p+"/") {
			return fmt.Sprintf("the mirror path %s collides with the jail's %s; put the tier root somewhere else", dest, p)
		}
	}
	return ""
}
