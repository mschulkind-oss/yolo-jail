package config

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// stores.go is the config half of the advisory store budgets and low-headroom
// warning (docs/design/stores-budget-headroom-warning.md, OQ-SB1, SB-D2, SB-D6).
//
// The [stores] table is user scope only. Its budgets are ADVISORY: they annotate
// `yolo stores` output and never trigger eviction or deletion, which is why the
// destructive byte ceilings that docs/reference/disk-footprint.md (OQ-DF4) forbids
// stay forbidden. A stored budget is a visibility threshold, not a reclaim policy.

// storesKey is the top-level table; headroomFloorKey and budgetsKey are its fields.
const (
	storesKey         = "stores"
	headroomFloorKey  = "headroom_floor"
	storesBudgetsKey  = "budgets"
	storesSizeExample = `"10 GiB", "500 MB", or an integer byte count`
)

// StoresConfig is the user's [stores] table, resolved to bytes.
//
// HeadroomFloorSet tells an explicit floor apart from the default, which is derived
// from the filesystem's capacity (storegc.DefaultPolicy().FreeThreshold) when unset.
// Budgets maps a store key or display name to its advisory limit in bytes. Keys are
// stored as written: a budget whose store is absent from the current inventory is
// kept, not refused, so a config carried to a fresh machine never fails.
type StoresConfig struct {
	HeadroomFloor    int64
	HeadroomFloorSet bool
	Budgets          map[string]int64
}

// byteSizePattern splits a size into its number and its optional unit. The number is
// a signed integer so that a negative value gets its own refusal, not a parse error.
var byteSizePattern = regexp.MustCompile(`^(-?\d+)\s*([A-Za-z]*)$`)

// byteSizeUnits maps each accepted unit (lowercased) to its multiplier. IEC units are
// powers of 1024; SI units are powers of 1000. A bare number is bytes.
var byteSizeUnits = map[string]int64{
	"": 1, "b": 1,
	"kib": 1 << 10, "mib": 1 << 20, "gib": 1 << 30, "tib": 1 << 40,
	"kb": 1_000, "mb": 1_000_000, "gb": 1_000_000_000, "tb": 1_000_000_000_000,
}

// ParseByteSize converts a user-written size to bytes. It accepts an integer with an
// optional IEC or SI unit (MiB, GiB, TiB, MB, GB, TB) or a bare byte count, and refuses
// zero, negative, fractional, overflowing, and unknown forms with a message that names
// the setting verb. Pure: no filesystem or environment access.
func ParseByteSize(raw string) (int64, error) {
	refuse := func(reason string) error {
		return fmt.Errorf("%q is not a usable size (%s); write %s, and change it with `yolo config set --user`", raw, reason, storesSizeExample)
	}
	m := byteSizePattern.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return 0, refuse("expected a number with an optional unit")
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, refuse("the number is out of range")
	}
	if n <= 0 {
		return 0, refuse("it must be greater than zero")
	}
	mult, ok := byteSizeUnits[strings.ToLower(m[2])]
	if !ok {
		return 0, refuse("unknown unit " + strconv.Quote(m[2]))
	}
	if n > math.MaxInt64/mult {
		return 0, refuse("the size is out of range")
	}
	return n * mult, nil
}

// LoadStoresConfig reads the [stores] table from the USER config only
// ($HOME/.config/yolo-jail/config.toml or the legacy JSONC, via loadUserScopeConfig).
// It never consults workspace, workspace-local, pack, or assembled config (SB-D2).
//
// Inside a jail it is inert and returns the zero value: a jail's own state dir is not
// the host's stores, so a host budget does not describe it. On the host, a malformed
// user value is an error with its own next step, never a silent default.
func LoadStoresConfig() (StoresConfig, error) {
	if inJail() {
		return StoresConfig{}, nil
	}
	path := paths.UserConfigPath()
	userCfg, err := loadUserScopeConfig(path, path, true, func(string) {})
	if err != nil {
		return StoresConfig{}, err
	}
	return storesValue(userCfg)
}

// storesValue resolves the [stores] table of cfg. A nil or absent table yields the zero
// value. Every error names its full path (config.stores.<field>) so validation and the
// loader report the same text.
func storesValue(cfg *jsonx.OrderedMap) (StoresConfig, error) {
	out := StoresConfig{Budgets: map[string]int64{}}
	if cfg == nil {
		return out, nil
	}
	v, present := cfg.Get(storesKey)
	if !present || v == nil {
		return out, nil
	}
	table, ok := v.(*jsonx.OrderedMap)
	if !ok {
		return out, fmt.Errorf("config.%s: expected a table with %s and %s (got %s)", storesKey, headroomFloorKey, storesBudgetsKey, pyReprValue(v))
	}
	if fv, ok := table.Get(headroomFloorKey); ok && fv != nil {
		n, err := ParseByteSize(fmt.Sprint(fv))
		if err != nil {
			return out, fmt.Errorf("config.%s.%s: %w", storesKey, headroomFloorKey, err)
		}
		out.HeadroomFloor, out.HeadroomFloorSet = n, true
	}
	if bv, ok := table.Get(storesBudgetsKey); ok && bv != nil {
		budgets, ok := bv.(*jsonx.OrderedMap)
		if !ok {
			return out, fmt.Errorf("config.%s.%s: expected a table of store key to size (got %s)", storesKey, storesBudgetsKey, pyReprValue(bv))
		}
		for _, key := range budgets.Keys() {
			raw, _ := budgets.Get(key)
			n, err := ParseByteSize(fmt.Sprint(raw))
			if err != nil {
				return out, fmt.Errorf("config.%s.%s.%s: %w", storesKey, storesBudgetsKey, key, err)
			}
			out.Budgets[key] = n
		}
	}
	return out, nil
}

// validateStores type-checks the [stores] table and refuses it outside user scope:
// a workspace or workspace-local value is refused whether it is TOML or legacy JSONC
// (SB-D2). The refusal names `yolo config set --user` as the next step.
func validateStores(config *jsonx.OrderedMap, workspace string, errs *[]string, edit ...*editValidationContext) {
	if _, err := storesValue(config); err != nil {
		add(errs, err.Error())
	}
	wsCfg, err := loadValidationWorkspaceConfig(workspace, edit...)
	if err != nil || wsCfg == nil {
		return
	}
	if wsValue, atWorkspace := wsCfg.Get(storesKey); atWorkspace && wsValue != nil {
		key, hint := storesKey+"."+headroomFloorKey, `'"10 GiB"'`
		if table, ok := wsValue.(*jsonx.OrderedMap); ok {
			if _, has := table.Get(headroomFloorKey); !has {
				if _, hasBudgets := table.Get(storesBudgetsKey); hasBudgets {
					key, hint = storesKey+"."+storesBudgetsKey+".<store>", `'"5 GiB"'`
				}
			}
		}
		add(errs, "config."+storesKey+": "+userOnlyRefusal(key, hint))
	}
}
