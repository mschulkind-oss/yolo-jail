package macosuser

import (
	"path/filepath"
	"sort"
)

// stageTapProgramsCommands returns the host stage commands that copy each admitted Homebrew tap
// program binary into dstDir with mode 0555 (docs/reference/private-tap-programs.md PT-D5).
func stageTapProgramsCommands(dstDir string, programs map[string]string) [][]string {
	if dstDir == "" || len(programs) == 0 {
		return nil
	}
	bins := make([]string, 0, len(programs))
	for bin := range programs {
		bins = append(bins, bin)
	}
	sort.Strings(bins)

	cmds := [][]string{
		{rmBin, "-rf", dstDir},
		{mkdirBin, "-p", dstDir},
	}
	for _, bin := range bins {
		src := programs[bin]
		if src == "" {
			continue
		}
		dst := filepath.Join(dstDir, bin)
		cmds = append(cmds,
			[]string{cpBin, src, dst},
			[]string{chmodBin, "0555", dst},
		)
	}
	cmds = append(cmds, []string{chmodBin, "0555", dstDir})
	return cmds
}
