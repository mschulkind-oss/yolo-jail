package check

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// sectionHostSharedCredentials reports `host_shared_credentials` and which selected packs
// declare a `host_view` (or use the brokered Claude host view) versus `shared_credentials`
// packs that do not yet declare a `host_view` (docs/design/universal-login-sharing.md §4.3, ULS-D2).
func (o *Options) sectionHostSharedCredentials(r *reporter) {
	if o.inJail() || !o.selectedPacksKnown {
		return
	}
	enabled := config.HostSharedCredentialsEnabled()

	var withView []string
	var withoutView []string
	for _, p := range o.selectedPacks {
		if p == nil || p.Decl == nil {
			continue
		}
		if run.ClaudeSharedCredentialDir([]*packload.Pack{p}) != "" {
			withView = append(withView, fmt.Sprintf("%s (brokered)", p.Name))
			continue
		}
		hasSharedCred := false
		var modes []string
		for _, h := range p.Decl.HookContributions() {
			if h.Name != "shared_credentials" {
				continue
			}
			hasSharedCred = true
			if h.HostView != nil {
				modes = append(modes, h.HostView.Mode)
			}
		}
		if !hasSharedCred {
			continue
		}
		if len(modes) > 0 {
			sort.Strings(modes)
			withView = append(withView, fmt.Sprintf("%s (%s)", p.Name, strings.Join(modes, ", ")))
		} else {
			withoutView = append(withoutView, p.Name)
		}
	}

	if !enabled && len(withView) == 0 && len(withoutView) == 0 {
		return
	}
	sort.Strings(withView)
	sort.Strings(withoutView)

	r.sectionHeader("Host Shared Credentials")
	if enabled {
		viewRoot := filepath.Join(paths.GlobalStorage(), "host-agents")
		r.ok(fmt.Sprintf("host_shared_credentials is on — yolo host uses managed host views under %s; disable with `yolo config set host_shared_credentials false --user`", viewRoot))
	} else {
		r.ok("host_shared_credentials is off — yolo host keeps your real-home logins; enable with `yolo config set host_shared_credentials true --user`")
	}
	if len(withView) > 0 {
		r.ok("packs declaring host_view: " + strings.Join(withView, ", "))
	}
	if len(withoutView) > 0 {
		r.dim("shared_credentials packs without host_view (keep real-home login at yolo host): " + strings.Join(withoutView, ", "))
	}
}
