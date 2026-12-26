package callbroker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

func (h *HTTPHandler) verifyHTTPNativeWriteChains(ctx context.Context, jail string, writes []Write) error {
	chains := make([][]Resource, 0, len(writes))
	for _, write := range writes {
		chains = append(chains, write.Chain)
	}
	return h.verifyHTTPNativeReads(ctx, jail, chains)
}

// verifyHTTPNativeReads obtains each declared parent from a new host read.
// Neither the classifier's chain nor a prior request's fact proves ancestry.
func (h *HTTPHandler) verifyHTTPNativeReads(ctx context.Context, jail string, reads [][]Resource) error {
	seen := make(map[Resource]string)
	for _, chain := range reads {
		if len(chain)-1 > maxLookupRounds {
			return errors.New("this resource is nested too deeply for yolo to check where it belongs, so nothing was sent. Name a resource closer to the top")
		}
		for i := 0; i+1 < len(chain); i++ {
			child, claimedParent := chain[i], chain[i+1]
			lookup, err := nativeHTTPLookup(h.input.Lookups, child.Type)
			if err != nil {
				return err
			}
			parent, err := h.readHTTPNativeParent(ctx, jail, lookup, child)
			if err != nil {
				return err
			}
			if prior, found := seen[child]; found && prior != parent {
				return errors.New("the resource moved while yolo was checking where it belongs, so nothing was sent. Check the resource on the host, then send the request again")
			}
			seen[child] = parent
			if claimedParent.ID != parent {
				return errors.New("the resource belongs somewhere other than where the pack said, so nothing was sent. Check the resource on the host, then send the request again")
			}
		}
	}
	return nil
}

func nativeHTTPLookup(lookups []loopholedecl.CallBrokerLookup, resource string) (loopholedecl.CallBrokerLookup, error) {
	var matched loopholedecl.CallBrokerLookup
	for _, lookup := range lookups {
		if lookup.HTTPResource == resource {
			if matched.Name != "" {
				return matched, errors.New("the pack gives two different ways to look up this resource, so nothing was sent. This is a bug in the pack: report it to the pack's author")
			}
			matched = lookup
		}
	}
	if matched.Name == "" || matched.HTTPMethod != "GET" || !strings.Contains(matched.HTTPPath, "{id}") {
		return matched, errors.New("the pack does not say how to look up this resource, so nothing was sent. This is a bug in the pack: report it to the pack's author. Running the call again will fail the same way")
	}
	return matched, nil
}

func (h *HTTPHandler) readHTTPNativeParent(ctx context.Context, jail string, lookup loopholedecl.CallBrokerLookup, child Resource) (string, error) {
	return h.readHTTPNativeParentWithFact(ctx, jail, lookup, child, nil)
}

func (h *HTTPHandler) readHTTPNativeParentWithFact(ctx context.Context, jail string, lookup loopholedecl.CallBrokerLookup, child Resource, fact *json.RawMessage) (parent string, err error) {
	if h.input.Version == callbrokerinput.SnapshotLaunchVersion && !snapshotTransactionHeld(ctx) {
		if _, held := ctx.Value(workingStateKey{}).(workingState); !held {
			// The transaction below holds the source lock, which the store snapshot also takes.
			working, now, err := h.workingFor(ctx)
			if err != nil {
				return "", err
			}
			ctx = withWorkingState(ctx, working, now)
		}
		err = h.snapshotReadTransaction(ctx, func(ctx context.Context) error {
			var err error
			parent, err = h.readHTTPNativeParentWithFact(ctx, jail, lookup, child, fact)
			return err
		})
		return parent, err
	}
	sf, _, err := h.currentAuthority()
	if err != nil {
		return "", err
	}
	if h.input.Executor != "core" {
		return "", errors.New("yolo cannot yet look things up for a pack that signs requests in its own way, so nothing was sent. Use a pack that lets yolo sign the request, or ask the human to do this on the host")
	}
	path := strings.ReplaceAll(lookup.HTTPPath, "{id}", url.PathEscape(child.ID))
	original := HTTPCall{Method: "GET", Path: path}
	classifier := h.classifier
	classifier.Roots = slices.Clone(sf.Repos)
	classifier.DefaultReadOnlyRoots = slices.Clone(sf.DefaultReadOnlyRoots)
	classified, err := classifier.ClassifyHTTP(ctx, original, h.input.HTTPBinding.HTTP.RequestHeaders)
	if err != nil || classified.Refused != nil || len(classified.Writes) != 0 || len(classified.Reads) != 1 || len(classified.Reads[0]) == 0 || classified.Reads[0][0] != child || !readAdmitted(sf, classified.Reads[0][len(classified.Reads[0])-1].ID) || !sameHTTPBytes(original, classified.Canonical) {
		return "", errors.New("a lookup this pack makes is not the plain read the pack declares, so nothing was sent. This is a bug in the pack: report it to the pack's author")
	}
	if err := h.gateHTTPLookup(ctx, classified); err != nil {
		return "", err
	}
	if _, _, err := h.currentAuthority(); err != nil {
		return "", err
	}
	if err := h.audit.RequiredContext(ctx, brokeraudit.Event{Event: "call-authorization", Service: h.input.Source, Jail: jail, Set: "read", Outcome: "authorized-before-lookup", CommandDigest: classified.CanonicalSHA256}); err != nil {
		return "", errors.New("yolo could not write its audit log, so nothing was sent. Ask the human to check the host's disk space and permissions, then send the request again")
	}
	credential, err := h.loadCredential(ctx, h.input.HTTPBinding.HTTP.Credential, []string{h.input.HTTPBinding.HTTP.Credential.Key})
	if err != nil {
		return "", err
	}
	if _, _, err := h.currentAuthority(); err != nil {
		return "", err
	}
	response, err := h.runStandingHTTP(ctx, classified.Canonical, credential)
	outcome := "refused"
	if response.PossibleTransmission {
		outcome = "ran"
	}
	h.audit.Append(brokeraudit.Event{Event: "lookup", Service: h.input.Source, Jail: jail, Set: "read", Outcome: outcome, CommandDigest: classified.CanonicalSHA256})
	if errors.Is(err, errFrontWithdrawn) {
		return "", err
	}
	if err != nil || response.Status != 200 {
		return "", errors.New("the lookup of this resource failed or returned nothing usable, so nothing was sent. Check the resource on the host, then send the request again")
	}
	if err := rejectDuplicateJSONFields(response.Body); err != nil {
		return "", errors.New("the lookup of this resource returned duplicate or extra fields, so nothing was sent. Check the resource on the host, then send the request again")
	}
	id, err := httpPointerString(response.Body, lookup.HTTPIDPointer)
	if err != nil || id != child.ID {
		return "", errors.New("the lookup of this resource returned a different or missing id, so nothing was sent. Check the resource on the host, then send the request again")
	}
	if lookup.HTTPParentPointer != "" {
		parent, err = httpPointerString(response.Body, lookup.HTTPParentPointer)
		if err != nil || parent == "" || len(classified.Reads[0]) < 2 || classified.Reads[0][1].ID != parent {
			return "", errors.New("the lookup of this resource named a parent yolo does not know or that changed, so nothing was sent. Check the resource on the host, then send the request again")
		}
	} else if len(classified.Reads[0]) != 1 {
		return "", errors.New("the lookup of a top-level resource named a parent the pack does not declare, so nothing was sent. This is a bug in the pack: report it to the pack's author")
	}
	if _, _, err := h.currentAuthority(); err != nil {
		return "", err
	}
	if fact != nil {
		*fact = append((*fact)[:0], response.Body...)
	}
	return parent, nil
}

// gateHTTPLookup decides a native lookup's own read before any provider send. An HTTP lookup
// has no withheld form, so a read that refuses or asks, and that no live answer covers, is
// refused naming its line: the broker sends no exploratory provider read.
func (h *HTTPHandler) gateHTTPLookup(ctx context.Context, lookup HTTPResult) error {
	policy, err := h.operationPolicy(true)
	if err != nil {
		return err
	}
	working, now, err := h.workingFor(ctx)
	if err != nil {
		return err
	}
	read := Classification{Reads: lookup.Reads, Operations: lookup.Operations}
	if decided := decideBundle(policy, read, working, h.workspace, h.input.Source, now); decided.Verdict.Verdict != "runs" {
		table := policy.Decide(read.Operations, brokerstore.ResolveWorkspace(h.workspace), workingMembers(working, now))
		return fmt.Errorf("yolo needs a lookup to check where this resource belongs, but the rules do not allow it (%s), so nothing was sent. Ask the human to change that rule with yolo allow on the host, or run yolo request. Then send the request again", lineOf(table.Operations))
	}
	return nil
}

func (h *HTTPHandler) lookupHTTP(jail string) LookupReader {
	return func(ctx context.Context, declared loopholedecl.CallBrokerLookup, arguments []string) (json.RawMessage, error) {
		if len(arguments) != 1 || arguments[0] == "" || strings.ContainsAny(arguments[0], "\x00\r\n") {
			return nil, errors.New("a lookup this pack makes needs one valid id, so nothing was sent. This is a bug in the pack: report it to the pack's author")
		}
		bound, err := nativeHTTPLookup(h.input.Lookups, declared.HTTPResource)
		if err != nil || bound.Name != declared.Name || bound.HTTPPath != declared.HTTPPath {
			return nil, errors.New("the pack declares more than one way to look up this resource, so nothing was sent. This is a bug in the pack: report it to the pack's author")
		}
		var fact json.RawMessage
		_, err = h.readHTTPNativeParentWithFact(ctx, jail, bound, Resource{Type: bound.HTTPResource, ID: arguments[0]}, &fact)
		if err != nil {
			return nil, err
		}
		if len(fact) > classifierLimit {
			return nil, errors.New("the lookup answer is larger than 64 KiB, so nothing was sent. Ask for a smaller resource")
		}
		return fact, nil
	}
}

func (h *HTTPHandler) runStandingHTTP(ctx context.Context, canonical HTTPCall, credential string) (HTTPExecution, error) {
	prepared, err := h.httpClient.preflight(ctx, h.input.HTTPBinding.HTTP, canonical, credential)
	if err != nil {
		return HTTPExecution{}, err
	}
	defer prepared.close()
	if _, _, err := h.currentAuthority(); err != nil {
		return HTTPExecution{}, err
	}
	if err := ctx.Err(); err != nil {
		return HTTPExecution{}, err
	}
	if err := h.begin(); err != nil {
		return HTTPExecution{}, err
	}
	defer h.end()
	return prepared.send()
}

func sameHTTPBytes(a, b HTTPCall) bool {
	return a.Method == b.Method && a.Path == b.Path && a.Query == b.Query && a.BodyPresent == b.BodyPresent &&
		bytes.Equal(a.Body, b.Body) && sameHeaders(a.Headers, b.Headers)
}

// httpPointerString implements RFC 6901 object and array segments, selecting
// exactly one JSON string. Its returned bytes are never classifier authority.
func httpPointerString(body []byte, pointer string) (string, error) {
	var current json.RawMessage = bytes.TrimSpace(body)
	if pointer != "" {
		if !strings.HasPrefix(pointer, "/") {
			return "", errors.New("invalid JSON Pointer")
		}
		for _, part := range strings.Split(pointer[1:], "/") {
			var key strings.Builder
			for i := 0; i < len(part); i++ {
				if part[i] != '~' {
					key.WriteByte(part[i])
					continue
				}
				i++
				if i >= len(part) || part[i] != '0' && part[i] != '1' {
					return "", errors.New("invalid JSON Pointer escape")
				}
				if part[i] == '0' {
					key.WriteByte('~')
				} else {
					key.WriteByte('/')
				}
			}
			current = bytes.TrimSpace(current)
			if len(current) == 0 {
				return "", errors.New("JSON Pointer field missing")
			}
			switch current[0] {
			case '{':
				var object map[string]json.RawMessage
				if err := json.Unmarshal(current, &object); err != nil {
					return "", err
				}
				current = object[key.String()]
			case '[':
				var list []json.RawMessage
				index, err := strconv.Atoi(key.String())
				if err != nil || index < 0 || strconv.Itoa(index) != key.String() || json.Unmarshal(current, &list) != nil || index >= len(list) {
					return "", errors.New("JSON Pointer array index missing")
				}
				current = list[index]
			default:
				return "", errors.New("JSON Pointer crossed a scalar")
			}
		}
	}
	current = bytes.TrimSpace(current)
	if len(current) == 0 || current[0] != '"' {
		return "", errors.New("JSON Pointer did not select a string")
	}
	var result string
	if err := json.Unmarshal(current, &result); err != nil || result == "" || strings.IndexFunc(result, unicode.IsControl) >= 0 {
		return "", errors.New("JSON Pointer selected an invalid native ID")
	}
	return result, nil
}
