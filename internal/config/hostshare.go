package config

import (
	"fmt"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// HostShareMode describes how a selected pack program reaches the host.
type HostShareMode string

const (
	HostShareNone        HostShareMode = "not shared"
	HostShareWithoutShim HostShareMode = "shared without shim"
	HostShareWithShim    HostShareMode = "shared with shim"
)

// HostShareSource identifies what decided a program's HostShareMode.
type HostShareSource string

const (
	HostShareSourceManifest HostShareSource = "manifest flag"
	HostShareSourceUserMap  HostShareSource = "user map"
	HostShareSourceDefault  HostShareSource = "default"
)

// HostShareDecision is the resolved host-sharing mode for one pack program and why.
type HostShareDecision struct {
	Mode   HostShareMode
	Source HostShareSource
	Detail string
}

// ExplainHostShareMode reports the active host-sharing mode for `bin` installed by `pack`,
// given its optional manifest `host_wrapper` flag (`packWrapperFlag`), and why that mode is
// active (manifest flag, user map, or default).
//
// Reads ONLY from user scope (`UserScopeConfigOrEmpty`), matching `HostWrappersAllows` and
// `HostFloorWire`.
func ExplainHostShareMode(pack, bin string, packWrapperFlag *bool) HostShareDecision {
	return explainHostShareMode(UserScopeConfigOrEmpty(), pack, bin, packWrapperFlag)
}

func explainHostShareMode(cfg *jsonx.OrderedMap, pack, bin string, packWrapperFlag *bool) HostShareDecision {
	packDefault := true
	if packWrapperFlag != nil {
		packDefault = *packWrapperFlag
	}

	wrapperAllowed, wrapSource, wrapDetail := explainHostWrapper(cfg, pack, bin, packWrapperFlag, packDefault)
	if wrapperAllowed {
		return HostShareDecision{
			Mode:   HostShareWithShim,
			Source: wrapSource,
			Detail: wrapDetail,
		}
	}

	floorAllowed, floorSource, floorDetail := explainHostFloor(cfg, pack)
	if floorAllowed {
		return HostShareDecision{
			Mode:   HostShareWithoutShim,
			Source: wrapSource,
			Detail: wrapDetail,
		}
	}

	return HostShareDecision{
		Mode:   HostShareNone,
		Source: floorSource,
		Detail: floorDetail,
	}
}

func explainHostWrapper(cfg *jsonx.OrderedMap, pack, bin string, packWrapperFlag *bool, packDefault bool) (bool, HostShareSource, string) {
	if v, present := cfg.Get(hostWrappersKey); present && v != nil {
		if b, ok := v.(bool); ok {
			if !b {
				return false, HostShareSourceUserMap, "host_wrappers = false"
			}
			if !packDefault {
				return false, HostShareSourceManifest, "host_wrapper = false"
			}
			if packWrapperFlag != nil && *packWrapperFlag {
				return true, HostShareSourceManifest, "host_wrapper = true"
			}
			return true, HostShareSourceUserMap, "host_wrappers = true"
		}
		if m, ok := asMap(v); ok {
			if pack != "" {
				if pv, has := m.Get(pack); has {
					if b, ok := pv.(bool); ok {
						return b, HostShareSourceUserMap, fmt.Sprintf("host_wrappers.%s = %v", pack, b)
					}
				}
			}
			if bin != "" && bin != pack {
				if bv, has := m.Get(bin); has {
					if b, ok := bv.(bool); ok {
						return b, HostShareSourceUserMap, fmt.Sprintf("host_wrappers.%s = %v", bin, b)
					}
				}
			}
			if !packDefault {
				return false, HostShareSourceManifest, "host_wrapper = false"
			}
			if wv, has := m.Get("*"); has {
				if b, ok := wv.(bool); ok {
					return b, HostShareSourceUserMap, fmt.Sprintf("host_wrappers.* = %v", b)
				}
			}
			if packWrapperFlag != nil && *packWrapperFlag {
				return true, HostShareSourceManifest, "host_wrapper = true"
			}
			return true, HostShareSourceDefault, "host_wrappers map default"
		}
		return false, HostShareSourceDefault, "host_wrappers invalid"
	}

	mode, declared := hostManagementValue(cfg)
	if !declared || mode != HostManagementOwn {
		return false, HostShareSourceDefault, `host_wrappers off when host_management is not "own"`
	}
	if !packDefault {
		return false, HostShareSourceManifest, "host_wrapper = false"
	}
	if packWrapperFlag != nil && *packWrapperFlag {
		return true, HostShareSourceManifest, "host_wrapper = true"
	}
	return true, HostShareSourceDefault, `host_management = "own"`
}

func explainHostFloor(cfg *jsonx.OrderedMap, pack string) (bool, HostShareSource, string) {
	v, present := cfg.Get(hostFloorKey)
	if !present || v == nil {
		return true, HostShareSourceDefault, "host_floor default"
	}
	if b, ok := v.(bool); ok {
		return b, HostShareSourceUserMap, fmt.Sprintf("host_floor = %v", b)
	}
	if m, ok := asMap(v); ok {
		if pack != "" {
			if pv, has := m.Get(pack); has {
				if b, ok := pv.(bool); ok {
					return b, HostShareSourceUserMap, fmt.Sprintf("host_floor.%s = %v", pack, b)
				}
			}
		}
		if wv, has := m.Get("*"); has {
			if b, ok := wv.(bool); ok {
				return b, HostShareSourceUserMap, fmt.Sprintf("host_floor.* = %v", b)
			}
		}
		return true, HostShareSourceDefault, "host_floor map default"
	}
	return true, HostShareSourceDefault, "host_floor default"
}
