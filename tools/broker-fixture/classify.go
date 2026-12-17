package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// The classifiers below are the fixture packs' own classifier programs. A pack ships a
// classifier next to its manifest; core runs it with the bounded one-value JSON input of
// docs/reference/pack-brokers.md and trusts none of its authority claims. They never see a
// credential, a host path, or the fixture's endpoint.

const classifierVersion = "yolo.call-broker-classifier/1"

// fixtureParent names the project that owns each seeded work item. The fixture seeds exactly
// these two, and the classifier answers for no other.
var fixtureParent = map[string]string{"a1": "alpha", "b1": "beta"}

type classifierRefusal struct {
	Class    string `json:"class"`
	Reason   string `json:"reason"`
	NextStep string `json:"next_step"`
}
type classifierResource struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}
type classifierWrite struct {
	Cell        string               `json:"cell"`
	Chain       []classifierResource `json:"chain"`
	Description string               `json:"description"`
}

// classifierRead is a legacy read: the bare resource chain, leaf first.
type classifierRead = []classifierResource

// itemChain is an item's resource chain, leaf first. An item the fixture did not seed belongs to
// the first declared root, which is what a lookup probing an arbitrary id is asking.
func itemChain(id string, roots []string) []classifierResource {
	parent := fixtureParent[id]
	if parent == "" && len(roots) > 0 {
		parent = roots[0]
	}
	return []classifierResource{{Type: "item", ID: id}, {Type: "project", ID: parent}}
}

func refusal(class, reason, next string) map[string]any {
	return map[string]any{"version": classifierVersion, "refused": classifierRefusal{class, reason, next}}
}

// classifyCLI answers the fixture CLI front. The argv it sees is the program's argv without
// the program's own name: `fixturectl get a1` arrives as ["get","a1"].
func classifyCLI(in io.Reader, out io.Writer) error {
	var input struct {
		Argv        []string `json:"argv"`
		StdinSHA256 string   `json:"stdin_sha256"`
		Roots       []string `json:"roots"`
	}
	if err := json.NewDecoder(io.LimitReader(in, 64<<10)).Decode(&input); err != nil {
		return fmt.Errorf("classifier input: %w", err)
	}
	return json.NewEncoder(out).Encode(classifyCLIArgv(input.Argv, input.StdinSHA256, input.Roots))
}

func classifyCLIArgv(argv []string, stdin string, roots []string) map[string]any {
	for _, word := range argv {
		if strings.HasPrefix(word, "--") || strings.HasPrefix(word, "/") || strings.HasPrefix(word, "~") {
			return refusal("host-file-output", "the fixture CLI takes no option or host path",
				"Run the command without options or paths; the host program picks its own output.")
		}
	}
	classification := func(extra map[string]any) map[string]any {
		c := map[string]any{"argv": argv, "stdin_sha256": stdin}
		for k, v := range extra {
			c[k] = v
		}
		return map[string]any{"version": classifierVersion, "classification": c}
	}
	switch {
	case len(argv) == 2 && argv[0] == "get" && (fixtureParent[argv[1]] != "" || len(roots) > 0):
		return classification(map[string]any{"reads": []classifierRead{itemChain(argv[1], roots)}})
	case len(argv) == 3 && argv[0] == "update" && fixtureParent[argv[1]] != "" && argv[2] != "":
		return classification(map[string]any{"writes": []classifierWrite{{Cell: "update_items", Chain: itemChain(argv[1], roots),
			Description: "set work item " + argv[1] + " to " + argv[2]}}})
	case len(argv) == 1 && argv[0] == "whoami" && len(roots) > 0:
		return classification(map[string]any{"reads": []classifierRead{{{Type: "project", ID: roots[0]}}}})
	}
	return refusal("unsupported", "the fixture CLI classifier knows only get ITEM, update ITEM STATE and whoami",
		"Use one of those three commands.")
}

// classifyHTTP answers the fixture HTTP front: POST /graphql with an optional operationName,
// either in the URL query or in a JSON body.
func classifyHTTP(in io.Reader, out io.Writer) error {
	var input struct {
		Request struct {
			Method  string `json:"method"`
			Path    string `json:"path"`
			Query   string `json:"query"`
			Headers []struct {
				Name   string   `json:"name"`
				Values []string `json:"values"`
			} `json:"headers"`
			BodyPresent bool   `json:"body_present"`
			BodyBase64  string `json:"body_base64"`
		} `json:"request"`
	}
	if err := json.NewDecoder(io.LimitReader(in, 5<<20)).Decode(&input); err != nil {
		return fmt.Errorf("classifier input: %w", err)
	}
	body, err := base64.StdEncoding.DecodeString(input.Request.BodyBase64)
	if err != nil {
		return fmt.Errorf("classifier input body: %w", err)
	}
	r := input.Request
	answer := classifyGraphQLRequest(r.Method, r.Path, r.Query, r.BodyPresent, body)
	return json.NewEncoder(out).Encode(answer)
}

// httpBodyDigest is core's length-delimited body identity: the presence byte and the body,
// each preceded by its 8-byte big-endian length.
func httpBodyDigest(present bool, body []byte) string {
	h := sha256.New()
	part := func(b []byte) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
	flag := byte(0)
	if present {
		flag = 1
	}
	part([]byte{flag})
	part(body)
	return hex.EncodeToString(h.Sum(nil))
}

func classifyGraphQLRequest(method, path, rawQuery string, bodyPresent bool, body []byte) map[string]any {
	if method != "POST" || path != "/graphql" {
		return refusal("unsupported", "the fixture exposes only POST /graphql", "Send the operation to POST /graphql.")
	}
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return refusal("invalid-query", "the URL query is not valid", "Send only an operationName in the URL query.")
	}
	for key := range values {
		if key != "operationName" || len(values[key]) != 1 {
			return refusal("invalid-query", "only operationName may appear in the URL query", "Remove the other URL query keys.")
		}
	}
	operationName := values.Get("operationName")
	document := bytes.TrimSpace(body)
	if len(document) > 0 && document[0] == '{' {
		query, bodyName, isJSON, derr := decodeGraphQLJSONRequest(document)
		if derr != nil {
			return refusal("invalid-body", derr.Error(), "Send a GraphQL document or a JSON object with query and operationName.")
		}
		if isJSON {
			if operationName != "" && bodyName != "" && operationName != bodyName {
				return refusal("conflicting-operation", "the URL and body name different operations", "Name the operation once.")
			}
			document = []byte(query)
			if bodyName != "" {
				operationName = bodyName
			}
		}
	}
	op, perr := parseGraphQL(document, operationName)
	if perr != nil {
		return refusal(graphQLRefusalClass(perr), perr.Error(), "Send one valid named operation over the fixture's project and item fields.")
	}
	canonical := map[string]any{"method": "POST", "path": "/graphql", "query": rawQuery, "headers": []any{},
		"body": map[string]any{"mode": "original", "present": bodyPresent, "sha256": httpBodyDigest(bodyPresent, body)}}
	classification := map[string]any{"canonical": canonical}
	switch op.kind {
	case "query":
		var reads []classifierRead
		for _, f := range op.fields {
			switch f.name {
			case "project":
				reads = append(reads, classifierRead{{Type: "project", ID: f.args["id"]}})
			case "item":
				reads = append(reads, itemChain(f.args["id"], nil))
			}
		}
		classification["reads"] = reads
	case "mutation":
		var writes []classifierWrite
		for _, f := range op.fields {
			writes = append(writes, classifierWrite{Cell: "update_items", Chain: itemChain(f.args["id"], nil),
				Description: "set work item " + f.args["id"] + " to " + f.args["state"]})
		}
		classification["writes"] = writes
	}
	return map[string]any{"version": classifierVersion, "classification": classification}
}

func graphQLRefusalClass(err error) string {
	switch msg := err.Error(); {
	case strings.Contains(msg, "subscription"):
		return "subscription"
	case strings.Contains(msg, "ambiguous"), strings.Contains(msg, "unknown operationName"):
		return "operationName-required"
	case strings.Contains(msg, "unknown GraphQL fixture"):
		return "unknown-field"
	}
	return "invalid-graphql"
}

var errClassifierUsage = errors.New("usage: broker-fixture classify cli|http  (JSON classifier input on stdin)")

// signExec is the signing pack executor's program. Core hands a pack executor the canonical
// call as one JSON value on stdin (never argv), and the host environment its declaration
// names. It signs the canonical argv with the fixture's private signing key, runs the same
// service call the direct client makes, and prints the signature after the response, so a
// test can verify the key was used on the host and never reached the classifier or the jail.
func signExec(in io.Reader, out io.Writer) error {
	var call struct {
		Argv []string `json:"argv"`
	}
	if err := json.NewDecoder(io.LimitReader(in, 1<<20)).Decode(&call); err != nil || len(call.Argv) == 0 {
		return errors.New("sign-exec: canonical call missing on stdin")
	}
	dir := os.Getenv("FIXTURE_STATE_DIR")
	if dir == "" {
		return errors.New("sign-exec: FIXTURE_STATE_DIR is not set; the pack must declare it in env_from_host")
	}
	key, err := os.ReadFile(filepath.Join(dir, "synthetic-signing-key"))
	if err != nil {
		return fmt.Errorf("sign-exec: %w", err)
	}
	if err := client(dir, call.Argv); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "\nsigned:%s\n", fixtureSignature(key, call.Argv))
	return err
}

// fixtureSignature is HMAC-SHA256 over the canonical argv, NUL-separated.
func fixtureSignature(key []byte, argv []string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(strings.Join(argv, "\x00")))
	return hex.EncodeToString(mac.Sum(nil))
}
