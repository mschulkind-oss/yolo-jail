package packload

import "github.com/mschulkind-oss/yolo-jail/internal/packdecl"

// ReadDeclaration reads only a staged pack's manifest: the declaration the full read
// (LoadDirStagedForUse) decodes, with the same decoder and the same problems, and none of the home,
// overlay, or sign-in checks that read walks the rest of the pack. The keeper's pack-tree check
// (keeperpacktree.go) uses it to establish the modules and supersessions a pack declares; any
// problem it reports sends the keeper to the full read, which refuses the tree as it always did.
func ReadDeclaration(root, name string) (*packdecl.Manifest, []string) {
	data, manifestFound, discoveryProblem := discoverManifest(root)
	if discoveryProblem != "" {
		return nil, []string{"pack " + name + ": " + discoveryProblem}
	}
	decl, problems, _ := decodeManifest(data, manifestFound, name, true)
	return decl, problems
}
