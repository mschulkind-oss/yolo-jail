package configmigrate

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// Every line of the activation layer names the step that makes it agree, and the refusal prints
// it under the line.
func TestEveryActivationDifferenceNamesItsNextStep(t *testing.T) {
	diffs := activationNextSteps([]Difference{
		{Layer: loopholeActivationLayer, Path: "aws-auth.enabled", Before: "false", After: "true"},
		{Layer: loopholeActivationLayer, Path: "journal.enabled", Before: "true", After: "false"},
		{Layer: loopholeActivationLayer, Path: "aws-auth.settings", Before: `{"profile": "a"}`, After: "(absent)"},
		{Layer: loopholeActivationLayer, Path: "audio.enabled", Before: "false", After: "true"},
		{Layer: loopholeActivationLayer, Path: "github-broker.enabled", Before: "true", After: "false"},
	}, shippedLoopholePacks(packload.Embedded()))
	for i, wants := range [][]string{
		// An off-switch loophole runs whenever its pack is selected: the old file keeps it off,
		// and no "enabled": true is needed to run it.
		{"write `off = true` under [allow.aws-auth]", "remove the `\"enabled\": false`", "`yolo config migrate`"},
		// Grants are built, so the next step is the pack line that runs it, never a wait.
		{"`yolo pack add journal`", "`yolo config migrate`"},
		// The settings step deletes what cannot be kept and never says "enabled": true, which
		// would turn on a loophole the old file keeps off.
		{"loopholes.aws-auth", "`yolo config migrate`"},
		{`"enabled": true under loopholes.audio`, `remove "audio" from packs`, "`yolo config migrate`"},
		// The step names the pack that ships the loophole, through the shipped manifests: there
		// is no github-broker pack.
		{"`yolo pack add github`"},
	} {
		for _, want := range wants {
			if !strings.Contains(diffs[i].Next, want) {
				t.Errorf("%s: next = %q, want it to contain %q", diffs[i].Path, diffs[i].Next, want)
			}
		}
	}
	if strings.Contains(diffs[2].Next, `"enabled": true`) {
		t.Errorf("the settings step advises enabled: true: %q", diffs[2].Next)
	}
	text := (&InequalityError{Plan: &MigrationPlan{Differences: diffs}}).Error()
	if !strings.Contains(text, "\n    next: "+diffs[0].Next) {
		t.Errorf("the refusal does not print the next step:\n%s", text)
	}
}
