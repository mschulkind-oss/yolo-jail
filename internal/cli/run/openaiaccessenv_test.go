package run

import (
	"slices"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/copilotauth"
	"github.com/mschulkind-oss/yolo-jail/internal/oauthbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/openauthclient"
)

func TestOpenAIAccessSocketIsRecognizedAsInheritedHostContract(t *testing.T) {
	known := knownLaunchYOLOEnvNames(nil, nil)
	for _, envName := range []string{openauthclient.AccessSocketEnv, oauthbroker.AccessSocketEnv, copilotauth.AccessSocketEnv} {
		if !slices.Contains(known, envName) {
			t.Fatalf("a granted host daemon's child must not be told to unset its supported %s socket capability", envName)
		}
	}
}
