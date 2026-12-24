package awsclassify

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
)

// A default read-only root admits an s3 read but never a write; the workspace root
// covering the same bucket stays writable, so a default never widens a write.
func TestDefaultReadOnlyS3RootAdmitsReadAndRefusesWrite(t *testing.T) {
	defaultOnly := callbroker.CLIInput{Version: protocolVersion, Front: "cli", Argv: []string{"s3", "ls", "s3://public-data/"},
		StdinSHA256: testDigest, DefaultReadOnlyRoots: []string{"s3://public-data"}}
	if answer := Classify(defaultOnly); answer.Refused != nil || answer.Classification == nil || len(answer.Classification.Reads) != 1 {
		t.Fatalf("default read-only root refused an s3 read: %+v", answer)
	}

	defaultWrite := defaultOnly
	defaultWrite.Argv = []string{"s3", "rm", "s3://public-data/key"}
	if answer := Classify(defaultWrite); answer.Classification != nil || answer.Refused == nil {
		t.Fatalf("default read-only root admitted an s3 write: %+v", answer)
	}

	workspaceWrite := defaultOnly
	workspaceWrite.Roots = []string{"s3://public-data"}
	workspaceWrite.DefaultReadOnlyRoots = nil
	workspaceWrite.Argv = []string{"s3", "rm", "s3://public-data/key"}
	if answer := Classify(workspaceWrite); answer.Classification == nil || len(answer.Classification.Writes) != 1 {
		t.Fatalf("workspace root no longer admits its write: %+v", answer)
	}
}
