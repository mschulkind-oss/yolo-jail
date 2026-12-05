package resourcegroups

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// CheckDelegatedIO is a selected-only, read-only authority preflight: the mapped
// unit must be in the user manager, and the io controller must reach its cgroup
// (listed in its cgroup.controllers, which is its parent enabling io for it).
// It does NOT require io in the unit's own cgroup.subtree_control: systemd
// enables a controller there only when a child UNIT needs it, which is what
// creating the two child slices does (EnsureChildSlices reads that back). It is
// not evidence that the limits will be enforced or the work placed.
func CheckDelegatedIO(paths IOPaths, read IOReadFile) error {
	if !paths.UserManager || read == nil || paths.Assigned == "" || filepath.Base(paths.Assigned) != "io.max" || !filepath.IsAbs(paths.Assigned) {
		return errors.New("The resource group this project uses is not known to your user manager, so yolo cannot limit disk I/O. Run yolo check --no-build to see which setting to change.")
	}
	controllers, err := read(filepath.Join(filepath.Dir(paths.Assigned), "cgroup.controllers"))
	if err != nil {
		return fmt.Errorf("yolo could not read which resource controllers the group has: %w", err)
	}
	if !slices.Contains(strings.Fields(string(controllers)), "io") {
		return errors.New("Your user manager does not hand disk I/O control to the resource group this project uses, because its cgroup.controllers lacks io. Add io to Delegate= in a user@.service drop-in and restart your user manager. Then give the slice a finite IOReadBandwidthMax or IOWriteBandwidthMax, and run yolo check --no-build.")
	}
	return nil
}
