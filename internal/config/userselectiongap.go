package config

import (
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// UserScopeSelectionGap says, in one sentence with its next step, why the user's pack selection
// does not resolve completely: the first entry that does not (an unfetched remote, a vanished
// local directory, a declaration that does not read) with its own error, or the selection
// closure's refusal. It reads and never fetches, so it can name the gap without changing it. ""
// means the selection resolves.
func UserScopeSelectionGap() string {
	entries, err := LoadPacks(func(string) {})
	if err != nil {
		return "yolo cannot read your packs list (" + oneLineErr(err) + "). Run `yolo config check` and fix what it names."
	}
	resolved := SelectedPackDeclarationsDetailed(entries, UserScopeSelection(), nil, packload.EmbeddedFS())
	embeddedNames := packload.EmbeddedNames()
	if len(resolved.Unresolved) > 0 {
		u := resolved.Unresolved[0]
		reason := "yolo cannot read its manifest: " + oneLineErr(u.Err)
		next := "Check it with `yolo pack ls`, or run `yolo pack remove " + u.Entry.Name + "` to drop it."
		if missing, source := vanishedLocalPack(u.Entry, embeddedNames); missing {
			reason = "its folder " + source + " does not exist"
			next = "Restore that folder, or run `yolo pack remove " + u.Entry.Name + "` to drop the pack."
		} else if _, fetchable, ok := skippableMissingPack(u.Entry, u.Err, nil, entries, embeddedNames); ok && fetchable {
			reason = "it has not been fetched into the pack store yet"
			next = "Fetch it with `yolo pack install` on the host, then launch again."
		}
		return "yolo did not read the selected pack " + u.Entry.Name + " (" + reason + "). " + next
	}
	if resolved.ClosureErr != nil {
		return "yolo cannot finish selecting your packs (" + oneLineErr(resolved.ClosureErr) + "). Fix what that says, then launch again."
	}
	return ""
}
