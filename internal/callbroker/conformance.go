package callbroker

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	kit "github.com/mschulkind-oss/yolo-jail/internal/callbrokerconformance"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokeridentity"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// ConformanceOptions configures a pack-author conformance run against a pack directory.
type ConformanceOptions struct {
	PackDir      string
	Loophole     string
	FixturesPath string
	Roots        []string
}

// ConformanceCaseReport records the evaluate and act verdicts for one fixture call.
type ConformanceCaseReport struct {
	Name            string `json:"name"`
	EvaluateVerdict string `json:"evaluate_verdict"`
	ActVerdict      string `json:"act_verdict"`
	Rule            string `json:"rule,omitempty"`
}

// ConformanceLookupReport records that a declared lookup classified as a read.
type ConformanceLookupReport struct {
	Name       string `json:"name"`
	Classified string `json:"classified"`
}

// ConformanceLoopholeReport summarizes conformance results for one call-broker loophole.
type ConformanceLoopholeReport struct {
	Loophole string                    `json:"loophole"`
	Source   string                    `json:"source"`
	Front    string                    `json:"front"`
	Cases    []ConformanceCaseReport   `json:"cases"`
	Lookups  []ConformanceLookupReport `json:"lookups,omitempty"`
}

// ConformanceReport is the complete result of RunPackConformance.
type ConformanceReport struct {
	Pack      string                      `json:"pack"`
	Loopholes []ConformanceLoopholeReport `json:"loopholes"`
}

type conformanceFixtureFile struct {
	FixtureContract string                  `json:"fixture_contract"`
	Roots           []string                `json:"roots"`
	Cases           []conformanceFixtureRow `json:"cases"`
}

type conformanceHTTPRequest struct {
	Method        string       `json:"method"`
	Path          string       `json:"path"`
	Query         string       `json:"query,omitempty"`
	Headers       []HTTPHeader `json:"headers,omitempty"`
	OperationName string       `json:"operationName,omitempty"`
	Body          string       `json:"body,omitempty"`
}

type conformanceFixtureExpected struct {
	Cell          string   `json:"cell,omitempty"`
	Refused       string   `json:"refused,omitempty"`
	CanonicalArgv []string `json:"canonical_argv,omitempty"`
	WriteCount    *int     `json:"write_count,omitempty"`
}

type conformanceFixtureRow struct {
	Name          string                      `json:"name"`
	Loophole      string                      `json:"loophole,omitempty"`
	Argv          []string                    `json:"argv,omitempty"`
	Stdin         string                      `json:"stdin,omitempty"`
	StdinBase64   string                      `json:"stdin_base64,omitempty"`
	Request       *conformanceHTTPRequest     `json:"request,omitempty"`
	LookupFacts   map[string]json.RawMessage  `json:"lookup_facts,omitempty"`
	Want          json.RawMessage             `json:"want,omitempty"`
	ErrorContains string                      `json:"error_contains,omitempty"`
	Expected      *conformanceFixtureExpected `json:"expected,omitempty"`
}

// RunPackConformance loads a pack's manifest and call_broker block, runs fixture calls
// twice for classifier determinism via callbrokerconformance, compares act and evaluate
// verdicts, and verifies every declared lookup classifies as a read.
func RunPackConformance(ctx context.Context, opts ConformanceOptions) (*ConformanceReport, error) {
	packDir := opts.PackDir
	if packDir == "" {
		packDir = "."
	}
	absDir, err := filepath.Abs(packDir)
	if err != nil {
		return nil, fmt.Errorf("resolve pack directory %q: %w", packDir, err)
	}
	packDirName := filepath.Base(absDir)

	tmp, err := paths.MkdirTemp("yolo-pack-conformance-")
	if err != nil {
		return nil, fmt.Errorf("create conformance scratch directory: %w", err)
	}
	defer os.RemoveAll(tmp)

	staged := filepath.Join(tmp, packDirName)
	if _, err := packstage.Stage(packstage.Spec{Root: absDir, Dest: staged}); err != nil {
		return nil, fmt.Errorf("stage pack %s: %w", absDir, err)
	}
	pack, problems := packload.LoadDir(staged, packDirName)
	if len(problems) > 0 {
		return nil, fmt.Errorf("load pack manifest: %s", strings.Join(problems, "; "))
	}
	if pack == nil {
		return nil, fmt.Errorf("pack at %s has no manifest", absDir)
	}

	granted, _ := pack.HonoredLoopholes()
	type brokerTarget struct {
		module packload.LoopholeModule
		lh     *loopholes.Loophole
	}
	var targets []brokerTarget
	for _, mod := range granted {
		lh, err := loopholes.LoadPackLoophole(mod.Dir)
		if err != nil {
			return nil, fmt.Errorf("load loophole %s: %w", mod.Dir, err)
		}
		if lh.CallBroker == nil {
			continue
		}
		if opts.Loophole != "" && lh.Name != opts.Loophole {
			continue
		}
		identities, err := callbrokeridentity.Resolve(staged, pack.Name, mod.Dir, lh.CallBroker)
		if err != nil {
			return nil, fmt.Errorf("resolve call_broker program identities for %s: %w", lh.Name, err)
		}
		lh.CallBroker.ProgramIdentities = identities
		if strings.HasPrefix(lh.CallBroker.Executor, "{program:") && strings.HasSuffix(lh.CallBroker.Executor, "}") {
			if _, err := resolvePinnedProgramIdentity("executor", lh.CallBroker.Executor, pack.Name, identities); err != nil {
				return nil, fmt.Errorf("resolve call_broker executor for %s: %w", lh.Name, err)
			}
		}
		targets = append(targets, brokerTarget{module: mod, lh: lh})
	}
	if len(targets) == 0 {
		if opts.Loophole != "" {
			return nil, fmt.Errorf("pack %q declares no call_broker loophole named %q", pack.Name, opts.Loophole)
		}
		return nil, fmt.Errorf("pack %q declares no call_broker loophole", pack.Name)
	}

	fixtureFile, err := loadConformanceFixtures(absDir, opts.FixturesPath)
	if err != nil {
		return nil, err
	}

	roots := slices.Clone(opts.Roots)
	if len(roots) == 0 && len(fixtureFile.Roots) > 0 {
		roots = slices.Clone(fixtureFile.Roots)
	}
	if roots == nil {
		roots = []string{}
	}

	report := &ConformanceReport{Pack: pack.Name}
	for _, target := range targets {
		lhReport, err := runLoopholeConformance(ctx, tmp, pack.Name, target.lh, fixtureFile.Cases, roots)
		if err != nil {
			return nil, fmt.Errorf("loophole %s: %w", target.lh.Name, err)
		}
		report.Loopholes = append(report.Loopholes, lhReport)
	}
	return report, nil
}

func loadConformanceFixtures(packDir, fixturesPath string) (*conformanceFixtureFile, error) {
	path := fixturesPath
	if path == "" {
		for _, candidate := range []string{"fixture-cases.v1.json", "conformance-cases.json"} {
			p := filepath.Join(packDir, candidate)
			if _, err := os.Stat(p); err == nil {
				path = p
				break
			}
		}
	}
	if path == "" {
		return nil, errors.New("no fixture cases found; pass --fixtures <path> or add fixture-cases.v1.json in the pack directory")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read fixture cases %s: %w", path, err)
	}
	var file conformanceFixtureFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse fixture cases %s: %w", path, err)
	}
	return &file, nil
}

func runLoopholeConformance(ctx context.Context, scratchRoot, packName string, lh *loopholes.Loophole, allCases []conformanceFixtureRow, roots []string) (ConformanceLoopholeReport, error) {
	cb := lh.CallBroker
	var rows []conformanceFixtureRow
	for _, row := range allCases {
		if row.Loophole == "" || row.Loophole == lh.Name {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return ConformanceLoopholeReport{}, fmt.Errorf("no fixture cases found for loophole %q; pass --fixtures <path> or add fixture-cases.v1.json", lh.Name)
	}

	classifier := Classifier{
		Source:       cb.Source,
		Argv:         cb.Classifier,
		Identities:   cb.ProgramIdentities,
		Roots:        roots,
		Resources:    cb.Resources,
		Cells:        cb.Cells,
		Lookups:      cb.Lookups,
		ReadOverPost: cb.ReadOverPost,
		ReadGrant:    true,
	}

	var allowedHeaders []string
	if cb.HTTP != nil {
		allowedHeaders = cb.HTTP.RequestHeaders
	}

	// 1. Run fixture calls twice via callbrokerconformance.CheckClassifications for determinism.
	factMap := make(map[string]map[string]json.RawMessage, len(rows))
	var classificationCases []kit.ClassificationCase
	for i, row := range rows {
		if row.Name == "" {
			return ConformanceLoopholeReport{}, fmt.Errorf("fixture case %d: missing name", i)
		}
		call, err := row.toKitCall(cb.Front)
		if err != nil {
			return ConformanceLoopholeReport{}, fmt.Errorf("fixture case %s: %w", row.Name, err)
		}
		if len(row.LookupFacts) > 0 {
			factMap[row.Name] = row.LookupFacts
		}
		classifyOne := conformanceFixtureClassifier(classifier, cb.Front, allowedHeaders, row.LookupFacts)
		cc := kit.ClassificationCase{
			Name:          row.Name,
			Call:          call,
			Want:          row.Want,
			ErrorContains: row.ErrorContains,
		}
		if len(cc.Want) == 0 && cc.ErrorContains == "" {
			raw, err := classifyOne(ctx, call)
			if err != nil {
				cc.ErrorContains = err.Error()
			} else {
				cc.Want = raw
			}
		}
		if row.Expected != nil && cc.ErrorContains == "" && len(cc.Want) > 0 {
			if err := verifyConformanceExpected(cb.Front, cc.Want, row.Expected); err != nil {
				return ConformanceLoopholeReport{}, fmt.Errorf("fixture case %s: %w", row.Name, err)
			}
		}
		classificationCases = append(classificationCases, cc)
	}

	// CheckClassifications runs each case twice and verifies identical JSON/errors.
	sharedClassify := func(ctx context.Context, call kit.Call) (json.RawMessage, error) {
		// Resolve per-case lookup facts if present; otherwise nil LookupReader.
		var facts map[string]json.RawMessage
		for _, row := range rows {
			if rowCall, err := row.toKitCall(cb.Front); err == nil && reflect.DeepEqual(rowCall, call) {
				facts = factMap[row.Name]
				break
			}
		}
		return conformanceFixtureClassifier(classifier, cb.Front, allowedHeaders, facts)(ctx, call)
	}
	if err := kit.CheckClassifications(ctx, sharedClassify, classificationCases); err != nil {
		return ConformanceLoopholeReport{}, fmt.Errorf("classifier determinism check failed: %w", err)
	}

	// 2. Compare act and evaluate verdicts for every fixture call.
	caseReports, err := compareConformanceEvaluateAndAct(ctx, scratchRoot, packName, lh, classifier, allowedHeaders, rows, roots)
	if err != nil {
		return ConformanceLoopholeReport{}, err
	}

	// 3. Verify every declared lookup classifies as a read.
	lookupReports, err := verifyConformanceLookups(ctx, cb, classifier, allowedHeaders)
	if err != nil {
		return ConformanceLoopholeReport{}, err
	}

	return ConformanceLoopholeReport{
		Loophole: lh.Name,
		Source:   cb.Source,
		Front:    cb.Front,
		Cases:    caseReports,
		Lookups:  lookupReports,
	}, nil
}

func (r conformanceFixtureRow) toKitCall(front string) (kit.Call, error) {
	if front == "http" {
		if r.Request == nil {
			return kit.Call{}, errors.New("http fixture case missing request")
		}
		raw, err := json.Marshal(r.Request)
		if err != nil {
			return kit.Call{}, err
		}
		return kit.Call{Stdin: raw}, nil
	}
	if len(r.Argv) == 0 {
		return kit.Call{}, errors.New("cli fixture case missing argv")
	}
	var stdin []byte
	if r.StdinBase64 != "" {
		decoded, err := base64.StdEncoding.DecodeString(r.StdinBase64)
		if err != nil {
			return kit.Call{}, fmt.Errorf("decode stdin_base64: %w", err)
		}
		stdin = decoded
	} else if r.Stdin != "" {
		stdin = []byte(r.Stdin)
	}
	return kit.Call{Argv: append([]string(nil), r.Argv...), Stdin: stdin}, nil
}

func conformanceFixtureClassifier(classifier Classifier, front string, allowedHeaders []string, facts map[string]json.RawMessage) kit.Classify {
	var lookup LookupReader
	if len(facts) > 0 {
		lookup = func(_ context.Context, declared loopholedecl.CallBrokerLookup, _ []string) (json.RawMessage, error) {
			if raw, ok := facts[declared.Name]; ok {
				return raw, nil
			}
			return nil, fmt.Errorf("no conformance fixture fact for lookup %q", declared.Name)
		}
	}
	return func(ctx context.Context, call kit.Call) (json.RawMessage, error) {
		if front == "http" {
			var req conformanceHTTPRequest
			if err := json.Unmarshal(call.Stdin, &req); err != nil {
				return nil, err
			}
			httpCall := HTTPCall{
				Method:      req.Method,
				Path:        req.Path,
				Query:       req.Query,
				Headers:     req.Headers,
				BodyPresent: req.Body != "",
				Body:        []byte(req.Body),
			}
			res, err := classifier.ClassifyHTTPWithLookups(ctx, httpCall, allowedHeaders, lookup)
			if err != nil {
				return nil, err
			}
			return json.Marshal(res)
		}
		ans, err := classifier.ClassifyCLI(ctx, call.Argv, call.Stdin, lookup)
		if err != nil {
			return nil, err
		}
		return json.Marshal(ans)
	}
}

func verifyConformanceExpected(front string, raw json.RawMessage, exp *conformanceFixtureExpected) error {
	if front == "http" {
		var res HTTPResult
		if err := json.Unmarshal(raw, &res); err != nil {
			return err
		}
		if exp.Refused != "" {
			if res.Refused == nil {
				return fmt.Errorf("expected refusal %q, got non-refusal", exp.Refused)
			}
			if exp.WriteCount != nil && *exp.WriteCount != 0 {
				return fmt.Errorf("refused call cannot expect %d writes", *exp.WriteCount)
			}
			return nil
		}
		if res.Refused != nil {
			return fmt.Errorf("unexpected refusal: %s (%s)", res.Refused.Class, res.Refused.Reason)
		}
		if exp.WriteCount != nil && len(res.Writes) != *exp.WriteCount {
			return fmt.Errorf("expected %d writes, got %d", *exp.WriteCount, len(res.Writes))
		}
		if exp.Cell != "" {
			if exp.Cell == "read" {
				if len(res.Reads) == 0 || len(res.Writes) != 0 {
					return fmt.Errorf("expected read cell, got reads=%d writes=%d", len(res.Reads), len(res.Writes))
				}
			} else {
				found := false
				for _, w := range res.Writes {
					if w.Cell == exp.Cell {
						found = true
						break
					}
				}
				if !found {
					return fmt.Errorf("expected write cell %q not found", exp.Cell)
				}
			}
		}
		return nil
	}

	var ans Answer
	if err := json.Unmarshal(raw, &ans); err != nil {
		return err
	}
	if exp.Refused != "" {
		if ans.Refused == nil {
			return fmt.Errorf("expected refusal %q, got non-refusal", exp.Refused)
		}
		return nil
	}
	if ans.Refused != nil {
		return fmt.Errorf("unexpected refusal: %s (%s)", ans.Refused.Class, ans.Refused.Reason)
	}
	if ans.Classification == nil {
		return errors.New("expected classification, got nil")
	}
	if len(exp.CanonicalArgv) > 0 && !reflect.DeepEqual(ans.Classification.Argv, exp.CanonicalArgv) {
		return fmt.Errorf("canonical argv %v, want %v", ans.Classification.Argv, exp.CanonicalArgv)
	}
	if exp.WriteCount != nil && len(ans.Classification.Writes) != *exp.WriteCount {
		return fmt.Errorf("expected %d writes, got %d", *exp.WriteCount, len(ans.Classification.Writes))
	}
	if exp.Cell != "" {
		if exp.Cell == "read" {
			if len(ans.Classification.Reads) == 0 || len(ans.Classification.Writes) != 0 {
				return fmt.Errorf("expected read cell, got reads=%d writes=%d", len(ans.Classification.Reads), len(ans.Classification.Writes))
			}
		} else {
			found := false
			for _, w := range ans.Classification.Writes {
				if w.Cell == exp.Cell {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("expected write cell %q not found", exp.Cell)
			}
		}
	}
	return nil
}

func compareConformanceEvaluateAndAct(ctx context.Context, scratchRoot, packName string, lh *loopholes.Loophole, classifier Classifier, allowedHeaders []string, rows []conformanceFixtureRow, roots []string) ([]ConformanceCaseReport, error) {
	cb := lh.CallBroker
	effectiveCells := make(map[string]config.CallBrokerCellPolicy, len(cb.Cells))
	for _, cell := range cb.Cells {
		if cell.IsRead() {
			continue
		}
		effectiveCells[cell.Name] = config.CallBrokerCellPolicy{
			Tables: map[string]config.CallBrokerTablePolicy{
				"working_set": {Ceiling: "on_request", Decision: "ask"},
				"all":         {Ceiling: "on_request", Decision: "ask"},
			},
		}
	}

	workDir := filepath.Join(scratchRoot, "conformance-"+lh.Name)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return nil, err
	}
	storeDir := filepath.Join(workDir, "store")
	if err := os.MkdirAll(storeDir, 0o700); err != nil {
		return nil, err
	}
	auditPath := filepath.Join(workDir, "audit.jsonl")
	store := &brokerstore.Store{Dir: storeDir, Source: cb.Source}
	if _, err := store.Working(); err != nil {
		return nil, err
	}
	audit := brokeraudit.Open(auditPath, nil)

	if cb.Front == "cli" {
		stubPath := filepath.Join(workDir, "stub-exec")
		stubBytes := []byte("#!/bin/sh\nexit 0\n")
		if err := os.WriteFile(stubPath, stubBytes, 0o755); err != nil {
			return nil, err
		}
		stubSum := sha256.Sum256(stubBytes)

		input := callbrokerinput.Launch{
			Version:           "yolo.call-broker-launch/2",
			FrontJailID:       "conformance-jail",
			Loophole:          lh.Name,
			Pack:              packName,
			Source:            cb.Source,
			Front:             cb.Front,
			Program:           cb.Program,
			Classifier:        cb.Classifier,
			Executor:          "core",
			ProgramIdentities: cb.ProgramIdentities,
			Roots:             roots,
			Resources:         cb.Resources,
			Cells:             cb.Cells,
			EffectiveCells:    effectiveCells,
			ReadStanding:      true,
			ReadGrantStanding: "granted",
			Lookups:           cb.Lookups,
		}
		inputBytes, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		inputFile := filepath.Join(workDir, "launch-input.json")
		if err := os.WriteFile(inputFile, inputBytes, 0o600); err != nil {
			return nil, err
		}
		h := &CLIHandler{
			inputFile:     inputFile,
			original:      inputBytes,
			input:         input,
			workspace:     workDir,
			classifier:    classifier,
			program:       pinnedCLI{bin: cb.Program, path: stubPath, sha256: hex.EncodeToString(stubSum[:]), env: []string{"PATH=" + os.Getenv("PATH")}},
			lookupProgram: pinnedCLI{bin: cb.Program, path: stubPath, sha256: hex.EncodeToString(stubSum[:]), env: []string{"PATH=" + os.Getenv("PATH")}},
			store:         store,
			audit:         audit,
		}

		reports := make([]ConformanceCaseReport, 0, len(rows))
		steps := make([]kit.Step, 0, len(rows))
		for _, row := range rows {
			call, err := row.toKitCall(cb.Front)
			if err != nil {
				return nil, err
			}
			evalV, _, evalErr := h.serveCLI(ctx, "evaluate", input.FrontJailID, call.Argv, call.Stdin)
			if evalErr != nil && row.ErrorContains == "" {
				return nil, fmt.Errorf("fixture case %s evaluate failed: %w", row.Name, evalErr)
			}
			idx := len(reports)
			reports = append(reports, ConformanceCaseReport{Name: row.Name, EvaluateVerdict: evalV.Verdict, Rule: evalV.Rule})
			var wantErr string
			if evalErr != nil {
				wantErr = evalErr.Error()
			}
			steps = append(steps, kit.Step{
				Name:          row.Name + " act vs evaluate",
				WantVerdict:   evalV.Verdict,
				ErrorContains: wantErr,
				Run: func(ctx context.Context) (kit.Observation, error) {
					actV, _, actErr := h.serveCLI(ctx, "act", input.FrontJailID, call.Argv, call.Stdin)
					reports[idx].ActVerdict = actV.Verdict
					if actV.Rule != evalV.Rule || actV.Digest != evalV.Digest {
						return kit.Observation{Verdict: actV.Verdict}, fmt.Errorf("act verdict (%s, rule=%q, digest=%q) differs from evaluate (%s, rule=%q, digest=%q)",
							actV.Verdict, actV.Rule, actV.Digest, evalV.Verdict, evalV.Rule, evalV.Digest)
					}
					return kit.Observation{Verdict: actV.Verdict}, actErr
				},
			})
		}
		if err := kit.CheckSteps(ctx, steps); err != nil {
			return nil, fmt.Errorf("act vs evaluate comparison failed: %w", err)
		}
		return reports, nil
	}

	// HTTP front: compare evaluate vs act verdicts through classification and decision policy.
	reports := make([]ConformanceCaseReport, 0, len(rows))
	steps := make([]kit.Step, 0, len(rows))
	for _, row := range rows {
		call, err := row.toKitCall(cb.Front)
		if err != nil {
			return nil, err
		}
		evalV, evalErr := evaluateConformanceHTTP(ctx, classifier, allowedHeaders, store, workDir, cb.Source, cb.Cells, effectiveCells, call)
		if evalErr != nil && row.ErrorContains == "" {
			return nil, fmt.Errorf("fixture case %s evaluate failed: %w", row.Name, evalErr)
		}
		idx := len(reports)
		reports = append(reports, ConformanceCaseReport{Name: row.Name, EvaluateVerdict: evalV.Verdict, Rule: evalV.Rule})
		var wantErr string
		if evalErr != nil {
			wantErr = evalErr.Error()
		}
		steps = append(steps, kit.Step{
			Name:          row.Name + " act vs evaluate",
			WantVerdict:   evalV.Verdict,
			ErrorContains: wantErr,
			Run: func(ctx context.Context) (kit.Observation, error) {
				actV, actErr := evaluateConformanceHTTP(ctx, classifier, allowedHeaders, store, workDir, cb.Source, cb.Cells, effectiveCells, call)
				reports[idx].ActVerdict = actV.Verdict
				if actV.Rule != evalV.Rule || actV.Digest != evalV.Digest {
					return kit.Observation{Verdict: actV.Verdict}, fmt.Errorf("act verdict (%s, rule=%q, digest=%q) differs from evaluate (%s, rule=%q, digest=%q)",
						actV.Verdict, actV.Rule, actV.Digest, evalV.Verdict, evalV.Rule, evalV.Digest)
				}
				return kit.Observation{Verdict: actV.Verdict}, actErr
			},
		})
	}
	if err := kit.CheckSteps(ctx, steps); err != nil {
		return nil, fmt.Errorf("act vs evaluate comparison failed: %w", err)
	}
	return reports, nil
}

func evaluateConformanceHTTP(ctx context.Context, classifier Classifier, allowedHeaders []string, store *brokerstore.Store, workspace, source string, declaredCells []loopholedecl.CallBrokerCell, effectiveCells map[string]config.CallBrokerCellPolicy, call kit.Call) (Verdict, error) {
	var req conformanceHTTPRequest
	if err := json.Unmarshal(call.Stdin, &req); err != nil {
		return Verdict{Verdict: "refused"}, err
	}
	httpCall := HTTPCall{
		Method:      req.Method,
		Path:        req.Path,
		Query:       req.Query,
		Headers:     req.Headers,
		BodyPresent: req.Body != "",
		Body:        []byte(req.Body),
	}
	classified, err := classifier.ClassifyHTTPWithLookups(ctx, httpCall, allowedHeaders, nil)
	if err != nil {
		return Verdict{Verdict: "refused"}, err
	}
	if classified.Refused != nil {
		return Verdict{Verdict: "refused", Rule: classified.Refused.Reason, Next: classified.Refused.NextStep}, nil
	}
	_, _, working, now, err := store.InspectContext(ctx)
	if err != nil {
		return Verdict{Verdict: "refused"}, err
	}
	bundle := Classification{
		Reads:      classified.Reads,
		Writes:     classified.Writes,
		Operations: classified.Operations,
	}
	h := &CLIHandler{
		input: callbrokerinput.Launch{
			Source:            source,
			Cells:             declaredCells,
			EffectiveCells:    effectiveCells,
			ReadStanding:      true,
			ReadGrantStanding: "granted",
		},
	}
	policy, err := h.operationPolicy(len(bundle.Reads) != 0)
	if err != nil {
		return Verdict{Verdict: "refused"}, err
	}
	decided := decideBundle(policy, bundle, working, workspace, source, now)
	verdict := decided.Verdict
	verdict.Digest = classified.CanonicalSHA256
	return verdict, nil
}

func verifyConformanceLookups(ctx context.Context, cb *loopholedecl.CallBroker, classifier Classifier, allowedHeaders []string) ([]ConformanceLookupReport, error) {
	if len(cb.Lookups) == 0 {
		return nil, nil
	}
	reports := make([]ConformanceLookupReport, 0, len(cb.Lookups))
	for _, lookup := range cb.Lookups {
		if cb.Front == "http" {
			method := lookup.HTTPMethod
			if method == "" {
				method = "GET"
			}
			path := strings.ReplaceAll(lookup.HTTPPath, "{id}", "conformance-id")
			req := conformanceHTTPRequest{Method: method, Path: path}
			rawReq, err := json.Marshal(req)
			if err != nil {
				return nil, err
			}
			call := kit.Call{Stdin: rawReq}
			classifyFn := conformanceFixtureClassifier(classifier, "http", allowedHeaders, nil)
			initial, err := classifyFn(ctx, call)
			if err != nil {
				return nil, fmt.Errorf("lookup %q failed classification: %w", lookup.Name, err)
			}
			if err := kit.CheckClassifications(ctx, classifyFn, []kit.ClassificationCase{{
				Name: "lookup:" + lookup.Name,
				Call: call,
				Want: initial,
			}}); err != nil {
				return nil, fmt.Errorf("lookup %q determinism check failed: %w", lookup.Name, err)
			}
			var res HTTPResult
			if err := json.Unmarshal(initial, &res); err != nil {
				return nil, fmt.Errorf("lookup %q returned invalid result: %w", lookup.Name, err)
			}
			httpCall := HTTPCall{Method: method, Path: path}
			if res.Refused != nil || len(res.Writes) != 0 || len(res.Reads) == 0 || !sameHTTPBytes(httpCall, res.Canonical) {
				return nil, fmt.Errorf("lookup %q did not classify as a read (refused=%v writes=%d reads=%d)", lookup.Name, res.Refused != nil, len(res.Writes), len(res.Reads))
			}
			reports = append(reports, ConformanceLookupReport{Name: lookup.Name, Classified: "read"})
			continue
		}

		argv := make([]string, len(lookup.CLI))
		for i, word := range lookup.CLI {
			argv[i] = strings.ReplaceAll(word, "{id}", "conformance-id")
		}
		call := kit.Call{Argv: argv}
		classifyFn := conformanceFixtureClassifier(classifier, "cli", nil, nil)
		initial, err := classifyFn(ctx, call)
		if err != nil {
			return nil, fmt.Errorf("lookup %q failed classification: %w", lookup.Name, err)
		}
		if err := kit.CheckClassifications(ctx, classifyFn, []kit.ClassificationCase{{
			Name: "lookup:" + lookup.Name,
			Call: call,
			Want: initial,
		}}); err != nil {
			return nil, fmt.Errorf("lookup %q determinism check failed: %w", lookup.Name, err)
		}
		var ans Answer
		if err := json.Unmarshal(initial, &ans); err != nil {
			return nil, fmt.Errorf("lookup %q returned invalid answer: %w", lookup.Name, err)
		}
		if ans.Refused != nil || ans.Local || ans.Classification == nil || len(ans.Classification.Writes) != 0 || len(ans.Classification.Reads) == 0 || !reflect.DeepEqual(ans.Classification.Argv, argv) {
			writes := 0
			reads := 0
			if ans.Classification != nil {
				writes = len(ans.Classification.Writes)
				reads = len(ans.Classification.Reads)
			}
			return nil, fmt.Errorf("lookup %q did not classify as a read (refused=%v writes=%d reads=%d)", lookup.Name, ans.Refused != nil, writes, reads)
		}
		reports = append(reports, ConformanceLookupReport{Name: lookup.Name, Classified: "read"})
	}
	return reports, nil
}
