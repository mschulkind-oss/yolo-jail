package config

import "github.com/mschulkind-oss/yolo-jail/internal/packload"

// The tests below drive the `packs` funnel with the shipped pack names, exactly as validation
// does; the production entry points take the names as a parameter.

func checkPacks(v any) ([]PackEntry, []string) {
	return checkPacksWithEmbeddedNames(v, packload.EmbeddedNames())
}

func lowerPackSource(source, name, itemPath string) (PackEntry, string) {
	return lowerPackSourceWithEmbeddedNames(source, name, itemPath, packload.EmbeddedNames())
}

func (w *wsRoot) read(path string) ([]byte, string, error) {
	return w.readWithInput(path, nil, nil, editRoleUnspecified, nil, 0)
}
