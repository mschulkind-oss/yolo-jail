package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/dirmap"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// packMap implements `yolo pack map <pack>` (docs/design/agent-directory-map.md §4.2, AM-D9):
// the full read-only evaluated directory map at the current notch, ending with a wipe answer.
// It never opens files, never offers to delete anything, never reads or writes the host seen
// record, and never exits non-zero for a map finding.
func packMap(args []string, out, errw io.Writer) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(errw, "usage: yolo pack map <pack>")
		return 2
	}
	packName := args[0]

	packs, err := loadSelectedPacksForDirMap(errw)
	if err != nil {
		fmt.Fprintf(errw, "yolo pack map: %v\n", err)
		return 1
	}

	foundPack := false
	for _, p := range packs {
		if p.Name == packName {
			foundPack = true
			break
		}
	}
	if !foundPack {
		fmt.Fprintf(errw, "yolo pack map: pack %q is not selected — select it first with `yolo pack add %s`\n", packName, packName)
		return 1
	}

	notch := dirmap.NotchHost
	hostMgmt := ""
	if os.Getenv("YOLO_VERSION") != "" {
		notch = dirmap.NotchJail
	} else {
		hostMgmt = string(config.HostManagementMode())
	}

	decls := dirmap.FromPacks(packs, notch, hostMgmt)
	hasRoot := false
	for _, r := range decls.Roots {
		if r.Pack == packName {
			hasRoot = true
			break
		}
	}
	if !hasRoot {
		for _, c := range decls.RootCollisions {
			for _, pn := range c.Packs {
				if pn == packName {
					hasRoot = true
				}
			}
		}
	}
	if !hasRoot {
		fmt.Fprintf(out, "Pack %q declares no directory map.\n", packName)
		return 0
	}

	home := paths.Home()
	envMap := dirmapEnvFromOS(decls, packs)
	yoloSet := dirmapYoloSetVars(packs, envMap, notch == dirmap.NotchJail)
	rep := dirmap.Evaluate(decls, dirmap.Options{
		Home:        home,
		Env:         envMap,
		YoloSetEnv:  yoloSet,
		FilterPacks: map[string]bool{packName: true},
	})
	fmt.Fprint(out, dirmap.FormatPackMap(rep))
	return 0
}

func loadSelectedPacksForDirMap(errw io.Writer) ([]*packload.Pack, error) {
	entries, err := config.LoadPacks(func(msg string) {
		if errw != nil {
			fmt.Fprintf(errw, "Warning: %s\n", msg)
		}
	})
	if err != nil {
		return nil, err
	}
	var packs []*packload.Pack
	for _, e := range entries {
		p, rerr := resolveConfiguredPackWithSpec(e, hostPackResolveSpec(true))
		if rerr != nil || p == nil {
			continue
		}
		packs = append(packs, p)
	}
	return packs, nil
}

func dirmapEnvFromOS(decls dirmap.Decls, packs []*packload.Pack) map[string]string {
	out := map[string]string{}
	for _, r := range decls.Roots {
		for _, e := range r.Entries {
			for _, v := range e.RelocatedBy {
				if val := os.Getenv(v); val != "" {
					out[v] = val
				}
			}
		}
	}
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, sh := range p.Decl.SessionHomes() {
			if sh.Env != "" {
				if val := os.Getenv(sh.Env); val != "" {
					out[sh.Env] = val
				}
			}
		}
	}
	return out
}

func dirmapYoloSetVars(packs []*packload.Pack, env map[string]string, inJail bool) map[string]bool {
	if !inJail {
		return nil
	}
	out := map[string]bool{}
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, sh := range p.Decl.SessionHomes() {
			if sh.Env != "" && env[sh.Env] != "" {
				out[sh.Env] = true
			}
		}
	}
	return out
}
