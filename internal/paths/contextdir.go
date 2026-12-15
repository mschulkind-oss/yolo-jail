package paths

import "strings"

// contextdir.go names the CONTEXT DIR to the agent: the directory context mounts appear
// under, which docs/reference/context-mounts.md#defined-terms defines and whose
// variable its CX-D4 decided.
//
// ONE SPELLING ON EVERY BACKEND is the whole point. A container binds context mounts under
// /ctx; macos-user cannot have a new top-level directory without /etc/synthetic.conf and a
// reboot, so its context dir is the root-owned staged tree instead
// (macosuser.StagedCtxRoot). Pack text and agents therefore write `$YOLO_CONTEXT_DIR/<rel>`,
// and a variable set on one backend only would make every reader branch.
//
// NOT YOLO_CTX_ROOT, which already means something else and keeps its meaning: that is
// where the ENTRYPOINT reads the host bytes it composes surfaces from, set only when a tree
// was staged — absent on podman, ~/.yolo-ctx on Apple Container. This one is agent-facing
// and set on EVERY launch, because the directory it names always exists (possibly empty),
// which is a deliberate departure from YOLO_PACK_ROOT's absence-is-the-signal rule.

// ContextDirEnv is the variable every launch exports naming the context dir.
const ContextDirEnv = "YOLO_CONTEXT_DIR"

// ContainerContextDir is the context dir on the container backends (podman and Apple
// Container): every context mount's default destination is a child of it.
const ContainerContextDir = "/ctx"

// ContextLinkName is the name, directly under the agent's home, of the link to the context
// dir (OQ-MM6, docs/reference/context-mounts.md#the-context-dir). It points at
// $YOLO_CONTEXT_DIR on every backend.
const ContextLinkName = "ctx"

// YOLO'S OWN CHILDREN OF THE CONTEXT DIR, on the container backends. Each is a bind the
// launch makes itself, so a context mount the user declares shares a namespace with them
// (docs/reference/context-mounts.md#where-the-bytes-are-named), and the `yolo check` duplicate-destination error
// refuses a `mounts` element at, inside or containing one (config.validateMountDestinations):
// podman refuses two binds at one path, and for a nested pair it creates the inner mountpoint
// in the outer bind's HOST directory, even through a `:ro` bind. The run pipeline's own
// constants are spelled from these, so a bind and its reservation are one name.
const (
	// ContextPacksDir is where the staged pack trees are bound (YOLO_PACK_ROOT on podman).
	ContextPacksDir = ContainerContextDir + "/packs"
	// ContextCapturesDir is where the vendor-installer capture store is bound.
	ContextCapturesDir = ContainerContextDir + "/captures"
	// ContextHostUserDir is the root the source-bearing `host_files` entries are bound under.
	ContextHostUserDir = ContainerContextDir + "/host-user"
	// ContextGlobalGitignore is where macos-user copies the host's global gitignore (git's
	// core.excludesFile) for its bootstrap, which has no mount to read it through. It sits
	// INSIDE ContextHostUserDir, so it needs no reservation of its own, and it cannot collide
	// with a host_files entry there: every name config.HostFileEntry.Slug produces either
	// passes through without a '_' or carries '_' followed by two hex digits, and "gl" is not
	// hex (config.HostFilePathFromSlug refuses it).
	ContextGlobalGitignore = ContextHostUserDir + "/_global-gitignore"
	// ContextHostFileModesDir is where macos-user records, for each directory host_files entry it
	// copies, the permission bits of every file in it (<slug>.json), for its bootstrap to create
	// each file in the home with: the staged copies must be readable by the sandbox account, so a
	// 0600 private key cannot ride its own mode across. Inside ContextHostUserDir for
	// ContextGlobalGitignore's reason: "mo" is not hex, so no slug spells it.
	ContextHostFileModesDir = ContextHostUserDir + "/_modes"
)

// ReservedContextPath is one of yolo's own children of the context dir, with what it holds.
type ReservedContextPath struct {
	Path, Holds string
}

// ReservedContextPaths lists yolo's own children of the context dir.
func ReservedContextPaths() []ReservedContextPath {
	return []ReservedContextPath{
		{ContextPacksDir, "the staged pack trees"},
		{ContextCapturesDir, "the vendor-installer capture store"},
		{ContextHostUserDir, "your host_files sources"},
	}
}

// ExpandContextDir expands $YOLO_CONTEXT_DIR and ${YOLO_CONTEXT_DIR} in value to contextDir.
// Other $VAR references and literals are left untouched. If contextDir is empty, value is
// returned unchanged.
func ExpandContextDir(value, contextDir string) string {
	if contextDir == "" || !strings.Contains(value, ContextDirEnv) {
		return value
	}
	const braced = "${" + ContextDirEnv + "}"
	const plain = "$" + ContextDirEnv
	var b strings.Builder
	for i := 0; i < len(value); {
		switch {
		case strings.HasPrefix(value[i:], braced):
			b.WriteString(contextDir)
			i += len(braced)
		case strings.HasPrefix(value[i:], plain) && (i+len(plain) == len(value) || !isEnvIdentByte(value[i+len(plain)])):
			b.WriteString(contextDir)
			i += len(plain)
		default:
			b.WriteByte(value[i])
			i++
		}
	}
	return b.String()
}

func isEnvIdentByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}
