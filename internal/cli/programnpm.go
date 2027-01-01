package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup"
	"github.com/mschulkind-oss/yolo-jail/internal/provision"
)

// npmCaptureInput is the entire installation authority passed into the sealed runtime.
// In particular it contains no server table, launch flags, environment or pack directory.
type npmCaptureInput struct {
	Owner     string
	Bin       string
	Package   string
	NodeFloor string
}

type npmCaptureRuntime struct {
	Image, Node, NodeDigest, NPM, Platform, ABI string
	TrustStore                                  string `json:"TrustStore,omitempty"`
}

// npmCaptureRuntimeDifferences names only mismatched fields: runtime equality is
// unchanged, and opaque metadata from a refused record is not printed to users.
func npmCaptureRuntimeDifferences(expected, actual npmCaptureRuntime) []string {
	var fields []string
	for _, field := range []struct{ name, expected, actual string }{
		{"Image", expected.Image, actual.Image}, {"Node", expected.Node, actual.Node},
		{"NodeDigest", expected.NodeDigest, actual.NodeDigest}, {"NPM", expected.NPM, actual.NPM},
		{"Platform", expected.Platform, actual.Platform}, {"ABI", expected.ABI, actual.ABI},
		{"TrustStore", expected.TrustStore, actual.TrustStore},
	} {
		if field.expected != field.actual {
			fields = append(fields, field.name)
		}
	}
	return fields
}

type npmCaptureResolution struct {
	NodeFloorUnavailable *run.NodeFloorUnavailable `json:"node_floor_unavailable,omitempty"`
	Unsupported          string                    `json:"unsupported,omitempty"`
	// ImageProvides and ImageIdentity are the sealed producer's answer that its image already
	// provides Input.Bin, at that path, in the image of that identity
	// (npmImageProvidedResolution). They ride beside Unsupported so the host can keep the verdict
	// per image identity (programimageverdict.go) without parsing the reason text.
	ImageProvides            string `json:"image_provides,omitempty"`
	ImageIdentity            string `json:"image_identity,omitempty"`
	Input                    npmCaptureInput
	Runtime                  npmCaptureRuntime
	Lock                     json.RawMessage
	Release, Source, BinPath string
	Fingerprint              string
	Dependencies             []string
}

type npmCaptureLock struct {
	LockfileVersion int `json:"lockfileVersion"`
	Packages        map[string]struct {
		Version   string            `json:"version"`
		Resolved  string            `json:"resolved"`
		Integrity string            `json:"integrity"`
		Link      bool              `json:"link"`
		Bin       map[string]string `json:"bin"`
	} `json:"packages"`
}

func npmCaptureHash(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
func (in npmCaptureInput) declarationIdentity() string {
	b, _ := json.Marshal(in)
	return npmCaptureHash(b)
}

func npmCaptureInputFor(owner string, inst packdecl.Install) (npmCaptureInput, bool) {
	// A self-update/refresh recipe is still executed by its established launcher.
	if inst.Kind != "npm" || len(inst.Flags) > 0 || len(inst.UpdateVerb) > 0 || inst.Refresh != nil || !packdecl.ValidBinName(inst.Bin) {
		return npmCaptureInput{}, false
	}
	in := npmCaptureInput{Owner: owner, Bin: inst.Bin, Package: inst.Package, NodeFloor: inst.NodeFloor}
	if _, _, err := npmCaptureSpec(in.Package); err != nil {
		return npmCaptureInput{}, false
	}
	return in, true
}

func npmCaptureSpec(spec string) (name, selector string, err error) {
	// Accept registry declarations only, not a path/URL/alias whose resolver differs.
	if spec == "" || strings.ContainsAny(spec, " \t\r\n\\:%") {
		return "", "", fmt.Errorf("unsupported npm registry declaration %q — use its existing launcher", spec)
	}
	i := strings.LastIndex(spec, "@")
	name, selector = spec, "latest"
	if i > 0 {
		name, selector = spec[:i], spec[i+1:]
	}
	if selector == "" || strings.Contains(selector, "/") {
		return "", "", fmt.Errorf("invalid npm selector — repair the package declaration")
	}
	parts := strings.Split(name, "/")
	if strings.HasPrefix(name, "@") {
		if len(parts) != 2 || len(parts[0]) < 2 {
			return "", "", fmt.Errorf("invalid scoped npm package — repair the package declaration")
		}
	} else if len(parts) != 1 {
		return "", "", fmt.Errorf("unsupported npm source — use its existing launcher")
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", "", fmt.Errorf("invalid npm package — repair the package declaration")
		}
	}
	return name, selector, nil
}

var errNPMCaptureUnsupported = errors.New("this npm dependency graph cannot be saved as a copy")

// npmCaptureImageProvidesMarker opens the Unsupported reason the sealed producer records for a
// program its image already provides. The reason crosses the producer's resolution file and the
// shared-demand result as TEXT, so the requester recognizes the case by this marker
// (npmCaptureImageProvided) rather than by an error identity that does not survive the trip.
const npmCaptureImageProvidesMarker = "the jail image already provides"

// npmImageProvidedResolution is the sealed producer's image half of the launcher collision check
// (entrypoint.launcherShadows): the host selects ordinary preparations without seeing the image,
// so the producer, which runs IN the image, answers whether the image provides in.Bin. When it
// does, the jail writes no launcher for the name and the image's copy runs, so nothing is
// prepared: the resolution is Unsupported, which every requester treats as "keep the jail's own
// decision" rather than as a failed launch. It returns nil when the image does not provide it.
func npmImageProvidedResolution(in npmCaptureInput, imageProvides func(string) string) *npmCaptureResolution {
	provided := imageProvides(in.Bin)
	if provided == "" {
		return nil
	}
	identity, _ := os.ReadFile(npmCaptureImagePath)
	return &npmCaptureResolution{Input: in, Unsupported: npmCaptureImageProvidesMarker + " " + provided +
		", so the jail writes no launcher for " + in.Bin + " and nothing is prepared",
		ImageProvides: provided, ImageIdentity: strings.TrimSpace(string(identity))}
}

// npmCaptureImageProvided reports whether err is the producer's answer that the image already
// provides the program (npmImageProvidedResolution).
func npmCaptureImageProvided(err error) bool {
	return errors.Is(err, errNPMCaptureUnsupported) && strings.Contains(err.Error(), npmCaptureImageProvidesMarker)
}

func (r npmCaptureResolution) inputs() (capture.ProgramInputs, error) {
	if r.NodeFloorUnavailable != nil {
		return capture.ProgramInputs{}, fmt.Errorf("failure payload is not a successful npm resolution — retry selected preparation")
	}
	if r.Unsupported != "" {
		return capture.ProgramInputs{}, fmt.Errorf("%w: %s", errNPMCaptureUnsupported, r.Unsupported)
	}
	name, _, err := npmCaptureSpec(r.Input.Package)
	if err != nil {
		return capture.ProgramInputs{}, err
	}
	var lock npmCaptureLock
	if err = json.Unmarshal(r.Lock, &lock); err != nil {
		return capture.ProgramInputs{}, err
	}
	if lock.LockfileVersion < 2 {
		return capture.ProgramInputs{}, fmt.Errorf("%w: complete dependency lock requires supported npm — retain the existing launcher", errNPMCaptureUnsupported)
	}
	root, ok := lock.Packages["node_modules/"+name]
	if !ok || root.Version == "" || root.Resolved == "" || root.Integrity == "" || root.Link {
		return capture.ProgramInputs{}, fmt.Errorf("%w: exact registry source/integrity is unavailable — use the existing launcher", errNPMCaptureUnsupported)
	}
	bin := root.Bin[r.Input.Bin]
	if !filepath.IsLocal(bin) || strings.Contains(bin, "\\") {
		return capture.ProgramInputs{}, fmt.Errorf("npm package has no confined declared bin %s — repair its declaration", r.Input.Bin)
	}
	deps := make([]string, 0, len(lock.Packages))
	for p, e := range lock.Packages {
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, "node_modules/") || !filepath.IsLocal(p) || e.Link || e.Version == "" || e.Resolved == "" || e.Integrity == "" {
			return capture.ProgramInputs{}, fmt.Errorf("%w: unresolved dependency %q — use the existing launcher", errNPMCaptureUnsupported, p)
		}
		deps = append(deps, p+"="+e.Version+"|"+e.Resolved+"|"+e.Integrity)
	}
	sort.Strings(deps)
	if r.Release != root.Version || r.Source != root.Resolved+"|"+root.Integrity || r.BinPath != bin || strings.Join(deps, "\n") != strings.Join(r.Dependencies, "\n") {
		return capture.ProgramInputs{}, fmt.Errorf("npm resolution does not match its dependency lock — retry preparation")
	}
	observed, _ := json.Marshal(r.Runtime)
	if r.Runtime.Image == "" || r.Runtime.Node == "" || r.Runtime.NodeDigest == "" || r.Runtime.NPM == "" || r.Runtime.Platform == "" || r.Runtime.ABI == "" || r.Runtime.TrustStore != "" && r.Runtime.TrustStore != npmCaptureTrustStore {
		return capture.ProgramInputs{}, fmt.Errorf("yolo did not see which runtime the npm install ran on. Run `yolo -u` to try again")
	}
	recipe := []byte("npm-ci-local-v1\x00" + r.BinPath + "\x00" + npmCaptureHash(r.Lock) + "\x00" + r.Fingerprint)
	return capture.ProgramInputs{Owner: r.Input.Owner, Bin: r.Input.Bin, Declared: r.Input.Package, Resolver: "npm", Release: r.Release, Source: r.Source, Recipe: npmCaptureHash(recipe), Dependencies: deps, Runtime: string(observed), Platform: r.Runtime.Platform, NodeABI: r.Runtime.ABI}, nil
}

// npmCaptureEnvironment is explicit even under the outer seal. npm configuration and
// credential variables inherited from another command must not retarget dependency resolution.
const npmCaptureTrustStorePath = "/etc/ssl/certs/ca-bundle.crt"
const npmCaptureTrustStore = "openssl:file=" + npmCaptureTrustStorePath + ";dir=disabled"

func npmCaptureEnvironment(home, node, userConfig string) []string {
	// Disable OpenSSL's compiled-in directory so only the immutable image bundle is trusted.
	return []string{"HOME=" + home, "TMPDIR=" + filepath.Dir(userConfig), "PATH=" + filepath.Dir(node) + ":/bin:/usr/bin", "LANG=C.UTF-8", "SSL_CERT_FILE=" + npmCaptureTrustStorePath, "SSL_CERT_DIR=", "NODE_OPTIONS=--use-openssl-ca", "NPM_CONFIG_CACHE=" + filepath.Join(home, ".cache/npm"), "NPM_CONFIG_USERCONFIG=" + userConfig, "NPM_CONFIG_GLOBALCONFIG=/dev/null", "NPM_CONFIG_UPDATE_NOTIFIER=false", "NPM_CONFIG_FUND=false", "MISE_DATA_DIR=" + filepath.Join(home, ".local/share/mise"), "MISE_CONFIG_DIR=" + filepath.Join(home, ".config/mise"), "MISE_YES=1"}
}

func createNPMCaptureUserConfig(baseDir string) (string, func(), error) {
	if baseDir != "" {
		if err := os.MkdirAll(baseDir, 0o755); err != nil {
			return "", nil, fmt.Errorf("create private npm config area: %w", err)
		}
	}
	var dir string
	var err error
	if baseDir == "" {
		dir, err = paths.MkdirTemp("yolo-npm-capture-")
	} else {
		dir, err = os.MkdirTemp(baseDir, "yolo-npm-capture-")
	}
	if err != nil {
		return "", nil, fmt.Errorf("create private npm config area: %w", err)
	}
	path := filepath.Join(dir, "user.npmrc")
	cleanup := func() {
		_ = os.RemoveAll(dir)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		cleanup()
		return "", nil, fmt.Errorf("create private npm user config: %w", err)
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("close private npm user config: %w", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		cleanup()
		return "", nil, fmt.Errorf("inspect private npm user config: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() != 0 || !filepath.IsAbs(path) {
		cleanup()
		return "", nil, fmt.Errorf("private npm user config is not an absolute empty regular file")
	}
	return path, cleanup, nil
}

func validateNPMCaptureTrustStore(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("the certificate bundle %s is missing from the build image. Rebuild the image, then run yolo -u: %w", path, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("yolo cannot read the certificate bundle %s in the build image. Rebuild the image, then run yolo -u: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("the certificate bundle %s in the build image is not a regular file. Rebuild the image, then run yolo -u", path)
	}
	return nil
}

type npmCaptureNodeIO struct {
	trustStorePath   string
	validateTrust    func(string) error
	resolveNodeFloor func(string) string
	lookPath         func(string) (string, error)
	runCommand       func(context.Context, string, []string, []string, io.Writer, io.Writer) error
}

var npmCaptureNode = func(ctx context.Context, home, floor, userConfig string, w io.Writer) (string, error) {
	return npmCaptureNodeWithIO(ctx, home, floor, userConfig, w, npmCaptureNodeIO{
		trustStorePath:   npmCaptureTrustStorePath,
		validateTrust:    validateNPMCaptureTrustStore,
		resolveNodeFloor: entrypoint.ResolveNodeForFloor,
		lookPath:         exec.LookPath,
		runCommand:       npmCaptureRunProcess,
	})
}

// npmCaptureRunProcess runs one mise command for the npm capture. Its child leads a process group that
// ends with the context, so a cancelled mise cannot leave its own children holding the output.
func npmCaptureRunProcess(ctx context.Context, name string, args, env []string, stdout, stderr io.Writer) error {
	cmd := procgroup.Command(ctx, name, args...)
	cmd.Env, cmd.Stdout, cmd.Stderr = env, stdout, stderr
	return cmd.Run()
}

// npmCaptureCI runs `npm ci` for the sealed install. It is a covered child: cancelling ctx ends npm and
// the processes npm started.
func npmCaptureCI(ctx context.Context, npmPath, root string, env []string, w io.Writer) error {
	cmd := procgroup.Command(ctx, npmPath, "ci", "--prefer-online", "--prefix", root)
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = w, w
	return cmd.Run()
}

// npmCaptureNodeWithIO keeps trust validation ahead of every resolver command. Its per-call
// seam lets tests exercise this boundary without changing the producer's fixed image path.
func npmCaptureNodeWithIO(ctx context.Context, home, floor, userConfig string, w io.Writer, ops npmCaptureNodeIO) (string, error) {
	if err := ops.validateTrust(ops.trustStorePath); err != nil {
		return "", err
	}
	if floor == "" {
		return ops.lookPath("node")
	}
	if node := ops.resolveNodeFloor(floor); node != "" {
		return node, nil
	}
	if !packdecl.ValidNodeFloor(floor) {
		return "", fmt.Errorf("the Node version a pack asks for is not valid. Fix the pack, then run yolo -u")
	}
	if err := ops.runCommand(ctx, "mise", []string{"install", "node@" + floor}, npmCaptureEnvironment(home, "/bin/node", userConfig), w, w); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", err
		}
		// A failed install is not availability evidence. Ask the same provider for its
		// release list; only a complete successful numeric observation can refuse.
		var releases npmCaptureReleaseList
		listCtx, cancel := context.WithTimeout(ctx, forkBuildWaitBound)
		listErr := ops.runCommand(listCtx, "mise", []string{"ls-remote", "node"}, npmCaptureEnvironment(home, "/bin/node", userConfig), &releases, w)
		if listCtx.Err() != nil && listErr == nil {
			listErr = listCtx.Err()
		}
		cancel()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if listErr == nil && npmCaptureNoSatisfyingRelease(releases.String(), floor) {
			available, observeErr := entrypoint.DescribeCaptureAvailableNodes()
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if observeErr != nil {
				return "", observeErr
			}
			return "", &run.NodeFloorUnavailable{Floor: floor, Available: available}
		}
		return "", err
	}
	var b strings.Builder
	if err := ops.runCommand(ctx, "mise", []string{"where", "node@" + floor}, npmCaptureEnvironment(home, "/bin/node", userConfig), &b, w); err != nil {
		return "", err
	}
	node := filepath.Join(strings.TrimSpace(b.String()), "bin/node")
	if _, err := os.Stat(node); err != nil {
		return "", err
	}
	return node, nil
}

// The provider observation is private and bounded, even if its output is malformed.
type npmCaptureReleaseList struct{ text strings.Builder }

func (b *npmCaptureReleaseList) Write(p []byte) (int, error) {
	if b.text.Len()+len(p) > 1<<20 {
		return 0, fmt.Errorf("mise release list exceeds its observation bound")
	}
	return b.text.Write(p)
}
func (b *npmCaptureReleaseList) String() string { return b.text.String() }

// Only mise's numeric, nonempty release-list output is availability evidence. A prerelease
// (`27.0.0-alpha.0.0.0`) counts by its release numbers.
func npmCaptureNoSatisfyingRelease(list, floor string) bool {
	if len(list) > 1<<20 {
		return false
	}
	lines := strings.Split(strings.TrimSpace(list), "\n")
	for _, line := range lines {
		v := strings.TrimSpace(line)
		if core, pre, ok := strings.Cut(v, "-"); ok {
			if pre == "" || strings.Trim(pre, "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ.-") != "" {
				return false
			}
			v = core
		}
		if strings.Trim(v, "0123456789.") != "" || !packdecl.ValidNodeFloor(v) || strings.Count(v, ".") != 2 || packdecl.SatisfiesNodeFloor(v, floor) {
			return false
		}
	}
	return true
}

var npmCaptureImagePath = "/etc/yolo-jail-image-identity"

// npmCaptureNPM resolves npm on the same explicit PATH used by the sealed
// observation. The image's nodejs-slim interpreter and npm have separate store
// prefixes, so a physical Node path need not have a sibling npm executable.
func npmCaptureNPM(node string) (string, error) {
	for _, dir := range []string{filepath.Dir(node), "/bin", "/usr/bin"} {
		path := filepath.Join(dir, "npm")
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return path, nil
		}
	}
	return "", fmt.Errorf("npm is not available with the selected Node. Start a new jail with yolo to try again")
}

func observeNPMCaptureRuntime(ctx context.Context, home, node string) (npmCaptureRuntime, error) {
	userConfig, cleanup, err := createNPMCaptureUserConfig("")
	if err != nil {
		return npmCaptureRuntime{}, err
	}
	defer cleanup()
	return observeNPMCaptureRuntimeWithConfig(ctx, home, node, userConfig)
}

func observeNPMCaptureRuntimeWithConfig(ctx context.Context, home, node, userConfig string) (npmCaptureRuntime, error) {
	image, err := os.ReadFile(npmCaptureImagePath)
	if err != nil {
		return npmCaptureRuntime{}, err
	}
	cmd := procgroup.Command(ctx, node, "-p", "JSON.stringify({node:process.version,abi:process.versions.modules,platform:process.platform,arch:process.arch})")
	cmd.Env = npmCaptureEnvironment(home, node, userConfig)
	b, err := cmd.Output()
	if err != nil {
		return npmCaptureRuntime{}, err
	}
	var p struct{ Node, ABI, Platform, Arch string }
	if err = json.Unmarshal(b, &p); err != nil {
		return npmCaptureRuntime{}, err
	}
	binary, err := os.ReadFile(node)
	if err != nil {
		return npmCaptureRuntime{}, err
	}
	npmBin, err := npmCaptureNPM(node)
	if err != nil {
		return npmCaptureRuntime{}, err
	}
	cmd = exec.CommandContext(ctx, npmBin, "--version")
	cmd.Env = npmCaptureEnvironment(home, node, userConfig)
	npm, err := cmd.Output()
	if err != nil {
		return npmCaptureRuntime{}, err
	}
	arch := p.Arch
	if arch == "x64" {
		arch = "amd64"
	}
	return npmCaptureRuntime{Image: strings.TrimSpace(string(image)), Node: p.Node, NodeDigest: npmCaptureHash(binary), NPM: strings.TrimSpace(string(npm)), Platform: p.Platform + "/" + arch, ABI: p.ABI, TrustStore: npmCaptureTrustStore}, nil
}

func resolveNPMCapture(ctx context.Context, in npmCaptureInput, dir, home string, w io.Writer) (*npmCaptureResolution, error) {
	name, selector, err := npmCaptureSpec(in.Package)
	if err != nil {
		return nil, err
	}
	userConfig, cleanup, err := createNPMCaptureUserConfig(dir)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	node, err := npmCaptureNode(ctx, home, in.NodeFloor, userConfig, w)
	if err != nil {
		var unavailable *run.NodeFloorUnavailable
		if errors.As(err, &unavailable) {
			unavailable.Owner, unavailable.Bin = in.Owner, in.Bin
		}
		return nil, err
	}
	observed, err := observeNPMCaptureRuntimeWithConfig(ctx, home, node, userConfig)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	pkg, _ := json.Marshal(map[string]any{"private": true, "dependencies": map[string]string{name: selector}})
	if err = os.WriteFile(filepath.Join(dir, "package.json"), pkg, 0644); err != nil {
		return nil, err
	}
	cmd := procgroup.Command(ctx, filepath.Join(filepath.Dir(node), "npm"), "install", "--package-lock-only", "--ignore-scripts", "--prefer-online", "--prefix", dir)
	cmd.Env = npmCaptureEnvironment(home, node, userConfig)
	cmd.Stdout, cmd.Stderr = w, w
	if err = cmd.Run(); err != nil {
		return nil, err
	}
	lockBytes, err := os.ReadFile(filepath.Join(dir, "package-lock.json"))
	if err != nil {
		return nil, err
	}
	var lock npmCaptureLock
	if err = json.Unmarshal(lockBytes, &lock); err != nil {
		return nil, err
	}
	root := lock.Packages["node_modules/"+name]
	r := &npmCaptureResolution{Input: in, Runtime: observed, Lock: lockBytes, Release: root.Version, Source: root.Resolved + "|" + root.Integrity, BinPath: root.Bin[in.Bin]}
	for p, e := range lock.Packages {
		if p != "" {
			r.Dependencies = append(r.Dependencies, p+"="+e.Version+"|"+e.Resolved+"|"+e.Integrity)
		}
	}
	sort.Strings(r.Dependencies)
	if _, err = r.inputs(); err != nil {
		if errors.Is(err, errNPMCaptureUnsupported) {
			return &npmCaptureResolution{Input: in, Unsupported: err.Error()}, nil
		}
		return nil, err
	}
	return r, nil
}

func npmCaptureArtifacts(in npmCaptureInput, identity string) []string {
	name, _, _ := npmCaptureSpec(in.Package)
	return []string{".local/lib/yolo-npm/" + identity, ".npm-global/bin/" + in.Bin, ".npm-global/lib/node_modules/" + name}
}

func installNPMCapture(ctx context.Context, r npmCaptureResolution, identity, home string, w io.Writer) error {
	return installNPMCaptureAt(ctx, r, identity, home, home, w)
}

func installNPMCaptureAt(ctx context.Context, r npmCaptureResolution, identity, home, stagingDir string, w io.Writer) error {
	inputs, err := r.inputs()
	if err != nil {
		return err
	}
	want, err := inputs.Identity()
	if err != nil {
		return err
	}
	if want != identity {
		return fmt.Errorf("npm capture identity changed — retry preparation")
	}
	userConfig, cleanup, err := createNPMCaptureUserConfig(stagingDir)
	if err != nil {
		return err
	}
	defer cleanup()
	node, err := npmCaptureNode(ctx, home, r.Input.NodeFloor, userConfig, w)
	if err != nil {
		return err
	}
	actual, err := observeNPMCaptureRuntimeWithConfig(ctx, home, node, userConfig)
	if err != nil {
		return err
	}
	if actual != r.Runtime || actual.Platform != runtime.GOOS+"/"+runtime.GOARCH {
		return fmt.Errorf("the npm runtime changed while the install was being prepared. Run `yolo -u` to try again")
	}
	name, _, _ := npmCaptureSpec(r.Input.Package)
	root := filepath.Join(home, ".local/lib/yolo-npm", identity)
	if err = os.MkdirAll(root, 0755); err != nil {
		return err
	}
	pkg, _ := json.Marshal(map[string]any{"private": true, "dependencies": map[string]string{name: r.Release}})
	// Preserve the root selector from the lock: npm ci checks it before installing.
	var lock struct {
		Packages map[string]json.RawMessage `json:"packages"`
	}
	_ = json.Unmarshal(r.Lock, &lock)
	if raw := lock.Packages[""]; len(raw) > 0 {
		var p map[string]any
		if json.Unmarshal(raw, &p) == nil {
			p["private"] = true
			pkg, _ = json.Marshal(p)
		}
	}
	if err = os.WriteFile(filepath.Join(root, "package.json"), pkg, 0644); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(root, "package-lock.json"), r.Lock, 0644); err != nil {
		return err
	}
	if err = npmCaptureCI(ctx, filepath.Join(filepath.Dir(node), "npm"), root, npmCaptureEnvironment(home, node, userConfig), w); err != nil {
		return err
	}
	pkgBytes, err := os.ReadFile(filepath.Join(root, "node_modules", name, "package.json"))
	if err != nil {
		return err
	}
	var installed struct{ Version string }
	if err := json.Unmarshal(pkgBytes, &installed); err != nil || installed.Version != r.Release {
		return fmt.Errorf("installed npm package does not match the resolved release — retry preparation without publishing it")
	}
	target := filepath.Join(root, "node_modules", name, filepath.FromSlash(r.BinPath))
	fi, err := os.Stat(target)
	if err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("npm did not install the selected binary — repair the package declaration")
	}
	for link, to := range map[string]string{filepath.Join(home, ".npm-global/bin", r.Input.Bin): target, filepath.Join(home, ".npm-global/lib/node_modules", name): filepath.Join(root, "node_modules", name)} {
		if err = os.MkdirAll(filepath.Dir(link), 0755); err != nil {
			return err
		}
		relative, err := filepath.Rel(filepath.Dir(link), to)
		if err != nil {
			return err
		}
		if err = os.Symlink(filepath.ToSlash(relative), link); err != nil {
			return err
		}
	}
	return nil
}

// runProgramNPM is hidden; only the sealed producer emits this pure-input command.
func runProgramNPM(args []string, w io.Writer) int {
	if len(args) != 3 || (args[0] != "resolve" && args[0] != "install") {
		fmt.Fprintln(w, "usage: yolo internal program-npm resolve|install INPUT OUTPUT-OR-IDENTITY")
		return 2
	}
	raw, err := os.ReadFile(args[1])
	if err != nil {
		fmt.Fprintln(w, err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	home := os.Getenv("HOME")
	if args[0] == "resolve" {
		if os.Getenv(entrypoint.SealedBuildEnv) != "1" {
			fmt.Fprintln(w, "npm resolution only runs inside a build jail that yolo started. Install the program the normal way instead.")
			return 1
		}
		var in npmCaptureInput
		err = json.Unmarshal(raw, &in)
		var r *npmCaptureResolution
		if err == nil {
			if r = npmImageProvidedResolution(in, entrypoint.ImageProvides); r == nil {
				r, err = resolveNPMCapture(ctx, in, path.Join(filepath.Dir(args[2]), "lock"), home, w)
			}
		}
		var unavailable *run.NodeFloorUnavailable
		if errors.As(err, &unavailable) {
			if !unavailable.Valid() {
				fmt.Fprintln(w, "yolo could not read the npm failure report. Run `yolo -u` to try again.")
				return 1
			}
			b, writeErr := json.Marshal(npmCaptureResolution{Input: in, NodeFloorUnavailable: unavailable})
			if writeErr == nil {
				writeErr = os.WriteFile(args[2], b, 0644)
			}
			if writeErr != nil {
				fmt.Fprintln(w, "yolo could not record the npm refusal:", writeErr, "- check the build folder permissions, then run yolo -u.")
				return 1
			}
			fmt.Fprintln(w, unavailable)
			return provision.RefusedStatus
		}
		if err == nil {
			var b []byte
			b, err = json.Marshal(r)
			if err == nil {
				err = os.WriteFile(args[2], b, 0644)
			}
		}
	} else {
		var r npmCaptureResolution
		err = json.Unmarshal(raw, &r)
		if err == nil {
			err = installNPMCaptureAt(ctx, r, args[2], home, filepath.Dir(args[1]), w)
		}
	}
	if err != nil {
		fmt.Fprintf(w, "npm capture: %v — retry the selected preparation\n", err)
		return 1
	}
	return 0
}
