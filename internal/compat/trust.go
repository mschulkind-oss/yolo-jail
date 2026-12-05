package compat

import (
	"fmt"
	"strings"
)

const (
	SafehouseTableVersion = "0.12.0"
	SandVaultTableVersion = "1.32.0"
)

// ParseSafehouseBool parses booleans by Safehouse's boolean rules (§4.4):
// whitespace-trimmed, case-insensitive;
// "1", "true", "yes", "on" are true;
// "0", "false", "no", "off", and "" are false.
// Returns (val, ok).
func ParseSafehouseBool(s string) (bool, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(s))
	switch trimmed {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off", "":
		return false, true
	default:
		return false, false
	}
}

// SafehouseTrustFlags contains the CLI flags related to Safehouse trust resolution.
type SafehouseTrustFlags struct {
	// HasTrustWorkdirConfig is true if --trust-workdir-config was specified on the CLI.
	HasTrustWorkdirConfig bool
	// RawTrustWorkdirConfig is the string value if --trust-workdir-config=VAL was passed;
	// if passed bare without '=', the caller sets "true"; an empty value after '=' is false.
	RawTrustWorkdirConfig string

	// HasAlwaysTrustWorkdirConfig is true if --always-trust-workdir-config was specified on the CLI.
	HasAlwaysTrustWorkdirConfig bool
	// RawAlwaysTrustWorkdirConfig is the string value if --always-trust-workdir-config=VAL was passed;
	// if passed bare without '=', the caller sets "true"; an empty value after '=' is false.
	RawAlwaysTrustWorkdirConfig string
}

// TrustDecision records the outcome of Safehouse trust precedence resolution (§4.4, NB-D5).
type TrustDecision struct {
	Trusted               bool
	Source                string // "cli-always", "cli-trust", "env", "trusted-workdirs", "default-untrusted"
	IgnoredStored         bool   // true if --always-trust-workdir-config=false ignored stored trust for this run
	UnmirroredPersistence bool   // true if --always-trust-workdir-config was specified
}

// ResolveSafehouseTrust implements the exact 5-step precedence in §4.4 (NB-D5).
//
//  1. Parse CLI booleans by Safehouse's boolean rules (trim whitespace, ignore case).
//     Invalid CLI values refuse. Conflicting --always-trust-workdir-config=true and
//     --trust-workdir-config=false also refuses.
//  2. --always-trust-workdir-config=true trusts this run. With explicit false, ignore
//     this workdir's stored trust for this run, then continue down the list.
//  3. An explicit --trust-workdir-config value wins next, including false.
//  4. If SAFEHOUSE_TRUST_WORKDIR_CONFIG is set, use the same boolean rules.
//     An effective invalid value refuses (never continues untrusted).
//     A higher-priority CLI choice bypasses this variable.
//  5. Only with no CLI or environment decision does canonical workdir's trusted-workdirs
//     entry apply (unless excluded in step 2). Otherwise default is untrusted.
func ResolveSafehouseTrust(
	workdir string,
	flags SafehouseTrustFlags,
	lookupEnv func(string) (string, bool),
	isStoredTrusted func(canonicalWorkdir string) (bool, error),
) (TrustDecision, error) {
	var alwaysVal, trustVal bool
	var hasAlways, hasTrust bool

	// Step 1: Parse CLI booleans and check for conflicts.
	if flags.HasAlwaysTrustWorkdirConfig {
		raw := flags.RawAlwaysTrustWorkdirConfig
		v, ok := ParseSafehouseBool(raw)
		if !ok {
			return TrustDecision{}, NewRefusal(
				fmt.Sprintf("safehouse: invalid boolean value %q for --always-trust-workdir-config", flags.RawAlwaysTrustWorkdirConfig),
				"supported values: true, false, 1, 0, yes, no, on, off",
			)
		}
		alwaysVal = v
		hasAlways = true
	}

	if flags.HasTrustWorkdirConfig {
		raw := flags.RawTrustWorkdirConfig
		v, ok := ParseSafehouseBool(raw)
		if !ok {
			return TrustDecision{}, NewRefusal(
				fmt.Sprintf("safehouse: invalid boolean value %q for --trust-workdir-config", flags.RawTrustWorkdirConfig),
				"supported values: true, false, 1, 0, yes, no, on, off",
			)
		}
		trustVal = v
		hasTrust = true
	}

	// Conflict check: --always-trust-workdir-config=true and --trust-workdir-config=false
	if hasAlways && alwaysVal && hasTrust && !trustVal {
		return TrustDecision{}, NewRefusal(
			"safehouse: conflicting flags: --always-trust-workdir-config=true conflicts with --trust-workdir-config=false",
			"remove one of the conflicting flags",
		)
	}

	ignoredStored := false
	unmirroredPersistence := false

	// Step 2: --always-trust-workdir-config
	if hasAlways {
		unmirroredPersistence = true
		if alwaysVal {
			return TrustDecision{
				Trusted:               true,
				Source:                "cli-always",
				IgnoredStored:         false,
				UnmirroredPersistence: true,
			}, nil
		}
		// Explicit false: ignore this workdir's stored trust for this run, continue down this list.
		ignoredStored = true
	}

	// Step 3: Explicit --trust-workdir-config wins next, including false.
	if hasTrust {
		return TrustDecision{
			Trusted:               trustVal,
			Source:                "cli-trust",
			IgnoredStored:         ignoredStored,
			UnmirroredPersistence: unmirroredPersistence,
		}, nil
	}

	// Step 4: If SAFEHOUSE_TRUST_WORKDIR_CONFIG is set, use boolean rules.
	// Note: A higher-priority CLI choice (steps 2 & 3) bypasses this variable.
	if lookupEnv != nil {
		if envVal, set := lookupEnv("SAFEHOUSE_TRUST_WORKDIR_CONFIG"); set {
			v, ok := ParseSafehouseBool(envVal)
			if !ok {
				return TrustDecision{}, NewRefusal(
					fmt.Sprintf("safehouse: invalid SAFEHOUSE_TRUST_WORKDIR_CONFIG value %q", envVal),
					"set SAFEHOUSE_TRUST_WORKDIR_CONFIG to a supported boolean (true, false, 1, 0, yes, no, on, off) or unset the variable",
				)
			}
			return TrustDecision{
				Trusted:               v,
				Source:                "env",
				IgnoredStored:         ignoredStored,
				UnmirroredPersistence: unmirroredPersistence,
			}, nil
		}
	}

	// Step 5: Only with no CLI or environment decision does canonical workdir's trusted-workdirs entry apply.
	if !ignoredStored && isStoredTrusted != nil {
		stored, err := isStoredTrusted(workdir)
		if err != nil {
			return TrustDecision{}, err
		}
		if stored {
			return TrustDecision{
				Trusted:               true,
				Source:                "trusted-workdirs",
				IgnoredStored:         false,
				UnmirroredPersistence: unmirroredPersistence,
			}, nil
		}
	}

	return TrustDecision{
		Trusted:               false,
		Source:                "default-untrusted",
		IgnoredStored:         ignoredStored,
		UnmirroredPersistence: unmirroredPersistence,
	}, nil
}
