package run

import (
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

// sharedArtifactsPlan describes the host-owned, read-only shared data artifact
// mount and loopback-TLS endpoint delivered into a jail (OQ-SDA1, SDA-D3).
type sharedArtifactsPlan struct {
	Active       bool
	DefaultRoot  string
	FastRoot     string
	ColdRoot     string
	MountTarget  string
	EndpointFile string
}

func hasConfiguredSharedArtifacts(cfg *jsonx.OrderedMap) bool {
	if cfg == nil {
		return false
	}
	if cats, err := config.LoadArtifactCatalogs(cfg); err == nil && len(cats) > 0 {
		return true
	}
	if arts, err := config.LoadArtifacts(cfg); err == nil && len(arts) > 0 {
		return true
	}
	return false
}

// planSharedArtifacts plans the read-only shared artifact mount when
// [[artifacts]] or [[artifact_catalogs]] are configured. The tier roots come from the user's
// [storage] table (config.LoadSharedArtifactTiers); a tier config that does not read leaves the
// plan's extra tiers unset, so the default root still mounts.
func planSharedArtifacts(cfg *jsonx.OrderedMap, defaultRoot string) sharedArtifactsPlan {
	if !hasConfiguredSharedArtifacts(cfg) {
		return sharedArtifactsPlan{}
	}
	tiers, err := config.LoadSharedArtifactTiers(nil)
	if err != nil {
		tiers = sharedartifacts.TierConfig{DefaultRoot: paths.SharedArtifactsDir()}
	}
	root := strings.TrimSpace(defaultRoot)
	if root == "" {
		root = tiers.DefaultRoot
	}
	if root == "" {
		root = paths.SharedArtifactsDir()
	}
	return sharedArtifactsPlan{
		Active:       true,
		DefaultRoot:  root,
		FastRoot:     tiers.FastRoot,
		ColdRoot:     tiers.ColdRoot,
		MountTarget:  paths.JailSharedArtifactsDir,
		EndpointFile: filepath.Join(paths.JailHostServicesDir, sharedartifacts.BrokerName+paths.ServiceEndpointExt),
	}
}

// SharedArtifactReadPaths are the host tier roots a macOS-user session of cfg may read (the
// Seatbelt grant, OQ-SDA1); nil when no artifacts are configured.
func SharedArtifactReadPaths(cfg *jsonx.OrderedMap) []string {
	return planSharedArtifacts(cfg, "").seatbeltReadPaths()
}

// releaseSharedArtifactPins drops every artifact pin the jail cname holds, when the jail exits, so
// the store may evict what only it was keeping. Nothing held is not an error.
func releaseSharedArtifactPins(cname string) error {
	if strings.TrimSpace(cname) == "" {
		return nil
	}
	tiers, err := config.LoadSharedArtifactTiers(nil)
	if err != nil {
		return err
	}
	return sharedartifacts.NewStore(tiers).UnpinJail(cname)
}

func (p sharedArtifactsPlan) containerMountArgs() []string {
	if !p.Active || strings.TrimSpace(p.DefaultRoot) == "" {
		return nil
	}
	target := strings.TrimSpace(p.MountTarget)
	if target == "" {
		target = paths.JailSharedArtifactsDir
	}
	args := []string{"-v", filepath.Clean(p.DefaultRoot) + ":" + target + ":ro"}
	if fast := strings.TrimSpace(p.FastRoot); fast != "" {
		args = append(args, "-v", filepath.Clean(fast)+":"+filepath.ToSlash(filepath.Join(target, "fast"))+":ro")
	}
	if cold := strings.TrimSpace(p.ColdRoot); cold != "" {
		args = append(args, "-v", filepath.Clean(cold)+":"+filepath.ToSlash(filepath.Join(target, "cold"))+":ro")
	}
	return args
}

func (p sharedArtifactsPlan) envArgs() []string {
	if !p.Active {
		return nil
	}
	var args []string
	target := strings.TrimSpace(p.MountTarget)
	if target == "" {
		target = paths.JailSharedArtifactsDir
	}
	if strings.TrimSpace(p.DefaultRoot) != "" {
		args = append(args, "-e", paths.SharedArtifactsDirEnv+"="+target)
	}
	if ep := strings.TrimSpace(p.EndpointFile); ep != "" {
		args = append(args, "-e", paths.SharedArtifactsEndpointEnv+"="+ep)
	}
	return args
}

func (p sharedArtifactsPlan) seatbeltReadPaths() []string {
	if !p.Active {
		return nil
	}
	seen := make(map[string]bool, 3)
	var out []string
	for _, r := range []string{p.DefaultRoot, p.FastRoot, p.ColdRoot} {
		clean := strings.TrimSpace(r)
		if clean == "" {
			continue
		}
		clean = filepath.Clean(clean)
		if !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	return out
}
