package config

import (
	"fmt"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// storemaintenance.go is the config half of automatic store maintenance
// (internal/storegc, docs/design/automatic-store-gc.md GC-D2): the opt-out of the
// host's user-level scheduler. It mirrors update_check's registration.

// storeMaintenanceKey is the top-level opt-OUT of automatic store maintenance.
const storeMaintenanceKey = "store_maintenance"

// StoreMaintenanceEnabled reports whether the user config allows automatic store
// maintenance. Absent or unreadable => true; only an explicit `false` turns it off.
//
// It reads USER scope only: /workspace is writable by whatever runs in a jail, so a
// workspace value would let a jailed agent switch off the host's cleanup.
// validateStoreMaintenance refuses the workspace spelling.
func StoreMaintenanceEnabled() bool {
	return storeMaintenanceValue(UserScopeConfigOrEmpty())
}

func storeMaintenanceValue(cfg *jsonx.OrderedMap) bool {
	v, present := cfg.Get(storeMaintenanceKey)
	if !present || v == nil {
		return DefaultStoreMaintenance
	}
	b, ok := v.(bool)
	return !ok || b
}

func storeMaintenanceProblem(v any) string {
	if _, ok := v.(bool); !ok {
		return fmt.Sprintf("expected true or false (got %s)", pyReprValue(v))
	}
	return ""
}

// validateStoreMaintenance type-checks `store_maintenance` and refuses the workspace spelling.
func validateStoreMaintenance(config *jsonx.OrderedMap, workspace string, errs *[]string, edit ...*editValidationContext) {
	if v, present := config.Get(storeMaintenanceKey); present && v != nil {
		if prob := storeMaintenanceProblem(v); prob != "" {
			add(errs, "config."+storeMaintenanceKey+": "+prob)
		}
	}
	wsCfg, err := loadValidationWorkspaceConfig(workspace, edit...)
	if err != nil || wsCfg == nil {
		return
	}
	if wsValue, atWorkspace := wsCfg.Get(storeMaintenanceKey); atWorkspace && wsValue != nil {
		add(errs, "config."+storeMaintenanceKey+": "+userOnlyRefusal(storeMaintenanceKey, "<value>")+" Set it in your user config with `yolo config set store_maintenance false`.")
	}
}
