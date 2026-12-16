package run

import (
	"io"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// noteWorkspaceMCPSources discloses any name collision between the host-composed canonical
// `mcp_servers` table and a selected pack's declared `workspace_mcp_sources` files on the
// launch stream (docs/design/workspace-mcp-sources.md WM-D1).
func (o *Options) noteWorkspaceMCPSources(cfg *jsonx.OrderedMap, packs []*packload.Pack, home string) {
	composed := packload.ComposeMCPServers(cfgMap(cfg, "mcp_servers"), packs, home)
	for _, c := range packload.FindWorkspaceMCPCollisions(o.Workspace, packs, composed) {
		_, _ = io.WriteString(o.Stderr, packload.FormatWorkspaceMCPCollision(c))
	}
}
