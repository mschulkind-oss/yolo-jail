package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/assetcatalog"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const catalogUsage = `Usage: yolo catalog <publish|rollback|list|pin|unpin|unrequest> [args]

Manage published asset catalogs: immutable generation publishing, atomic
` + "`current`" + ` activation and rollback, foreground session version pinning, and
workspace catalog request removal.

Subcommands:
  publish <catalog> <generation> --from <dir>
                           Publish files from <dir> as a new immutable generation
                           and atomically flip ` + "`current`" + ` to it.
  rollback <catalog> [<generation>]
                           Atomically roll ` + "`current`" + ` back to <generation>, or to
                           the previous generation in history when omitted.
  list [<catalog>]         List published catalogs, or all generations of <catalog>
                           with ` + "`current`" + ` and protected session-pin markers.
  pin <catalog> --session <id> [--dest <path>]
                           Pin foreground session <id> to <catalog>'s current
                           generation (or return its existing pinned generation).
  unpin --session <id>     Release foreground session <id>'s catalog pins.
  unrequest <catalog> [--project|--local|--file <path>] [--dry-run]
                           Remove [requests.catalogs.<catalog>] from the workspace
                           config file without touching sibling requests or host grants.

Flags:
  --from <dir>             Source directory of assets for publish.
  --session <id>           Foreground session ID for pin/unpin.
  --dest <path>            Container mount destination for pin (default under /run/yolo/asset-catalogs).
  --store <dir>            Override the asset catalog store root.
  --pins-dir <dir>         Override the session pins state directory.
  --workspace <dir>        Override the workspace directory for unrequest.
  --project                Target the workspace project file (yolo-jail.toml).
  --local                  Target the workspace local file (yolo-jail.local.toml).
  --file <path>            Target an explicit workspace config file.
  --dry-run                Preview unrequest without modifying the file.
  --format <fmt>           Output format: text (default) or json.
  --json                   Shorthand for --format json.
  -h, --help               Show this help.

Effects:
  publish, rollback, pin, and unpin mutate only yolo's asset-catalog and pin
  stores; unrequest edits only the targeted workspace config file. list is read-only.

Examples:
  yolo catalog list
  yolo catalog publish weights v1 --from ./weights-v1
  yolo catalog rollback weights
  yolo catalog pin weights --session fg-1
  yolo catalog unpin --session fg-1
  yolo catalog unrequest weights`

type catalogEnv struct {
	storeRoot string
	pinsDir   string
	workspace string
	now       func() time.Time
}

func runCatalog(args []string) int {
	if answerHelp("catalog", args, os.Stdout) {
		return 0
	}
	return catalogMain(args, catalogEnv{
		storeRoot: paths.AssetCatalogsDir(),
		pinsDir:   paths.AssetCatalogPinsDir(),
		workspace: configEditWorkspace(),
		now:       time.Now,
	}, os.Stdout, os.Stderr)
}

func catalogMain(args []string, env catalogEnv, out, errw io.Writer) int {
	rest := args
	if len(rest) > 0 && rest[0] == "catalog" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		fmt.Fprintf(errw, "yolo catalog: name a subcommand: publish, rollback, list, pin, unpin, or unrequest.\n\n%s\n", catalogUsage)
		return 2
	}
	verb, rest := rest[0], rest[1:]
	switch verb {
	case "publish":
		return catalogPublish(rest, env, out, errw)
	case "rollback":
		return catalogRollback(rest, env, out, errw)
	case "list":
		return catalogList(rest, env, out, errw)
	case "pin":
		return catalogPin(rest, env, out, errw)
	case "unpin":
		return catalogUnpin(rest, env, out, errw)
	case "unrequest":
		return catalogUnrequest(rest, env, out, errw)
	default:
		fmt.Fprintf(errw, "yolo catalog: unknown subcommand %q (expected publish, rollback, list, pin, unpin, or unrequest).\n", verb)
		return 2
	}
}

type catalogCommonFlags struct {
	storeRoot string
	pinsDir   string
	format    string
}

func parseCatalogCommonFlag(args []string, i int, cf *catalogCommonFlags, verb string, errw io.Writer) (consumed int, handled bool, code int) {
	a := args[i]
	switch {
	case a == "--store":
		if i+1 >= len(args) {
			fmt.Fprintf(errw, "yolo catalog %s: --store needs a directory path.\n", verb)
			return 0, true, 2
		}
		cf.storeRoot = args[i+1]
		return 1, true, 0
	case strings.HasPrefix(a, "--store="):
		cf.storeRoot = strings.TrimPrefix(a, "--store=")
		return 0, true, 0
	case a == "--pins-dir":
		if i+1 >= len(args) {
			fmt.Fprintf(errw, "yolo catalog %s: --pins-dir needs a directory path.\n", verb)
			return 0, true, 2
		}
		cf.pinsDir = args[i+1]
		return 1, true, 0
	case strings.HasPrefix(a, "--pins-dir="):
		cf.pinsDir = strings.TrimPrefix(a, "--pins-dir=")
		return 0, true, 0
	case a == "--json":
		cf.format = outfmt.JSON
		return 0, true, 0
	case a == "--format":
		if i+1 >= len(args) {
			fmt.Fprintf(errw, "yolo catalog %s: --format needs text or json.\n", verb)
			return 0, true, 2
		}
		f := args[i+1]
		if !outfmt.Valid(f) {
			fmt.Fprintf(errw, "yolo catalog %s: unknown format %q (expected text or json)\n", verb, f)
			return 0, true, 2
		}
		cf.format = f
		return 1, true, 0
	case strings.HasPrefix(a, "--format="):
		f := strings.TrimPrefix(a, "--format=")
		if !outfmt.Valid(f) {
			fmt.Fprintf(errw, "yolo catalog %s: unknown format %q (expected text or json)\n", verb, f)
			return 0, true, 2
		}
		cf.format = f
		return 0, true, 0
	}
	return 0, false, 0
}

func newCatalogStore(env catalogEnv, cf catalogCommonFlags) *assetcatalog.Store {
	root := cf.storeRoot
	if root == "" {
		root = env.storeRoot
	}
	s := assetcatalog.NewStore(root)
	if env.now != nil {
		s.Now = env.now
	}
	return s
}

func newCatalogPins(env catalogEnv, cf catalogCommonFlags) *assetcatalog.SessionPins {
	dir := cf.pinsDir
	if dir == "" {
		dir = env.pinsDir
	}
	return assetcatalog.NewSessionPins(dir)
}

func writeCatalogJSON(out io.Writer, v any) int {
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return 1
	}
	return 0
}

func catalogPublish(args []string, env catalogEnv, out, errw io.Writer) int {
	var cf catalogCommonFlags
	var fromDir string
	var pos []string
	for i := 0; i < len(args); i++ {
		if n, ok, code := parseCatalogCommonFlag(args, i, &cf, "publish", errw); ok {
			if code != 0 {
				return code
			}
			i += n
			continue
		}
		a := args[i]
		switch {
		case a == "--from":
			if i+1 >= len(args) {
				fmt.Fprintln(errw, "yolo catalog publish: --from needs a directory path.")
				return 2
			}
			fromDir = args[i+1]
			i++
		case strings.HasPrefix(a, "--from="):
			fromDir = strings.TrimPrefix(a, "--from=")
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(errw, "yolo catalog publish: unknown flag %q\n", a)
			return 2
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) != 2 || strings.TrimSpace(fromDir) == "" {
		fmt.Fprintln(errw, "yolo catalog publish: usage: yolo catalog publish <catalog> <generation> --from <dir>")
		return 2
	}
	catalogName, genID := pos[0], pos[1]
	assets, err := collectCatalogAssets(fromDir)
	if err != nil {
		fmt.Fprintf(errw, "yolo catalog publish: %v\n", err)
		return 1
	}
	store := newCatalogStore(env, cf)
	gen, err := store.Publish(catalogName, genID, assets)
	if err != nil {
		fmt.Fprintf(errw, "yolo catalog publish: %v\n", err)
		return 1
	}
	if cf.format == outfmt.JSON {
		return writeCatalogJSON(out, gen)
	}
	fmt.Fprintf(out, "Published %s/%s (%d assets) -> %s\n", gen.Catalog, gen.ID, len(gen.Manifest.Assets), gen.Dir)
	return 0
}

func collectCatalogAssets(fromDir string) (map[string][]byte, error) {
	info, err := os.Stat(fromDir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%q is not a directory", fromDir)
	}
	assets := map[string][]byte{}
	err = filepath.WalkDir(fromDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == fromDir {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink %q in catalog source directory", p)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("refusing non-regular file %q in catalog source directory", p)
		}
		rel, err := filepath.Rel(fromDir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		assets[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		return nil, err
	}
	return assets, nil
}

func catalogRollback(args []string, env catalogEnv, out, errw io.Writer) int {
	var cf catalogCommonFlags
	var pos []string
	for i := 0; i < len(args); i++ {
		if n, ok, code := parseCatalogCommonFlag(args, i, &cf, "rollback", errw); ok {
			if code != 0 {
				return code
			}
			i += n
			continue
		}
		if strings.HasPrefix(args[i], "-") {
			fmt.Fprintf(errw, "yolo catalog rollback: unknown flag %q\n", args[i])
			return 2
		}
		pos = append(pos, args[i])
	}
	if len(pos) < 1 || len(pos) > 2 {
		fmt.Fprintln(errw, "yolo catalog rollback: usage: yolo catalog rollback <catalog> [<generation>]")
		return 2
	}
	catalogName := pos[0]
	target := ""
	if len(pos) == 2 {
		target = pos[1]
	}
	store := newCatalogStore(env, cf)
	gen, err := store.Rollback(catalogName, target)
	if err != nil {
		fmt.Fprintf(errw, "yolo catalog rollback: %v\n", err)
		return 1
	}
	if cf.format == outfmt.JSON {
		return writeCatalogJSON(out, gen)
	}
	fmt.Fprintf(out, "Rolled back %s current -> %s (%s)\n", gen.Catalog, gen.ID, gen.Dir)
	return 0
}

type catalogListEntry struct {
	Catalog     string   `json:"catalog"`
	Current     string   `json:"current,omitempty"`
	Generations []string `json:"generations"`
	Protected   []string `json:"protected,omitempty"`
}

func catalogList(args []string, env catalogEnv, out, errw io.Writer) int {
	var cf catalogCommonFlags
	var pos []string
	for i := 0; i < len(args); i++ {
		if n, ok, code := parseCatalogCommonFlag(args, i, &cf, "list", errw); ok {
			if code != 0 {
				return code
			}
			i += n
			continue
		}
		if strings.HasPrefix(args[i], "-") {
			fmt.Fprintf(errw, "yolo catalog list: unknown flag %q\n", args[i])
			return 2
		}
		pos = append(pos, args[i])
	}
	if len(pos) > 1 {
		fmt.Fprintln(errw, "yolo catalog list: usage: yolo catalog list [<catalog>]")
		return 2
	}
	store := newCatalogStore(env, cf)
	pins := newCatalogPins(env, cf)

	var names []string
	if len(pos) == 1 {
		names = []string{pos[0]}
	} else {
		entries, err := os.ReadDir(store.Root)
		if err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(errw, "yolo catalog list: %v\n", err)
			return 1
		}
		for _, e := range entries {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
	}

	var list []catalogListEntry
	for _, name := range names {
		gens, err := store.ListGenerations(name)
		if err != nil {
			fmt.Fprintf(errw, "yolo catalog list: %v\n", err)
			return 1
		}
		var currentID string
		if cur, err := store.ResolveCurrent(name); err == nil {
			currentID = cur.ID
		}
		protMap, err := pins.ProtectedGenerations(store, name)
		if err != nil {
			fmt.Fprintf(errw, "yolo catalog list: %v\n", err)
			return 1
		}
		var prot []string
		for id := range protMap {
			prot = append(prot, id)
		}
		sort.Strings(prot)
		list = append(list, catalogListEntry{
			Catalog:     name,
			Current:     currentID,
			Generations: gens,
			Protected:   prot,
		})
	}

	if cf.format == outfmt.JSON {
		if len(pos) == 1 && len(list) == 1 {
			return writeCatalogJSON(out, list[0])
		}
		if list == nil {
			list = []catalogListEntry{}
		}
		return writeCatalogJSON(out, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(out, "No published asset catalogs.")
		return 0
	}
	for _, entry := range list {
		curLabel := entry.Current
		if curLabel == "" {
			curLabel = "(none)"
		}
		fmt.Fprintf(out, "%s: current=%s generations=%s\n", entry.Catalog, curLabel, strings.Join(entry.Generations, ", "))
	}
	return 0
}

func catalogPin(args []string, env catalogEnv, out, errw io.Writer) int {
	var cf catalogCommonFlags
	var sessionID, dest string
	var pos []string
	for i := 0; i < len(args); i++ {
		if n, ok, code := parseCatalogCommonFlag(args, i, &cf, "pin", errw); ok {
			if code != 0 {
				return code
			}
			i += n
			continue
		}
		a := args[i]
		switch {
		case a == "--session":
			if i+1 >= len(args) {
				fmt.Fprintln(errw, "yolo catalog pin: --session needs a session ID.")
				return 2
			}
			sessionID = args[i+1]
			i++
		case strings.HasPrefix(a, "--session="):
			sessionID = strings.TrimPrefix(a, "--session=")
		case a == "--dest":
			if i+1 >= len(args) {
				fmt.Fprintln(errw, "yolo catalog pin: --dest needs an absolute container path.")
				return 2
			}
			dest = args[i+1]
			i++
		case strings.HasPrefix(a, "--dest="):
			dest = strings.TrimPrefix(a, "--dest=")
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(errw, "yolo catalog pin: unknown flag %q\n", a)
			return 2
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) != 1 || strings.TrimSpace(sessionID) == "" {
		fmt.Fprintln(errw, "yolo catalog pin: usage: yolo catalog pin <catalog> --session <id> [--dest <path>]")
		return 2
	}
	store := newCatalogStore(env, cf)
	pins := newCatalogPins(env, cf)
	del, err := pins.PinForeground(store, pos[0], sessionID, dest)
	if err != nil {
		fmt.Fprintf(errw, "yolo catalog pin: %v\n", err)
		return 1
	}
	if cf.format == outfmt.JSON {
		return writeCatalogJSON(out, del)
	}
	fmt.Fprintf(out, "Pinned %s for session %s -> %s (%s -> %s:ro)\n", del.Catalog, sessionID, del.GenerationID, del.HostDir, del.ContainerDest)
	return 0
}

func catalogUnpin(args []string, env catalogEnv, out, errw io.Writer) int {
	var cf catalogCommonFlags
	var sessionID string
	for i := 0; i < len(args); i++ {
		if n, ok, code := parseCatalogCommonFlag(args, i, &cf, "unpin", errw); ok {
			if code != 0 {
				return code
			}
			i += n
			continue
		}
		a := args[i]
		switch {
		case a == "--session":
			if i+1 >= len(args) {
				fmt.Fprintln(errw, "yolo catalog unpin: --session needs a session ID.")
				return 2
			}
			sessionID = args[i+1]
			i++
		case strings.HasPrefix(a, "--session="):
			sessionID = strings.TrimPrefix(a, "--session=")
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(errw, "yolo catalog unpin: unknown flag %q\n", a)
			return 2
		default:
			fmt.Fprintf(errw, "yolo catalog unpin: unexpected argument %q\n", a)
			return 2
		}
	}
	if strings.TrimSpace(sessionID) == "" {
		fmt.Fprintln(errw, "yolo catalog unpin: usage: yolo catalog unpin --session <id>")
		return 2
	}
	pins := newCatalogPins(env, cf)
	if err := pins.ReleaseSession(sessionID); err != nil {
		fmt.Fprintf(errw, "yolo catalog unpin: %v\n", err)
		return 1
	}
	if cf.format == outfmt.JSON {
		return writeCatalogJSON(out, map[string]any{"session": sessionID, "released": true})
	}
	fmt.Fprintf(out, "Unpinned session %s\n", sessionID)
	return 0
}

func catalogUnrequest(args []string, env catalogEnv, out, errw io.Writer) int {
	var cf catalogCommonFlags
	choice := config.EditTargetChoice{Kind: config.EditTargetAutomatic}
	workspace := env.workspace
	dryRun := false
	var pos []string
	for i := 0; i < len(args); i++ {
		if n, ok, code := parseCatalogCommonFlag(args, i, &cf, "unrequest", errw); ok {
			if code != 0 {
				return code
			}
			i += n
			continue
		}
		a := args[i]
		switch {
		case a == "--user":
			fmt.Fprintln(errw, "yolo catalog unrequest: workspace catalog requests live only in workspace config files (--project or --local), never --user.")
			return 2
		case a == "--project":
			if choice.Kind != config.EditTargetAutomatic {
				fmt.Fprintln(errw, "yolo catalog unrequest: choose only one of --project, --local, or --file.")
				return 2
			}
			choice.Kind = config.EditTargetProject
		case a == "--local":
			if choice.Kind != config.EditTargetAutomatic {
				fmt.Fprintln(errw, "yolo catalog unrequest: choose only one of --project, --local, or --file.")
				return 2
			}
			choice.Kind = config.EditTargetLocal
		case a == "--file":
			if choice.Kind != config.EditTargetAutomatic || i+1 >= len(args) {
				fmt.Fprintln(errw, "yolo catalog unrequest: --file takes one path and cannot be combined with --project or --local.")
				return 2
			}
			choice = config.EditTargetChoice{Kind: config.EditTargetFile, File: args[i+1]}
			i++
		case strings.HasPrefix(a, "--file="):
			if choice.Kind != config.EditTargetAutomatic {
				fmt.Fprintln(errw, "yolo catalog unrequest: --file cannot be combined with --project or --local.")
				return 2
			}
			choice = config.EditTargetChoice{Kind: config.EditTargetFile, File: strings.TrimPrefix(a, "--file=")}
		case a == "--workspace":
			if i+1 >= len(args) {
				fmt.Fprintln(errw, "yolo catalog unrequest: --workspace needs a directory path.")
				return 2
			}
			workspace = args[i+1]
			i++
		case strings.HasPrefix(a, "--workspace="):
			workspace = strings.TrimPrefix(a, "--workspace=")
		case a == "--dry-run":
			dryRun = true
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(errw, "yolo catalog unrequest: unknown flag %q\n", a)
			return 2
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) != 1 {
		fmt.Fprintln(errw, "yolo catalog unrequest: usage: yolo catalog unrequest <catalog> [--project|--local|--file <path>] [--dry-run]")
		return 2
	}
	catalogName := pos[0]

	targetFile, err := resolveWorkspaceCatalogRequestFile(workspace, catalogName, choice)
	if err != nil {
		fmt.Fprintf(errw, "yolo catalog unrequest: %v\n", err)
		return 1
	}
	if targetFile == "" {
		if cf.format == outfmt.JSON {
			return writeCatalogJSON(out, map[string]any{"catalog": catalogName, "changed": false})
		}
		fmt.Fprintf(out, "No workspace request for catalog %q; nothing was written.\n", catalogName)
		return 0
	}

	if dryRun {
		present, err := workspaceFileHasCatalogRequest(targetFile, catalogName)
		if err != nil {
			fmt.Fprintf(errw, "yolo catalog unrequest: %v\n", err)
			return 1
		}
		if cf.format == outfmt.JSON {
			return writeCatalogJSON(out, map[string]any{"catalog": catalogName, "file": targetFile, "would_change": present, "dry_run": true})
		}
		if present {
			fmt.Fprintf(out, "Dry run; would remove [requests.catalogs.%s] from %s.\n", catalogName, targetFile)
		} else {
			fmt.Fprintf(out, "Dry run; no [requests.catalogs.%s] in %s.\n", catalogName, targetFile)
		}
		return 0
	}

	changed, err := assetcatalog.RemoveWorkspaceRequest(targetFile, catalogName)
	if err != nil {
		fmt.Fprintf(errw, "yolo catalog unrequest: %v\n", err)
		return 1
	}
	if cf.format == outfmt.JSON {
		return writeCatalogJSON(out, map[string]any{"catalog": catalogName, "file": targetFile, "changed": changed})
	}
	if !changed {
		fmt.Fprintf(out, "No [requests.catalogs.%s] in %s; nothing was written.\n", catalogName, targetFile)
		return 0
	}
	fmt.Fprintf(out, "Removed [requests.catalogs.%s] from %s.\n", catalogName, targetFile)
	return 0
}

func resolveWorkspaceCatalogRequestFile(workspace string, catalogName string, choice config.EditTargetChoice) (string, error) {
	switch choice.Kind {
	case config.EditTargetFile:
		return choice.File, nil
	case config.EditTargetLocal:
		if workspace == "" {
			return "", fmt.Errorf("no workspace directory resolved")
		}
		return filepath.Join(workspace, paths.WorkspaceLocalConfigTOMLName), nil
	case config.EditTargetProject:
		if workspace == "" {
			return "", fmt.Errorf("no workspace directory resolved")
		}
		return filepath.Join(workspace, paths.WorkspaceConfigTOMLName), nil
	default:
		if workspace == "" {
			return "", nil
		}
		for _, name := range []string{paths.WorkspaceLocalConfigTOMLName, paths.WorkspaceConfigTOMLName} {
			cand := filepath.Join(workspace, name)
			ok, err := workspaceFileHasCatalogRequest(cand, catalogName)
			if err != nil {
				return "", err
			}
			if ok {
				return cand, nil
			}
		}
		return "", nil
	}
}

func workspaceFileHasCatalogRequest(path, catalogName string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	doc, err := configdoc.Parse(data, configdoc.TOML)
	if err != nil {
		return false, fmt.Errorf("parse %s: %w", path, err)
	}
	reqsRaw, ok := doc.Values.Get("requests")
	if !ok {
		return false, nil
	}
	reqs, ok := reqsRaw.(*jsonx.OrderedMap)
	if !ok {
		return false, nil
	}
	catsRaw, ok := reqs.Get("catalogs")
	if !ok {
		return false, nil
	}
	cats, ok := catsRaw.(*jsonx.OrderedMap)
	if !ok {
		return false, nil
	}
	_, has := cats.Get(catalogName)
	return has, nil
}
