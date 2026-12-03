package callbroker

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// FuzzCLIAndHTTPCallPrep fuzzes the pure preparation steps that sit between an
// untrusted jail request and a pack's classifier: header filtering, raw field
// validation, strict frame decoding and operation normalization. Every oracle
// below is spelled independently of the code under test. Seed execution is part
// of the short package gate; fuzzing never starts a tool.
func FuzzCLIAndHTTPCallPrep(f *testing.F) {
	f.Add("GET", "/v1/items", "a=b", "Authorization", "x-ok", uint8(0), uint8(0), "list", "alpha", "team:alpha")
	f.Add("POST", "http://evil/x", "", "Host", "x-ok", uint8(1), uint8(1), "create", "task", "team:beta")
	f.Add("GET", "/a?b", "q\r\nX: y", "yolo-verdict", "Yolo-Request", uint8(2), uint8(2), "get", "project", "team:alpha")
	f.Add("GE T", "*", "#frag", "COOKIE", "cookie", uint8(1), uint8(3), "", "", "")
	f.Fuzz(func(t *testing.T, method, path, query, header, approvedHeader string, depth, caseMode uint8, cell, id, root string) {
		checkHTTPFieldOracle(t, method, path, query)
		checkHeaderFiltering(t, header, approvedHeader, caseMode)
		checkDuplicateKeyRejection(t, header, depth, caseMode)
		checkNormalizedOperations(t, cell, id, root)
	})
}

func foldCase(s string, mode uint8) string {
	switch mode % 3 {
	case 0:
		return strings.ToUpper(s)
	case 1:
		return strings.ToLower(s)
	}
	out := []byte(s)
	for i, b := range out {
		if i%2 == 0 && b >= 'a' && b <= 'z' {
			out[i] = b - 'a' + 'A'
		}
	}
	return string(out)
}

func isBlockedOracle(name string) bool {
	n := strings.ToLower(name)
	return n == "host" || n == "authorization" || n == "cookie" || strings.HasPrefix(n, "yolo-")
}

func checkHTTPFieldOracle(t *testing.T, method, path, query string) {
	t.Helper()
	err := validateHTTPFields(method, path, query)
	mustReject := !strings.HasPrefix(path, "/") || // opaque ("*", "mailto:x") and absolute ("http://h/x") forms
		strings.ContainsAny(path, "\x00\r\n?#") || strings.ContainsAny(query, "\x00\r\n#")
	if mustReject && err == nil {
		t.Fatalf("validateHTTPFields accepted method=%q path=%q query=%q", method, path, query)
	}
	if err == nil {
		for _, bad := range []string{"\x00", "\r", "\n", "#"} {
			if strings.Contains(path+query, bad) {
				t.Fatalf("accepted %q in %q%q", bad, path, query)
			}
		}
	}
	for _, scheme := range []string{"http://", "https://", "ftp://"} {
		if validateHTTPFields("GET", scheme+"host"+path, query) == nil {
			t.Fatalf("absolute URL accepted: %q", scheme+"host"+path)
		}
	}
	for _, bad := range []string{"\x00", "\r", "\n", "?", "#"} {
		if validateHTTPFields("GET", "/p"+bad, "") == nil {
			t.Fatalf("path byte %q accepted", bad)
		}
	}
}

func checkHeaderFiltering(t *testing.T, header, approvedHeader string, mode uint8) {
	t.Helper()
	names := []string{header, approvedHeader, "Host", "Authorization", "Cookie", "Yolo-Anything", "x-ok"}
	var headers []HTTPHeader
	var approved []string
	for _, n := range names {
		headers = append(headers, HTTPHeader{Name: foldCase(n, mode), Values: []string{"v"}}, HTTPHeader{Name: n, Values: []string{"v"}})
		approved = append(approved, n)
	}
	call := HTTPCall{Method: "GET", Path: "/ok", Headers: headers}
	// Selecting a blocked name is itself refused, so the broker cannot be told to forward one.
	if got, err := prepareHTTPCall(call, approved); err == nil {
		assertNoBlocked(t, got)
	}
	var safe []string
	for _, n := range approved {
		if !isBlockedOracle(n) {
			safe = append(safe, foldCase(n, mode+1))
		}
	}
	got, err := prepareHTTPCall(call, safe)
	if err == nil {
		assertNoBlocked(t, got)
		for _, h := range got.Headers {
			ok := false
			for _, s := range safe {
				ok = ok || strings.EqualFold(s, h.Name)
			}
			if !ok {
				t.Fatalf("unapproved header %q survived", h.Name)
			}
		}
	}
	for _, blocked := range []string{"Host", "Authorization", "Cookie", "Yolo-Verdict", "yolo-" + header} {
		for m := uint8(0); m < 3; m++ {
			name := foldCase(blocked, m)
			if _, err := prepareHTTPCall(call, []string{name}); err == nil && validHTTPToken(name) {
				t.Fatalf("approving blocked header %q was accepted", name)
			}
			out, err := prepareHTTPCall(HTTPCall{Method: "GET", Path: "/", Headers: []HTTPHeader{{Name: name, Values: []string{"v"}}}}, nil)
			if err == nil {
				assertNoBlocked(t, out)
			}
		}
	}
}

func assertNoBlocked(t *testing.T, call HTTPCall) {
	t.Helper()
	for _, h := range call.Headers {
		if isBlockedOracle(h.Name) {
			t.Fatalf("blocked header %q survived prepareHTTPCall", h.Name)
		}
	}
}

func checkDuplicateKeyRejection(t *testing.T, header string, depth, mode uint8) {
	t.Helper()
	name, _ := json.Marshal(header)
	hdr := `{"name":` + string(name) + `,"values":["v"]`
	call := `{"method":"GET","path":"/","query":"","headers":[%HDR%],"body_present":false,"body_base64":""}`
	frame := `{"op":"call","http":%CALL%}`
	dupKey := func(k string) string {
		if mode%2 == 0 {
			return k // exact duplicate
		}
		return strings.ToUpper(k[:1]) + k[1:] // case-folded duplicate
	}
	switch depth % 3 {
	case 0:
		frame = `{"op":"call","http":%CALL%,"` + dupKey("op") + `":"call"}`
	case 1:
		call = strings.Replace(call, `"body_base64":""}`, `"body_base64":"","`+dupKey("path")+`":"/"}`, 1)
	case 2:
		hdr += `,"` + dupKey("name") + `":"x"`
	}
	hdr += `}`
	raw := strings.Replace(strings.Replace(strings.Replace(frame, "%CALL%", call, 1), "%HDR%", hdr, 1), "%HDR%", hdr, 1)
	if !json.Valid([]byte(raw)) {
		return
	}
	if err := validateHTTPBrokerFrame([]byte(raw)); err == nil {
		t.Fatalf("duplicate key (mode %d depth %d) accepted: %s", mode, depth, raw)
	}
	// The same document with no duplicate injected is the control: only the duplicate may be why it failed.
	if err := rejectDuplicateJSONFields([]byte(`{"a":{"b":[{"c":1,"d":2}]},"e":1}`)); err != nil {
		t.Fatalf("control rejected: %v", err)
	}
	if rejectDuplicateJSONFields([]byte(`{"a":{"b":[{"c":1,"c":2}]}}`)) == nil {
		t.Fatal("nested duplicate accepted")
	}
}

func checkNormalizedOperations(t *testing.T, cell, id, root string) {
	t.Helper()
	cells := []loopholedecl.CallBrokerCell{{Name: "list", Kind: "read"}, {Name: "get", Kind: "read"}, {Name: "create"}}
	c := Classifier{Source: "fixture", Roots: []string{"team:alpha"}, Resources: []loopholedecl.CallBrokerResource{{Type: "project"}, {Type: "task", Parent: "project"}}, Cells: cells, ReadGrant: true}
	chains := [][]Resource{
		{{Type: "project", ID: id}},
		{{Type: "task", ID: id}, {Type: "project", ID: root}},
		{{Type: "project", ID: "team:alpha"}},
	}
	for _, chain := range chains {
		call := &Classification{
			Reads:  [][]Resource{chain},
			Writes: []Write{{Cell: cell, Chain: chain, Description: "fuzz write"}},
		}
		call.ReadDescriptors = []Read{{Cell: cell, Chain: chain}}
		if err := c.normalizeOperations(call, typedClassifierVersion, false, false); err != nil {
			continue
		}
		for _, op := range call.Operations {
			declared := false
			for _, dc := range cells {
				declared = declared || dc.Name == op.Cell
			}
			if !declared {
				t.Fatalf("operation names undeclared cell %q", op.Cell)
			}
			if len(op.Chain) == 0 || op.Chain[len(op.Chain)-1].ID != "team:alpha" {
				t.Fatalf("operation leaves the approved root: %+v", op.Chain)
			}
		}
	}
}
