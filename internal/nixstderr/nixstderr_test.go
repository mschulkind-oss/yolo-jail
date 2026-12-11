package nixstderr

import (
	"bufio"
	"io"
	"strings"
	"testing"
)

// TestReadLineCappedReadsEveryLineWhole: each line comes back without its newline, cut to the cap
// and flagged when longer, and the reader is left at the next line either way.
func TestReadLineCappedReadsEveryLineWhole(t *testing.T) {
	long := strings.Repeat("y", 100)
	r := bufio.NewReaderSize(strings.NewReader("short\n"+"exactly10!\n"+long+"\n"+"last, no newline"), 16)
	want := []struct {
		line string
		long bool
	}{
		{"short", false},
		{"exactly10!", false},
		{long[:10], true},
		{"last, no n", true},
	}
	for i, w := range want {
		line, isLong, err := readLineCapped(r, 10)
		if string(line) != w.line || isLong != w.long {
			t.Errorf("line %d: got (%q, long %v), want (%q, long %v)", i, line, isLong, w.line, w.long)
		}
		if i < len(want)-1 && err != nil {
			t.Fatalf("line %d: %v", i, err)
		}
		if i == len(want)-1 && err != io.EOF {
			t.Errorf("the unterminated last line ended with %v, want io.EOF", err)
		}
	}
}

// TestSummarize pins each recognized nix stderr shape and the precedence between them.
func TestSummarize(t *testing.T) {
	cases := map[string]string{
		"copying path '/nix/store/abc123-hello-1.0' from 'https://cache'": "Fetching hello-1.0",
		"building '/nix/store/def456-foo.drv'...":                         "Building foo",
		"fetching git input 'git+file:///x'":                              "Fetching flake inputs...",
		"warning: fetching 'github:NixOS/nixpkgs'":                        "Fetching flake inputs...",
		"evaluating derivation 'x'":                                       "Evaluating flake...",
		"  [3/5 built, 2 copied (10.2 MiB)]  ":                            "[3/5 built, 2 copied (10.2 MiB)]",
		"[1/2 fetched]":                                                   "[1/2 fetched]",
		"unrelated noise":                                                 "",
	}
	for in, want := range cases {
		if got := Summarize(in); got != want {
			t.Errorf("Summarize(%q) = %q, want %q", in, got, want)
		}
	}
}
