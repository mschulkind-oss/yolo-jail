package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func validateReadableProfileSelection(value any) error {
	if value == nil {
		return nil
	}
	if selections, ok := asMap(value); ok {
		for _, receiver := range selections.Keys() {
			selected, _ := selections.Get(receiver)
			if selected == nil {
				continue
			}
			if _, problem := profileSetOf(selected); problem != "" {
				return fmt.Errorf("config.%s.%s: %s", ProfileKey, receiver, problem)
			}
		}
		return nil
	}
	if _, problem := profileSetOf(value); problem != "" {
		return fmt.Errorf("config.%s: %s", ProfileKey, problem)
	}
	return nil
}

// readableBrokerSelection resolves one strict user snapshot to selected broker declarations.
// Filtered roots stay leased through the closure and declaration reads; the returned metadata is detached.
// A selected remote pack the store lacks is fetched in line and read (fetchMissingPackNow); one
// whose artifact stays missing (a failed fetch, a vanished local directory) is left out and named
// in notes (skippableMissingPack); every other failure to resolve a selected pack still fails the
// whole read.
func readableBrokerSelection(user *jsonx.OrderedMap, sources *Sources) ([]string, []ReadableBrokerDeclaration, []ReadablePackDeclaration, []string, error) {
	entries, problems := lowerReadablePackEntriesForLiveBroker(user, sources)
	if len(problems) != 0 {
		return nil, nil, nil, nil, fmt.Errorf("read selected user pack entries: %v", problems)
	}
	entries = appendImplicitPacks(entries)

	var temporaryRoots []string
	defer func() {
		for _, root := range temporaryRoots {
			_ = os.RemoveAll(root)
		}
	}()
	var notes, skipped []string
	embeddedNames := packload.EmbeddedNames()
	skip := func(entry PackEntry, err, fetchErr error) bool {
		note, _, ok := skippableMissingPack(entry, err, fetchErr, entries, embeddedNames)
		if !ok {
			note, ok = skippableUnreadablePack(entry, err, entries, embeddedNames)
		}
		if !ok {
			return false
		}
		if !slices.Contains(notes, note) {
			notes = append(notes, note)
			skipped = append(skipped, entry.Name)
		}
		return true
	}
	resolveOnce := func(entry PackEntry) (*packload.Pack, error) {
		spec := ResolvePackSpec{
			ReadOnlyStore: true,
			WorkingTreeDir: func() (string, error) {
				root, err := paths.MkdirTemp("yolo-readable-broker-pack-")
				if err != nil {
					return "", err
				}
				temporaryRoots = append(temporaryRoots, root)
				return filepath.Join(root, entry.Slug()), nil
			},
		}
		if len(entry.Only) > 0 || len(entry.Exclude) > 0 {
			root, err := paths.MkdirTemp("yolo-readable-broker-pack-")
			if err != nil {
				return nil, err
			}
			temporaryRoots = append(temporaryRoots, root)
			spec.Dest = filepath.Join(root, entry.Slug())
		}
		resolved, err := ResolvePack(entry, spec)
		if err != nil {
			return nil, err
		}
		if resolved.StagedFrom != "" {
			return nil, fmt.Errorf("yolo cannot find the files for pack %s on this machine. Run `yolo pack install` on the host, then run the command again", entry.Name)
		}
		if resolved.Pack == nil || len(resolved.Problems) != 0 {
			return nil, &packDeclarationError{Name: entry.Name, Problems: resolved.Problems}
		}
		return resolved.Pack, nil
	}
	resolve := func(entry PackEntry) (*packload.Pack, error) {
		if skip(entry, nil, nil) {
			return nil, nil
		}
		pack, err := resolveOnce(entry)
		if err == nil {
			return pack, nil
		}
		// A pack the store lacks is fetched, here, as a launch would, and read; the missing state
		// normally just disappears. Only a fetch that fails leaves it skipped, with its error.
		var fetchErr error
		if _, fetchable, ok := skippableMissingPack(entry, err, nil, entries, embeddedNames); ok && fetchable {
			if attempted, ferr := fetchMissingPackNow(entry); attempted {
				if ferr == nil {
					if pack, err = resolveOnce(entry); err == nil {
						return pack, nil
					}
				}
				fetchErr = ferr
			}
		}
		if skip(entry, err, fetchErr) {
			return nil, nil
		}
		return nil, err
	}

	var profileErr, profilesErr, viaErr error
	var userProfiles map[string]packload.UserProfile
	var viaProfiles map[string]packload.UserProfile
	if _, active := user.Get("active_provider"); !active {
		if value, present := user.Get("profiles"); present && value != nil {
			var problems []string
			userProfiles, problems = checkProfiles(value)
			if len(problems) != 0 {
				profilesErr = fmt.Errorf("user profiles: %v", problems)
			}
		}
	}
	selection := packload.Selection{
		UseProfiles: func(selected []*packload.Pack) map[string]string {
			if _, active := user.Get("active_provider"); active {
				profiles, resolved, err := explicitEditViaSelection(user, selected)
				viaProfiles, viaErr = resolved, err
				return profiles
			}
			if raw, present := user.Get(ProfileKey); present {
				if err := validateReadableProfileSelection(raw); err != nil {
					profileErr = err
					return nil
				}
				if _, ok := ProfileSelectionOf(raw); !ok {
					profileErr = fmt.Errorf("config.%s: invalid profile selection", ProfileKey)
					return nil
				}
			}
			return ConfigProfileTable(user, selected)
		},
		UserProfiles: func() (map[string]packload.UserProfile, error) {
			if profileErr != nil {
				return nil, profileErr
			}
			if viaErr != nil {
				return nil, viaErr
			}
			if profilesErr != nil {
				return nil, profilesErr
			}
			if _, active := user.Get("active_provider"); active {
				return clonePackUserProfiles(viaProfiles), nil
			}
			return clonePackUserProfiles(userProfiles), nil
		},
	}
	sel, err := SelectPacks(entries, PackSelectSpec{
		Resolve: resolve,
		Join: func(pack *packload.Pack) (*packload.Pack, error) {
			return resolve(EmbeddedPackEntry(pack.Name))
		},
		FailFast:  true,
		Selection: selection,
	})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if profileErr != nil {
		return nil, nil, nil, nil, profileErr
	}
	if profilesErr != nil {
		return nil, nil, nil, nil, profilesErr
	}
	if viaErr != nil {
		return nil, nil, nil, nil, viaErr
	}
	if !sel.Complete() {
		return nil, nil, nil, nil, fmt.Errorf("selected user pack declarations are incomplete: %v %v", sel.Unresolved, sel.ClosureErr)
	}

	packs := sel.Packs()
	if err := skippedProfileProblem(user, packs, userProfiles, skipped); err != nil {
		return nil, nil, nil, nil, err
	}
	selected := make([]string, 0, len(packs))
	for _, pack := range packs {
		if pack == nil || pack.Name == "" {
			return nil, nil, nil, nil, fmt.Errorf("selected user pack declaration has no identity")
		}
		selected = append(selected, pack.Name)
	}
	declarations, settings, err := ReadableDeclarationsForPacks(packs)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return selected, declarations, settings, notes, nil
}
