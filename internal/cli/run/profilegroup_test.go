package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func probeConsumerPack(t *testing.T, name, bin string) *packload.Pack {
	t.Helper()
	root := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"` + name + `","contributes":[{"kind":"program","bin":"` + bin + `","via":"npm","package":"@acme/` + bin + `","protocols":["openai"]}]}`
	if err := os.WriteFile(filepath.Join(root, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	p, problems := packload.LoadDir(root, name)
	if len(problems) != 0 {
		t.Fatalf("loading %s: %v", name, problems)
	}
	return p
}

// A bare profile is selected for every provider-consuming program a pack installs
// (config.ReceiversOf), excluding non-LLM [[program]] binaries without a provider/model
// consumer surface (such as agy and chrome-devtools-mcp). The launch explains a shared
// unreached reason once for the provider-consuming programs and gives one next step for the
// group, without naming non-LLM tools.
// Driven through noteUseProfiles, so deleting the grouping call fails here.
func TestABareProfileExplainsASharedReasonOnceForEveryProgram(t *testing.T) {
	packs := []*packload.Pack{officialPack(t, "claude"), officialPack(t, "copilot"),
		probeConsumerPack(t, "probe", "probe"), officialPack(t, "agy"),
		officialPack(t, "chrome-devtools"), officialPack(t, "bedrock"), officialPack(t, "aws-auth")}
	got := profileLineChannelWith(t, packs, func(o *Options) { o.ProfileName = "bedrock" }, emptyEnv(), nil)
	var unreached []string
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "reaches nothing for") {
			unreached = append(unreached, line)
		}
	}
	if len(unreached) != 1 {
		t.Fatalf("want one reaches-nothing line, got %d:\n%s", len(unreached), got)
	}
	line := unreached[0]
	if n := strings.Count(line, "has no address, only the platform"); n != 1 {
		t.Errorf("the shared reason is said %d times, want once:\n%s", n, line)
	}
	for _, want := range []string{"copilot and probe", "-p copilot= -p probe=", "-p <program>=<name>"} {
		if !strings.Contains(line, want) {
			t.Errorf("line lacks %q:\n%s", want, line)
		}
	}
	for _, unwanted := range []string{"agy", "chrome-devtools-mcp"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("non-LLM program %q must not appear in profile disclosure or warnings:\n%s", unwanted, got)
		}
	}
}
