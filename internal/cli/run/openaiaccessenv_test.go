package run

import (
	"slices"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/openauthclient"
)

func TestOpenAIAccessSocketIsRecognizedAsInheritedHostContract(t *testing.T) {
	if !slices.Contains(knownLaunchYOLOEnvNames(nil, nil), openauthclient.AccessSocketEnv) {
		t.Fatal("a granted host daemon's child must not be told to unset its supported OpenAI socket capability")
	}
}
