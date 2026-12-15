package config

import "testing"

// THE TIMING PRECEDENCE (docs/reference/pi-extension-store-builds.md XB-D18, YOLO-JAIL-50, and
// the implementation decision that extends OQ-PD31 to a tree's two governing packs): the owning
// agent pack's own entry, then the contributing pack's, then "*", then a top-level value, then
// next-launch by default; explicit "launch" and false are at the launch, and an entry that is no
// setting is absent.
func TestPackTimingDecisionPrecedence(t *testing.T) {
	const next, launch = AgentUpdatesNextLaunch, AgentUpdatesAtLaunch
	for _, c := range []struct {
		wire string
		want string
	}{
		{``, next},
		{`true`, next},
		{`false`, launch},
		{`"launch"`, launch},
		{`"next-launch"`, next},
		{`{"*":"next-launch"}`, next},
		{`{"*":"next-launch","pi":true}`, next},
		{`{"*":"next-launch","pi":"launch"}`, launch},
		{`{"*":"launch","pi":true}`, next},
		{`{"*":true,"pi":"next-launch"}`, next},
		{`{"*":"launch","pi":"next-launch"}`, next},
		{`{"matt":"next-launch"}`, next},
		{`{"pi":"launch","matt":"next-launch"}`, launch},
		{`{"*":"next-launch","matt":true}`, next},
		{`{"*":"next-launch","matt":"launch"}`, launch},
		{`{"pi":"later","*":"launch"}`, launch},
		{`{"pi":false}`, launch},
		{`{"pi":false,"*":"next-launch"}`, launch},
		{`{"other":"launch"}`, next},
		{`[1]`, next},
		{`not json`, next},
	} {
		if got := PackTimingDecision(c.wire, "pi", "matt"); got != c.want {
			t.Errorf("PackTimingDecision(%s, pi, matt) = %q, want %q", c.wire, got, c.want)
		}
	}
	// An owner-less tree reads its contributing pack alone.
	if got := PackTimingDecision(`{"*":"launch","matt":"next-launch"}`, "matt"); got != next {
		t.Errorf("an owner-less tree's own entry = %q, want next-launch", got)
	}
	if got := PackTimingDecision(`{"pi":"launch"}`, "matt"); got != next {
		t.Errorf("an owner-less tree read another pack's entry: %q", got)
	}
}
