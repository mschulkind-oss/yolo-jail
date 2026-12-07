package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// embeddedSourceNextStep is the next step for a shipped pack this yolo build could not read: the
// fault is the installed build's, not the user's config.
const embeddedSourceNextStep = "This yolo is missing the packs it ships with. Reinstall it with `yolo update`, then run the command again."

func (ctx *editValidationContext) selectedPacks() ([]*packload.Pack, error) {
	if ctx.rawUser == nil {
		return nil, fmt.Errorf("planned user config source is missing from explicit edit context")
	}
	if ctx.embeddedNamesErr != nil {
		return nil, fmt.Errorf("yolo could not list the packs it ships with: %w. %s", ctx.embeddedNamesErr, embeddedSourceNextStep)
	}
	entries, problems := lowerReadablePackEntriesFromEmbeddedNames(ctx.rawUser, ctx.userOrigins, ctx.embeddedNames)
	if len(problems) != 0 {
		return nil, fmt.Errorf("read planned pack entries: %v", problems)
	}
	entries = appendImplicitPacks(entries)
	fsys := ctx.embeddedFS
	embedded := map[string]*packload.Pack{}
	var embeddedErr error
	// lookup is the closure's universe, the shipped packs by name, as the launch's
	// embeddedPackLookup is: a name yolo does not ship is a MISS, never a failure. The closure
	// asks for names it may not find on purpose — a fork's base it does not see among the
	// selected packs by Name (ResolveNeeds; a configured base's Name is its handle), or a need —
	// and the closure itself refuses, naming the pack and the fix, when the miss matters
	// (ApplyForks, ResolveNeeds). Only a shipped pack that could not be READ is embeddedErr.
	lookup := func(name string) (*packload.Pack, bool) {
		if pack, ok := embedded[name]; ok {
			return pack, true
		}
		if fsys == nil {
			embeddedErr = fmt.Errorf("this yolo does not include the shipped pack %s", name)
			return nil, false
		}
		info, err := fs.Stat(fsys, name)
		if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.IsDir()) {
			return nil, false
		}
		if err != nil {
			embeddedErr = fmt.Errorf("yolo could not read the shipped pack %s: %w", name, err)
			return nil, false
		}
		root := filepath.Join(string(filepath.Separator), "embedded", name)
		pack, packProblems, err := packload.ReadSelectedPackFS(fsys, name, root, name, nil, nil)
		if err != nil {
			embeddedErr = fmt.Errorf("yolo could not read the shipped pack %s: %w", name, err)
			return nil, false
		}
		if len(packProblems) != 0 {
			embeddedErr = fmt.Errorf("the shipped pack %s has problems: %v", name, packProblems)
			return nil, false
		}
		pack.Official = true
		embedded[name] = pack
		return pack, true
	}
	resolve := func(entry PackEntry) (*packload.Pack, error) {
		if entry.Skills != nil {
			if entry.Embedded() {
				name := entry.EmbeddedName
				if name == "" {
					name = entry.Name
				}
				source, err := fs.Sub(fsys, name)
				if err != nil {
					return nil, err
				}
				resolved, err := projectPackSkills(entry, ResolvePackSpec{ReadOnlyStore: true}, filepath.Join(string(filepath.Separator), "embedded", name), "", source)
				return resolved.Pack, err
			}
			if ctx.isJailEdit() {
				if err := scopedLocalPackVisibility(entry); err != nil {
					if errors.Is(err, ErrPackUnverifiableInJail) {
						ctx.packNotes = append(ctx.packNotes, err.Error())
						return nil, nil
					}
					return nil, err
				}
			}
			resolved, err := ResolvePack(entry, ResolvePackSpec{ReadOnlyStore: true})
			if err != nil && !entry.IsLocal() && isUnfetchedPackErr(err) {
				ctx.packNotes = append(ctx.packNotes, unfetchedPackNote(entry.Name, err, true))
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			return resolved.Pack, nil
		}
		var pack *packload.Pack
		var problems []string
		var err error
		if entry.Embedded() {
			if fsys == nil {
				return nil, fmt.Errorf("this yolo does not include the shipped pack %s", entry.Name)
			}
			sourceName := entry.EmbeddedName
			if sourceName == "" {
				sourceName = entry.Name
			}
			root := filepath.Join(string(filepath.Separator), "embedded", sourceName)
			pack, problems, err = packload.ReadSelectedPackFS(fsys, sourceName, root, entry.Name, entry.Only, entry.Exclude)
			if err != nil {
				return nil, err
			}
			pack.Official = true
		} else {
			root, err := ctx.configuredPackRoot(entry)
			if errors.Is(err, ErrPackUnverifiableInJail) {
				// Unverifiable here, as `yolo check` in the jail leaves it
				// (SelectedPackDeclarations' partial answer): the edit cannot touch `packs`, so
				// it changes nothing this pack declares, and the host checks it at its launch.
				ctx.packNotes = append(ctx.packNotes, err.Error())
				return nil, nil
			}
			if err != nil && !entry.IsLocal() && isUnfetchedPackErr(err) {
				ctx.packNotes = append(ctx.packNotes, unfetchedPackNote(entry.Name, err, false))
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
			pack, problems, err = packload.ReadSelectedPackPath(root, entry.Name, entry.Only, entry.Exclude, entry.IsLocal())
			if err != nil {
				return nil, err
			}
			pack.Local = entry.IsLocal()
		}
		if len(problems) != 0 {
			return nil, fmt.Errorf("the pack %s has problems: %v", entry.Name, problems)
		}
		return pack, nil
	}
	selection := packload.Selection{
		UseProfiles: func(set []*packload.Pack) map[string]string {
			if _, active := ctx.rawUser.Get("active_provider"); !active {
				return ConfigProfileTable(ctx.rawUser, set)
			}
			var closureProfiles map[string]packload.UserProfile
			var closureErr error
			active, closureProfiles, closureErr := explicitEditViaSelection(ctx.rawUser, set)
			ctx.viaSelectionErr = closureErr
			ctx.viaProfiles = closureProfiles
			return active
		},
		UserProfiles: func() (map[string]packload.UserProfile, error) {
			if ctx.viaSelectionErr != nil {
				return nil, ctx.viaSelectionErr
			}
			if _, active := ctx.rawUser.Get("active_provider"); active {
				return clonePackUserProfiles(ctx.viaProfiles), nil
			}
			value, present := ctx.rawUser.Get("profiles")
			if !present || value == nil {
				return map[string]packload.UserProfile{}, nil
			}
			profiles, problems := checkProfiles(value)
			if len(problems) != 0 {
				return nil, fmt.Errorf("user profiles: %v", problems)
			}
			return profiles, nil
		},
	}
	selected, err := selectPacksWithEmbeddedLookup(entries, PackSelectSpec{Resolve: resolve, FailFast: true, Selection: selection}, lookup)
	if err != nil {
		if embeddedErr != nil {
			return nil, fmt.Errorf("yolo did not change your config, because it could not read a pack this edit selects: %w (%v). %s", embeddedErr, err, embeddedSourceNextStep)
		}
		return nil, fmt.Errorf("resolve planned pack selection: %w", err)
	}
	if ctx.viaSelectionErr != nil {
		return nil, fmt.Errorf("resolve planned active provider selection for pack closure: %w", ctx.viaSelectionErr)
	}
	if embeddedErr != nil {
		return nil, fmt.Errorf("yolo did not change your config, because it could not read a pack this edit selects: %w. %s", embeddedErr, embeddedSourceNextStep)
	}
	if !selected.Complete() {
		return nil, fmt.Errorf("planned pack selection is incomplete: %v %v", selected.Unresolved, selected.ClosureErr)
	}
	return selected.Packs(), nil
}

func explicitEditViaSelection(config *jsonx.OrderedMap, packs []*packload.Pack) (map[string]string, map[string]packload.UserProfile, error) {
	var authored *jsonx.OrderedMap
	if raw, present := config.Get(providersKey); present {
		var ok bool
		authored, ok = raw.(*jsonx.OrderedMap)
		if !ok {
			return nil, nil, fmt.Errorf("config.providers: expected a table")
		}
	}
	declarations, err := packload.ComposeProviderDeclarations(authored, packs)
	if err != nil {
		return nil, nil, fmt.Errorf("compose selected provider declarations: %w", err)
	}
	selection, err := ConfigActiveProviderSelection(config)
	if err != nil {
		return nil, nil, err
	}
	resolved, err := ResolveActiveProviders(declarations, selection, ProviderReceivers(packs))
	if err != nil {
		return nil, nil, err
	}
	active := make(map[string]string)
	profiles := make(map[string]packload.UserProfile)
	for receiver, targets := range resolved.ByReceiver {
		if len(targets) == 0 || targets[0].Target.Native {
			continue
		}
		// ResolveVias consumes the existing singular profile table. The F selector result
		// is already in precedence order; use its primary provider just as the legacy table
		// exposes its primary profile, without guessing from authored aliases.
		target := targets[0]
		profile := "\x00readable-provider:" + target.Provider
		if target.Target.Variant != "" {
			profile += "/" + target.Target.Variant
		}
		active[receiver] = profile
		profiles[profile] = packload.UserProfile{Provider: target.Provider, Via: target.Via}
	}
	return active, profiles, nil
}

func clonePackUserProfiles(source map[string]packload.UserProfile) map[string]packload.UserProfile {
	cloned := make(map[string]packload.UserProfile, len(source))
	for name, profile := range source {
		cloned[name] = profile
	}
	return cloned
}

func selectedPackRoot(entry PackEntry) (string, error) {
	if entry.PhysicalPath != "" {
		return entry.PhysicalPath, nil
	}
	if entry.LocalPath != "" {
		return entry.LocalPath, nil
	}
	address, err := url.Parse(entry.Source)
	if err != nil || address.Scheme != "file" || address.Path == "" {
		return "", fmt.Errorf("pack %s has no readable local source path", entry.Name)
	}
	return filepath.FromSlash(address.Path), nil
}

// ErrPackUnverifiableInJail marks host-source facts that cannot be validated in a jail.
// Readable invalid declarations remain failures, not skipped coverage.
var ErrPackUnverifiableInJail = errors.New("pack source is not visible in this jail")

func scopedLocalPackVisibility(entry PackEntry) error {
	if entry.Skills == nil || !entry.IsLocal() {
		return nil
	}
	root, err := selectedPackRoot(entry)
	if err != nil {
		return err
	}
	if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return &unverifiableInJailError{name: entry.Name, err: err, scoped: true}
	}
	return nil
}

type unverifiableInJailError struct {
	name   string
	err    error
	scoped bool
}

func (e *unverifiableInJailError) Error() string {
	if e.scoped {
		return fmt.Sprintf("yolo did not check which parts of the pack %s are selected, because its files are not visible in this jail (%v). Run `yolo check` on the host to check it.", e.name, e.err)
	}
	return fmt.Sprintf("yolo did not check the pack %s here, because its files are not visible in this jail (%v). "+
		"Run `yolo check` on the host to check it.", e.name, e.err)
}

func (e *unverifiableInJailError) Is(target error) bool { return target == ErrPackUnverifiableInJail }

// isJailEdit says this edit runs in a jail. A jail sees only the copies of the user's packs its
// launch delivered (YOLO_PACK_ROOT), never the host paths and pack store they came from.
// readEditContext refuses a user-scope edit in a jail, so such an edit is a project or local
// one, which cannot change `packs`; the scope test keeps that true by construction.
func (ctx *editValidationContext) isJailEdit() bool {
	return inJail() && ctx.target.scope != ExplicitEditUser
}

// configuredPackRoot is the directory a non-embedded configured pack is read from. On the host
// it is the configured path or the pack store's tree, and any failure refuses. In a jail it falls
// back to the delivered copy, as packsrc.Store.Resolve does for `yolo check`, and a pack with
// neither is ErrPackUnverifiableInJail for the caller to step aside from.
func (ctx *editValidationContext) configuredPackRoot(entry PackEntry) (string, error) {
	jailEdit := ctx.isJailEdit()
	var root string
	var err error
	sourceRoot := true
	if entry.IsLocal() {
		root, err = selectedPackRoot(entry)
		if err == nil && jailEdit {
			root, sourceRoot, err = jailLocalPackRoot(entry, root)
		} else if err == nil {
			if _, statErr := os.Stat(root); errors.Is(statErr, fs.ErrNotExist) {
				// The host sees every local pack, so a missing directory is a real fault.
				return "", fmt.Errorf("the directory %s of the pack %s does not exist. Restore it, or run `yolo pack remove %s` "+
					"to take the pack out of your packs list, then run the command again", root, entry.Name, entry.Name)
			}
		}
	} else {
		root, sourceRoot, err = selectedFetchedPackRoot(entry, jailEdit)
	}
	if err != nil && jailEdit {
		return "", &unverifiableInJailError{name: entry.Name, err: err}
	}
	if err != nil {
		return "", err
	}
	if sourceRoot {
		return confinedPackRoot(root, entry.Subdir, entry.IsLocal())
	}
	return root, nil
}

// jailLocalPackRoot is a local pack's root as a jail can read it: the configured path when it
// exists here, else the copy the launch delivered under YOLO_PACK_ROOT.
func jailLocalPackRoot(entry PackEntry, root string) (resolvedRoot string, sourceRoot bool, err error) {
	_, statErr := os.Stat(root)
	if statErr == nil {
		return root, true, nil
	}
	store := &packsrc.Store{Dir: paths.PacksDir()}
	if delivered, ok := store.DeliveredPackDir(entry.Slug()); ok {
		return delivered, false, nil
	}
	return "", false, fmt.Errorf("pack root %s: %w", root, statErr)
}

// selectedFetchedPackRoot resolves a fetched pack read-only. A delivered (staged) tree is
// refused on the host, where its source and filters cannot be proved for the planned entry;
// jailEdit accepts it, since in a jail that tree is the pack this jail runs and the edit cannot
// change the entry.
func selectedFetchedPackRoot(entry PackEntry, jailEdit bool) (root string, sourceRoot bool, err error) {
	address, err := packsrc.Parse(entry.Source)
	if entry.AllowDefaultRef {
		address, err = packsrc.ParsePackAddress(entry.Source)
	}
	if err != nil {
		return "", false, fmt.Errorf("pack %s source address: %w", entry.Name, err)
	}
	store := &packsrc.Store{Dir: paths.PacksDir()}
	var resolved *packsrc.Resolved
	if entry.AllowDefaultRef && address.Ref == "" {
		resolved, err = store.ResolvePackDefault(address, entry.Name, entry.Slug(), entry.Source,
			packsrc.LockPath(paths.UserConfigPath()), true)
	} else {
		resolved, err = store.ResolveExisting(address, entry.Slug())
	}
	if err != nil {
		return "", false, fmt.Errorf("pack %s read-only source lookup: %w", entry.Name, err)
	}
	if resolved.StagedFrom != "" && !jailEdit {
		return "", false, fmt.Errorf("yolo cannot find the files for the pack %s as this entry selects them. Run `yolo pack install` on the host, then try the edit again", entry.Name)
	}
	return resolved.Root, resolved.StagedFrom == "", nil
}

func isUnfetchedPackErr(err error) bool {
	return errors.Is(err, packsrc.ErrNotFetched) ||
		errors.Is(err, packsrc.ErrNotCheckedOut) ||
		errors.Is(err, packsrc.ErrDefaultRefUnavailable)
}

func unfetchedPackReason(err error) string {
	switch {
	case errors.Is(err, packsrc.ErrNotCheckedOut):
		return "not checked out in the pack store yet"
	case errors.Is(err, packsrc.ErrDefaultRefUnavailable):
		return "no recorded default-ref pin yet"
	default:
		return "not fetched yet"
	}
}

func unfetchedPackNote(name string, err error, scoped bool) string {
	reason := unfetchedPackReason(err)
	if scoped {
		return fmt.Sprintf("pack %s scoped selection is unverified (%s); the next host launch resolves its candidates (or run `yolo pack install` once it is in your config)", name, reason)
	}
	return fmt.Sprintf("pack %s is unverified (%s); the next host launch will fetch it (or run `yolo pack install` once it is in your config)", name, reason)
}
