package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// vanishedPackNote is the disclosure for a selected pack vanishedLocalPack left out: which pack,
// what is missing, the next step, and that the grant stays in effect.
func vanishedPackNote(entry PackEntry, source string) string {
	return fmt.Sprintf("selected pack %s was skipped: its local source %s does not exist, so it declares nothing and the broker's grants are unaffected. "+
		"Restore that directory or run `yolo pack remove %s`; the broker rereads the config on the next call", entry.Name, source, entry.Name)
}

// UserScopeSelectedPacksWithNotes is UserScopeSelectedPacks for a reader of broker declarations
// (the approval hook, the timed-offer cap): an entry whose artifact is missing
// (skippableMissingPack: a vanished local directory, a remote the store has not fetched) is not
// an incomplete selection, it is named in notes (a remote is fetched in line first, and noted only
// when that fetch fails);
// every other unresolved entry, and any closure error, still makes complete false, and each is
// named in problems with its own error, so a caller that fails closed can say what to repair.
func UserScopeSelectedPacksWithNotes() (packs []*packload.Pack, notes, problems []string, complete bool) {
	packs, notes, problems, complete, _ = userScopeSelectedPacksWithNotes(false)
	return packs, notes, problems, complete
}

// UserScopeSelectedPacksWithNotesScoped is UserScopeSelectedPacksWithNotes for long-lived callers
// (host brokers) that read selected pack declarations on every request: any local-clone working
// tree is staged into a per-call temporary directory removed by cleanup rather than the
// process-lifetime pack tree. Callers must invoke cleanup once they finish reading the returned packs.
func UserScopeSelectedPacksWithNotesScoped() (packs []*packload.Pack, notes, problems []string, complete bool, cleanup func()) {
	return userScopeSelectedPacksWithNotes(true)
}

func userScopeSelectedPacksWithNotes(scoped bool) (packs []*packload.Pack, notes, problems []string, complete bool, cleanup func()) {
	var errs []error
	for attempt := 0; ; attempt++ {
		var retry bool
		packs, notes, problems, complete, cleanup, errs, retry = userScopeSelectedPacksWithNotesOnce(scoped)
		if !retry || brokerlock.Held() || attempt >= len(authorityRetryDelays) {
			break
		}
		if cleanup != nil {
			cleanup()
		}
		authorityRetrySleep(authorityRetryDelays[attempt])
	}
	if !complete && len(errs) > 0 {
		if syntaxErr, ok := allFallbackEligibleUserConfigSyntaxErrs(errs); ok {
			if user, sources, note, ok := fallbackLiveUserConfigSnapshot(paths.UserConfigPath(), syntaxErr); ok {
				if cleanup != nil {
					cleanup()
				}
				packs, notes, problems, complete, cleanup = userScopeSelectedPacksWithNotesFromUser(scoped, user, sources)
				notes = append([]string{note}, notes...)
			}
		}
	}
	return packs, notes, problems, complete, cleanup
}

func userScopeSelectedPacksWithNotesOnce(scoped bool) (packs []*packload.Pack, notes, problems []string, complete bool, cleanup func(), errs []error, retry bool) {
	entries, err := loadPacksDirect(func(string) {})
	if err != nil {
		return nil, nil, []string{"yolo could not read your pack list: " + err.Error()}, false, func() {}, []error{err}, isTransientAuthorityReadErr(err)
	}
	selection := UserScopeSelection()
	packs, notes, problems, complete, cleanup, errs = resolveUserScopeSelectedPacksWithNotes(scoped, entries, selection, func() (*jsonx.OrderedMap, error) {
		return userScopeConfigDirect(true, func(string) {})
	})
	retry = !complete && len(errs) > 0 && allTransientAuthorityReadErrs(errs)
	return packs, notes, problems, complete, cleanup, errs, retry
}

func userScopeSelectedPacksWithNotesFromUser(scoped bool, user *jsonx.OrderedMap, sources *Sources) (packs []*packload.Pack, notes, problems []string, complete bool, cleanup func()) {
	_, _, readable, _ := resolveUserConfigPath(paths.UserConfigPath())
	readable = readable || userLayerIsTOML()
	entries, _ := packEntriesFromUserConfig(user, sources, readable)
	selection := SelectionWithSelectableProfiles(
		func() *jsonx.OrderedMap { return user },
		func(set []*packload.Pack) map[string]string { return ConfigProfileTable(user, set) },
	)
	packs, notes, problems, complete, cleanup, _ = resolveUserScopeSelectedPacksWithNotes(scoped, entries, selection, func() (*jsonx.OrderedMap, error) {
		return user, nil
	})
	return packs, notes, problems, complete, cleanup
}

func resolveUserScopeSelectedPacksWithNotes(scoped bool, entries []PackEntry, selection packload.Selection, getUser func() (*jsonx.OrderedMap, error)) (packs []*packload.Pack, notes, problems []string, complete bool, cleanup func(), errs []error) {
	var temporaryRoots []string
	cleanup = func() {
		for _, root := range temporaryRoots {
			_ = os.RemoveAll(root)
		}
		temporaryRoots = nil
	}
	var workingTreeDir func(PackEntry) (string, error)
	if scoped {
		workingTreeDir = func(entry PackEntry) (string, error) {
			root, err := os.MkdirTemp("", "yolo-selected-packs-")
			if err != nil {
				return "", err
			}
			temporaryRoots = append(temporaryRoots, root)
			return filepath.Join(root, entry.Slug()), nil
		}
	}
	resolved := selectedPackDeclarationsDetailedWithStore(entries, selection, nil, packload.EmbeddedFS(), "", "", workingTreeDir)
	embeddedNames := packload.EmbeddedNames()
	// A remote the store lacks is fetched, here, as a launch would; when any fetch lands the
	// selection is resolved again, so the missing state normally just disappears.
	fetchErrs := map[string]error{}
	fetched := false
	for _, u := range resolved.Unresolved {
		if _, fetchable, ok := skippableMissingPack(u.Entry, u.Err, nil, entries, embeddedNames); ok && fetchable {
			if attempted, ferr := fetchMissingPackNow(u.Entry); attempted {
				if ferr == nil {
					fetched = true
				} else {
					fetchErrs[u.Entry.Name] = ferr
				}
			}
		}
	}
	if fetched {
		cleanup()
		resolved = selectedPackDeclarationsDetailedWithStore(entries, selection, nil, packload.EmbeddedFS(), "", "", workingTreeDir)
	}
	complete = resolved.ClosureErr == nil
	if resolved.ClosureErr != nil {
		problems = append(problems, "pack selection: "+resolved.ClosureErr.Error())
		errs = append(errs, resolved.ClosureErr)
	}
	var skipped []string
	for _, u := range resolved.Unresolved {
		if note, _, ok := skippableMissingPack(u.Entry, u.Err, fetchErrs[u.Entry.Name], entries, embeddedNames); ok {
			notes = append(notes, note)
			skipped = append(skipped, u.Entry.Name)
			continue
		}
		if note, ok := skippableUnreadablePack(u.Entry, u.Err, entries, embeddedNames); ok {
			notes = append(notes, note)
			skipped = append(skipped, u.Entry.Name)
			continue
		}
		complete = false
		problems = append(problems, fmt.Sprintf("pack %s: %v", u.Entry.Name, u.Err))
		if u.Err != nil {
			errs = append(errs, u.Err)
		}
	}
	packs = resolved.Packs()
	if len(skipped) != 0 {
		if user, uerr := getUser(); uerr != nil {
			complete = false
			problems = append(problems, "read the user config: "+uerr.Error())
			errs = append(errs, uerr)
		} else {
			var own map[string]packload.UserProfile
			if raw, present := user.Get("profiles"); present && raw != nil {
				own, _ = checkProfiles(raw)
			}
			if perr := skippedProfileProblem(user, packs, own, skipped); perr != nil {
				complete = false
				problems = append(problems, perr.Error())
				errs = append(errs, perr)
			}
		}
	}
	return packs, notes, problems, complete, cleanup, errs
}

// vanishedLocalPack reports a selected entry whose source is a local directory that does not
// exist, and the path. It is the one failure that PROVES the entry cannot bear on a broker's
// policy: with no directory there is no manifest, so it declares no broker, capability, profile
// or need, and the read is the same as one without the entry (the launch itself would fail on it,
// so no jail runs with a different answer). Everything else is left to fail the read: an
// unreadable or invalid manifest, a remote source that is not cached (it may declare), a
// permission error (the directory may exist), a clone-backed entry, and an entry named like a
// shipped pack, which a present copy would shadow.
func vanishedLocalPack(entry PackEntry, embeddedNames []string) (bool, string) {
	if entry.Embedded() || entry.Local != "" || entry.EmbeddedName != "" {
		return false, ""
	}
	addr, err := packsrc.Parse(entry.Source)
	if entry.AllowDefaultRef {
		addr, err = packsrc.ParsePackAddress(entry.Source)
	}
	if err != nil || !addr.IsLocal() {
		return false, ""
	}
	// A present copy could carry a shipped pack's name (the entry's, its last segment, or its
	// directory's) and shadow it, so a vanished one named like a shipped pack stays a failure.
	for _, name := range []string{entry.Name, path.Base(entry.Name), filepath.Base(addr.Path)} {
		if slices.Contains(embeddedNames, name) {
			return false, ""
		}
	}
	if _, err := os.Stat(addr.Path); errors.Is(err, fs.ErrNotExist) {
		return true, addr.Path
	}
	return false, ""
}
