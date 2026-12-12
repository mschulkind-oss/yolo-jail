package main

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cliconform"
)

// TestGoldfishConformance holds yolo-cglimit to the checked-in goldfish.json: read-only
// verbs write nothing, emit no ANSI off a TTY, every --help example resolves,
// and the level-2 black-box probe passes. It builds the binary offline.
func TestGoldfishConformance(t *testing.T) {
	cliconform.Check(t, cliconform.Spec{
		Package:      ".",
		Name:         "yolo-cglimit",
		GoldfishJSON: "goldfish.json",
		Level:        2,
		ReadOnly:     [][]string{{"--docs"}, {"--docs", "reference"}, {"--docs", "--json"}},
	})
}
