package entrypoint

import (
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"strings"
)

// Helpers with no production caller, kept for tests only.

// sourceAgentLauncherSegments renders the source launcher for one program a fork builds, split at
// every exec-prefix position (npmAgentLauncherSegments' reason: a declared node_floor that nothing
// meets at generation is joined in by the provisioning stage). keyDir is forkKeyDir.
func sourceAgentLauncherSegments(inst *packdecl.Install, d ForkDelivery, stampDir, keyDir, receiptsPath,
	capturesPath string, updates bool, servers launcherServers, flags *packload.LaunchInjection) []string {
	return sourceAgentLauncherSegmentsWithTmpdir(inst, d, stampDir, keyDir, receiptsPath,
		capturesPath, updates, servers, flags, "", false, "")
}

// npmAgentLauncher renders the npm lazy-install launcher for one `program via npm`
// contribution.
//
// The declared package string is split here rather than in the shell, because the template
// needs both halves in DIFFERENT places (see npmspec.go): the name indexes node_modules
// and is the only thing `npm view` accepts, while the install spec is the name plus
// whatever selector the pack asked for. Splitting it in bash would mean re-deriving npm's
// scoped-package rule in a launcher that has to keep working when the pack author gets it
// slightly wrong.
//
// EVERY VALUE IS shquote'd — see the splice contract on npmLauncherTemplate. `flags` takes
// Join rather than Quote because it is a LIST that must reach npm as several argv words;
// Join quotes each word and leaves only the separating spaces splittable, which is the one
// place in these templates where word splitting is intended rather than tolerated. The
// trailing space is the template's, not the value's: the sentinel is glued to
// `--prefer-online`, so an empty list must render nothing at all.
//
// __YOLO_PINNED__ IS THE ONE QUOTING CALL NO TEST CAN KILL, and that is a property of the
// value rather than a gap: `pinned` is the string "0" or "1", decided three lines up from a
// bool, so Quote is the identity on every input it can ever receive. It is quoted anyway so
// the contract has no exemptions for a reader to memorize; a mutation run will report it as
// a survivor, and that report is correct.
//
// pack is the name of the pack that declares inst, which the launcher's line for an install that
// lands nowhere names (packOwnerLine).
func npmAgentLauncher(pack string, inst *packdecl.Install, stampDir, receiptsPath string,
	updates bool, servers launcherServers, flags *packload.LaunchInjection) string {
	return strings.Join(npmAgentLauncherSegments(pack, inst, stampDir, receiptsPath, updates, servers, flags),
		nodeExecPrefix(inst.NodeFloor))
}

// npmAgentLauncherSegments is npmAgentLauncher split at every place the exec prefix goes, so
// joining the segments with a prefix IS the launcher rendered with it, byte for byte. It exists
// for AR-L5 (docs/reference/agent-program-runtimes.md): a launcher whose declared floor resolved to
// nothing at generation keeps these segments (writeFloorPending), and the provisioning stage joins
// them with the interpreter it has just installed (RegenerateFloorLaunchers), so every other byte
// of the regenerated launcher is the one the boot rendered.
//
// The split point is a token no value can hold: random per render, so a pack value that happens
// to spell the template's sentinel cannot become a place the interpreter is spliced.
func npmAgentLauncherSegments(pack string, inst *packdecl.Install, stampDir, receiptsPath string,
	updates bool, servers launcherServers, flags *packload.LaunchInjection, prepared ...func(string) string) []string {
	return npmAgentLauncherSegmentsWithTmpdir(pack, inst, stampDir, receiptsPath, updates, servers, flags, "", false, "", prepared...)
}

func ensureGraphicsTreesWithRename(targets []graphicsTreeTarget, rename func(string, string) error) (created []graphicsRollbackTree, preserved map[string]bool, err error) {
	ops := systemGraphicsFSOps()
	ops.rename = rename
	return ensureGraphicsTreesWithOps(targets, ops)
}

// pathBytes sums the regular-file bytes under path: st_size for a file, a recursive walk for
// a directory, zero for a symlink or anything else.
//
// SYMLINKS ARE NOT FOLLOWED, in the walk or at the root. A global-bin symlink into a package
// would otherwise count that package's bytes a second time, and a link out of the home would
// count a file this act is not going to remove.
func pathBytes(path string) int64 { return pathBytesIn(hostOrphanFS{}, path) }
