package packdecl

import (
	"fmt"

	"github.com/mschulkind-oss/yolo-jail/internal/buildcache"
)

const (
	// MaxBuildCaches is the maximum number of build_caches entries per contribution.
	MaxBuildCaches = 8
	// MaxRestoreKeys is the maximum number of restore_keys entries per build_caches entry.
	MaxRestoreKeys = 8
	// MaxBuildCachePaths is the maximum number of paths entries per build_caches entry.
	MaxBuildCachePaths = 32
)

// BuildCache declares one host-side CircleCI-style keyed directory snapshot for a buildable
// program or files contribution.
type BuildCache struct {
	Key         string   `json:"key"`
	RestoreKeys []string `json:"restore_keys,omitempty"`
	Paths       []string `json:"paths"`
}

// CloneBuildCaches returns a deep copy of in, or nil when in is empty.
func CloneBuildCaches(in []BuildCache) []BuildCache {
	if len(in) == 0 {
		return nil
	}
	out := make([]BuildCache, len(in))
	for i, bc := range in {
		out[i] = BuildCache{
			Key:         bc.Key,
			RestoreKeys: append([]string(nil), bc.RestoreKeys...),
			Paths:       append([]string(nil), bc.Paths...),
		}
	}
	return out
}

func buildCachesProblems(label string, c Contribution) []string {
	if c.BuildCaches == nil {
		return nil
	}
	if c.Build == "" {
		return []string{fmt.Sprintf("%s: \"build_caches\" requires \"build\" — only contributions that run a build command can restore or save build caches", label)}
	}
	if len(c.BuildCaches) == 0 {
		return []string{fmt.Sprintf("%s.build_caches: must contain 1 to %d entries when present", label, MaxBuildCaches)}
	}
	var problems []string
	if len(c.BuildCaches) > MaxBuildCaches {
		problems = append(problems, fmt.Sprintf("%s.build_caches: has %d entries; maximum is %d", label, len(c.BuildCaches), MaxBuildCaches))
	}
	seenPaths := make(map[string]int)
	for i, entry := range c.BuildCaches {
		entryLabel := fmt.Sprintf("%s.build_caches[%d]", label, i)
		if entry.Key == "" {
			problems = append(problems, entryLabel+".key: must not be empty")
		} else if err := buildcache.ValidateTemplate(entry.Key); err != nil {
			problems = append(problems, fmt.Sprintf("%s.key: %v", entryLabel, err))
		}
		if len(entry.RestoreKeys) > MaxRestoreKeys {
			problems = append(problems, fmt.Sprintf("%s.restore_keys: has %d entries; maximum is %d", entryLabel, len(entry.RestoreKeys), MaxRestoreKeys))
		}
		seenRestore := make(map[string]struct{}, len(entry.RestoreKeys))
		for j, rk := range entry.RestoreKeys {
			if rk == "" {
				problems = append(problems, fmt.Sprintf("%s.restore_keys[%d]: must not be empty", entryLabel, j))
				continue
			}
			if _, dup := seenRestore[rk]; dup {
				problems = append(problems, fmt.Sprintf("%s.restore_keys[%d]: duplicate restore_key %q", entryLabel, j, rk))
			}
			seenRestore[rk] = struct{}{}
			if err := buildcache.ValidateTemplate(rk); err != nil {
				problems = append(problems, fmt.Sprintf("%s.restore_keys[%d]: %v", entryLabel, j, err))
			}
		}
		if len(entry.Paths) == 0 {
			problems = append(problems, entryLabel+".paths: must contain 1 to 32 entries")
		} else if len(entry.Paths) > MaxBuildCachePaths {
			problems = append(problems, fmt.Sprintf("%s.paths: has %d entries; maximum is %d", entryLabel, len(entry.Paths), MaxBuildCachePaths))
		}
		for j, p := range entry.Paths {
			if p == "" {
				problems = append(problems, fmt.Sprintf("%s.paths[%d]: must not be empty", entryLabel, j))
				continue
			}
			if prev, dup := seenPaths[p]; dup {
				if prev == i {
					problems = append(problems, fmt.Sprintf("%s.paths[%d]: duplicate path %q", entryLabel, j, p))
				} else {
					problems = append(problems, fmt.Sprintf("%s.paths[%d]: duplicate path %q (already declared in build_caches[%d])", entryLabel, j, p, prev))
				}
			} else {
				seenPaths[p] = i
			}
			if err := buildcache.ValidatePath(p); err != nil {
				problems = append(problems, fmt.Sprintf("%s.paths[%d] %q: %v", entryLabel, j, p, err))
			}
		}
	}
	return problems
}
