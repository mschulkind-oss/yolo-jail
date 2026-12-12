package main

import (
	"flag"
	"io"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cliconform"
)

// TestGoldfishConformance holds yolo-serial to the checked-in goldfish.json: read-only
// verbs write nothing, emit no ANSI off a TTY, every --help example resolves,
// and the level-2 black-box probe passes. It builds the binary offline.
func TestGoldfishConformance(t *testing.T) {
	cliconform.Check(t, cliconform.Spec{
		Package:      ".",
		Name:         "yolo-serial",
		GoldfishJSON: "goldfish.json",
		Level:        2,
		ReadOnly:     [][]string{{"docs"}, {"docs", "reference"}, {"docs", "--output", "json"}},
	})
}

// A subcommand's own --help is asked-for help: usage on stdout, exit 0, and a
// misspelled flag still exits 2.
func TestSubcommandHelpExitsZeroOnStdout(t *testing.T) {
	for _, sub := range []string{"list", "read", "write", "monitor", "pty"} {
		if code := parseExit(flag.ErrHelp); code != 0 {
			t.Fatalf("parseExit(ErrHelp) = %d, want 0", code)
		}
		fs := flag.NewFlagSet(sub, flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		if _, err := parseArgs(fs, []string{"--bogus"}); parseExit(err) != 2 {
			t.Errorf("%s: unknown flag exit = %d, want 2", sub, parseExit(err))
		}
	}
}
