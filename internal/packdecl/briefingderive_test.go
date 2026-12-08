package packdecl

import (
	"reflect"
	"strings"
	"testing"
)

func TestDecodeAcceptsDeclaredBriefingProducer(t *testing.T) {
	_, problems := Decode([]byte(`{"name":"house","contributes":[{"kind":"briefing","derive":"finishing","reads":[{"access":"git","optional":true}],"agents":["pi"]}]}`))
	if len(problems) != 0 {
		t.Fatalf("declared producer refused: %v", problems)
	}
}

func TestBriefingProducerJSONAndTOMLStrictTolerantParity(t *testing.T) {
	jsonSrc := []byte(`{
		"name": "house",
		"contributes": [
			{"kind": "intercept", "bin": "gh", "forward": ["yolo", "gh-proxy"]},
			{
				"kind": "briefing",
				"derive": "finishing",
				"reads": [{"access": "git", "optional": true}],
				"describes": ["intercept"],
				"agents": ["pi"]
			},
			{"kind": "briefing", "agents": ["claude"]}
		]
	}`)
	tomlSrc := []byte(`
name = "house"

[[intercept]]
bin = "gh"
forward = ["yolo", "gh-proxy"]

[[briefing]]
derive = "finishing"
reads = [{ access = "git", optional = true }]
describes = ["intercept"]
agents = ["pi"]

[[briefing]]
agents = ["claude"]
`)

	jm, jProbs := Decode(jsonSrc)
	if len(jProbs) != 0 {
		t.Fatalf("Decode(JSON) problems = %v", jProbs)
	}
	tm, tProbs := DecodeTOML(tomlSrc)
	if len(tProbs) != 0 {
		t.Fatalf("DecodeTOML problems = %v", tProbs)
	}

	jTol, jTolProbs, jSkip := DecodeTolerant(jsonSrc)
	if len(jTolProbs) != 0 || len(jSkip) != 0 {
		t.Fatalf("DecodeTolerant problems=%v skipped=%v", jTolProbs, jSkip)
	}
	tTol, tTolProbs, tSkip := DecodeTOMLTolerant(tomlSrc)
	if len(tTolProbs) != 0 || len(tSkip) != 0 {
		t.Fatalf("DecodeTOMLTolerant problems=%v skipped=%v", tTolProbs, tSkip)
	}

	jUse, jUseProbs, jUseSkip := DecodeForUse(jsonSrc)
	if len(jUseProbs) != 0 || len(jUseSkip) != 0 {
		t.Fatalf("DecodeForUse problems=%v skipped=%v", jUseProbs, jUseSkip)
	}
	tUse, tUseProbs, tUseSkip := DecodeTOMLForUse(tomlSrc)
	if len(tUseProbs) != 0 || len(tUseSkip) != 0 {
		t.Fatalf("DecodeTOMLForUse problems=%v skipped=%v", tUseProbs, tUseSkip)
	}

	for name, m := range map[string]*Manifest{
		"Decode":           jm,
		"DecodeTOML":       tm,
		"DecodeTolerant":   jTol,
		"DecodeTOMLTol":    tTol,
		"DecodeForUse":     jUse,
		"DecodeTOMLForUse": tUse,
	} {
		if len(m.Contributes) != 3 {
			t.Fatalf("%s: len(Contributes) = %d, want 3", name, len(m.Contributes))
		}
		prod := m.Contributes[1]
		if !prod.IsBriefingProducer() {
			t.Fatalf("%s: IsBriefingProducer() = false", name)
		}
		if prod.Derive != "finishing" {
			t.Errorf("%s: Derive = %q, want finishing", name, prod.Derive)
		}
		wantReads := ContributionReads{Access: []BriefingRead{{Access: "git", Optional: true}}}
		if !reflect.DeepEqual(prod.Reads, wantReads) {
			t.Errorf("%s: Reads = %+v, want %+v", name, prod.Reads, wantReads)
		}
		if !reflect.DeepEqual(prod.Describes, []Kind{KindIntercept}) {
			t.Errorf("%s: Describes = %+v, want [intercept]", name, prod.Describes)
		}
		if !reflect.DeepEqual(prod.Agents, []string{"pi"}) {
			t.Errorf("%s: Agents = %+v, want [pi]", name, prod.Agents)
		}
		if got := prod.SourceKey(); got != "briefing/finishing.md" {
			t.Errorf("%s: SourceKey() = %q, want briefing/finishing.md", name, got)
		}
		rem := m.Contributes[2]
		if rem.IsBriefingProducer() {
			t.Errorf("%s: remainder contribution reported IsBriefingProducer() = true", name)
		}
		if got := rem.SourceKey(); got != "" {
			t.Errorf("%s: remainder SourceKey() = %q, want empty", name, got)
		}
	}

	if tm.Contributes[1].Location.Line == 0 || tm.Contributes[1].Location.File != ManifestTOMLName {
		t.Errorf("TOML producer Location = %+v, want non-zero line in %s", tm.Contributes[1].Location, ManifestTOMLName)
	}
}

func TestBriefingProducerValidationRefusals(t *testing.T) {
	cases := []struct {
		name      string
		json      string
		toml      string
		wantSub   string
		strictAll bool // true if refused on tolerant path too
	}{
		{
			name:      "invalid slug uppercase",
			json:      `{"name":"p","contributes":[{"kind":"briefing","derive":"Finishing"}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nderive = \"Finishing\"\n",
			wantSub:   "lower-case slug",
			strictAll: true,
		},
		{
			name:      "invalid slug slash",
			json:      `{"name":"p","contributes":[{"kind":"briefing","derive":"a/b"}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nderive = \"a/b\"\n",
			wantSub:   "lower-case slug",
			strictAll: true,
		},
		{
			name:      "invalid slug underscore",
			json:      `{"name":"p","contributes":[{"kind":"briefing","derive":"a_b"}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nderive = \"a_b\"\n",
			wantSub:   "lower-case slug",
			strictAll: true,
		},
		{
			name:      "invalid slug trailing hyphen",
			json:      `{"name":"p","contributes":[{"kind":"briefing","derive":"a-"}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nderive = \"a-\"\n",
			wantSub:   "lower-case slug",
			strictAll: true,
		},
		{
			name:      "derive on non-briefing kind",
			json:      `{"name":"p","contributes":[{"kind":"skills","derive":"finishing"}]}`,
			toml:      "name = \"p\"\n[[skills]]\nderive = \"finishing\"\n",
			wantSub:   `does not take "derive"`,
			strictAll: true,
		},
		{
			name:      "derive on briefing destination",
			json:      `{"name":"p","contributes":[{"kind":"briefing","agent":"pi","into":".pi/AGENTS.md","derive":"finishing"}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nagent = \"pi\"\ninto = \".pi/AGENTS.md\"\nderive = \"finishing\"\n",
			wantSub:   `DESTINATION`,
			strictAll: true,
		},
		{
			name:      "from on producer",
			json:      `{"name":"p","contributes":[{"kind":"briefing","derive":"finishing","from":"briefing/a.md"}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nderive = \"finishing\"\nfrom = \"briefing/a.md\"\n",
			wantSub:   `takes no "from"`,
			strictAll: true,
		},
		{
			name:      "into on producer",
			json:      `{"name":"p","contributes":[{"kind":"briefing","derive":"finishing","into":".pi/AGENTS.md"}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nderive = \"finishing\"\ninto = \".pi/AGENTS.md\"\n",
			wantSub:   `takes no "into"`,
			strictAll: true,
		},
		{
			name:      "reads on non-producer briefing",
			json:      `{"name":"p","contributes":[{"kind":"briefing","reads":[{"access":"git"}]}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nreads = [{ access = \"git\" }]\n",
			wantSub:   `"reads" is only valid on a briefing producer`,
			strictAll: true,
		},
		{
			name:      "reads missing access name",
			json:      `{"name":"p","contributes":[{"kind":"briefing","derive":"finishing","reads":[{"optional":true}]}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nderive = \"finishing\"\nreads = [{ optional = true }]\n",
			wantSub:   "must not be empty",
			strictAll: true,
		},
		{
			name:      "reads duplicate access",
			json:      `{"name":"p","contributes":[{"kind":"briefing","derive":"finishing","reads":[{"access":"git"},{"access":"git","optional":true}]}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nderive = \"finishing\"\nreads = [{ access = \"git\" }, { access = \"git\", optional = true }]\n",
			wantSub:   `duplicate access source "git"`,
			strictAll: true,
		},
		{
			name:      "reads optional wrong type",
			json:      `{"name":"p","contributes":[{"kind":"briefing","derive":"finishing","reads":[{"access":"git","optional":"yes"}]}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nderive = \"finishing\"\nreads = [{ access = \"git\", optional = \"yes\" }]\n",
			wantSub:   "cannot unmarshal string",
			strictAll: true,
		},
		{
			name:      "reads string elements on producer",
			json:      `{"name":"p","contributes":[{"kind":"briefing","derive":"finishing","reads":["AGENTS.md"]}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nderive = \"finishing\"\nreads = [\"AGENTS.md\"]\n",
			wantSub:   "must be access objects",
			strictAll: true,
		},
		{
			name:      "reads object elements on instructions",
			json:      `{"name":"p","contributes":[{"kind":"instructions","agent":"claude","bin":"claude","reads":[{"access":"git"}]}]}`,
			toml:      "name = \"p\"\n[[instructions]]\nagent = \"claude\"\nbin = \"claude\"\nreads = [{ access = \"git\" }]\n",
			wantSub:   "not access objects",
			strictAll: true,
		},
		{
			name:      "duplicate derive name",
			json:      `{"name":"p","contributes":[{"kind":"briefing","derive":"finishing","agents":["pi"]},{"kind":"briefing","derive":"finishing","agents":["claude"]}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nderive = \"finishing\"\nagents = [\"pi\"]\n[[briefing]]\nderive = \"finishing\"\nagents = [\"claude\"]\n",
			wantSub:   `briefing/finishing.md`,
			strictAll: false,
		},
		{
			name:      "derive collides with declared from",
			json:      `{"name":"p","contributes":[{"kind":"briefing","derive":"finishing","agents":["pi"]},{"kind":"briefing","from":"briefing/finishing.md","agents":["claude"]}]}`,
			toml:      "name = \"p\"\n[[briefing]]\nderive = \"finishing\"\nagents = [\"pi\"]\n[[briefing]]\nfrom = \"briefing/finishing.md\"\nagents = [\"claude\"]\n",
			wantSub:   `briefing/finishing.md`,
			strictAll: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, jProbs := Decode([]byte(tc.json))
			if !strings.Contains(strings.Join(jProbs, "\n"), tc.wantSub) {
				t.Errorf("Decode(JSON) problems = %v, want substring %q", jProbs, tc.wantSub)
			}
			_, tProbs := DecodeTOML([]byte(tc.toml))
			tJoined := strings.Join(tProbs, "\n")
			if !strings.Contains(tJoined, tc.wantSub) {
				t.Errorf("DecodeTOML problems = %v, want substring %q", tProbs, tc.wantSub)
			}
			if !strings.Contains(tJoined, ManifestTOMLName) {
				t.Errorf("DecodeTOML problems = %v, want %s location", tProbs, ManifestTOMLName)
			}
			if tc.strictAll {
				_, jTolProbs, _ := DecodeTolerant([]byte(tc.json))
				if !strings.Contains(strings.Join(jTolProbs, "\n"), tc.wantSub) {
					t.Errorf("DecodeTolerant problems = %v, want substring %q", jTolProbs, tc.wantSub)
				}
				_, tTolProbs, _ := DecodeTOMLTolerant([]byte(tc.toml))
				if !strings.Contains(strings.Join(tTolProbs, "\n"), tc.wantSub) {
					t.Errorf("DecodeTOMLTolerant problems = %v, want substring %q", tTolProbs, tc.wantSub)
				}
			}
		})
	}
}

func TestBriefingProducerTolerantSkipsUnknownFieldWholeContribution(t *testing.T) {
	jsonSrc := []byte(`{
		"name": "house",
		"contributes": [
			{"kind": "briefing", "derive": "finishing", "future_field": true, "agents": ["pi"]},
			{"kind": "briefing", "agents": ["claude"]}
		]
	}`)
	tomlSrc := []byte(`
name = "house"

[[briefing]]
derive = "finishing"
future_field = true
agents = ["pi"]

[[briefing]]
agents = ["claude"]
`)

	jm, jProbs, jSkip := DecodeTolerant(jsonSrc)
	if len(jProbs) != 0 {
		t.Fatalf("DecodeTolerant problems = %v", jProbs)
	}
	if len(jSkip) != 1 || !strings.Contains(jSkip[0], "future_field") || !strings.Contains(jSkip[0], "finishing") {
		t.Fatalf("DecodeTolerant skipped = %v, want skip naming future_field and finishing", jSkip)
	}
	if len(jm.Contributes) != 1 || jm.Contributes[0].Derive != "" {
		t.Fatalf("DecodeTolerant kept %+v, want only remainder entry", jm.Contributes)
	}

	tm, tProbs, tSkip := DecodeTOMLTolerant(tomlSrc)
	if len(tProbs) != 0 {
		t.Fatalf("DecodeTOMLTolerant problems = %v", tProbs)
	}
	if len(tSkip) != 1 || !strings.Contains(tSkip[0], "future_field") || !strings.Contains(tSkip[0], "briefing[0]") {
		t.Fatalf("DecodeTOMLTolerant skipped = %v, want skip naming future_field and briefing[0]", tSkip)
	}
	if len(tm.Contributes) != 1 || tm.Contributes[0].Derive != "" {
		t.Fatalf("DecodeTOMLTolerant kept %+v, want only remainder entry", tm.Contributes)
	}
}
