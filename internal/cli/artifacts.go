package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

const artifactsUsage = `Usage: yolo artifacts <subcommand>

Inspect and materialize shared data artifacts and storage tiers.

Subcommands:
  tiers [--json] [--target <path>]
        Probe configured storage tiers for filesystem type, free space, and
        block-cloning (reflink/clonefile) support.
  list [--json]
        List declared [[artifact_catalogs]] and [[artifacts]] with trust
        classification and local cache status.
  status [--json]
        Show cached bytes, 50 GiB LRU cap, active running-jail pins, and
        per-consumer full-copy attribution.
  ensure <ref> [--mode ro|cow] [--target <path>] [--allow-full-copy] [--json]
        Materialize a declared artifact into the content-addressed store and
        expose it in ro or cow mode. Refuses cow when block cloning is
        unavailable unless --allow-full-copy is passed.
        In a jail whose artifact broker is running, the host downloads it
        and this prints the jail's read-only path; --target and --mode cow are
        refused there, so run those on the host.

  --help, -h    Show this help.

Examples:
  yolo artifacts tiers
  yolo artifacts list
  yolo artifacts status
  yolo artifacts ensure corp/weights@1 --mode ro`

type artifactsCLIOptions struct {
	Tiers      sharedartifacts.TierConfig
	Store      *sharedartifacts.Store
	Catalogs   []config.ArtifactCatalogConfig
	Artifacts  []config.ArtifactConfig
	ConsumerID string
	JailID     string
	Workspace  string
	// BrokerEndpoint is the endpoint file of the jail's artifact broker, "" when this process has
	// none: list and ensure then ask it instead of reading the config and the store here.
	BrokerEndpoint string
}

func runArtifacts(args []string) int {
	rest := args
	if len(rest) > 0 {
		rest = rest[1:]
	}
	if endpoint := artifactsBrokerEndpoint(); endpoint != "" && len(rest) > 0 && brokerServes(rest[0]) {
		return artifactsMain(rest, os.Stdout, os.Stderr, artifactsCLIOptions{BrokerEndpoint: endpoint})
	}
	opts, err := loadArtifactsCLIOptions()
	if err != nil {
		fmt.Fprintf(os.Stderr, "yolo artifacts: %v\n", err)
		return 1
	}
	return artifactsMain(rest, os.Stdout, os.Stderr, opts)
}

func loadArtifactsCLIOptions() (artifactsCLIOptions, error) {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	tiers := sharedartifacts.TierConfig{
		DefaultRoot: paths.SharedArtifactsDir(),
	}
	userTiers, err := config.LoadSharedArtifactTiers(func(msg string) {
		fmt.Fprintf(os.Stderr, "yolo artifacts: %s\n", msg)
	})
	if err != nil {
		return artifactsCLIOptions{}, err
	}
	tiers = userTiers
	opts := artifactsCLIOptions{
		Tiers:      tiers,
		ConsumerID: cwd,
		Workspace:  cwd,
	}
	cfg, err := config.LoadConfig(cwd, false, nil)
	if err != nil {
		return opts, err
	}
	cats, err := config.LoadArtifactCatalogs(cfg)
	if err != nil {
		return opts, err
	}
	arts, err := config.LoadArtifacts(cfg)
	if err != nil {
		return opts, err
	}
	opts.Catalogs = cats
	opts.Artifacts = arts
	return opts, nil
}

func artifactsMain(args []string, out, errw io.Writer, opts artifactsCLIOptions) int {
	if len(args) == 0 {
		fmt.Fprintln(out, artifactsUsage)
		return 0
	}
	if args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Fprintln(out, artifactsUsage)
		return 0
	}
	switch args[0] {
	case "tiers":
		return artifactsTiers(args[1:], out, errw, opts)
	case "list", "ls":
		return artifactsList(args[1:], out, errw, opts)
	case "status":
		return artifactsStatus(args[1:], out, errw, opts)
	case "ensure":
		return artifactsEnsure(args[1:], out, errw, opts)
	default:
		fmt.Fprintf(errw, "yolo artifacts: unknown subcommand %q\n\n%s\n", args[0], artifactsUsage)
		return 1
	}
}

func (o artifactsCLIOptions) store() *sharedartifacts.Store {
	if o.Store != nil {
		return o.Store
	}
	return sharedartifacts.NewStore(o.Tiers)
}

func artifactsTiers(args []string, out, errw io.Writer, opts artifactsCLIOptions) int {
	var jsonOut bool
	var targetPath string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			jsonOut = true
		case "--target":
			if i+1 >= len(args) {
				fmt.Fprintln(errw, "yolo artifacts tiers: --target requires a path")
				return 1
			}
			i++
			targetPath = args[i]
		case "--help", "-h":
			fmt.Fprintln(out, artifactsUsage)
			return 0
		default:
			if strings.HasPrefix(args[i], "--target=") {
				targetPath = strings.TrimPrefix(args[i], "--target=")
				continue
			}
			fmt.Fprintf(errw, "yolo artifacts tiers: unknown flag %q\n", args[i])
			return 1
		}
	}

	caps, err := sharedartifacts.ProbeTierCapabilities(opts.Tiers, targetPath)
	if err != nil {
		fmt.Fprintf(errw, "yolo artifacts tiers: %v\n", err)
		return 1
	}
	if jsonOut {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"tiers": caps})
		return 0
	}
	for _, c := range caps {
		fmt.Fprintf(out, "%-8s  fs=%-8s  ro=%-5t  cow=%-5t  avail=%d  root=%s\n",
			c.Name, c.Filesystem, c.ReadOnly, c.CopyOnWrite, c.AvailableBytes, c.Root)
	}
	return 0
}

type artifactListItem struct {
	config.ArtifactConfig
	Cached      bool                     `json:"cached"`
	CachedTier  sharedartifacts.TierName `json:"cached_tier,omitempty"`
	CachedBytes int64                    `json:"cached_bytes,omitempty"`
}

func artifactsList(args []string, out, errw io.Writer, opts artifactsCLIOptions) int {
	var jsonOut bool
	for _, arg := range args {
		switch arg {
		case "--json":
			jsonOut = true
		case "--help", "-h":
			fmt.Fprintln(out, artifactsUsage)
			return 0
		default:
			fmt.Fprintf(errw, "yolo artifacts list: unknown flag %q\n", arg)
			return 1
		}
	}

	if opts.BrokerEndpoint != "" {
		return brokerArtifactsList(out, errw, opts.BrokerEndpoint, jsonOut)
	}

	st := opts.store()
	status, err := st.Status()
	if err != nil {
		fmt.Fprintf(errw, "yolo artifacts list: %v\n", err)
		return 1
	}
	byDigest := make(map[string]sharedartifacts.ArtifactRecord, len(status.Artifacts))
	for _, rec := range status.Artifacts {
		byDigest[rec.Digest] = rec
	}

	items := make([]artifactListItem, 0, len(opts.Artifacts))
	for _, a := range opts.Artifacts {
		item := artifactListItem{ArtifactConfig: a}
		if rec, ok := byDigest[a.SHA256]; ok {
			item.Cached = true
			item.CachedTier = rec.Tier
			item.CachedBytes = rec.SizeBytes
		}
		items = append(items, item)
	}
	return printArtifactsList(out, opts.Catalogs, items, jsonOut)
}

func printArtifactsList(out io.Writer, catalogs []config.ArtifactCatalogConfig, items []artifactListItem, jsonOut bool) int {
	if jsonOut {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"catalogs":  catalogs,
			"artifacts": items,
		})
		return 0
	}
	if len(catalogs) == 0 && len(items) == 0 {
		fmt.Fprintln(out, "No artifact catalogs or artifacts declared.")
		return 0
	}
	for _, c := range catalogs {
		fmt.Fprintf(out, "catalog  %-20s  trust=%-7s  %s\n", c.Name, c.TrustClass, c.URL)
	}
	for _, a := range items {
		state := "remote"
		if a.Cached {
			state = fmt.Sprintf("cached(%s,%dB)", a.CachedTier, a.CachedBytes)
		}
		name := a.Ref
		if name == "" {
			name = a.URL
		}
		fmt.Fprintf(out, "artifact %-20s  trust=%-7s  mode=%-3s  %s\n", name, a.TrustClass, a.Mode, state)
	}
	return 0
}

type artifactStatusPayload struct {
	sharedartifacts.StoreStatus
	Consumers map[string]sharedartifacts.ConsumerUsage `json:"consumers"`
}

func artifactsStatus(args []string, out, errw io.Writer, opts artifactsCLIOptions) int {
	var jsonOut bool
	for _, arg := range args {
		switch arg {
		case "--json":
			jsonOut = true
		case "--help", "-h":
			fmt.Fprintln(out, artifactsUsage)
			return 0
		default:
			fmt.Fprintf(errw, "yolo artifacts status: unknown flag %q\n", arg)
			return 1
		}
	}

	st := opts.store()
	status, err := st.Status()
	if err != nil {
		fmt.Fprintf(errw, "yolo artifacts status: %v\n", err)
		return 1
	}
	ledger := &sharedartifacts.ConsumerLedger{Root: opts.Tiers.DefaultRoot}
	consumers, err := ledger.AllUsage()
	if err != nil {
		fmt.Fprintf(errw, "yolo artifacts status: %v\n", err)
		return 1
	}

	if jsonOut {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(artifactStatusPayload{
			StoreStatus: status,
			Consumers:   consumers,
		})
		return 0
	}
	fmt.Fprintf(out, "Shared artifacts: %d / %d bytes (%d cached, %d pinned digests, %d consumers)\n",
		status.TotalBytes, status.MaxBytes, len(status.Artifacts), len(status.PinnedDigests), len(consumers))
	for _, rec := range status.Artifacts {
		fmt.Fprintf(out, "  %s  tier=%s  bytes=%d  entries=%d\n", rec.Digest, rec.Tier, rec.SizeBytes, rec.Entries)
	}
	for id, usage := range consumers {
		fmt.Fprintf(out, "  consumer=%s  full_copy_bytes=%d  copies=%d\n", id, usage.BytesCopied, usage.Copies)
	}
	return 0
}

func artifactsEnsure(args []string, out, errw io.Writer, opts artifactsCLIOptions) int {
	var ref string
	var modeFlag string
	var targetFlag string
	var allowFullCopy bool
	var allowFullCopySet bool
	var jsonOut bool

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--help" || arg == "-h":
			fmt.Fprintln(out, artifactsUsage)
			return 0
		case arg == "--json":
			jsonOut = true
		case arg == "--allow-full-copy":
			allowFullCopy = true
			allowFullCopySet = true
		case arg == "--mode":
			if i+1 >= len(args) {
				fmt.Fprintln(errw, "yolo artifacts ensure: --mode requires ro or cow")
				return 1
			}
			i++
			modeFlag = args[i]
		case strings.HasPrefix(arg, "--mode="):
			modeFlag = strings.TrimPrefix(arg, "--mode=")
		case arg == "--target":
			if i+1 >= len(args) {
				fmt.Fprintln(errw, "yolo artifacts ensure: --target requires a path")
				return 1
			}
			i++
			targetFlag = args[i]
		case strings.HasPrefix(arg, "--target="):
			targetFlag = strings.TrimPrefix(arg, "--target=")
		case strings.HasPrefix(arg, "-"):
			fmt.Fprintf(errw, "yolo artifacts ensure: unknown flag %q\n", arg)
			return 1
		case ref == "":
			ref = arg
		default:
			fmt.Fprintf(errw, "yolo artifacts ensure: unexpected argument %q\n", arg)
			return 1
		}
	}

	if ref == "" {
		fmt.Fprintln(errw, "yolo artifacts ensure: <ref> is required; run `yolo artifacts list` to see declared artifacts")
		return 1
	}

	if opts.BrokerEndpoint != "" {
		req := sharedartifacts.BrokerEnsureRequest{Ref: ref, Mode: sharedartifacts.ExposureMode(modeFlag), TargetPath: targetFlag}
		return brokerArtifactsEnsure(out, errw, opts.BrokerEndpoint, req, jsonOut)
	}

	// Approved is resolved on the host from the user ceiling, the workspace request, and the
	// host-only approval record; it is never read from TOML. A jail never resolves it itself.
	if !config.InJail() {
		if err := config.ResolveArtifactApprovals(opts.Workspace, opts.Artifacts); err != nil {
			fmt.Fprintf(errw, "yolo artifacts ensure: %v (failing closed: private artifacts stay unapproved)\n", err)
			return 1
		}
	}
	var matched *config.ArtifactConfig
	for i := range opts.Artifacts {
		a := &opts.Artifacts[i]
		if a.Ref == ref || a.URL == ref || a.SHA256 == ref {
			matched = a
			break
		}
	}
	if matched == nil {
		fmt.Fprintf(errw, "yolo artifacts ensure: artifact %q not found in [[artifacts]]; declare it in config or run `yolo artifacts list`\n", ref)
		return 1
	}
	if matched.NeedsApproval && !matched.Approved {
		key := config.ArtifactGrantKey(matched.Ref, matched.URL)
		fmt.Fprintf(errw, "yolo artifacts ensure: artifact %q is private and not approved for this workspace (default-off).\n"+
			"  request it:  yolo request artifacts %s\n"+
			"  allow it:    yolo allow artifacts on_request %s   (host)\n"+
			"  then apply:  yolo config apply   (host)\n", ref, key, key)
		return 1
	}

	mode := matched.Mode
	if modeFlag != "" {
		mode = sharedartifacts.ExposureMode(modeFlag)
	}
	if mode == "" {
		mode = sharedartifacts.ModeRO
	}
	if mode != sharedartifacts.ModeRO && mode != sharedartifacts.ModeCOW {
		fmt.Fprintf(errw, "yolo artifacts ensure: invalid --mode %q (expected \"ro\" or \"cow\")\n", mode)
		return 1
	}

	targetPath := matched.Target
	if targetFlag != "" {
		targetPath = targetFlag
	}
	if allowFullCopySet {
		// CLI flag overrides config default.
	} else {
		allowFullCopy = matched.AllowFullCopy
	}

	st := opts.store()
	ensureRes, err := st.Ensure(context.Background(), sharedartifacts.EnsureRequest{
		Ref:      matched.Ref,
		URL:      matched.URL,
		SHA256:   matched.SHA256,
		Format:   matched.Format,
		TierHint: matched.TierHint,
		JailID:   opts.JailID,
		Approved: matched.Approved,
	})
	if err != nil {
		fmt.Fprintf(errw, "yolo artifacts ensure: %v\n", err)
		return 1
	}

	consumerID := opts.ConsumerID
	if strings.TrimSpace(consumerID) == "" {
		consumerID = filepath.Dir(targetPath)
	}
	exposeRes, err := sharedartifacts.ExposeArtifact(context.Background(), sharedartifacts.ExposeRequest{
		Digest:        ensureRes.Digest,
		SourcePath:    ensureRes.Path,
		TargetPath:    targetPath,
		Mode:          mode,
		ConsumerID:    consumerID,
		AllowFullCopy: allowFullCopy,
		Tiers:         opts.Tiers,
		Ledger:        &sharedartifacts.ConsumerLedger{Root: opts.Tiers.DefaultRoot},
	})
	if err != nil {
		var cowErr *sharedartifacts.CowRefusalError
		if errors.As(err, &cowErr) {
			fmt.Fprintf(errw, "yolo artifacts ensure: %v\n", cowErr)
			if jsonOut {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				_ = enc.Encode(map[string]any{
					"error":       cowErr.Error(),
					"cow_refusal": cowErr,
				})
			}
			return 1
		}
		fmt.Fprintf(errw, "yolo artifacts ensure: %v\n", err)
		return 1
	}

	return printArtifactsEnsured(out, ref, ensureRes, exposeRes, jsonOut)
}

func printArtifactsEnsured(out io.Writer, ref string, ensureRes sharedartifacts.EnsureResult,
	exposeRes sharedartifacts.ExposeResult, jsonOut bool) int {
	if jsonOut {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"ref":         ref,
			"digest":      ensureRes.Digest,
			"tier":        ensureRes.Tier,
			"cache_hit":   ensureRes.CacheHit,
			"trust_class": ensureRes.TrustClass,
			"size_bytes":  ensureRes.SizeBytes,
			"exposure":    exposeRes,
		})
		return 0
	}
	fmt.Fprintf(out, "Ensured %s (sha256=%s tier=%s mode=%s path=%s cloned=%t full_copy=%t)\n",
		ref, ensureRes.Digest, ensureRes.Tier, exposeRes.Mode, exposeRes.Path, exposeRes.Cloned, exposeRes.FullCopy)
	return 0
}
