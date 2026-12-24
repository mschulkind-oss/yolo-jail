// Package callbroker validates selected pack classifiers before any call can become
// a decision. This package does not authorize or execute service calls.
package callbroker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

const classifierLimit = 64 << 10

// classifierDeadline bounds ONE classifier process: the checksum check, the
// exec and its answer. It does not cover the core-run lookups between rounds,
// the authority checks they make, or the host program a lookup executes, so a
// slow service or a busy host does not turn a legitimate call into a refusal.
const classifierDeadline = 2 * time.Second

// classificationBudget bounds a whole multi-round classification, lookups
// included, for a caller that brings no deadline of its own (a revalidation
// under the store's transaction); it is the CLI handler's per-call budget.
const classificationBudget = cliHandlerCallBudget
const maxLookupRounds = 3

// CLIInput is all the information supplied to a classifier: never a credential,
// host environment, endpoint, user config path or original stdin bytes.
type CLIInput struct {
	Version     string   `json:"version"`
	Front       string   `json:"front"`
	Argv        []string `json:"argv"`
	StdinSHA256 string   `json:"stdin_sha256"`
	Roots       []string `json:"roots"`
	// DefaultReadOnlyRoots are default-origin roots that admit reads only; a write must
	// match a workspace root in Roots.
	DefaultReadOnlyRoots []string `json:"default_read_only_roots,omitempty"`
	// AWSFence is a jail-requested selector, restricted to an approved EC2 root.
	AWSFence string       `json:"aws_fence,omitempty"`
	Facts    []LookupFact `json:"facts,omitempty"`
	// Execution is present only on the one extraction round after an allowed write ran
	// (ExtractCLIJoined): the bounded output of the host CLI the classifier may read the
	// created resource from. Never present on a classification round.
	Execution *ExecutionOutput `json:"execution,omitempty"`
}

// ExecutionOutput is what an allowed call printed, bounded to the classifier limit, handed to
// the classifier so it can name the resource the call created.
type ExecutionOutput struct {
	ExitCode  int    `json:"exit_code"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	Truncated bool   `json:"truncated,omitempty"`
}

// JoinedResource is the classifier's answer to an extraction round: the executed cell that
// created a resource and its chain, leaf first.
type JoinedResource struct {
	Cell  string     `json:"cell"`
	Chain []Resource `json:"chain"`
}

// LookupFact is one fact the classifier is given. A /2 fact carries exactly one of a value
// and the status "withheld", which names a lookup core did not send and has no data for.
type LookupFact struct {
	Name      string          `json:"name"`
	Arguments []string        `json:"arguments"`
	Value     json.RawMessage `json:"value,omitempty"`
	Status    string          `json:"status,omitempty"`
}

const withheldFactStatus = "withheld"

type LookupRequest struct {
	Name      string   `json:"name"`
	Arguments []string `json:"arguments"`
}

type Resource struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type Write struct {
	Kind string `json:"kind,omitempty"`
	Cell string `json:"cell"`
	// Candidates are the declared write cells a withheld fact would have chosen between: at
	// least two, unique, in place of Cell, and legal only after core withheld a lookup.
	Candidates  []string   `json:"candidates,omitempty"`
	Chain       []Resource `json:"chain"`
	Description string     `json:"description"`
	// Facts are the values a cross-source `follows` rule matches against the followed
	// source's working set, keyed by the declared follows fact name.
	Facts       map[string]string `json:"facts,omitempty"`
	kindPresent bool
	// followed is set by core, never the classifier: a live follows rule matched this
	// write's fact in the followed source's working set, so its table is working_set.
	followed bool
}

type Classification struct {
	Argv        []string     `json:"argv"`
	StdinSHA256 string       `json:"stdin_sha256"`
	Reads       [][]Resource `json:"reads,omitempty"`
	Writes      []Write      `json:"writes,omitempty"`
	// OutputFile is an optional jail-local destination path declared by a pack's
	// classifier when the host command streams its payload to stdout. Core streams
	// stdout frames to the jail-side forwarder, which writes them directly to
	// OutputFile inside the jail without buffering in memory or touching host paths.
	OutputFile string `json:"output_file,omitempty"`
	// StreamStdin requests full-duplex bidirectional stdin streaming between the
	// jail forwarder and the host command (for interactive or ProxyCommand tunnels
	// such as `aws ssm start-session`), bypassing upfront stdin buffering and the
	// short client connection deadline.
	StreamStdin     bool                     `json:"stream_stdin,omitempty"`
	ReadDescriptors []Read                   `json:"-"`
	Operations      []brokerpolicy.Operation `json:"-"`
	// Withheld are the lookups core did not send because read policy withheld them, in the
	// order the classifier asked. Never decoded: core records them.
	Withheld []WithheldLookup `json:"-"`
	// contextDigest is the identity of the execution context this call was routed to; core
	// sets it after classification, never the classifier, and "" is the default context.
	contextDigest string
	// facts are the lookup facts this classification was answered with, and factsRead is
	// whether at least one of them was a value core sent rather than a withheld one. Core
	// sets both; follows evaluate only after a lookup succeeded.
	facts     []LookupFact
	factsRead bool
}

type Refusal struct {
	Class    string `json:"class"`
	Reason   string `json:"reason"`
	NextStep string `json:"next_step"`
}

type Answer struct {
	Version        string          `json:"version"`
	Classification *Classification `json:"classification,omitempty"`
	Lookups        []LookupRequest `json:"lookups,omitempty"`
	Refused        *Refusal        `json:"refused,omitempty"`
	Local          bool            `json:"local,omitempty"`
	// Joined is the extraction branch: valid only on the round that was handed an Execution.
	Joined []JoinedResource `json:"joined,omitempty"`
}

// Classifier is the selected staged declaration and gate-approved scope, never a
// jail-supplied executable path. No service call is executed by ClassifyCLI.
type Classifier struct {
	Source     string
	Argv       []string
	Identities map[string]loopholedecl.CallBrokerProgramIdentity
	Roots      []string
	// DefaultReadOnlyRoots admit reads only; validateChain refuses a write that matches
	// only one of these.
	DefaultReadOnlyRoots []string
	Resources            []loopholedecl.CallBrokerResource
	Cells                []loopholedecl.CallBrokerCell
	Lookups              []loopholedecl.CallBrokerLookup
	// Joins is the declared joins_working_set; its follows facts bound Write.Facts and its
	// cell rules bound what an extraction may join.
	Joins        []loopholedecl.CallBrokerJoin
	ReadOverPost []string
	ReadGrant    bool // Declaration presence, not permission to execute a read.

	// deadline bounds one classifier process; zero means classifierDeadline.
	// Tests set it to exceed or stay within the bound deterministically.
	deadline time.Duration

	// withInvocationTimeout wraps each classifier invocation's context with its
	// per-process deadline; nil uses context.WithTimeout(ctx, c.invokeDeadline()).
	withInvocationTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

func (c Classifier) invokeDeadline() time.Duration {
	if c.deadline > 0 {
		return c.deadline
	}
	return classifierDeadline
}

func (c Classifier) startInvocationTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.withInvocationTimeout != nil {
		return c.withInvocationTimeout(ctx, c.invokeDeadline())
	}
	return context.WithTimeout(ctx, c.invokeDeadline())
}

// LookupReader is supplied by core only after it has checked a read grant and
// checked that the lookup's own classification is a standing read. Nil refuses
// every lookup, rather than turning a classifier's demand into authority.
type LookupReader func(context.Context, loopholedecl.CallBrokerLookup, []string) (json.RawMessage, error)

func (c Classifier) ClassifyCLI(ctx context.Context, argv []string, stdin []byte, read LookupReader) (Answer, error) {
	return c.ClassifyCLIDigest(ctx, argv, fmt.Sprintf("%x", sha256.Sum256(stdin)), read)
}

// ClassifyCLIDigest replays the classifier from the command's recorded stdin hash.
// The classifier protocol receives only the hash, never stdin bytes; the actual
// invocation hashes its own original stdin before dispatch.
func (c Classifier) ClassifyCLIDigest(ctx context.Context, argv []string, stdinSHA256 string, read LookupReader) (Answer, error) {
	if len(stdinSHA256) != 64 {
		return Answer{}, errors.New("yolo could not check the input to this command, so nothing ran. Run the command again")
	}
	for _, digit := range stdinSHA256 {
		if !strings.ContainsRune("0123456789abcdef", digit) {
			return Answer{}, errors.New("yolo could not check the input to this command, so nothing ran. Run the command again")
		}
	}
	if c.Source == "" || len(c.Argv) == 0 || len(argv) == 0 {
		return Answer{}, errors.New("yolo has no pack settings for this command, so nothing ran. Restart the jail with the pack selected")
	}
	ctx, cancel := context.WithTimeout(ctx, classificationBudget)
	defer cancel()
	input := CLIInput{Version: "yolo.call-broker-classifier/1", Front: "cli", Argv: append([]string(nil), argv...),
		StdinSHA256: stdinSHA256, Roots: append([]string(nil), c.Roots...), DefaultReadOnlyRoots: append([]string(nil), c.DefaultReadOnlyRoots...), AWSFence: awsFenceSelectorOf(ctx)}
	var negotiation classifierNegotiation
	var withheld []WithheldLookup
	round := 0
	for process := 0; process < maxLookupRounds+2; process++ {
		answer, err := c.invoke(ctx, input)
		if err != nil {
			return Answer{}, fmt.Errorf("the %s pack could not tell what this command would change (%w), so nothing ran. Report this to the pack's author. Running it again will fail the same way", c.Source, err)
		}
		upgrade, err := negotiation.upgrade(c, process == 0, input.Version, answer.Version,
			answer.Classification != nil && len(answer.Classification.Reads) != 0, len(answer.Lookups) != 0)
		if err != nil {
			return Answer{}, err
		}
		if err := c.validateMode(answer, input, upgrade); err != nil {
			return Answer{}, fmt.Errorf("the %s pack could not tell what this command would change (%w), so nothing ran. Report this to the pack's author. Running it again will fail the same way", c.Source, err)
		}
		if upgrade {
			input.Version = typedClassifierVersion
			continue
		}
		if len(answer.Lookups) == 0 {
			if answer.Classification != nil {
				answer.Classification.Withheld = withheld
				answer.Classification.facts = slices.Clone(input.Facts)
				answer.Classification.factsRead = slices.ContainsFunc(input.Facts, func(f LookupFact) bool { return f.Status != withheldFactStatus })
			}
			return answer, nil
		}
		if round == maxLookupRounds {
			return Answer{}, fmt.Errorf("the %s pack asked for more than three lookups, so nothing ran. Report this to the pack's author. Running it again will fail the same way", c.Source)
		}
		if read == nil {
			return Answer{}, fmt.Errorf("the %s pack needs a lookup that requires read access, so nothing ran. Run yolo request to ask for read access, then run the command again", c.Source)
		}
		round++
		for _, lookup := range answer.Lookups {
			if len(input.Facts) >= maxLookupFacts {
				return Answer{}, errors.New("the pack asked for too many lookups, so nothing ran. This is a bug in the pack: report it to the pack's author")
			}
			var declared *loopholedecl.CallBrokerLookup
			for i := range c.Lookups {
				if c.Lookups[i].Name == lookup.Name {
					declared = &c.Lookups[i]
					break
				}
			}
			if declared == nil {
				return Answer{}, fmt.Errorf("the %s pack asked for a lookup it does not declare, so nothing ran. Report this to the pack's author. Running it again will fail the same way", c.Source)
			}
			fact, err := read(ctx, *declared, lookup.Arguments)
			var held *WithheldLookup
			if errors.As(err, &held) {
				if negotiation.legacyLabel != typedClassifierVersion {
					return Answer{}, &WithheldFactError{Lookup: *held, Source: c.Source}
				}
				input.Version = typedClassifierVersion
				input.Facts = append(input.Facts, LookupFact{Name: lookup.Name, Arguments: lookup.Arguments, Status: withheldFactStatus})
				withheld = append(withheld, *held)
				continue
			}
			if err != nil {
				return Answer{}, fmt.Errorf("a lookup for the %s pack failed (%w), so nothing ran. Check that this pack has read access, then run the command again", c.Source, err)
			}
			if !json.Valid(fact) || len(fact) > classifierLimit {
				return Answer{}, fmt.Errorf("a lookup for the %s pack returned an answer yolo cannot use, so nothing ran. Report this to the pack's author. Running it again will fail the same way", c.Source)
			}
			input.Facts = append(input.Facts, LookupFact{Name: lookup.Name, Arguments: lookup.Arguments, Value: fact})
		}
	}
	return Answer{}, errors.New("the pack asked for too many lookups, so nothing ran. This is a bug in the pack: report it to the pack's author. Running it again will fail the same way")
}

func (c Classifier) invoke(ctx context.Context, input CLIInput) (Answer, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return Answer{}, err
	}
	if len(payload) > classifierLimit {
		return Answer{}, errors.New("classifier input exceeds 64 KiB")
	}
	raw, err := c.invokePayload(ctx, payload)
	if err != nil {
		return Answer{}, err
	}
	if err := rejectDuplicateJSONFields(raw); err != nil {
		return Answer{}, fmt.Errorf("classifier answer is not strict JSON: %w", err)
	}
	var answer Answer
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&answer); err != nil {
		return Answer{}, fmt.Errorf("classifier answer is not strict JSON: %w", err)
	}
	if decoder.Decode(new(any)) != io.EOF {
		return Answer{}, errors.New("classifier answer has trailing data")
	}
	return answer, nil
}

func (c Classifier) invokePayload(ctx context.Context, payload []byte) ([]byte, error) {
	ctx, cancel := c.startInvocationTimeout(ctx)
	defer cancel()
	binary := c.Argv[0]
	if strings.HasPrefix(binary, "{program:") && strings.HasSuffix(binary, "}") {
		identity, err := resolvePinnedProgramIdentity("classifier", binary, "", c.Identities)
		if err != nil {
			return nil, err
		}
		binary = identity.Path
	} else if binary == "yolo" {
		var err error
		binary, err = os.Executable()
		if err != nil {
			return nil, err
		}
	} else {
		return nil, errors.New("classifier must be selected staged program or yolo")
	}
	cmd := exec.Command(binary, c.Argv[1:]...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	cmd.Stdin = bytes.NewReader(payload)
	var stdout boundedAnswer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	if err := runOwnedGroup(ctx, cmd); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return nil, fmt.Errorf("classifier lifecycle failed: %w", err)
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("classifier timed out or was cancelled: %w", ctx.Err())
		}
		return nil, fmt.Errorf("classifier exited unsuccessfully: %w", err)
	}
	if stdout.tooLarge {
		return nil, errors.New("classifier answer exceeds 64 KiB")
	}
	return append([]byte(nil), stdout.Bytes()...), nil
}

type boundedAnswer struct {
	buffer   bytes.Buffer
	tooLarge bool
}

func (b *boundedAnswer) Bytes() []byte { return b.buffer.Bytes() }

func (b *boundedAnswer) Write(p []byte) (int, error) {
	if b.buffer.Len()+len(p) > classifierLimit {
		b.tooLarge = true
		return len(p), nil
	}
	return b.buffer.Write(p)
}

func (c Classifier) validate(a Answer, input CLIInput) error {
	return c.validateMode(a, input, false)
}

func (c Classifier) validateMode(a Answer, input CLIInput, provisional bool) error {
	if !compatibleClassifierVersion(a.Version, input.Version) {
		return errors.New("unknown classifier protocol version")
	}
	kinds := 0
	if a.Classification != nil {
		kinds++
	}
	if len(a.Lookups) != 0 {
		kinds++
	}
	if a.Refused != nil {
		kinds++
	}
	if a.Local {
		kinds++
	}
	if len(a.Joined) != 0 {
		kinds++
		if input.Execution == nil {
			return errors.New("classifier answered joined for a call that was not executed")
		}
	}
	if kinds != 1 {
		return errors.New("classifier must answer exactly one kind")
	}
	if a.Refused != nil && (a.Refused.Class == "" || a.Refused.Reason == "" || a.Refused.NextStep == "" ||
		len(a.Refused.Reason) > 512 || len(a.Refused.NextStep) > 512 ||
		termsafe.HasUnsafe(a.Refused.Reason) || termsafe.HasUnsafe(a.Refused.NextStep)) {
		return errors.New("classifier refusal is missing, unsafe or oversized")
	}
	if a.Local && !(len(input.Argv) == 1 && (input.Argv[0] == "--help" || input.Argv[0] == "--version" || input.Argv[0] == "version")) {
		return errors.New("classifier declared a non-local command local")
	}
	if len(a.Lookups) > 0 {
		for _, lookup := range a.Lookups {
			found := false
			for _, named := range c.Lookups {
				if named.Name == lookup.Name {
					found = true
					break
				}
			}
			if !found {
				return errors.New("unknown lookup")
			}
		}
	}
	if a.Classification == nil {
		return nil
	}
	call := a.Classification
	if len(call.Argv) == 0 || call.StdinSHA256 != input.StdinSHA256 || len(call.Reads)+len(call.Writes) == 0 {
		return errors.New("canonical call is empty or changed its stdin")
	}
	for _, word := range call.Argv {
		if strings.ContainsRune(word, 0) {
			return errors.New("canonical argv contains NUL")
		}
	}
	if call.OutputFile != "" {
		if call.OutputFile == "-" || len(call.OutputFile) > 4096 || strings.ContainsAny(call.OutputFile, "\x00\r\n") {
			return errors.New("canonical output_file is invalid")
		}
		if call.StreamStdin {
			return errors.New("canonical call cannot combine output_file with stream_stdin")
		}
	}
	withheldFact := slices.ContainsFunc(input.Facts, func(f LookupFact) bool { return f.Status == withheldFactStatus })
	return c.normalizeOperations(call, input.Version, provisional, withheldFact)
}

func (c Classifier) validateChain(chain []Resource) error {
	if len(chain) == 0 || len(chain) > len(c.Resources) {
		return errors.New("missing or cyclic resource chain")
	}
	parentOf := map[string]string{}
	for _, r := range c.Resources {
		parentOf[r.Type] = r.Parent
	}
	seen := map[string]bool{}
	for i, r := range chain {
		parent, ok := parentOf[r.Type]
		if !ok || r.ID == "" || seen[r.Type] || strings.ContainsAny(r.ID, "\x00\r\n") {
			return errors.New("undeclared resource or invalid resource chain")
		}
		seen[r.Type] = true
		if i+1 < len(chain) {
			if parent != chain[i+1].Type {
				return errors.New("resource parent chain changed")
			}
		} else if parent != "" {
			return errors.New("resource chain has no scope root")
		}
	}
	scope := chain[len(chain)-1].ID
	if slices.Contains(c.Roots, scope) || slices.Contains(c.DefaultReadOnlyRoots, scope) {
		return nil
	}
	return errors.New("resource is outside gate-approved scope")
}
