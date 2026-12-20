package cli

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/gitremote"
)

func TestPredictionJSONGainsPlainExplanationFields(t *testing.T) {
	body := []byte(`{"schema":"yolo.access.prediction/1","source":"git","verdict":"asks","rule":"needs-approval","request_id":"r-ab12","next":[{"who":"human","where":"host","run":"yolo approve r-ab12"},{"who":"agent","where":"jail","run":"yolo wait r-ab12"}]}`)
	var got map[string]string
	var all map[string]json.RawMessage
	out := withPredictionExplanation(body)
	if err := json.Unmarshal(out, &all); err != nil {
		t.Fatal(err)
	}
	got = map[string]string{}
	for _, k := range []string{"decision", "why", "agent_next", "human_next"} {
		var v string
		if err := json.Unmarshal(all[k], &v); err != nil {
			t.Fatalf("field %s missing or not text in %s", k, out)
		}
		got[k] = v
	}
	if got["decision"] != "asks" || got["agent_next"] != "yolo wait r-ab12" || got["human_next"] != "yolo approve r-ab12" || got["why"] == "" {
		t.Fatalf("explanation = %v", got)
	}
	if string(all["verdict"]) != `"asks"` || string(all["request_id"]) != `"r-ab12"` {
		t.Fatalf("broker fields must survive: %s", out)
	}
}

func TestExplanationLeavesNonPredictionsAlone(t *testing.T) {
	body := []byte(`{"schema":"yolo.access/1","source":"git"}`)
	if string(withPredictionExplanation(body)) != string(body) {
		t.Fatal("status body must pass through unchanged")
	}
}

func TestAccessJSONForGitPushCarriesExplanation(t *testing.T) {
	setAccessTestUserPacks(t, "git")
	prediction := []byte(`{"schema":"yolo.access.prediction/1","source":"git","verdict":"refused","rule":"not-in-scope","next":[{"who":"human","where":"host","detail":"run yolo allow"}]}`)
	deps := accessDeps{gitCall: func(context.Context, string, []string, func(string) string) ([]byte, int) { return prediction, 0 }}
	out, errOut := accessFiles(t)
	code := runAccessWithDeps([]string{"--json", "--", "git", "push", "origin", "HEAD:refs/heads/x"}, deps, func(key string) string {
		switch key {
		case "YOLO_HOST_DIR":
			return "/synthetic-workspace"
		case gitremote.EndpointEnv:
			return "/git-endpoint"
		}
		return ""
	}, strings.NewReader(""), out, errOut)
	if code != 0 {
		t.Fatalf("exit=%d", code)
	}
	if _, err := out.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(out)
	var got map[string]string
	_ = json.Unmarshal(raw, &got)
	if got["decision"] != "refused" || got["human_next"] != "run yolo allow" || got["why"] == "" {
		t.Fatalf("--json must carry the explanation fields: %s", raw)
	}
}

// A withheld authority is in the plain-language why, and the host step is in human_next.
func TestExplanationNamesWithheldAuthority(t *testing.T) {
	body := []byte(`{"schema":"yolo.access.prediction/1","source":"git","verdict":"refused","rule":"one refusal","authority_error":"allow: expected a table","next":[{"who":"human","where":"host","run":"yolo check"}]}`)
	var all map[string]json.RawMessage
	if err := json.Unmarshal(withPredictionExplanation(body), &all); err != nil {
		t.Fatal(err)
	}
	var why, human string
	_ = json.Unmarshal(all["why"], &why)
	_ = json.Unmarshal(all["human_next"], &human)
	if !strings.Contains(why, "withheld") || !strings.Contains(why, "allow.git") || human != "yolo check" {
		t.Fatalf("why=%q human_next=%q", why, human)
	}
}
