package config

import (
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/pytext"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// validate_loopholesettings.go is core's half of docs/reference/pack-system.md:
// a loophole's MANIFEST declares which config keys it owns and what type each
// takes, and this is where `loopholes.<name>.settings` is checked against that
// declaration.
//
// # Why the block is nested rather than spread across the entry
//
// The `loopholes.<name>` key set is deliberately CLOSED (knownLoopholeOverrideKeys),
// and closing it is what makes a typo beside `enabled` an error rather than an inert
// key. A nested `settings` object keeps that closure intact while opening exactly one
// door: an unknown key INSIDE settings is checked against the pack's declaration, an
// unknown key BESIDE it is still the existing error.
//
// # Why an unknown key here is an ERROR and not a warning
//
// Because the declarations are AUTHORITATIVE (OQ-K1). The design first assumed core
// might be unable to see a pack's declaration at launch and would therefore have to
// accept values unvalidated — but a host launch fetches a missing git pack BEFORE
// validation runs (its pack refresh step, OQ-PF1 in docs/reference/pack-system.md),
// and a pack still unresolvable after that is a FATAL launch error naming the pack
// (and the fetch error, when there was one). So there is no launch in which a
// configured pack's declaration is missing and the jail starts anyway, and
// validation keeps its teeth.
//
// The one case that does survive — this build's decoder not understanding a
// declaration written for a newer one — is handled a level down, in
// loopholedecl.parseSettings, and it is handled as a REFUSAL rather than a
// pass-through, for the reason that governs this whole file: core must never hand a
// host daemon a value it could not validate.

// validateLoopholeSettings checks one entry's `settings` block against the
// loophole's declarations. info is nil when no loophole of that name is
// discoverable from here, which is the ONLY unvalidated case and already carries
// its own "no loophole named X is installed" warning from the caller — adding a
// second message for the same absence would report one mistake twice.
func validateLoopholeSettings(spec *jsonx.OrderedMap, path string, info *LoopholeInfo, errs *[]string) {
	v, present := spec.Get("settings")
	if !present || v == nil {
		return
	}
	settings, ok := asMap(v)
	if !ok {
		add(errs, path+".settings: expected an object of setting name -> value")
		return
	}
	if info == nil {
		return
	}
	legacy := legacyGrantSettings(info)
	if settings.Len() > 0 && len(info.Settings) == 0 && len(legacy) == 0 {
		add(errs, path+".settings: "+pytext.Repr(info.Name)+" has no settings to configure. Remove this table.")
		return
	}
	for _, key := range settings.Keys() {
		keyPath := path + ".settings." + key
		decl, declared := loopholedecl.SettingByKey(info.Settings, key)
		if !declared {
			decl, declared = legacy[key]
		}
		if !declared {
			add(errs, keyPath+": no such setting. "+pytext.Repr(info.Name)+" has these settings: "+
				declaredKeyList(info.Settings))
			continue
		}
		value, _ := settings.Get(key)
		if value == nil {
			// null is not "use the default": a declared key with a null value is a
			// value of the wrong type, and treating it as absence would make
			// `"visible": null` and a missing key the same edit with different words.
			add(errs, keyPath+": expected "+settingTypePhrase(decl.Type)+", got null")
			continue
		}
		coerced, typeErr := loopholedecl.CoerceSettingValue(decl.Type, value)
		if typeErr != "" {
			add(errs, keyPath+": "+typeErr)
			continue
		}
		if info.HTTPProxy != nil {
			if _, hpErr := validateHTTPProxySettingValue(key, coerced); hpErr != nil {
				add(errs, keyPath+": "+hpErr.Error())
			}
		}
	}
}

// loopholeSettingsScopeViolations applies the per-key `scope` rule to ONE workspace
// config file's contribution to a `loopholes.<name>.settings` block. The returned
// messages are host-side errors; the caller downgrades them in-jail exactly as it
// does the two-verbs key rows (docs/reference/loophole-system.md#the-two-verbs).
//
// # The scope rule is per KEY, and this is the only place it can be enforced
//
// `env` is refused at workspace scope wholesale because every value in it reaches a
// host daemon's spawn environment. A settings key is different: it is typed,
// declared, and validated, and OQ-K2 ruled that a workspace MAY supply one — gated
// by the config-change approval flow, which became a real control only when the
// approval snapshot moved host-side and non-interactive launches stopped
// auto-accepting. The per-key `scope` field is what lets a declaration say otherwise
// for a key that should not travel with a repo.
//
// # Why a user-scope key cannot simply be "bounded" by the workspace
//
// docs/reference/pack-system.md#a-packs-own-config-keys corrects R5 — the scope
// ruling at docs/reference/loophole-system.md#principles — on exactly this point, and
// the correction is load-bearing here: MergeConfig union-merges EVERY list at every
// depth, and the replace-wholesale exception was deleted on purpose. So a user-scope
// ceiling list that a workspace NARROWS is inexpressible — a workspace can only ever
// WIDEN. For an allowlist that inverts the intended safety property, which is why the
// answer is a refusal rather than an intersection.
//
// ⚠ TWO DOCS CARRY AN `R5` AND THEY ARE DIFFERENT RULINGS. loophole-system.md's is the
// scope ruling above; pack-system.md files this correction under its OWN `R5`
// (docs/reference/pack-system.md#why-its-this-way), and loophole-system.md's CAUTION
// says so. Never resolve a bare `R5` in this corner by matching the letter.
func loopholeSettingsScopeViolations(name string, spec *jsonx.OrderedMap, srcFile string, info *LoopholeInfo) []string {
	if info == nil {
		return nil
	}
	v, present := spec.Get("settings")
	if !present || v == nil {
		return nil
	}
	settings, ok := asMap(v)
	if !ok {
		return nil // the shape pass reports the type error
	}
	path := "config.loopholes." + name
	legacy := legacyGrantSettings(info)
	var out []string
	for _, key := range settings.Keys() {
		decl, declared := loopholedecl.SettingByKey(info.Settings, key)
		manifestSetting := declared
		if !declared {
			decl, declared = legacy[key]
		}
		if !declared || decl.Scope != loopholedecl.SettingScopeUser || decl.LegacyWorkspace {
			continue // a legacy_workspace value is read and disclosed (legacyWorkspaceSettingNotes)
		}
		msg := path + ".settings." + key + ": only your own config can set this, because " +
			srcFile + " can be edited by an agent. "
		value, _ := settings.Get(key)
		if set := userSettingSetCommand(name, key, value); manifestSetting && set != "" {
			msg += "To set it in " + loopholeUserConfigHint() + ", run on the host:\n    " + set + "\nThen remove it from " + srcFile + "."
		} else {
			msg += "Move this key to " + loopholeUserConfigHint() + "."
		}
		out = append(out, msg)
	}
	return out
}

// legacyWorkspaceSettingNotes is the one-line disclosure for each user-scope setting a legacy
// project file writes whose manifest declares `legacy_workspace` (no shipped pack since serial's
// `default_baud` became request scope, LC-D17): the
// value is read as the user's for this launch, as v0.15.1 read it, rather than refused
// (docs/reference/config/rulings.md LC-D2). A `loopholes` block exists only in a legacy JSONC
// file, so a TOML project cannot reach this.
func legacyWorkspaceSettingNotes(name string, spec *jsonx.OrderedMap, srcFile string, info *LoopholeInfo) []string {
	if info == nil {
		return nil
	}
	settings, ok := asMap(getOr(spec, "settings", nil))
	if !ok {
		return nil
	}
	var out []string
	for _, key := range settings.Keys() {
		decl, declared := loopholedecl.SettingByKey(info.Settings, key)
		if !declared || decl.Scope != loopholedecl.SettingScopeUser || !decl.LegacyWorkspace {
			continue
		}
		msg := "config.loopholes." + name + ".settings." + key + ": this setting belongs in your own config, " +
			"but yolo still uses the value from " + srcFile + " because it grants no access."
		value, _ := settings.Get(key)
		if set := userSettingSetCommand(name, key, value); set != "" {
			msg += " To move it, run on the host:\n    " + set
		}
		out = append(out, msg)
	}
	return out
}

// userSettingSetCommand is the `yolo config set --user` command that writes a loophole's
// user-scope setting with the value a workspace file gave it, or "" when the value cannot be
// spelled as one TOML value. The key is `allow.<loophole>.<key>`, the spelling the user config
// takes in either format: `yolo config set` writes it into config.toml and into a legacy
// config.jsonc alike, and refuses the legacy `loopholes.<name>.settings.<key>` spelling as
// renamed. The value is the TOML spelling the verb parses, shell-quoted.
func userSettingSetCommand(name, key string, value any) string {
	encoded, err := configdoc.EncodeValue(value, configdoc.TOML)
	if err != nil {
		return ""
	}
	return "yolo config set --user " + shquote.Join([]string{"allow." + name + "." + key, string(encoded)})
}

// legacyGrantSettings is the legacy settings a grant-declaring loophole's `[[grants]]` read
// through the legacy projection (loopholegrantlegacy.go), as declarations: a `legacy_setting`
// is the user-scope boolean it was (journal's `full`), a `legacy_values` the workspace-scope list
// it was (`visible`, `allowed_devices`). The manifest may no longer declare them as settings, and
// a legacy file still writing them is read as grants, not refused as unknown.
func legacyGrantSettings(info *LoopholeInfo) map[string]loopholedecl.Setting {
	if info == nil {
		return nil
	}
	out := map[string]loopholedecl.Setting{}
	for _, g := range info.Grants {
		if g.LegacySetting != "" {
			out[g.LegacySetting] = loopholedecl.Setting{Key: g.LegacySetting, Type: loopholedecl.SettingTypeBool,
				Scope: loopholedecl.SettingScopeUser}
		}
		if g.LegacyValues != "" {
			out[g.LegacyValues] = loopholedecl.Setting{Key: g.LegacyValues, Type: loopholedecl.SettingTypeStringList,
				Scope: loopholedecl.SettingScopeWorkspace}
		}
	}
	return out
}

// declaredKeyList renders a loophole's declared setting keys for a "no such
// setting" error, SORTED — the message is a spelling aid, and a reader scanning it
// for the name they meant wants alphabetical order, not the author's.
func declaredKeyList(settings []loopholedecl.Setting) string {
	keys := loopholedecl.SettingKeys(settings)
	if len(keys) == 0 {
		return "none"
	}
	sorted := append([]string(nil), keys...)
	sort.Strings(sorted)
	parts := make([]string, len(sorted))
	for i, k := range sorted {
		parts[i] = pytext.Repr(k)
	}
	return strings.Join(parts, ", ")
}

// settingTypePhrase renders a declared type as the noun phrase the type errors use,
// so "expected a list of strings" reads the same whether it came from here or from
// loopholedecl.CoerceSettingValue.
func settingTypePhrase(typ string) string {
	switch typ {
	case loopholedecl.SettingTypeBool:
		return "true or false"
	case loopholedecl.SettingTypeInt:
		return "an integer"
	case loopholedecl.SettingTypeStringList:
		return "a list of strings"
	default:
		return "a string"
	}
}
