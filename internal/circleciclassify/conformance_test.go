package circleciclassify

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
	kit "github.com/mschulkind-oss/yolo-jail/internal/callbrokerconformance"
)

const conformanceRoot = "gh/acme/app"

// conformanceClassify is the CircleCI adapter for the common classification script, driven
// through the real Run entry the selected pack's classifier dispatch uses.
func conformanceClassify(roots ...string) kit.Classify {
	return func(_ context.Context, call kit.Call) (json.RawMessage, error) {
		in := callbroker.CLIInput{Version: typedProtocolVersion, Front: "cli", Argv: call.Argv, StdinSHA256: strings.Repeat("a", 64), Roots: roots}
		raw, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		var out, errOut strings.Builder
		if code := Run([]string{"circleci"}, strings.NewReader(string(raw)), &out, &errOut); code != 0 {
			return nil, &exitError{code, errOut.String()}
		}
		return json.RawMessage(out.String()), nil
	}
}

type exitError struct {
	code int
	text string
}

func (e *exitError) Error() string { return e.text }

func conformanceRefusal(t *testing.T, class, reason, next string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(callbroker.Answer{Version: typedProtocolVersion, Refused: &callbroker.Refusal{Class: class, Reason: reason, NextStep: next}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

const (
	unsupportedNext = "Use `circleci run list --project gh/<org>/<repo>` for scoped reads, or run the command on the host"
	flagsNext       = "Use `circleci run list --project gh/<org>/<repo>` with only the supported listing flags"
	scopeNext       = "Add the repository to this workspace's approved scope with `yolo check`, then retry"
)

// CircleCI has no write cell, so its common state assertions are: a scoped run listing is a
// typed read and never a write, and everything else (including every write-shaped verb and an
// uncovered or absent root) is refused with a next step and no classification.
func TestConformanceCircleCIClassifications(t *testing.T) {
	read := func(argv ...string) json.RawMessage {
		a := callbroker.Answer{Version: typedProtocolVersion}
		a.Classification = callbroker.NewReadClassification(argv, strings.Repeat("a", 64), callbroker.Read{Cell: "list_runs", Chain: []callbroker.Resource{{Type: "project", ID: conformanceRoot}}})
		raw, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	local, _ := json.Marshal(callbroker.Answer{Version: typedProtocolVersion, Local: true})
	cases := []kit.ClassificationCase{
		{Name: "run list", Call: kit.Call{Argv: []string{"run", "list", "--project", conformanceRoot}}, Want: read("run", "list", "--project", conformanceRoot)},
		{Name: "run list flags", Call: kit.Call{Argv: []string{"run", "list", "--project=" + conformanceRoot, "--branch", "main", "--json"}}, Want: read("run", "list", "--project=gh/acme/app", "--branch", "main", "--json")},
		{Name: "local version", Call: kit.Call{Argv: []string{"--version"}}, Want: local},
		{Name: "write verb", Call: kit.Call{Argv: []string{"workflow", "rerun", "wf1"}}, Want: conformanceRefusal(t, "unsupported", "this CircleCI verb is not enabled by the scoped pack", unsupportedNext)},
		{Name: "unknown flag", Call: kit.Call{Argv: []string{"run", "list", "--project", conformanceRoot, "--token", "synthetic"}}, Want: conformanceRefusal(t, "unsupported", "unknown CircleCI run-list argument or flag", flagsNext)},
		{Name: "uncovered project", Call: kit.Call{Argv: []string{"run", "list", "--project", "gh/elsewhere/app"}}, Want: conformanceRefusal(t, "scope", "the CircleCI project is not a gate-approved workspace root", scopeNext)},
		{Name: "non-GitHub slug", Call: kit.Call{Argv: []string{"run", "list", "--project", "bb/acme/app"}}, Want: conformanceRefusal(t, "scope", "only a GitHub CircleCI project slug (`gh/<org>/<repo>`) can be scoped by this pack", "Use the GitHub project slug for a repository approved at this workspace's CircleCI scope gate")},
	}
	if err := kit.CheckClassifications(context.Background(), conformanceClassify(conformanceRoot), cases); err != nil {
		t.Fatal(err)
	}
	t.Run("inert without a root", func(t *testing.T) {
		// A workspace with no approved CircleCI root covers nothing: the same listing refuses.
		inert := []kit.ClassificationCase{{Name: "no roots", Call: cases[0].Call, Want: conformanceRefusal(t, "scope", "the CircleCI project is not a gate-approved workspace root", scopeNext)}}
		if err := kit.CheckClassifications(context.Background(), conformanceClassify(), inert); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("protocol mismatch", func(t *testing.T) {
		bad := func(context.Context, kit.Call) (json.RawMessage, error) {
			var out, errOut strings.Builder
			code := Run([]string{"circleci"}, strings.NewReader(`{"version":"bogus","front":"cli","argv":["run","list"]}`), &out, &errOut)
			return nil, &exitError{code, errOut.String()}
		}
		if err := kit.CheckClassifications(context.Background(), bad, []kit.ClassificationCase{{Name: "bogus", ErrorContains: "protocol is unsupported"}}); err != nil {
			t.Fatal(err)
		}
	})
}
