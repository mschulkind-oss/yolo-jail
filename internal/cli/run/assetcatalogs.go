package run

import (
	"github.com/mschulkind-oss/yolo-jail/internal/assetcatalog"
)

// assetCatalogMountArgs emits one read-only bind mount per delivered published asset
// catalog generation, resolving directly to the immutable generations/<id> directory.
func assetCatalogMountArgs(deliveries []assetcatalog.Delivery) ([]string, error) {
	return assetcatalog.MountArgs(deliveries)
}

func assetCatalogPinsEnvValue(deliveries []assetcatalog.Delivery) string {
	return assetcatalog.EnvValue(deliveries)
}
