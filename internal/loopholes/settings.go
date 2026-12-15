package loopholes

import (
	"os"
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/pytext"
)

// settings.go is the DELIVERY half of docs/reference/pack-system.md: the
// manifest declared the keys (internal/loopholedecl/settings.go), the user
// supplied values under `loopholes.<name>.settings`, internal/config validated
// them — and this is where the two become a file yolo owns.
//
// # Why a file yolo writes, rather than any channel that already existed
//
// There was no channel. The manifest spawns `--socket {socket}` with no config
// argument, the spawn sets no cwd, and nothing ever set YOLO_HOST_PROCESSES_CONFIG
// — so `host_processes.visible` was per-workspace only because the DAEMON opened the
// raw workspace file itself from an inherited cwd. That is a coincidence of process
// cwd, not a designed path, and it had a hole in it: the file was re-read on EVERY
// REQUEST, so an agent could rewrite yolo-jail.jsonc mid-session and widen its own
// allowlist with no relaunch and therefore no approval gate.
//
// Reading a file CORE writes closes that (OQ-K3): the value is resolved once, at
// launch, from the merged config, and changing it now needs a restart — which is
// exactly where the config-approval gate lives.
//
// The one channel that would have been easier is the one that is forbidden:
// `loopholes.<name>.env` is user-scope-only because it reaches a host daemon's spawn
// ENVIRONMENT. A path is different in kind, not in degree — the workspace supplies
// VALUES and yolo decides what the file says.
//
// # It is a flat map, and it stays one
//
// No includes, no layering, no comments, no provenance. Every declared key is
// present exactly once, in declaration order, already coerced to its declared type.
// A settings file that grew any of those would be a second config system, which is
// the risk docs/reference/pack-system.md#a-packs-own-config-keys names. The flat-map
// MITIGATION did not graduate with it and is only in the pre-graduation risk table:
// `git show 2faee0cc^:docs/design/pack-config-keys.md`, §6.

// SettingsFileName is the basename of the resolved settings file inside a
// loophole's state dir.
//
// An ALIAS rather than a second spelling: loopholedecl owns the literal because its
// schema refusal has to name the file (refuseSettingsFileCrossingIntoTheJail), and
// two packages spelling one filename is how the write side and the rule about it come
// to disagree.
const SettingsFileName = loopholedecl.SettingsFileName

// SettingsFileFor returns the path {settings} resolves to for a loophole: a file in
// its own per-loophole STATE dir.
//
// The state dir is name-keyed rather than staging-keyed (see StateDirFor), so the
// path survives a restage — which matters for the same reason it matters for a
// pack-shipped CA: an argv baked into a manifest must name a stable location, or
// every launch would hand the daemon a different path.
func SettingsFileFor(name string) string {
	return filepath.Join(StateDirFor(name), SettingsFileName)
}

// SettingsFromConfig returns one `loopholes.<name>.settings` value from the merged
// loopholes block, or nil when no settings were supplied.
func SettingsFromConfig(block *jsonx.OrderedMap, name string) *jsonx.OrderedMap {
	if block == nil {
		return nil
	}
	entryValue, ok := block.Get(name)
	if !ok {
		return nil
	}
	entry, ok := entryValue.(*jsonx.OrderedMap)
	if !ok {
		return nil
	}
	settingsValue, ok := entry.Get("settings")
	if !ok {
		return nil
	}
	settings, _ := settingsValue.(*jsonx.OrderedMap)
	return settings
}

// SuppliedSettings is lp's settings as block supplies them: its own `<name>.settings`, and, where
// lp's pack is named otherwise (a configured pack, named by where it comes from), each key lp
// declares that the pack's entry holds and its own does not. Under a TOML user config
// ConfigBlock lays the `[allow.<pack>]` table at the pack's name, so without the second read a
// path pack's loophole is handed none of the settings its user wrote
// (docs/reference/config/rulings.md LC-D10). Every reader of a loophole's supplied settings
// (the launch, `yolo check`, `yolo loopholes`, `yolo config migrate`'s proof) goes through it.
func SuppliedSettings(block *jsonx.OrderedMap, lp *Loophole) *jsonx.OrderedMap {
	if lp == nil {
		return nil
	}
	own := SettingsFromConfig(block, lp.Name)
	if lp.Pack == "" || lp.Pack == lp.Name {
		return own
	}
	packs := SettingsFromConfig(block, lp.Pack)
	if packs == nil {
		return own
	}
	var out *jsonx.OrderedMap
	for _, decl := range lp.Settings {
		v, ok := packs.Get(decl.Key)
		if !ok {
			continue
		}
		if own != nil {
			if _, set := own.Get(decl.Key); set {
				continue
			}
		}
		if out == nil {
			out = jsonx.NewOrderedMap()
			if own != nil {
				out = jsonx.DeepCopyMap(own)
			}
		}
		out.Set(decl.Key, v)
	}
	if out == nil {
		return own
	}
	return out
}

// ResolveSettings folds one loophole's config-supplied values over its manifest
// declarations and returns the flat map to write.
//
// supplied is the `loopholes.<name>.settings` object from the MERGED config (nil
// when nothing supplied any). The result carries EVERY declared key — a supplied
// value where there is one, the declaration's `default` otherwise, and the type's
// zero where the declaration named no default. Totality is the contract a daemon
// reads against: it never has to tell "absent" from "false".
//
// problems is non-empty only for a value internal/config would already have refused
// (wrong type, or a key no declaration knows). It cannot normally happen on the
// launch path — ValidateConfig runs first and its errors are fatal — but it CAN
// in-jail, where the scope pass downgrades to warnings, and it must not become
// silence: a value dropped without a word is how a daemon comes to run on a
// configuration nobody wrote. The DECLARATION wins in every such case, which is the
// fail-closed direction: an unvalidatable value never reaches the file.
func ResolveSettings(lp *Loophole, supplied *jsonx.OrderedMap) (*jsonx.OrderedMap, []string) {
	out := jsonx.NewOrderedMap()
	var problems []string
	if lp == nil {
		return out, nil
	}
	for _, decl := range lp.Settings {
		value := decl.Default
		if supplied != nil {
			if v, ok := supplied.Get(decl.Key); ok && v != nil {
				coerced, typeErr := loopholedecl.CoerceSettingValue(decl.Type, v)
				if typeErr != "" {
					problems = append(problems, "loopholes."+lp.Name+".settings."+decl.Key+": "+
						typeErr+" — keeping the declared default")
				} else {
					value = coerced
				}
			}
		}
		out.Set(decl.Key, value)
	}
	// A supplied key no declaration knows never reaches the file (the loop above is
	// driven by the DECLARATIONS, not by what was supplied), but it is reported, or a
	// typo would be invisible at exactly the moment the user is wondering why nothing
	// changed. internal/config already errors on it host-side; this is the in-jail
	// warning path saying the same thing.
	//
	// A key a grant names as its legacy setting (journal's `full`, host-processes' `visible`)
	// is not one: the legacy projection reads its value as that grant
	// (config/loopholegrantlegacy.go), and calling it unknown would tell the reader to delete
	// a value that is honored.
	if supplied != nil {
		for _, key := range supplied.Keys() {
			if retiredIntoAGrant(lp, key) {
				continue
			}
			if _, declared := loopholedecl.SettingByKey(lp.Settings, key); !declared {
				problems = append(problems, "loopholes."+lp.Name+".settings."+key+
					": no such setting — "+pytext.Repr(lp.Name)+" declares "+
					settingKeyList(lp.Settings))
			}
		}
	}
	return out, problems
}

// retiredIntoAGrant is whether key is a retired setting one of lp's grants reads as its
// legacy_setting or legacy_values, or one of lp's grant kinds.
func retiredIntoAGrant(lp *Loophole, key string) bool {
	for _, g := range lp.Grants {
		// A grant kind itself is the user-sourced request a TOML user config's
		// `[allow.<pack>] <kind> = [...]` writes beside the pack's settings
		// (docs/reference/config/rulings.md LC-D16), never a setting.
		if g.LegacySetting == key || g.LegacyValues == key || g.Kind == key {
			return true
		}
	}
	return false
}

// WriteSettings resolves and writes one loophole's settings file, returning its
// path. A loophole declaring no settings writes NOTHING and returns "": there is no
// file to name, which is the same fact loopholedecl refuses a `{settings}` token
// over.
//
// # Written whole, and written 0600
//
// Whole because a daemon started concurrently with a partial write would read a
// truncated file; the write goes to a temp name in the same dir and renames over,
// so a reader sees the old bytes or the new ones. 0600 because the values are
// whatever a user's config put there — nothing in the schema says a setting is not
// a credential.
//
// THE MODE IS NOT WHAT KEEPS IT OUT OF THE JAIL, and reading it that way was a live
// defect until 2026-08-18. A jail's agent runs as UID 0, so a file the container can
// see at all it can read. What keeps this one host-side is a SCHEMA rule: the state
// dir crosses into a jail only for a loophole with a `jail_daemon`, and such a
// manifest may no longer leave `state_files` absent (the whole-dir mount) or name
// this file in it — loopholedecl.refuseSettingsFileCrossingIntoTheJail refuses both
// at load. The mode is the host-side, single-user half of the story only.
func WriteSettings(lp *Loophole, supplied *jsonx.OrderedMap) (string, []string, error) {
	if lp == nil || len(lp.Settings) == 0 {
		return "", nil, nil
	}
	payload, problems, err := SettingsPayload(lp, supplied)
	if err != nil {
		return "", problems, err
	}
	path := SettingsFileFor(lp.Name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", problems, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), SettingsFileName+".*")
	if err != nil {
		return "", problems, err
	}
	tmpName := tmp.Name()
	// Discarded: on the success path the rename below has already moved this name
	// away, so ENOENT is the expected answer; on a failure path the error being
	// returned is the one the caller must see, and a failed cleanup of a 0600 temp
	// file in yolo's own state dir adds nothing to it.
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		// Discarded for the same reason at both sites below: the Close is releasing a
		// handle on a file that is about to be removed and never renamed into place,
		// and the error already in hand is what failed.
		_ = tmp.Close()
		return "", problems, err
	}
	if _, err := tmp.WriteString(payload + "\n"); err != nil {
		_ = tmp.Close()
		return "", problems, err
	}
	if err := tmp.Close(); err != nil {
		return "", problems, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return "", problems, err
	}
	return path, problems, nil
}

// SettingsPayload is the exact JSON object WriteSettings writes for these supplied values,
// without writing it — so a reader that must compare a config against what a daemon was
// handed (`yolo check`, an attach) resolves through the same function and encoding the
// launch writes with, rather than a second rendering that could disagree.
func SettingsPayload(lp *Loophole, supplied *jsonx.OrderedMap) (string, []string, error) {
	values, problems := ResolveSettings(lp, supplied)
	payload, err := jsonx.DumpsCompact(values)
	return payload, problems, err
}

// FrozenSettingsBytes returns the exact newline-terminated bytes used for a settings file.
// Callers retain this slice and must never replace it with bytes reread from a validator input.
func FrozenSettingsBytes(lp *Loophole, supplied *jsonx.OrderedMap) ([]byte, []string, error) {
	payload, problems, err := SettingsPayload(lp, supplied)
	if err != nil {
		return nil, problems, err
	}
	return []byte(payload + "\n"), problems, nil
}

// WritePrivateSettingsSnapshot writes frozen settings bytes to a unique 0600 file in the
// loophole's private state directory. The caller owns cleanup and, for a running daemon,
// keeps the path until that owned service has fully stopped.
func WritePrivateSettingsSnapshot(lp *Loophole, frozen []byte) (string, func(), error) {
	if lp == nil {
		return "", func() {}, os.ErrInvalid
	}
	dir := StateDirFor(lp.Name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", func() {}, err
	}
	file, err := os.CreateTemp(dir, "settings-"+SettingsFileName+"-*")
	if err != nil {
		return "", func() {}, err
	}
	path := file.Name()
	cleanup := func() { _ = os.Remove(path) }
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		cleanup()
		return "", func() {}, err
	}
	if _, err := file.Write(frozen); err != nil {
		_ = file.Close()
		cleanup()
		return "", func() {}, err
	}
	if err := file.Close(); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return path, cleanup, nil
}

// WriteSettingsBytes atomically replaces path with the exact frozen bytes. A caller that
// coordinates shared singleton publication must hold its lifecycle lock around this call.
func WriteSettingsBytes(path string, frozen []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), SettingsFileName+".*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(frozen); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// settingKeyList renders the declared keys for an error message.
func settingKeyList(settings []Setting) string {
	keys := loopholedecl.SettingKeys(settings)
	if len(keys) == 0 {
		return "no settings at all"
	}
	out := ""
	for i, k := range keys {
		if i > 0 {
			out += ", "
		}
		out += pytext.Repr(k)
	}
	return out
}

// UnsetRequiredSettings names the settings lp cannot start without that this launch's supplied
// values leave empty, in declaration order. Today that is an `[http_proxy]` loophole's `url` and
// `token_file` (loopholedecl.validateHTTPProxySettings makes both user-scope with no default), so
// an unset one resolves to "" and the proxy daemon exits at startup naming nothing.
func UnsetRequiredSettings(lp *Loophole, supplied *jsonx.OrderedMap) []string {
	if lp == nil || lp.HTTPProxy == nil {
		return nil
	}
	values, _ := ResolveSettings(lp, supplied)
	var missing []string
	if v, _ := values.Get(loopholedecl.SettingKeyHTTPProxyURL); v == nil || v == "" {
		missing = append(missing, loopholedecl.SettingKeyHTTPProxyURL)
	}
	tok, _ := values.Get(loopholedecl.SettingKeyHTTPProxyTokenFile)
	authSvc, _ := values.Get(loopholedecl.SettingKeyHTTPProxyAuthService)
	if (tok == nil || tok == "") && (authSvc == nil || authSvc == "") {
		missing = append(missing, loopholedecl.SettingKeyHTTPProxyTokenFile)
	}
	return missing
}
