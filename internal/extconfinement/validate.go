package extconfinement

import (
	"fmt"
	"strings"
)

// Refusal is returned by ValidateGrants when an external provider does not
// declare every capability a launch requests.
type Refusal struct {
	Provider string
	Missing  []string // "filesystem confinement", "credential omission", "read-only paths", "a custom HOME", "custom environment", "loopback ports"
}

func (r *Refusal) Error() string {
	return fmt.Sprintf(
		"setup provider %q cannot guarantee %s, which this launch needs.\n"+
			"Use yolo's own Seatbelt wall for this launch:\n"+
			"    yolo --setup seatbelt-self -- claude\n"+
			"Or ask the provider's maintainer for it, and upgrade when it ships.",
		r.Provider,
		strings.Join(r.Missing, ", "),
	)
}

// ValidateGrants returns nil, or a *Refusal naming every missing capability in
// Capabilities field order.
func ValidateGrants(provider string, caps Capabilities, req Request) error {
	var missing []string
	if req.Autonomy {
		if !caps.FilesystemConfinement {
			missing = append(missing, "filesystem confinement")
		}
		if !caps.CredentialOmission {
			missing = append(missing, "credential omission")
		}
	}
	if req.ReadOnlyPaths && !caps.ReadOnlyPaths {
		missing = append(missing, "read-only paths")
	}
	if req.CustomHome && !caps.CustomHome {
		missing = append(missing, "a custom HOME")
	}
	if req.CustomEnv && !caps.CustomEnv {
		missing = append(missing, "custom environment")
	}
	if req.LoopbackPorts && !caps.LoopbackPorts {
		missing = append(missing, "loopback ports")
	}
	if len(missing) > 0 {
		return &Refusal{
			Provider: provider,
			Missing:  missing,
		}
	}
	return nil
}
