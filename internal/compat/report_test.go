package compat

import (
	"strings"
	"testing"
)

func TestReportRenderDisclosure(t *testing.T) {
	rep := &Report{
		Tool:    "sandvault",
		Version: "1.32.0",
	}

	rep.Add(KindMirrored, "claude (sv claude)", "pack claude", "")
	rep.Add(KindApproximated, "workspace /Users/Shared/sv-you/repos/app", "workspace restricted to current directory", "")
	rep.Add(KindApproximated, "--browser", "chrome-devtools pack", "")
	rep.Add(KindNotMirrored, "Homebrew tools on PATH", "host Homebrew tools are not visible inside jail", "list tools in install.nix")
	rep.Add(KindDeclined, "-x / --no-sandbox", "yolo always runs confined", "use a container setup")
	rep.Add(KindNotNeeded, "-N / --native-install", "yolo manages installation", "")

	out := rep.RenderDisclosure("Apple Container (SandVault's account boundary is approximated by a VM)", true, "~/.config/yolo-jail/workspaces/app.imported.toml")

	if !strings.Contains(out, "Trying yolo on your SandVault 1.32.0 setup — no configuration written.") {
		t.Errorf("missing header in disclosure: %s", out)
	}
	if !strings.Contains(out, "backend:      Apple Container") {
		t.Errorf("missing backend in disclosure: %s", out)
	}
	if !strings.Contains(out, "mirrored:") {
		t.Errorf("missing mirrored in disclosure: %s", out)
	}
	if !strings.Contains(out, "approximated:") {
		t.Errorf("missing approximated in disclosure: %s", out)
	}
	if !strings.Contains(out, "not mirrored:") {
		t.Errorf("missing not mirrored in disclosure: %s", out)
	}
	if !strings.Contains(out, "declined:") {
		t.Errorf("missing declined in disclosure: %s", out)
	}
	if !strings.Contains(out, "state:        created .yolo/ in this project (untracked in git); undo with: rm -rf .yolo") {
		t.Errorf("missing state undo line in disclosure: %s", out)
	}
	if !strings.Contains(out, "Keep it: yolo import sandvault   (writes ~/.config/yolo-jail/workspaces/app.imported.toml)") {
		t.Errorf("missing Keep it line in disclosure: %s", out)
	}
}

func TestRefusalError(t *testing.T) {
	err := NewRefusal("something was refused", "do this instead")
	if !strings.Contains(err.Error(), "something was refused. Next step: do this instead") {
		t.Errorf("unexpected RefusalError string: %q", err.Error())
	}
}
