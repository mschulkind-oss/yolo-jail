package jailcontent

import (
	"fmt"
	"strings"
)

const briefingStampPrefix = "<!-- yolo-briefing: "
const briefingStampSuffix = " -->"

// BriefingStamp is the machine-readable header comment embedded in every rendered
// briefing so yolo's launch and apply paths can verify that an artifact matches the
// active setup, confinement tier, and workspace before handing control to an agent
// (US-D6, docs/design/environment-manager-user-stories.md).
type BriefingStamp struct {
	Setup       string
	Confinement string
	Workspace   string
}

// FormatBriefingStamp formats st as the canonical HTML comment line.
func FormatBriefingStamp(st BriefingStamp) string {
	return fmt.Sprintf("%ssetup=%s confinement=%s workspace=%s%s",
		briefingStampPrefix, st.Setup, st.Confinement, st.Workspace, briefingStampSuffix)
}

// ParseBriefingStamp extracts the first yolo-briefing stamp comment from content.
func ParseBriefingStamp(content string) (BriefingStamp, bool) {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, briefingStampPrefix) || !strings.HasSuffix(trimmed, briefingStampSuffix) {
			continue
		}
		body := strings.TrimSuffix(strings.TrimPrefix(trimmed, briefingStampPrefix), briefingStampSuffix)
		var st BriefingStamp
		// workspace= is last and may contain spaces; extract setup= and confinement= first.
		setupTok, rest, ok := strings.Cut(body, " ")
		if !ok || !strings.HasPrefix(setupTok, "setup=") {
			return BriefingStamp{}, false
		}
		st.Setup = strings.TrimPrefix(setupTok, "setup=")
		confTok, wsTok, ok := strings.Cut(rest, " ")
		if !ok || !strings.HasPrefix(confTok, "confinement=") || !strings.HasPrefix(wsTok, "workspace=") {
			return BriefingStamp{}, false
		}
		st.Confinement = strings.TrimPrefix(confTok, "confinement=")
		st.Workspace = strings.TrimPrefix(wsTok, "workspace=")
		return st, true
	}
	return BriefingStamp{}, false
}

// VerifyBriefingStamp verifies that content carries a yolo-briefing stamp matching
// expected (setup, confinement, and workspace when expected.Workspace != "").
func VerifyBriefingStamp(content string, expected BriefingStamp) error {
	got, ok := ParseBriefingStamp(content)
	if !ok {
		return fmt.Errorf("briefing is missing its `%s...%s` stamp (expected setup=%s confinement=%s)",
			briefingStampPrefix, briefingStampSuffix, expected.Setup, expected.Confinement)
	}
	if got.Setup != expected.Setup || got.Confinement != expected.Confinement ||
		(expected.Workspace != "" && got.Workspace != expected.Workspace) {
		return fmt.Errorf("briefing stamp mismatch: file has setup=%s confinement=%s workspace=%s, "+
			"active launch expects setup=%s confinement=%s workspace=%s",
			got.Setup, got.Confinement, got.Workspace,
			expected.Setup, expected.Confinement, expected.Workspace)
	}
	return nil
}
