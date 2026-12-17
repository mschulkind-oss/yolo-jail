// Package circleciclassify implements the built-in CircleCI call-broker classifier.
package circleciclassify

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
)

const protocolVersion = "yolo.call-broker-classifier/1"
const typedProtocolVersion = "yolo.call-broker-classifier/2"

var circleCIProjectSlug = regexp.MustCompile(`^gh/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)$`)

// Run handles `yolo internal call-broker-classify circleci`. It reads only the
// versioned classifier protocol and writes one answer; it never runs CircleCI.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] != "circleci" {
		fmt.Fprintln(stderr, "This command is run by yolo for the circleci pack. It is not meant to be run by hand.")
		return 64
	}
	var input callbroker.CLIInput
	decoder := json.NewDecoder(io.LimitReader(stdin, 64*1024+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		fmt.Fprintln(stderr, "yolo could not read the circleci command it was given, so nothing ran. Run the circleci command again.")
		return 2
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		fmt.Fprintln(stderr, "yolo could not read the circleci command it was given because extra data followed it, so nothing ran. Run the circleci command again.")
		return 2
	}
	if input.Version != protocolVersion && input.Version != typedProtocolVersion || input.Front != "cli" || len(input.Argv) == 0 {
		fmt.Fprintln(stderr, "The circleci pack and this yolo disagree on how to talk to each other, so nothing ran. Restart the jail so its tools match the host's yolo.")
		return 2
	}
	answer := Classify(input)
	if err := json.NewEncoder(stdout).Encode(answer); err != nil {
		fmt.Fprintln(stderr, "CircleCI classifier could not write its answer")
		return 2
	}
	return 0
}

// Classify turns one CircleCI CLI call into a typed answer. Every verb of the documented
// matrix has a spec (see verbs): reads are rooted in the gate-approved workspace roots,
// writes name their cell and a resource chain up to one of those roots, and an id that does
// not carry its project (workflow, job) is resolved by a core-run lookup before any write.
// Everything else is refused with its next step. The classifier never runs CircleCI and
// has no HTTP fallback.
func Classify(input callbroker.CLIInput) callbroker.Answer {
	answer := callbroker.Answer{Version: typedProtocolVersion}
	if input.Version != protocolVersion && input.Version != typedProtocolVersion || input.Front != "cli" || len(input.Argv) == 0 {
		return refused(answer, "unsupported", "The circleci pack and this yolo disagree on how to talk to each other, so nothing ran.", "Restart the jail so its tools match the host's yolo.")
	}
	argv := input.Argv
	if len(argv) == 1 && (argv[0] == "--help" || argv[0] == "--version" || argv[0] == "version") {
		answer.Local = true
		return answer
	}
	if r := refusedCommand(argv); r != nil {
		answer.Refused = r
		return answer
	}
	sp, rest := lookupSpec(argv)
	if sp == nil {
		return refused(answer, "unsupported", unsupportedVerb, unsupportedNext)
	}
	args, err := parseArgs(sp, rest)
	if err != nil {
		return refused(answer, "unsupported", err.Error(), "Use `circleci "+strings.Join(sp.verb, " ")+"` with only the supported arguments and flags, or run the command on the host")
	}
	if input.Execution != nil {
		return extract(answer, input, sp, args)
	}
	project := args.project
	if sp.resolve == byProject {
		if project == "" {
			return refused(answer, "unsupported", "circleci "+sp.verb[0]+" "+sp.verb[1]+" needs --project <slug> here, because the broker does not read your git remotes to find it.", "Use `circleci "+strings.Join(sp.verb, " ")+" --project gh/<org>/<repo>`")
		}
		if r := checkRoot(input.Roots, project); r != nil {
			answer.Refused = r
			return answer
		}
	}
	switch sp.resolve {
	case rooted:
		return classifyRooted(answer, input, sp, args)
	case byWorkflow, byJob:
		return classifyResolved(answer, input, sp, args)
	}
	return build(answer, input, sp, args, project, nil)
}

type resolveKind int

const (
	byProject  resolveKind = iota // --project names the project
	rooted                        // a get lookup: read once per approved root
	byWorkflow                    // the workflow id is resolved to its project by lookup
	byJob                         // the job id is resolved to its project by lookup
)

const (
	flagBool = iota
	flagValue
)

type spec struct {
	verb    []string
	cell    string
	write   bool
	resolve resolveKind
	// minPos and maxPos bound the positional arguments (ids and names).
	minPos, maxPos int
	flags          map[string]int
	// leaf is the resource a project-scoped write targets by its first positional.
	leaf string
	// desc is the user-terms description; %s is the first positional.
	desc string
}

var (
	flagsList    = map[string]int{"--project": flagValue, "--branch": flagValue, "-b": flagValue, "--json": flagBool}
	flagsProject = map[string]int{"--project": flagValue, "--json": flagBool}
	flagsJSON    = map[string]int{"--json": flagBool}
)

// verbs is the documented CircleCI verb matrix (docs/reference/pack-brokers.md §11.2).
var verbs = []spec{
	{verb: []string{"run", "list"}, cell: "list_runs", flags: flagsList},
	{verb: []string{"run", "get"}, cell: "get_resources", minPos: 1, maxPos: 1, flags: flagsProject, desc: "read run %s"},
	{verb: []string{"run", "watch"}, cell: "get_resources", minPos: 1, maxPos: 1, flags: flagsProject, desc: "watch run %s"},
	{verb: []string{"run", "trigger"}, cell: "trigger_pipelines", write: true, flags: flagsList, desc: "trigger a pipeline run"},
	{verb: []string{"run", "cancel"}, cell: "cancel", write: true, minPos: 1, maxPos: 1, flags: flagsProject, leaf: "pipeline", desc: "cancel run %s"},
	{verb: []string{"run", "approve"}, cell: "approve_holds", write: true, resolve: byJob, minPos: 1, maxPos: 1, flags: flagsJSON, desc: "approve hold job %s"},
	{verb: []string{"workflow", "list"}, cell: "get_resources", flags: flagsList, desc: "list workflows"},
	{verb: []string{"workflow", "get"}, cell: "get_resources", resolve: rooted, minPos: 1, maxPos: 1, flags: flagsJSON, desc: "read workflow %s"},
	{verb: []string{"workflow", "rerun"}, cell: "rerun_workflows", write: true, resolve: byWorkflow, minPos: 1, maxPos: 1, flags: map[string]int{"--from-failed": flagBool, "--json": flagBool}, desc: "rerun workflow %s"},
	{verb: []string{"workflow", "cancel"}, cell: "cancel", write: true, resolve: byWorkflow, minPos: 1, maxPos: 1, flags: flagsJSON, desc: "cancel workflow %s"},
	{verb: []string{"job", "get"}, cell: "get_resources", resolve: rooted, minPos: 1, maxPos: 1, flags: flagsJSON, desc: "read job %s"},
	{verb: []string{"job", "output"}, cell: "get_resources", resolve: byJob, minPos: 1, maxPos: 1, flags: flagsJSON, desc: "read output of job %s"},
	{verb: []string{"job", "artifact"}, cell: "get_resources", resolve: byJob, minPos: 1, maxPos: 1, flags: flagsJSON, desc: "list artifacts of job %s"},
	{verb: []string{"testresult", "list"}, cell: "get_resources", resolve: byJob, minPos: 1, maxPos: 1, flags: flagsJSON, desc: "list test results of job %s"},
	{verb: []string{"testresult", "get"}, cell: "get_resources", resolve: byJob, minPos: 1, maxPos: 1, flags: flagsJSON, desc: "read test results of job %s"},
	{verb: []string{"pipeline", "list"}, cell: "get_resources", flags: flagsList, desc: "list pipelines"},
	{verb: []string{"pipeline", "run"}, cell: "trigger_pipelines", write: true, flags: flagsList, desc: "run a pipeline"},
	{verb: []string{"pipeline", "create"}, cell: "project_settings", write: true, flags: map[string]int{"--project": flagValue, "--name": flagValue, "--json": flagBool}, desc: "create a pipeline definition"},
	{verb: []string{"envvar", "list"}, cell: "get_resources", flags: flagsProject, desc: "list environment variable names"},
	{verb: []string{"envvar", "set"}, cell: "project_envvars", write: true, minPos: 1, maxPos: 2, flags: flagsProject, desc: "set environment variable %s"},
	{verb: []string{"envvar", "delete"}, cell: "project_envvars", write: true, minPos: 1, maxPos: 1, flags: flagsProject, desc: "delete environment variable %s"},
	{verb: []string{"context", "list"}, cell: "get_resources", flags: flagsProject, desc: "list contexts"},
	{verb: []string{"context", "get"}, cell: "get_resources", minPos: 1, maxPos: 1, flags: flagsProject, desc: "read context %s"},
	{verb: []string{"context", "create"}, cell: "contexts", write: true, minPos: 1, maxPos: 1, flags: flagsProject, leaf: "context", desc: "create context %s"},
	{verb: []string{"context", "delete"}, cell: "contexts", write: true, minPos: 1, maxPos: 1, flags: flagsProject, leaf: "context", desc: "delete context %s"},
	{verb: []string{"context", "secret", "list"}, cell: "get_resources", minPos: 1, maxPos: 1, flags: flagsProject, desc: "list secret names of context %s"},
	{verb: []string{"context", "secret", "set"}, cell: "contexts", write: true, minPos: 2, maxPos: 3, flags: flagsProject, leaf: "context", desc: "set a secret in context %s"},
	{verb: []string{"context", "secret", "delete"}, cell: "contexts", write: true, minPos: 2, maxPos: 2, flags: flagsProject, leaf: "context", desc: "delete a secret from context %s"},
}

// lookupSpec matches the longest verb prefix of argv and returns the arguments after it.
func lookupSpec(argv []string) (*spec, []string) {
	var best *spec
	for i := range verbs {
		v := verbs[i].verb
		if len(argv) >= len(v) && equal(argv[:len(v)], v) && (best == nil || len(v) > len(best.verb)) {
			best = &verbs[i]
		}
	}
	if best == nil {
		return nil, nil
	}
	return best, argv[len(best.verb):]
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

type parsed struct {
	project string
	branch  string
	pos     []string
}

func literal(s string) bool {
	return s != "" && !strings.HasPrefix(s, "-") && !strings.ContainsAny(s, "\x00\r\n")
}

func parseArgs(sp *spec, args []string) (parsed, error) {
	var out parsed
	name := strings.Join(sp.verb, "-")
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			out.pos = append(out.pos, arg)
			if !literal(arg) {
				return out, errors.New("a CircleCI " + name + " argument must be a literal value")
			}
			continue
		}
		flag, value, hasValue := strings.Cut(arg, "=")
		kind, ok := sp.flags[flag]
		if !ok {
			return out, errors.New("unknown CircleCI " + name + " argument or flag")
		}
		canon := flag
		if flag == "-b" {
			canon = "--branch"
		}
		if seen[canon] {
			return out, errors.New("repeated " + canon + " is not supported")
		}
		seen[canon] = true
		if kind == flagBool {
			if hasValue {
				return out, errors.New(flag + " takes no value and may appear only once")
			}
			continue
		}
		if !hasValue {
			if i+1 == len(args) {
				return out, errors.New(flag + " requires a value")
			}
			i++
			value = args[i]
		}
		if !literal(value) {
			return out, errors.New(flag + " requires a literal value")
		}
		switch canon {
		case "--project":
			out.project = value
		case "--branch":
			out.branch = value
		}
	}
	if len(out.pos) < sp.minPos || len(out.pos) > sp.maxPos {
		return out, errors.New("CircleCI " + name + " has the wrong number of arguments")
	}
	return out, nil
}

func checkRoot(roots []string, project string) *callbroker.Refusal {
	if !circleCIProjectSlug.MatchString(project) {
		return &callbroker.Refusal{Class: "scope", Reason: nonGitHubSlug, NextStep: nonGitHubSlugNext}
	}
	for _, root := range roots {
		if project == root {
			return nil
		}
	}
	return &callbroker.Refusal{Class: "scope", Reason: "This CircleCI project is not one of the repositories this workspace may use, so nothing ran.", NextStep: scopeNext}
}

const (
	nonGitHubSlug     = "This pack can only limit CircleCI commands to a GitHub project slug such as gh/<org>/<repo>."
	nonGitHubSlugNext = "Use the GitHub project slug of a repository this workspace may use."
	unsupportedVerb   = "This circleci command is not one the pack allows, so nothing ran."
	unsupportedNext   = "Use `circleci run list --project gh/<org>/<repo>` for scoped reads, or run the command on the host"
	scopeNext         = "Run yolo request github repos <OWNER/REPO> and ask the human to run yolo config apply on the host. Then run the command again."
)

func desc(sp *spec, args parsed) string {
	if strings.Contains(sp.desc, "%s") && len(args.pos) > 0 {
		d := fmt.Sprintf(sp.desc, args.pos[0])
		if len(d) <= 200 {
			return d
		}
	}
	return strings.ReplaceAll(sp.desc, " %s", "")
}

// classifyRooted answers a workflow or job get: the call names no project, so the read is
// rooted in every gate-approved workspace root. It is also the exact form of the declared
// lookups, so resolving an id never needs a lookup of its own.
func classifyRooted(answer callbroker.Answer, input callbroker.CLIInput, sp *spec, args parsed) callbroker.Answer {
	if len(input.Roots) == 0 {
		return refused(answer, "scope", "This CircleCI project is not one of the repositories this workspace may use, so nothing ran.", scopeNext)
	}
	var reads []callbroker.Read
	for _, root := range input.Roots {
		if !circleCIProjectSlug.MatchString(root) {
			continue
		}
		reads = append(reads, callbroker.Read{Cell: sp.cell, Chain: []callbroker.Resource{{Type: "project", ID: root}}, Description: desc(sp, args)})
	}
	if len(reads) == 0 {
		return refused(answer, "scope", "This CircleCI project is not one of the repositories this workspace may use, so nothing ran.", scopeNext)
	}
	return readAnswer(answer, input, reads)
}

func readAnswer(answer callbroker.Answer, input callbroker.CLIInput, reads []callbroker.Read) callbroker.Answer {
	c := &callbroker.Classification{Argv: append([]string(nil), input.Argv...), StdinSHA256: input.StdinSHA256}
	for _, r := range reads {
		c.Reads = append(c.Reads, r.Chain)
		if input.Version == typedProtocolVersion {
			c.ReadDescriptors = append(c.ReadDescriptors, r)
		}
	}
	answer.Classification = c
	return answer
}

// fact is what a resolving lookup prints: the project the id belongs to and its parents.
type fact struct {
	ProjectSlug string `json:"project_slug"`
	PipelineID  string `json:"pipeline_id"`
	WorkflowID  string `json:"workflow_id"`
}

func classifyResolved(answer callbroker.Answer, input callbroker.CLIInput, sp *spec, args parsed) callbroker.Answer {
	name := "workflow-project"
	if sp.resolve == byJob {
		name = "job-project"
	}
	id := args.pos[0]
	var value *callbroker.LookupFact
	for i := range input.Facts {
		if input.Facts[i].Name == name && len(input.Facts[i].Arguments) == 1 && input.Facts[i].Arguments[0] == id {
			value = &input.Facts[i]
		}
	}
	if value == nil {
		answer.Lookups = []callbroker.LookupRequest{{Name: name, Arguments: []string{id}}}
		return answer
	}
	if value.Status != "" || len(value.Value) == 0 {
		return refused(answer, "scope", "yolo could not find which project this CircleCI id belongs to, so nothing ran.", "Run yolo request to ask for read access to the repository, then run the command again. Or ask the human to run it on the host.")
	}
	var f fact
	if err := json.Unmarshal(value.Value, &f); err != nil || f.ProjectSlug == "" || f.PipelineID == "" || sp.resolve == byJob && f.WorkflowID == "" ||
		!literal(f.PipelineID) || !literal(f.WorkflowID) && sp.resolve == byJob {
		return refused(answer, "scope", "The CircleCI lookup did not say which project this id belongs to, so nothing ran.", "Run the command again. If it fails the same way, ask the human to run it on the host.")
	}
	if r := checkRoot(input.Roots, f.ProjectSlug); r != nil {
		answer.Refused = r
		return answer
	}
	var chain []callbroker.Resource
	switch sp.resolve {
	case byWorkflow:
		chain = []callbroker.Resource{{Type: "workflow", ID: id}, {Type: "pipeline", ID: f.PipelineID}, {Type: "project", ID: f.ProjectSlug}}
	default:
		chain = []callbroker.Resource{{Type: "job", ID: id}, {Type: "workflow", ID: f.WorkflowID}, {Type: "pipeline", ID: f.PipelineID}, {Type: "project", ID: f.ProjectSlug}}
	}
	if !sp.write {
		chain = chain[len(chain)-1:]
	}
	return build(answer, input, sp, args, f.ProjectSlug, chain)
}

// build assembles the read or write for a call whose project is settled. chain is the
// resolved chain, or nil for a project-scoped call.
func build(answer callbroker.Answer, input callbroker.CLIInput, sp *spec, args parsed, project string, chain []callbroker.Resource) callbroker.Answer {
	root := callbroker.Resource{Type: "project", ID: project}
	if chain == nil {
		chain = []callbroker.Resource{root}
		if sp.leaf != "" {
			chain = append([]callbroker.Resource{{Type: sp.leaf, ID: args.pos[0]}}, chain...)
		}
	}
	if !sp.write {
		return readAnswer(answer, input, []callbroker.Read{{Cell: sp.cell, Chain: chain, Description: desc(sp, args)}})
	}
	w := callbroker.Write{Cell: sp.cell, Chain: chain, Description: desc(sp, args)}
	if sp.cell == "trigger_pipelines" && args.branch != "" {
		// Offered to the declared follows rule (git's working-set branches).
		w.Facts = map[string]string{"branch": args.branch}
	}
	answer.Classification = &callbroker.Classification{Argv: append([]string(nil), input.Argv...), StdinSHA256: input.StdinSHA256, Writes: []callbroker.Write{w}}
	return answer
}

// extract names the pipeline a triggering call created, from the host CLI's redacted JSON
// output, so it joins the working set (joins_working_set cell = "trigger_pipelines").
func extract(answer callbroker.Answer, input callbroker.CLIInput, sp *spec, args parsed) callbroker.Answer {
	if sp.cell != "trigger_pipelines" || input.Execution == nil || input.Execution.ExitCode != 0 || args.project == "" {
		return refused(answer, "unsupported", "This call created nothing that yolo can name, so yolo cannot track it.", "Run `circleci run list --project gh/<org>/<repo>` to find it")
	}
	if r := checkRoot(input.Roots, args.project); r != nil {
		answer.Refused = r
		return answer
	}
	var out struct {
		ID         string `json:"id"`
		PipelineID string `json:"pipeline_id"`
	}
	if err := json.Unmarshal([]byte(input.Execution.Stdout), &out); err != nil {
		return refused(answer, "unsupported", "The trigger printed no JSON naming the pipeline it started, so yolo cannot track it.", "Run the trigger with --json so yolo can track the pipeline it starts.")
	}
	id := out.PipelineID
	if id == "" {
		id = out.ID
	}
	if !literal(id) {
		return refused(answer, "unsupported", "The trigger printed no pipeline id, so yolo cannot track the pipeline it started.", "Run the trigger with --json so yolo can track the pipeline it starts.")
	}
	answer.Joined = []callbroker.JoinedResource{{Cell: "trigger_pipelines", Chain: []callbroker.Resource{{Type: "pipeline", ID: id}, {Type: "project", ID: args.project}}}}
	return answer
}

func refused(answer callbroker.Answer, class, reason, next string) callbroker.Answer {
	answer.Refused = &callbroker.Refusal{Class: class, Reason: reason, NextStep: next}
	return answer
}

// refusedCommand names the explicit refusals of docs/reference/pack-brokers.md §11.3, each with
// the next step, before any grammar is considered. It never offers an HTTP fallback.
func refusedCommand(argv []string) *callbroker.Refusal {
	host := "Run the command on the host with your own login; the broker never runs it"
	r := func(reason, next string) *callbroker.Refusal {
		return &callbroker.Refusal{Class: "unsupported", Reason: reason, NextStep: next}
	}
	two := ""
	if len(argv) > 1 {
		two = argv[1]
	}
	switch argv[0] {
	case "api":
		return r("`circleci api` is a raw passthrough to every API version and would skip every limit this pack sets", "Use a named verb such as `circleci run list --project gh/<org>/<repo>`; otherwise run it on the host")
	case "auth", "setting", "settings":
		return r("`circleci "+argv[0]+"` prints, moves or redirects the host credential", "Ask the human to run `circleci auth login` on the host; the credential never enters the jail")
	case "env":
		if two == "subst" {
			return r("`circleci env subst` can print an injected token", host)
		}
	case "extension":
		return r("`circleci extension` runs or installs programs on the host", host)
	case "mcp":
		return r("`circleci mcp` serves on the host", host)
	case "completion", "update":
		if argv[0] == "update" || two == "install" {
			return r("`circleci "+argv[0]+"` installs or changes host programs", host)
		}
	case "preflight":
		if two == "run" {
			return r("`circleci preflight run` pushes a branch", "Push the branch with `git push` through the git broker, then trigger the pipeline")
		}
	case "runner":
		return r("`circleci runner` prints runner tokens or config", host)
	case "orb":
		if two == "publish" {
			return r("`circleci orb publish` is irreversible and organization-wide", host)
		}
	case "namespace":
		if two == "delete" {
			return r("`circleci namespace delete` is irreversible and organization-wide", host)
		}
	case "config":
		if two == "generate" {
			return r("`circleci config generate` writes host files", host)
		}
	case "migrate":
		return r("`circleci migrate` writes host files", host)
	case "project":
		if two == "link" {
			return r("`circleci project link` writes host files", host)
		}
	}
	for _, a := range argv {
		flag, _, _ := strings.Cut(a, "=")
		switch flag {
		case "-o", "--out", "--output", "--out-file", "--outfile", "--output-file":
			return r("`"+flag+"` writes a host file", "Run the same command without the flag; output streams to stdout")
		case "--host", "--token", "--endpoint", "--insecure-storage":
			return r("`"+flag+"` redirects or supplies the host credential", "Use the human's host login; the broker takes no host, token or endpoint flag")
		}
	}
	return nil
}
