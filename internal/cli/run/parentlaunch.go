package run

// parentlaunch.go is what a fresh launch has already PROVED when it starts a fork build's child launch
// (internal/cli's forkbuildchild.go), so the child does not prove it again: the machine store is laid
// out, the runtime answers, and the image both launches ask for is loaded. Without it each child repeated
// the storage setup and the runtime probe, and queued behind its own parent on the image-load lock.
//
// THE CHILD CHECKS WHAT IT IS TOLD. Each fact names what it was proved about, and the child takes it only
// when that is what this launch would ask for itself: the same store directory, the runtime of its own
// setup, the same image inputs, and an image the runtime confirms it still holds. A fact that is missing
// or does not match is ignored, and the ordinary step runs, with its own refusals. Only a sealed launch
// reads any of it.

import (
	"context"
	"encoding/json"
	"os"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// ParentLaunch is the parent launch's proved facts, as they cross to the child. The zero value of each
// field proves nothing.
type ParentLaunch struct {
	// Storage is the machine store directory the parent ran ensureStorage on.
	Storage string `json:"storage,omitempty"`
	// Runtime is the runtime that answered the parent's probe.
	Runtime string `json:"runtime,omitempty"`
	// PodmanInfo is a Linux podman's answer to that probe, verbatim: the child's Podman facts
	// (podmanready.go), which later steps read.
	PodmanInfo string `json:"podman_info,omitempty"`
	// OrbStack is the one fact a macOS podman's answer gives (orbstackroute.go).
	OrbStack bool `json:"orbstack,omitempty"`
	// Image is the image the parent loaded, nil when it has none to hand.
	Image *ParentImage `json:"image,omitempty"`
}

// ParentImage is a loaded image and the inputs it was loaded for.
type ParentImage struct {
	// Inputs is the parent's imageInputs, which the child's must equal.
	Inputs    string `json:"inputs"`
	Ref       string `json:"ref"`
	StorePath string `json:"store_path"`
}

// parentImagePromise is the image the startup region's IMG node proves, which the FORK node's builds
// wait for.
type parentImagePromise struct {
	once sync.Once
	done chan struct{}
	img  *ParentImage
}

func newParentImagePromise() *parentImagePromise {
	return &parentImagePromise{done: make(chan struct{})}
}

// settle answers the promise; nil is "no image to hand". The first answer stands.
func (p *parentImagePromise) settle(img *ParentImage) {
	p.once.Do(func() {
		p.img = img
		close(p.done)
	})
}

// wait is the answer, or nil when ctx ends first. A nil promise has no image.
func (p *parentImagePromise) wait(ctx context.Context) *ParentImage {
	if p == nil {
		return nil
	}
	select {
	case <-p.done:
		return p.img
	case <-ctx.Done():
		return nil
	}
}

// parentLaunchFor is what a build request carries for its children (ForkBuildRequest.ParentLaunch):
// this launch's facts on rt, waiting for its image. A build calls it only when it is about to start a
// child, so the slot's checks and hits never wait.
func (o *Options) parentLaunchFor(rt string) func(context.Context) *ParentLaunch {
	facts := ParentLaunch{Storage: paths.GlobalStorage(), Runtime: rt, OrbStack: o.orbStackPodman}
	if o.usesReadinessGate(rt) {
		if o.podmanFacts != nil && o.podmanFacts.parsed {
			facts.PodmanInfo = o.podmanFacts.json
		} else {
			facts.Runtime = "" // no answer to hand, so nothing is proved
		}
	}
	promise := o.parentImage
	return func(ctx context.Context) *ParentLaunch {
		p := facts
		p.Image = promise.wait(ctx)
		return &p
	}
}

// parentPreparedStorage reports whether the parent launch ran ensureStorage on the store this launch
// uses, and it is still there.
func (o *Options) parentPreparedStorage() bool {
	if !o.Sealed || o.ParentLaunch == nil || o.ParentLaunch.Storage == "" ||
		o.ParentLaunch.Storage != paths.GlobalStorage() {
		return false
	}
	fi, err := os.Stat(o.ParentLaunch.Storage)
	return err == nil && fi.IsDir()
}

// adoptParentRuntime takes the runtime the parent launch proved, when it is the one this launch's setup
// names and is installed here, with the facts its probe answered.
func (o *Options) adoptParentRuntime() (string, bool) {
	p := o.ParentLaunch
	if !o.Sealed || p == nil || p.Runtime == "" || p.Runtime != o.Setup.Backend() {
		return "", false
	}
	if _, ok := o.LookPath(p.Runtime); !ok {
		return "", false
	}
	if o.usesReadinessGate(p.Runtime) {
		if _, parsed := parsePodmanInfo(p.PodmanInfo); !parsed {
			return "", false
		}
		o.acceptPodmanFacts(p.PodmanInfo)
	}
	o.orbStackPodman = p.OrbStack
	return p.Runtime, true
}

// imageInputs names every input that decides which image opts asks for (imageLoadKey, and the ambient
// package list, which one process's memo has no need to compare), in a form two launches of one yolo
// compare equal.
func (o *Options) imageInputs(opts image.AutoLoadOptions) string {
	extra, err := canonicalJSON(opts.ExtraPackages)
	if err != nil {
		return ""
	}
	b, err := json.Marshal(struct {
		Key     imageLoadKey
		Ambient string
	}{imageLoadKey{Runtime: opts.Runtime, RepoRoot: opts.RepoRoot, Attr: opts.Attr, Extra: extra,
		IsMacOS: opts.IsMacOS, JailReadsHostStore: opts.JailReadsHostStore}, opts.AmbientExtraPackages})
	if err != nil {
		return ""
	}
	return string(b)
}

// canonicalJSON is l as JSON with every object's keys sorted: a package table keeps its written key
// order in the parent and loses it crossing to the child.
func canonicalJSON(l []any) (string, error) {
	var v any
	if err := json.Unmarshal([]byte(jsonDumpsOrEmptyList(l)), &v); err != nil {
		return "", err
	}
	b, err := json.Marshal(v)
	return string(b), err
}

// provenImage is img as this launch hands it to its builds, nil when it names no image a child could
// check: a fallback image has no store path, and was not built for these inputs.
func (o *Options) provenImage(cfg *jsonx.OrderedMap, rt, repoRoot string, sp storePackagesPlan, img image.LoadResult) *ParentImage {
	if !img.OK || img.Ref == "" || img.StorePath == "" {
		return nil
	}
	inputs := o.imageInputs(o.imageLoadOptions(cfg, rt, repoRoot, sp))
	if inputs == "" {
		return nil
	}
	return &ParentImage{Inputs: inputs, Ref: img.Ref, StorePath: img.StorePath}
}

// adoptParentImage takes the image the parent launch loaded, when it was loaded for exactly what opts
// asks and confirm says the runtime still holds it.
func (o *Options) adoptParentImage(opts image.AutoLoadOptions, confirm func(image.LoadResult) bool) (image.LoadResult, bool) {
	if !o.Sealed || o.ParentLaunch == nil || o.ParentLaunch.Image == nil {
		return image.LoadResult{}, false
	}
	p := o.ParentLaunch.Image
	res := image.LoadResult{OK: true, Ref: p.Ref, StorePath: p.StorePath}
	if p.Ref == "" || p.StorePath == "" || p.Inputs == "" || p.Inputs != o.imageInputs(opts) || !confirm(res) {
		return image.LoadResult{}, false
	}
	o.pr(o.Stderr).printf("[dim]Image build skipped: %s is loaded, and matches this build's image inputs.[/dim]",
		richtext.Escape(p.Ref))
	return res, true
}
