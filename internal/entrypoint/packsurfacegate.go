package entrypoint

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"os"
	"reflect"
	"sort"
	"strconv"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// surfaceCachePass owns exactly one ConfigurePackSurfaces read/modify/write. Planned but
// unwritten surfaces retain their record; a surface which reaches the writer invalidates it
// unless that write proves that all of its inputs are stable.
type surfaceCachePass struct {
	file    bootCacheFile
	planned map[string]bool
}

func surfaceCacheKey(s manifest.Surface) string { return s.Agent + "/" + s.Name }

func beginSurfaceCache(e *Env) {
	f := readBootCache(e)
	if f.Surfaces == nil {
		f.Surfaces = map[string]bootCacheRecord{}
	}
	e.surfaceCache = &surfaceCachePass{file: f, planned: map[string]bool{}}
}

func endSurfaceCache(e *Env) {
	st := e.surfaceCache
	e.surfaceCache = nil
	for key := range st.file.Surfaces {
		if !st.planned[key] {
			delete(st.file.Surfaces, key)
		}
	}
	writeBootCacheFile(e, st.file)
}

type surfaceWriteGate struct {
	hit         bool
	key, digest string
	paths       []string
	before      map[string]surfaceFileState
	capture     *bootCapture
}

type surfaceFileState struct {
	Present bool
	Mode    uint32
	Hash    string
}

// Include every sidecar even for mechanisms which do not currently read it. These paths
// are resolved by the same target as the writers, not reconstructed from a naming convention.
func surfaceGatePaths(e *Env, s manifest.Surface) []string {
	t := e.renderTarget()
	return []string{t.SurfacePath(t.Prepare(s)), t.LastRenderPath(s.Agent, s.Name),
		t.LastRenderPath(s.Agent, s.Name) + seededBaselineSuffix,
		t.OverlayPath(s.Agent, s.Name), t.ListCapturePath(s.Agent, s.Name),
		t.ListRecordPath(s.Agent, s.Name), t.SelectionPath(s.Agent, s.Name),
		t.ProvenancePath(s.Agent, s.Name)}
}

func surfaceSnapshot(paths []string) (map[string]surfaceFileState, bool) {
	// Without readable mount topology we cannot prove that a successful no-op write
	// was not a mount-point refusal. In particular, do not infer safety off Linux.
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, false
	}
	out := map[string]surfaceFileState{}
	for _, p := range paths {
		if p == "" {
			continue
		}
		if mountPointIn(string(mounts), p) {
			return nil, false
		}
		info, err := os.Lstat(p)
		if os.IsNotExist(err) {
			out[p] = surfaceFileState{}
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return nil, false
		}
		sum, ok := hashFile(p)
		if !ok {
			return nil, false
		}
		out[p] = surfaceFileState{true, uint32(info.Mode()), sum}
	}
	return out, true
}

func beginSurfaceWrite(e *Env, mechanism string, s manifest.Surface, l surfaceLayers, c *surfaceContribs) (g surfaceWriteGate) {
	g.key = surfaceCacheKey(s)
	if e.surfaceCache == nil {
		return g
	}
	defer func() {
		if !g.hit {
			e.note("boot_cache_hit=false surface=" + g.key)
			if g.digest != "" {
				g.capture = startCapture(e)
			}
		}
	}()
	rec, exists := e.surfaceCache.file.Surfaces[g.key]
	delete(e.surfaceCache.file.Surfaces, g.key)
	t, shared := e.renderTarget(), e.sharedRenderTarget()
	eligible := !e.captureOnly && !e.hostTarget &&
		t.SurfacePath(t.Prepare(s)) == shared.SurfacePath(shared.Prepare(s)) &&
		t.LastRenderPath(s.Agent, s.Name) == shared.LastRenderPath(s.Agent, s.Name)
	if c != nil && (c.hostLeaves != nil || c.hostClears != nil || c.hostLeafClears != nil) {
		eligible = false
	}
	if !eligible {
		return g
	}
	g.paths = surfaceGatePaths(e, s)
	var ok bool
	g.before, ok = surfaceSnapshot(g.paths)
	if !ok {
		return g
	}
	g.digest, ok = surfaceFingerprint(e, mechanism, s, l, c, g.paths, g.before)
	if !ok {
		return g
	}
	if exists && rec.InputDigest == g.digest {
		g.hit = true
		e.surfaceCache.file.Surfaces[g.key] = rec
		e.note("boot_cache_hit=true surface=" + g.key)
		replayLines(e, rec.Lines)
	}
	return g
}

func (g surfaceWriteGate) finish(e *Env, w surfaceWrite, err error) {
	if g.capture == nil {
		return
	}
	lines := g.capture.stop(e)
	if err != nil || w.archived != "" || w.firstMigration {
		return
	}
	after, ok := surfaceSnapshot(g.paths)
	if !ok || !reflect.DeepEqual(g.before, after) {
		return
	}
	e.surfaceCache.file.Surfaces[g.key] = bootCacheRecord{InputDigest: g.digest, Lines: lines}
}

func surfaceFingerprint(e *Env, mechanism string, s manifest.Surface, l surfaceLayers, c *surfaceContribs,
	paths []string, state map[string]surfaceFileState) (string, bool) {
	h := sha256.New()
	d := surfaceDigester{digester{h}}
	// The two argument structs have private fields: name each explicitly, never JSON-marshal
	// them (which would silently hash {}). Struct values below reject unexported fields.
	values := []any{buildStamp(), mechanism, s, e.Home, e.WorkspaceDir(), paths,
		l.hostBytes, l.computed, l.inFull, e.Getenv("YOLO_JAIL_DIAG"), state}
	if c != nil {
		values = append(values, "contributions", c.overlays, c.lists, len(c.providerKeys))
		for _, key := range c.providerKeys {
			pattern := any(nil)
			if key.Matches != nil {
				pattern = key.Matches.String()
			}
			values = append(values, key.Pointer, pattern)
		}
	}
	if mechanism == manifest.ModeRMW {
		held := e.mcpWithheld[s.Key()]
		values = append(values, held.source, held.servers, e.mcpGatedFor(s.Agent), e.mcpGatedReach,
			e.remoteMCPWithheld[s.Agent], e.mcpPlatformWithheld[s.Key()], e.mcpSuperseded[s.Agent])
	}
	if !surfaceDigestValue(d, reflect.ValueOf(values), 0) {
		return "", false
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// surfaceDigester length-frames strings: layer strings and host bytes may contain NUL,
// so the boot digester's separator alone is not a faithful encoding here.
type surfaceDigester struct{ digester }

func (d surfaceDigester) str(parts ...string) {
	for _, p := range parts {
		d.digester.str(strconv.Itoa(len(p)), p)
	}
}

// surfaceDigestValue encodes types and container boundaries, preserving ordered-map order.
// Unsupported values (including cycles, bounded by depth) disable the gate, not the render.
func surfaceDigestValue(d surfaceDigester, v reflect.Value, depth int) bool {
	if depth > 64 {
		return false
	}
	if !v.IsValid() {
		d.str("nil")
		return true
	}
	d.str(v.Type().PkgPath(), v.Type().String())
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			d.str("nil")
			return true
		}
		if m, ok := v.Interface().(*jsonx.OrderedMap); ok {
			d.str("ordered", strconv.Itoa(m.Len()))
			for _, k := range m.Keys() {
				d.str(k)
				x, _ := m.Get(k)
				if !surfaceDigestValue(d, reflect.ValueOf(x), depth+1) {
					return false
				}
			}
			return true
		}
		return surfaceDigestValue(d, v.Elem(), depth+1)
	case reflect.String:
		d.str(v.String())
	case reflect.Bool:
		d.str(strconv.FormatBool(v.Bool()))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		d.str(strconv.FormatInt(v.Int(), 10))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		d.str(strconv.FormatUint(v.Uint(), 10))
	case reflect.Float32, reflect.Float64:
		if math.IsNaN(v.Float()) || math.IsInf(v.Float(), 0) {
			return false
		}
		d.str(strconv.FormatFloat(v.Float(), 'x', -1, v.Type().Bits()))
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			d.str("nil")
			return true
		}
		d.str("length", strconv.Itoa(v.Len()))
		for i := 0; i < v.Len(); i++ {
			if !surfaceDigestValue(d, v.Index(i), depth+1) {
				return false
			}
		}
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return false
		}
		if v.IsNil() {
			d.str("nil")
			return true
		}
		keys := v.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
		d.str("length", strconv.Itoa(len(keys)))
		for _, k := range keys {
			d.str(k.String())
			if !surfaceDigestValue(d, v.MapIndex(k), depth+1) {
				return false
			}
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			f := v.Type().Field(i)
			if f.PkgPath != "" {
				return false
			}
			d.str(f.Name)
			if !surfaceDigestValue(d, v.Field(i), depth+1) {
				return false
			}
		}
	default:
		return false
	}
	return true
}
