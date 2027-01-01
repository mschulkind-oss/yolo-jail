{
  description = "YOLO Jail: declarative agentic development environments, from a sealed jail to your host";

  # ── Prebuilt-image binary cache (Cachix) ────────────────────────────────
  # The OCI image contains a few Linux (aarch64-linux) derivations built
  # from THIS repo's source (yolo-jail-conf, the entrypoint pkg, the stream
  # script) that are never on cache.nixos.org — so building the image on
  # macOS otherwise needs a Linux builder.  Publishing the built image to a
  # Cachix cache lets every macOS user *download* it instead (zero setup).
  #
  # ENABLED (2026-07-20).  Rename `yolo-jail` throughout if you claim a
  # different cache name (also `just cachix-push`'s CACHE default and the CACHIX_CACHE repository variable).
  nixConfig = {
    extra-substituters = [ "https://yolo-jail.cachix.org" ];
    extra-trusted-public-keys = [ "yolo-jail.cachix.org-1:6SMCmaSd8DsVfj5EHAdpgIZi0RE14zyYrAWnV8WxFLM=" ];
  };

  inputs = {
    nixpkgs.url = "github:nixos/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";

    # x86_64-darwin ONLY.  nixpkgs 26.11 THROWS on that system ("Nixpkgs 26.11
    # has dropped support for x86_64-darwin"), and because `pkgs` below is
    # evaluated for every system flake-utils enumerates, that throw took out
    # every host-side nix call on an Intel Mac — `nix eval .#installPrefix`
    # included, which is what the integration suite's staleness oracle runs.
    #
    # That is not a hypothetical Intel-Mac-user problem; it is CI.  The macOS
    # nightly has to run on `macos-26-intel` because GitHub's Apple Silicon
    # runners cannot nest a VM for Podman Machine (see nightly-macos.yml), so
    # the ONLY hosted runner exercising the macOS code paths is x86_64.  It went
    # red for 29 consecutive nights (last green 2026-07-21, the morning of the
    # flake.lock bump that crossed 26.11) with 29 failing tests, and the roadmap
    # recorded it as "nix is broken on that runner, not in our tree" — the
    # opposite of true.
    #
    # 26.05 is the LAST nixpkgs release supporting x86_64-darwin and is
    # security-fixed only to the end of 2026, so this is a deadline and not a
    # fix: when it lapses the choice is a self-hosted arm64 Mac runner (nested
    # virt) or dropping the container-backend macOS tests to macos-user only.
    # Deliberately NOT used for aarch64-darwin — real Mac users stay on 26.11.
    nixpkgs-x86-darwin.url = "github:nixos/nixpkgs/nixpkgs-26.05-darwin";

    # ── The layer-aware image pipeline (docs/reference/image-staging-vs-baking.md#delivering-into-the-runtime) ──
    # `nix2container.buildImage` produces an image.json NAMING per-layer digests
    # instead of a script that streams a docker-archive, and `skopeo-nix2container`
    # is a skopeo carrying a `nix:` source transport that reads it.  Together they
    # replace `streamLayeredImage` + `podman load`, whose sequential tar could not
    # ask the destination which blobs it already held — 81 s of a 96 s image load
    # was podman re-ingesting layers it had (image-staging-vs-baking.md#cost-model).
    #
    # `follows` IS MANDATORY, not hygiene: without it a second nixpkgs closure is
    # locked, evaluated and fetched on every eval of this flake.
    #
    # ⚠ NEVER reach for `nix2container.packages.<system>.*` or
    # `nix2container.lib.<system>`.  Those attrs evaluate
    # `nixpkgs.legacyPackages.x86_64-darwin`, which under this `follows` is
    # nixpkgs 26.11 and THROWS on that system — the exact failure the
    # nixpkgs-x86-darwin comment above says cost 29 red CI nights, re-entering
    # through a new door.  The whole input is consumed as
    # `import inputs.nix2container { inherit pkgs; }`, one call, below.
    nix2container = {
      url = "github:nlewo/nix2container";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs = { self, nixpkgs, nixpkgs-x86-darwin, flake-utils, nix2container }:
    let
      # ── The image's own identity, for staleness checks ───────────────────
      # A value that moves when — and only when — an INPUT TO THE IMAGE moves.
      # Since the Go build left the image derivation, that is exactly
      # `flake.nix` + `flake.lock`: every package set, FHS link, /etc file and
      # env entry is spelled in the first, and every nixpkgs version in the
      # second.  The only other paths this file reads — `goSrc` and
      # `bin/linux-<arch>` — feed `installPrefix`, which is BIND-MOUNTED at
      # launch and is not image content, so a Go change cannot make a loaded
      # image stale and is correctly absent here.
      #
      # It is baked into the image as the CONTENTS of
      # `/etc/yolo-jail-image-identity` and compared against
      # `nix eval --raw .#imageIdentity` (integration/imageskew_test.go).
      #
      # IT IS A CONTENT HASH, AND IT IS DEFINED OUT HERE, FOR ONE REASON:
      # EVERY OTHER HOST HAS TO BE ABLE TO COMPUTE IT.  It used to be a
      # `pkgs.runCommand` inside `eachDefaultSystem` whose STORE PATH was the
      # identity — content identical on every system, path carrying the
      # evaluating host's `system`.  So a darwin host could not vouch for a
      # Linux-built image from this very commit: the eval disagreed with the
      # image, every launch demanded a rebuild it had no Linux builder to
      # perform, and the macOS nightly went red on that one fact
      # (docs/reference/image-staging-vs-baking.md#why-its-this-way; OQ-IP1
      # ruled cross-system invariance a REQUIREMENT — "an identity a second
      # host cannot compute is not an identity, it is a local cache key
      # wearing one").  Living out
      # here, where neither `system` nor `pkgs` is in scope, is what makes that
      # structural instead of a promise: there is nothing per-host to leak in.
      #
      # `builtins.hashFile`, not a derivation, because the oracle must be
      # answerable BY EVAL.  integration/imageskew_test.go asks on every suite
      # start, and this reaches no nixpkgs at all (~0.1s, against ~0.4s for the
      # store-path oracle it replaces); turning it into a build would cost
      # minutes a run and is the one regression worse than the bug.  A fixed-output derivation
      # would also be system-independent, but its `outputHash` is the NAR hash
      # of a directory nix cannot know before building it — so an FOD here is
      # either a build or a hardcoded lie.
      #
      # DELIBERATELY NOT COVERED, exactly as before: `YOLO_EXTRA_PACKAGES` (so
      # every per-workspace `packages:` lib-farm image shares one identity) and
      # the full/lean/minimal variant flag.  It answers "was this image built
      # from this flake", never "is it the same variant".
      #
      # The leading `sha256:` is there so a bare `cat` of the baked file is
      # self-describing, and so the Go side can reject a value it does not
      # recognise rather than comparing two arbitrary strings.
      imageIdentity =
        "sha256:" + builtins.hashString "sha256" (
          "yolo-jail-image-identity v1\n"
          + "flake.nix ${builtins.hashFile "sha256" ./flake.nix}\n"
          + "flake.lock ${builtins.hashFile "sha256" ./flake.lock}\n"
        );

      # ── The build stamp carried into source-built Go binaries ────────────
      # `scripts/build-go.sh` and `just install` stamp the same fields through
      # linker flags, and staged bundles carry them in yolo-build-stamp.json.
      # Version/commit describe the source revision; snapshotIdentity/buildKind
      # distinguish a frozen development build from other binaries without
      # changing image identity or the image/load/package boundaries.
      #
      # Two sources, first match wins:
      #
      #   1. A STAMP FILE, `yolo-build-stamp.json` at the flake root. The shared
      #      bundle pipeline writes its version/commit and, when present, its
      #      snapshotIdentity/buildKind. A copied bundle is a `path:` flake with
      #      no git metadata, so this is how its binaries and flake stay paired.
      #      Never commit one at the repo root: a git flake sees tracked files
      #      only, and a tracked stamp would name a different build.
      #   2. THE FLAKE'S OWN GIT METADATA, when the source is a git checkout
      #      (`self.rev`, or `self.dirtyRev` for uncommitted work). Nix has the
      #      commit but not the tags, so the version cannot be `git describe`'s
      #      `<tag>+<n>.g<hash>`: it is `<release>+g<hash>[.dirty]`, the release
      #      being the newest `## [x.y.z]` heading in CHANGELOG.md and the
      #      distance `<n>` left out because nix cannot read it. The hash is 12
      #      hex digits, long enough that version.SourceSkew's `git rev-parse`
      #      of GitCommit never hits an ambiguous prefix.
      #
      # Neither source applies (a `path:` flake with no stamp): metadata fields
      # are empty, as before. Snapshot identity and build kind are optional for
      # ordinary Nix builds.
      buildStamp =
        let
          stampFile = ./. + "/yolo-build-stamp.json";
          fromFile = builtins.fromJSON (builtins.readFile stampFile);
          rev = self.rev or self.dirtyRev or "";
          dirty = !(self ? rev) && (self ? dirtyRev);
          hash = builtins.substring 0 12 rev;
          changelog = ./. + "/CHANGELOG.md";
          releases =
            if builtins.pathExists changelog then
              builtins.filter (m: m != null) (map
                (builtins.match "## [[]([0-9]+[.][0-9]+[.][0-9]+)[]].*")
                (builtins.filter builtins.isString
                  (builtins.split "\n" (builtins.readFile changelog))))
            else [ ];
          release = if releases == [ ] then "0" else builtins.head (builtins.head releases);
        in
        if builtins.pathExists stampFile then {
          version = fromFile.version or "";
          commit = fromFile.commit or "";
          snapshotIdentity = fromFile.snapshotIdentity or "";
          buildKind = fromFile.buildKind or "";
        }
        else if rev != "" then {
          version = "${release}+g${hash}" + (if dirty then ".dirty" else "");
          commit = hash;
          snapshotIdentity = "";
          buildKind = "";
        }
        else { version = ""; commit = ""; snapshotIdentity = ""; buildKind = ""; };
    in
    # The system list is spelled HERE, not taken from `eachDefaultSystem`: that is
    # nix-systems/default, whose list the 2026-11-24 flake.lock bump moved to one without
    # x86_64-darwin, silently dropping every x86_64-darwin output (the floor, the darwin
    # profile) with the lock green.  A lock bump must not change what this flake offers.
    flake-utils.lib.eachSystem [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ] (system:
      let
        # See the nixpkgs-x86-darwin input comment: 26.11 throws on x86_64-darwin,
        # and every attribute below reaches `pkgs`.
        hostNixpkgs = if system == "x86_64-darwin" then nixpkgs-x86-darwin else nixpkgs;
        pkgs = hostNixpkgs.legacyPackages.${system};

        # OCI images are always Linux containers.  When building on macOS
        # (darwin), map to the equivalent Linux system so the image gets native
        # Linux packages (e.g. aarch64-darwin → aarch64-linux).
        # Requires a Linux builder in Nix (nix-darwin linux-builder, remote
        # builder, or container-based builder).

        # Alias pkgs.dockerTools locally as ociTools so the rest of the file
        # stays free of the 'docker' token. pkgs.dockerTools is a nixpkgs
        # naming convention for a general-purpose OCI image builder and has
        # nothing to do with Docker-the-runtime.
        # ONLY `builderImage` still uses this.  The JAIL image moved to
        # nix2container (see `n2c` below); `streamLayeredImage` survives here for
        # the macOS offload's sshd+nix builder, which is pushed to GHCR by
        # publish.yml as a docker-archive and has no local layer-reuse problem to
        # solve.
        ociTools = pkgs.dockerTools;
        imageSystem = builtins.replaceStrings ["-darwin"] ["-linux"] system;
        imagePkgs = nixpkgs.legacyPackages.${imageSystem};

        # ── The layer-aware image generator and its copier ────────────────────
        # ONE `import` for the whole file, and it takes the HOST `pkgs` on
        # purpose: both halves are programs that RUN on the host — the generator
        # at nix build time, skopeo at launch time — exactly as `ociTools =
        # pkgs.dockerTools` did, while image CONTENTS keep coming from
        # `imagePkgs`.  Reaching for the input's own `packages.<system>` attrs
        # instead is the trap the input comment names.
        n2cAll = import nix2container { inherit pkgs; };
        n2c = n2cAll.nix2container;

        # The image's CPU architecture.  Passed explicitly rather than left to
        # nix2container's `arch ? pkgs.go.GOARCH` default: that default reads the
        # HOST's Go arch, which happens to agree with the image's today only
        # because the darwin→linux mapping above preserves the architecture.  The
        # image system is the authority on what the image is for, so say so.
        imageArch =
          if imageSystem == "x86_64-linux" then "amd64"
          else if imageSystem == "aarch64-linux" then "arm64"
          else throw "yolo-jail: no OCI arch mapping for image system ${imageSystem}";

        # Architecture-aware multilib path, listed in the image's /etc/ld.so.conf
        linuxMultilib =
          if imageSystem == "x86_64-linux" then "x86_64-linux-gnu"
          else if imageSystem == "aarch64-linux" then "aarch64-linux-gnu"
          else "${builtins.head (builtins.split "-" imageSystem)}-linux-gnu";

        # ── Go-port binary cross-compile (go-port plan §3) ─────────────────
        # Static, CGO-free cross-compile of every cmd/ binary to the image's
        # Linux target arch, using the HOST Go toolchain (pkgs.go, not
        # imagePkgs).  Go cross-compiles natively (aarch64-darwin ->
        # aarch64-linux) with zero Linux builder, preserving the flake's
        # no-Linux-builder property.  vendorHash=null + committed vendor/
        # (once deps exist) keeps the --impure eval reproducible.
        goArch =
          if imageSystem == "x86_64-linux" then "amd64"
          else if imageSystem == "aarch64-linux" then "arm64"
          else builtins.head (builtins.split "-" imageSystem);
        # Only the files that affect a Go build — keeps the derivation from
        # rebuilding when unrelated repo files (docs, Python) change.
        goSrc = pkgs.lib.fileset.toSource {
          root = ./.;
          fileset = pkgs.lib.fileset.unions (
            [ ./go.mod ]
            ++ pkgs.lib.optionals (builtins.pathExists ./go.sum) [ ./go.sum ]
            ++ pkgs.lib.optionals (builtins.pathExists ./vendor) [ ./vendor ]
            ++ pkgs.lib.optionals (builtins.pathExists ./cmd) [ ./cmd ]
            ++ pkgs.lib.optionals (builtins.pathExists ./internal) [ ./internal ]
            # packs/ is a TOP-LEVEL package (embed.FS of the OFFICIAL pack manifests)
            # imported by internal/packload, living outside cmd/ and internal/, so it
            # must be listed explicitly or the hermetic -mod=vendor build fails with
            # "cannot find module providing package .../packs". Omitted here it
            # VANISHES from the image while `go build` stays green — and the failure
            # is worse than a build error, because a jail would come up with no packs
            # and therefore no agent, looking like a config problem.
            #
            # `bundled_loopholes/` was the OTHER entry of this shape and is deleted
            # (2026-08-19): its last manifest became a contribution of `packs/claude`
            # and the channel was retired (docs/reference/loophole-system.md OQ-BP4).
            # It was listed under `pathExists`, so removing the directory alone would
            # have left a working build and a stale comment — this is the comment.
            ++ pkgs.lib.optionals (builtins.pathExists ./packs) [ ./packs ]
          );
        };
        # Prebuilt short-circuit: if the flake source carries
        # ./bin/linux-${goArch} (a shipped or baked bundle — flake.nix +
        # flake.lock + static binaries), consume those instead of compiling.
        # The repo never commits bin/, and a git flake only ever sees tracked
        # files, so an in-repo build (self-hosting: `yolo -- bash` from
        # /workspace) always compiles from source; a path: flake (the shipped
        # tarball / the baked in-image bundle) sees the binaries and skips the
        # Go toolchain and source tree entirely. One flake, one resolution
        # method, two outcomes decided purely by what is on disk — this is what
        # makes "two files and a binary" build the same image the source tree
        # does.
        # The -ldflags stamp the normalized buildStamp fields into the Go
        # binaries, including optional snapshot identity and build kind.
        goStampLdflags = pkgs.lib.escapeShellArg (
          "-X github.com/mschulkind-oss/yolo-jail/internal/version.buildVersion=${buildStamp.version}"
          + " -X github.com/mschulkind-oss/yolo-jail/internal/version.GitCommit=${buildStamp.commit}"
          + " -X github.com/mschulkind-oss/yolo-jail/internal/version.SnapshotIdentity=${buildStamp.snapshotIdentity}"
          + " -X github.com/mschulkind-oss/yolo-jail/internal/version.BuildKind=${buildStamp.buildKind}");
        # The derivation's own `version`, which lands in its store name: the
        # stamp, or 0-dev when it is empty or holds a character a store name
        # refuses (a stamp file is free text).
        goDrvVersion =
          if builtins.match "[A-Za-z0-9.+_-]+" buildStamp.version != null
          then buildStamp.version else "0-dev";
        prebuiltBinDir = ./. + "/bin/linux-${goArch}";
        goBinaries =
          if builtins.pathExists prebuiltBinDir then
            pkgs.runCommand "yolo-jail-go-prebuilt" { } ''
              mkdir -p $out/bin
              cp ${prebuiltBinDir}/* $out/bin/
              chmod +x $out/bin/*
            ''
          else pkgs.stdenv.mkDerivation {
            pname = "yolo-jail-go";
            version = goDrvVersion;
            src = goSrc;
            nativeBuildInputs = [ pkgs.go ];
            # Hermetic: no network in the Nix sandbox. Vendored deps (or an
            # empty module graph) satisfy `-mod` without a proxy fetch.
            buildPhase = ''
              runHook preBuild
              export HOME=$TMPDIR
              export GOCACHE=$TMPDIR/go-cache
              export GOFLAGS=''${GOFLAGS:-}
              export CGO_ENABLED=0
              export GOOS=linux
              export GOARCH=${goArch}
              [ -d vendor ] && export GOFLAGS="-mod=vendor $GOFLAGS" || export GOPROXY=off
              mkdir -p $out/bin
              for d in cmd/*/; do
                name="$(basename "$d")"
                echo "go build $name -> $out/bin/$name (linux/${goArch})"
                go build -trimpath -ldflags ${goStampLdflags} -o "$out/bin/$name" "./$d"
              done
              runHook postBuild
            '';
            dontInstall = true;
            dontFixup = true;
          };

        # Extra packages from project config (passed via YOLO_EXTRA_PACKAGES env var).
        # A string entry, and an object's ``name``, is a nixpkgs ATTRIBUTE PATH
        # (resolvePackageAttr below):
        #   "strace"               → a top-level package, default output
        #   "gtk4.dev"             → gtk4's "dev" output
        #   "rocmPackages.clr"     → a member of a package collection
        #   "rocmPackages.clr.icd" → a member's "icd" output
        # Object forms (all support an optional ``outputs`` list — e.g. ["out" "dev"]):
        #   {"name": "freetype", "nixpkgs": "<commit>"}      → pinned nixpkgs commit
        #   {"name": "freetype", "version": "2.14.1",        → version override (build from source)
        #    "url": "mirror://...", "hash": "sha256-..."}
        #   {"name": "gtk4", "outputs": ["out", "dev"]}      → latest, multiple outputs
        extraPackageSpecs = let
          raw = builtins.getEnv "YOLO_EXTRA_PACKAGES";
        in
          if raw == "" then [] else builtins.fromJSON raw;

        # Walk ``propagatedBuildInputs`` transitively starting from ``drv``,
        # deduplicating by store path.  Used to chase the *header* closure
        # when a ``.dev`` output is requested: gtk4.dev → pango.dev →
        # harfbuzz.dev, so ``pkg-config --cflags gtk4`` actually resolves.
        # genericClosure handles cycles and dedup for us.
        #
        # ``propagatedBuildInputs`` lists may contain ``null`` entries
        # (nixpkgs uses ``lib.optional cond pkg`` patterns that resolve to
        # null when disabled) and bare strings, so filter to honest
        # derivations before recursing.
        isDerivation = p:
          p != null && builtins.isAttrs p && (p ? outPath);

        # ── `packages` entries are nixpkgs ATTRIBUTE PATHS ─────────────────
        # docs/reference/image-staging-vs-baking.md, OQ-NP1 ruled (C) on
        # 2026-10-05: an entry installs what `nix build nixpkgs#<entry>`
        # builds.  Nix reaches that value by plain attribute access, one name
        # at a time, and so does this — no name is ever reinterpreted:
        #   rocmPackages.clr               a member of a collection
        #   gtk4.dev                       gtk4's `dev` output
        #   texlivePackages.abc.texsource  the SEPARATE texsource derivation
        #       that attribute holds, not the `texsource` output of abc whose
        #       name it shadows (measured 2026-10-05: two derivations, two
        #       store paths — the design's §4.3).
        # A name that is not letters, digits, `_` and `-` is quoted the way Nix
        # quotes it, `nerd-fonts."m+"` or `rubyPackages."http_parser.rb"`, and a
        # quoted name is taken whole: its dots separate nothing.  `yolo check`
        # (packageNameRe, internal/config) refuses every other shape, so this
        # parses only well-formed paths.
        packageAttrPath = s:
          map (m:
            let t = builtins.head m;
            in if builtins.substring 0 1 t == "\""
               then builtins.substring 1 (builtins.stringLength t - 2) t
               else t)
            (builtins.filter builtins.isList
              (builtins.split "(\"[^\"]*\"|[^.\"]+)" s));

        # A path spelled back the way a user writes it, for messages and names.
        showAttrPath = names: builtins.concatStringsSep "." (map (n:
          if builtins.match "[a-zA-Z0-9_-]+" n != null then n else "\"${n}\"")
          names);

        # Walk an entry's attribute path down from `root`.  Each step tests `?`
        # before it reads, because a missing attribute is an abort tryEval
        # cannot catch, and the non-container path below must be able to SKIP
        # an unknown entry.  The value the walk ends on is never forced here.
        walkPackageAttr = root: entry:
          builtins.foldl' (w: name:
            if !w.found then w
            else if builtins.isAttrs w.value && w.value ? ${name} then
              w // { parent = w.value; value = w.value.${name};
                     walked = w.walked ++ [ name ]; }
            else w // { found = false; missing = name; })
          { found = true; value = root; parent = null; walked = [ ]; missing = null; }
          (packageAttrPath entry);

        # Split a walk's value into the BASE derivation and the outputs
        # selected from it, the pair every consumer below reads.  The /lib farm
        # applies getLib to the base, and a `.dev` request walks the base's
        # propagated inputs, so an output keeps its parent as the base: getLib
        # of gtk4.dev is gtk4.dev itself, headers only, and libgtk-4.so would
        # never reach /lib (the design's §4.2).
        #
        # Whether the value IS an output of the derivation one step up is read
        # from Nix's own marker, the one `nix build` reads to build a single
        # output: `outputSpecified`, with `outputName` equal to the last name,
        # on a parent derivation listing that output.  ⚠ The last name alone is
        # not evidence: texlivePackages.abc lists `texsource` in its outputs,
        # and its `texsource` attribute is another derivation whose outputName
        # is "out".  Anything that is not an output of its parent is its own
        # base.  Either way the image receives exactly the value the path
        # names, because selectOutputs reads `base.${leaf}`, which is it.
        splitPackageAttr = w:
          let
            leaf = pkgs.lib.last w.walked;
            isOutputOfParent =
              builtins.length w.walked >= 2
              && isDerivation w.parent
              && (w.value.outputSpecified or false) == true
              && (w.value.outputName or null) == leaf
              && builtins.elem leaf (w.parent.outputs or [ "out" ]);
          in
            if isOutputOfParent then {
              drv = w.parent;
              outputs = [ leaf ];
              base = showAttrPath (pkgs.lib.init w.walked);
            } else {
              drv = w.value;
              outputs = null;
              base = showAttrPath w.walked;
            };

        # Why a walk found nothing, naming the step that failed.  When that
        # step was a derivation its outputs are listed, an output typo being
        # the likeliest way to get here with a dotted entry.
        missingPackageReason = w:
          let at = showAttrPath w.walked;
          in
            if w.walked == [ ] then "nixpkgs has no attribute \"${w.missing}\""
            else if !(builtins.isAttrs w.value) then
              "nixpkgs.${at} is a ${builtins.typeOf w.value}, so it has no"
              + " attribute \"${w.missing}\""
            else
              "nixpkgs.${at} has no attribute \"${w.missing}\""
              + pkgs.lib.optionalString (isDerivation w.value)
                  (" (its outputs are "
                   + builtins.concatStringsSep ", " (w.value.outputs or [ "out" ])
                   + ")");
        missingPackageError = entry: w:
          "yolo: `packages` entry \"${entry}\" names nothing in nixpkgs: "
          + missingPackageReason w + ".  An entry is the attribute path"
          + " `nix build nixpkgs#<entry>` takes; find the right one with"
          + " `nix search nixpkgs <name>`, then fix or remove the entry.";

        # A `packages` entry can name a nixpkgs attribute that is not a package:
        # a COLLECTION of packages (`xorg`, `python3Packages`, `llvmPackages`,
        # `gst_all_1`), or something that was never installable at all (`lib`,
        # `fetchurl`, `system`).  Nothing downstream can notice.  The value flows
        # into the image's `contents` and into the /lib farm's `map toString`,
        # and the first thing that TOUCHES it is nix's own string coercion:
        #     error: cannot coerce a set to a string:
        #       { appres = «thunk»; bdftopcf = «thunk»; «218 attributes elided» }
        # reported from inside pkgs/build-support/docker/default.nix, two layers
        # from its cause — 228 elided attribute names and not one mention of
        # `packages`, of yolo, or of the entry the user actually wrote.  Naming
        # that entry is the whole point of this guard; the member sample makes
        # the fix legible, because "xorg is a collection" only helps someone who
        # can see what a collection holds — and the fix is to name one.
        #
        # `attr` is the attribute path walked, spelled back; `entry` is the
        # config entry verbatim.
        nonPackageError = attr: entry: v:
          let
            names = builtins.attrNames v;
            # The first three members that are packages, stopping early and
            # scanning at most `cap` names: a collection can hold ~12k attrs
            # (python3Packages) and this runs on the way to an abort.  It is a
            # scan rather than a fixed window because python3Packages' first 49
            # names are removed aliases that throw (measured 2026-10-06), so a
            # window of the first 40 named no member of a set of packages and
            # called it a set that "holds no packages".  `? outPath` is a
            # membership test, so it never forces a build.
            cap = 500;
            scan = i: found:
              if builtins.length found >= 3 || i >= builtins.length names || i >= cap
              then found
              else
                let n = builtins.elemAt names i;
                    a = builtins.tryEval (isDerivation v.${n});
                in scan (i + 1) (if a.success && a.value then found ++ [ n ] else found);
            members = scan 0 [ ];
            listing = "`nix eval nixpkgs#${attr} --apply builtins.attrNames`";
            example = "${attr}.${showAttrPath [ (builtins.head members) ]}";
          in
            if !builtins.isAttrs v then
              "yolo: `packages` entry \"${entry}\" resolves to nixpkgs."
              + "${attr}, which is not a package (it is a "
              + builtins.typeOf v + ", not a derivation). Remove it from"
              + " `packages`."
            # A set with nothing derivation-shaped in it is not a package
            # collection either (`lib`, `stdenvNoCC.hostPlatform`), so it gets
            # no member sample and no "name a member" advice to act on.
            else if members == [] && builtins.length names <= cap then
              "yolo: `packages` entry \"${entry}\" resolves to nixpkgs."
              + "${attr}, which is a set, not a package — it has no derivation"
              + " to install and holds no packages. Remove it from `packages`."
            # A set too large to scan whole, with no package among the names
            # scanned: say only what was seen.
            else if members == [] then
              "yolo: `packages` entry \"${entry}\" resolves to nixpkgs."
              + "${attr}, which is a set of " + toString (builtins.length names)
              + " attributes, not a package — it has no derivation to install,"
              + " and none of the first " + toString cap + " is a package"
              + " either.  If it holds the package you want, name that member"
              + " (${listing} lists them); otherwise remove the entry."
            else
              "yolo: `packages` entry \"${entry}\" resolves to nixpkgs."
              + "${attr}, which is a package COLLECTION of "
              + toString (builtins.length names) + " attributes, not a package"
              + " — it has no derivation to install.\n"
              + "  Members include: "
              + builtins.concatStringsSep ", " (map (n: showAttrPath [ n ]) members)
              + ", ...\n"
              + "  Name the member you want instead: an entry is a nixpkgs"
              + " attribute path, so \"${example}\" installs what"
              + " `nix build nixpkgs#${example}` builds.  To list them all:"
              + " ${listing}.";

        # The image path's resolver: an entry naming nothing, or naming
        # something that is not a package, aborts HERE, naming the entry.
        resolvePackageAttr = root: entry:
          let w = walkPackageAttr root entry;
          in
            if !w.found then throw (missingPackageError entry w)
            else if !(isDerivation w.value)
            then throw (nonPackageError (showAttrPath w.walked) entry w.value)
            else splitPackageAttr w;

        # An object entry's `outputs` select from its base.  A `name` that
        # already selects an output AND an `outputs` list are two selections of
        # one thing, so the entry is refused rather than one silently winning.
        objectOutputsConflict = spec: r:
          (spec.outputs or [ ]) != [ ] && r.outputs != null;
        objectOutputsError = spec: r:
          "yolo: `packages` entry {\"name\": \"${spec.name}\", ...} selects an"
          + " output twice: its name is the \"${builtins.head r.outputs}\" output"
          + " of nixpkgs.${r.base}, and it also lists `outputs`.  Name the"
          + " package and list every output you want there: {\"name\": \""
          + r.base + "\", \"outputs\": "
          + builtins.toJSON (pkgs.lib.unique (r.outputs ++ spec.outputs)) + "}.";
        objectOutputs = spec: r:
          if objectOutputsConflict spec r then throw (objectOutputsError spec r)
          else if (spec.outputs or [ ]) != [ ] then spec.outputs
          else r.outputs;

        propagatedClosure = drv:
          builtins.genericClosure {
            startSet = [ { key = drv.outPath; pkg = drv; } ];
            operator = item:
              map (p: { key = p.outPath; pkg = p; })
                  (builtins.filter isDerivation
                    (item.pkg.propagatedBuildInputs or []));
          };

        # Expand a selected output of ``drv`` into a list of derivations.
        # For ``dev`` specifically, also pull in the dev outputs of every
        # transitively propagated package — that's what nix-shell does
        # implicitly when you put gtk4 in buildInputs, and what users need
        # for cgo / FFI builds.  Other outputs (bin, lib, man, doc) are not
        # propagated: they don't chain the same way and propagation would
        # bloat the image with surprise content.
        expandSelected = drv: output:
          if output == "dev" then
            let
              closure = propagatedClosure drv;
              # Drop the root (we always include it explicitly so a
              # ``dev``-less package surfaces a clear Nix error rather than
              # silently disappearing) and keep every reachable package
              # that exposes a dev output.
              propagated = builtins.filter
                (i: i.key != drv.outPath && i.pkg ? dev)
                closure;
            in
              [ drv.dev ] ++ map (i: i.pkg.dev) propagated
          else
            [ drv.${output} ];

        # Resolve a derivation + optional list of output names to a list of
        # derivations.  Empty/missing outputs → just the default derivation.
        selectOutputs = drv: outs:
          if outs == null || outs == []
          then [ drv ]
          else builtins.concatMap (o: expandSelected drv o) outs;

        # Mesa's NixOS graphics tree is not the ordinary shared-library farm.
        # Recognize only selected Mesa runtime outputs, and inspect the actual
        # advertised outputs rather than guessing a `drivers` output exists.
        graphicsDriverOutputNames = r:
          let
            advertised = r.drv.outputs or [ "out" ];
            requested = if r.outputs == null then
              [ "out" ] ++ pkgs.lib.optional (builtins.elem "drivers" advertised) "drivers"
            else r.outputs;
          in builtins.filter (o: builtins.elem o advertised && builtins.elem o [ "out" "drivers" ]) requested;
        graphicsDriverCandidates = specs:
          builtins.concatMap (r:
            let outputs = graphicsDriverOutputNames r;
                host = r.drv.stdenv.hostPlatform.system;
            in if builtins.elem r.attr [ "mesa" "pkgsi686Linux.mesa" ] && outputs != [] then [ {
              name = "mesa";
              version = r.drv.version;
              arch = if host == "i686-linux" then "32" else "64";
              outputs = map (o: r.drv.${o}) outputs;
            } ] else []
          ) specs;
        is32BitGraphicsSpec = r:
          builtins.elem r.attr [ "mesa" "pkgsi686Linux.mesa" ]
          && graphicsDriverOutputNames r != []
          && r.drv.stdenv.hostPlatform.system == "i686-linux";
        mkGraphicsDriverManifest = { name, destination, candidates }:
          let
            outputPaths = builtins.concatMap (candidate: candidate.outputs) candidates;
            candidateScript = candidate: ''
              graphics_lib=""
              graphics_share=""
              ${pkgs.lib.concatMapStringsSep "\n" (output: ''
                if [ -z "$graphics_lib" ]; then
                  for marker in ${output}/lib/libgallium*.so; do
                    if [ -e "$marker" ]; then graphics_lib=${pkgs.lib.escapeShellArg "${output}/lib"}; break; fi
                  done
                fi
                if [ -z "$graphics_share" ]; then
                  for marker in ${output}/share/glvnd/egl_vendor.d/*.json; do
                    if [ -e "$marker" ]; then graphics_share=${pkgs.lib.escapeShellArg "${output}/share"}; break; fi
                  done
                fi
              '') candidate.outputs}
              if [ -z "$graphics_lib" ] || [ -z "$graphics_share" ]; then
                echo "yolo: selected Mesa ${candidate.version} (${candidate.arch}-bit) lacks a verified libgallium/glvnd output; choose a supported Mesa pin or remove this package" >&2
                exit 1
              fi
              graphics_manifest=$(${pkgs.jq}/bin/jq -cn \
                --arg name ${pkgs.lib.escapeShellArg candidate.name} \
                --arg version ${pkgs.lib.escapeShellArg candidate.version} \
                --arg arch ${pkgs.lib.escapeShellArg candidate.arch} \
                --arg lib "$graphics_lib" --arg share "$graphics_share" \
                --argjson prior "$graphics_manifest" \
                '$prior | .drivers += [{name:$name,version:$version,arch:$arch,lib:$lib,share:$share}]')
            '';
          in pkgs.runCommand name { nativeBuildInputs = [ pkgs.jq ]; buildInputs = outputPaths; } ''
            mkdir -p "$out/${builtins.dirOf destination}"
            graphics_manifest='{"drivers":[]}'
            ${pkgs.lib.concatMapStringsSep "\n" candidateScript candidates}
            printf '%s\n' "$graphics_manifest" > "$out/${destination}"
          '';

        # Resolve each package spec to its base derivation + requested
        # output names (null → default output).  extraPackages (image
        # contents) and extraLibPackages (the /lib symlink farm) both
        # derive from this, so they can make different output choices
        # from the same spec.
        # Every branch resolves its attribute path through resolvePackageAttr,
        # so a missing attribute, a collection or a non-package aborts HERE,
        # naming the config entry — including the version-override branch,
        # whose `.overrideAttrs` on a collection would otherwise report a
        # missing attribute instead.
        resolvedPackageSpecs = map (spec:
          if builtins.isString spec then
            let r = resolvePackageAttr imagePkgs spec;
            in { inherit (r) drv outputs; attr = r.base; }
          else if spec ? nixpkgs then
            # Pinned to a specific nixpkgs commit
            let
              pinnedPkgs = import (builtins.fetchTarball {
                url = "https://github.com/NixOS/nixpkgs/archive/${spec.nixpkgs}.tar.gz";
              }) { system = imageSystem; };
              r = resolvePackageAttr pinnedPkgs spec.name;
            in { inherit (r) drv; outputs = objectOutputs spec r; attr = r.base; }
          else if spec ? version && spec ? url && spec ? hash then
            # Version override: rebuild existing package with different source
            let r = resolvePackageAttr imagePkgs spec.name;
            in {
              drv = r.drv.overrideAttrs (old: {
                version = spec.version;
                src = imagePkgs.fetchurl {
                  url = spec.url;
                  hash = spec.hash;
                };
              });
              outputs = objectOutputs spec r;
              attr = r.base;
            }
          else
            let r = resolvePackageAttr imagePkgs spec.name;
            in { inherit (r) drv; outputs = objectOutputs spec r; attr = r.base; }
        ) extraPackageSpecs;

        extraPackages = builtins.concatMap
          (r: selectOutputs r.drv r.outputs) resolvedPackageSpecs;
        imageGraphicsCandidates = graphicsDriverCandidates resolvedPackageSpecs;
        imageGraphicsManifest = mkGraphicsDriverManifest {
          name = "yolo-image-graphics-drivers";
          destination = "etc/yolo-jail/graphics-drivers.json";
          candidates = imageGraphicsCandidates;
        };
        imageGraphics32Outputs = builtins.concatMap
          (candidate: if candidate.arch == "32" then candidate.outputs else []) imageGraphicsCandidates;
        # The 32-bit ABI tree is mounted at /run/opengl-driver-32 from the
        # manifest's direct output references; do not flatten it into the
        # image's native root or /lib farms.
        imageExtraPackages = builtins.filter
          (output: !(builtins.elem (toString output) (map toString imageGraphics32Outputs))) extraPackages;

        # ── Native NON-CONTAINER resolution (any notch with no image) ──────
        # Mirror resolvedPackageSpecs but resolve against `pkgs` (the flake's
        # own `system`) instead of imagePkgs, and thread `system` (NOT
        # imageSystem) into the pinned/version branches.
        # Each spec is wrapped in tryEval + guarded by lib.meta.availableOn so
        # a package with no build for THIS system is SKIPPED (warn-and-skip)
        # instead of failing the whole shell.  Same YOLO_EXTRA_PACKAGES
        # contract as the image path.  Only NEW outputs are added below; the
        # image path is untouched, so Linux eval stays safe (empty specs →
        # empty results).
        #
        # NOT "darwin" anything, despite macos-user being the only caller
        # today: `system` is flake-utils' per-system argument and availableOn
        # is a per-system predicate, so this whole block resolves for
        # x86_64-linux exactly as it does for aarch64-darwin.  The axis is
        # "no baked image", not "macOS" — the `guest` notch needs a tool
        # closure for precisely the reason `host` does
        # (docs/reference/provisioner-sets.md, which absorbed that design), and a
        # darwin-shaped name would have to be renamed again to serve it.
        noncontainerResolved = map (spec:
          let
            entry = if builtins.isString spec then spec else spec.name;
            # Source attrset for the base attr: pinned specs fetch their own
            # nixpkgs (system = darwin), everything else resolves from `pkgs`.
            #
            # LIMITATION (warn-and-skip covers PLATFORM availability only): a
            # pinned {nixpkgs:<rev>} whose fetchTarball fails (bad/deleted rev,
            # offline) or a {version,url,hash} override with a bad hash aborts
            # the WHOLE eval — builtins fetch/IO errors are NOT catchable by
            # tryEval (verified).  So pinned/override specs are all-or-nothing,
            # same as the image path; only plain-string specs get graceful
            # skip.  The CLI (darwin_packages.materialize) translates the raw
            # nix abort into an actionable message.  A lock-time fix (pinned
            # nixpkgs as flake inputs) is future work — see
            # findings #2/#7 of the deleted review, at
            # `git show 5eb1643f^:docs/qa/macos-user-review-findings.md`.
            src =
              if (!builtins.isString spec) && spec ? nixpkgs then
                import (builtins.fetchTarball {
                  url = "https://github.com/NixOS/nixpkgs/archive/${spec.nixpkgs}.tar.gz";
                }) { inherit system; }
              else pkgs;
            # The same attribute-path walk as the image path.  `?` membership
            # NEVER throws for a missing attr (tryEval can't catch
            # attribute-missing errors — only `throw`/`assert`), so the walk's
            # `?` at every step, not tryEval, is what makes an unknown package
            # — or an unknown name anywhere along a dotted path — skippable.
            walk = walkPackageAttr src entry;
            present = walk.found;
            split = splitPackageAttr walk;
            # The entry as written names it in the skip warning and the skip list,
            # so the macos-user refusal's advice, {"name": "<pkg>", "platforms":
            # ["linux"]}, can be filled in from it verbatim.  The floor below
            # drops its own copy of the BASE path ("gtk4" for "gtk4.dev").
            name = entry;
            floorName = if present then split.base else entry;
            drv =
              if !present then null
              else if (!builtins.isString spec)
                   && spec ? version && spec ? url && spec ? hash then
                split.drv.overrideAttrs (old: {
                  version = spec.version;
                  src = pkgs.fetchurl { url = spec.url; hash = spec.hash; };
                })
              else split.drv;
            outputs =
              if !present then null
              else if builtins.isString spec then split.outputs
              else objectOutputs spec split;
            # availableOn reads meta.platforms/badPlatforms (never builds).
            # Wrap in tryEval to absorb a package whose meta itself throws.
            okAttempt =
              if !present then { success = true; value = false; }
              else builtins.tryEval
                (pkgs.lib.meta.availableOn { inherit system; } drv);
            # availableOn is a PLATFORM predicate, and the other reason nixpkgs
            # refuses a package is NOT a platform fact: an unfree licence (also
            # broken/insecure/blocklisted).  check-meta raises that one when the
            # derivation is REALIZED, not when its meta is read, so okAttempt's
            # tryEval reports an unfree package *available*, warn-and-skip never
            # runs, and the abort resurfaces later inside buildEnv as a raw
            # check-meta trace (`packages: ["claude-code"]`, and identically
            # `["vscode"]` / `["terraform"]`).
            #
            # meta.available is nixpkgs' OWN verdict on exactly that question
            # (`validity.valid != "no"`), and it reads without throwing.  It
            # beats a bare meta.unfree test because it flips back to true under
            # NIXPKGS_ALLOW_UNFREE=1 / allowUnfreePredicate — so a user who
            # deliberately opted in still gets the package instead of a silent
            # skip.  yolo does NOT set that variable for them: unfree is a
            # licence decision the user makes once, machine-wide.
            metaAttempt =
              if !present then { success = true; value = true; }
              else builtins.tryEval (drv.meta.available or true);
            metaOK = metaAttempt.success && metaAttempt.value;
            # Read purely to make the skip message name the real reason; an
            # unfree licence is user-actionable where "broken" is not.
            unfreeAttempt =
              if !present then { success = true; value = false; }
              else builtins.tryEval (drv.meta.unfree or false);
            # Reason precedence matters, and the PLATFORM case must come first:
            # meta.available folds `unsupported` in alongside the licence checks,
            # so testing metaOK first mislabels a plain platform miss (iptables
            # on darwin) as "broken or blocklisted".  availableOn is the narrow
            # predicate, so it gets to name its own case.
            skipReason =
              if !present then
                (if walk.walked == [ ] then "no such package in nixpkgs"
                 else missingPackageReason walk)
              else if !(okAttempt.success && okAttempt.value) then
                "no ${system} build"
              else if unfreeAttempt.success && unfreeAttempt.value then
                "nixpkgs refuses it: unfree licence (allowing unfree packages "
                + "on this machine is your call to make)"
              else
                "nixpkgs refuses it: marked broken, insecure, or "
                + "licence-blocklisted";
          in
            # A collection or a non-package is a CONFIG error, not a platform
            # fact, so it is fatal here rather than warn-and-skip — and the test
            # sits OUTSIDE okAttempt, whose tryEval would otherwise swallow the
            # throw and relabel a typo'd `packages` entry "no ${system} build".
            # An object naming an output twice is the same kind of error.
            if present && !(isDerivation walk.value)
            then throw (nonPackageError (showAttrPath walk.walked) entry walk.value)
            else if present && !(builtins.isString spec)
                    && objectOutputsConflict spec split
            then throw (objectOutputsError spec split)
            else {
              inherit name floorName outputs drv skipReason;
              attr = if present then split.base else entry;
              available = present && metaOK
                && okAttempt.success && okAttempt.value;
            }
        ) extraPackageSpecs;

        noncontainerKept = builtins.filter (r: r.available) noncontainerResolved;
        noncontainerSkipped = builtins.filter (r: !r.available) noncontainerResolved;
        noncontainerSkippedNames = map (r: r.name) noncontainerSkipped;
        noncontainerGraphicsCandidates = if pkgs.stdenv.hostPlatform.isLinux
          then graphicsDriverCandidates noncontainerKept else [];
        noncontainerGraphics32Outputs = builtins.concatMap
          (candidate: if candidate.arch == "32" then candidate.outputs else []) noncontainerGraphicsCandidates;
        noncontainerPackageOutputs = builtins.concatMap
          (r: selectOutputs r.drv r.outputs) noncontainerKept;
        # 32-bit Mesa outputs are carried by the manifest's direct references
        # and exposed only at /run/opengl-driver-32; flattening them beside the
        # native package tree can collide with the 64-bit Mesa tree.
        noncontainerProfilePackageOutputs = if pkgs.stdenv.hostPlatform.isLinux then
          builtins.filter (output: !(builtins.elem (toString output) (map toString noncontainerGraphics32Outputs))) noncontainerPackageOutputs
          else noncontainerPackageOutputs;
        noncontainerGraphicsManifest = if pkgs.stdenv.hostPlatform.isLinux then
          mkGraphicsDriverManifest {
            name = "yolo-noncontainer-graphics-drivers";
            destination = "share/yolo-jail/graphics-drivers.json";
            candidates = noncontainerGraphicsCandidates;
          }
          else null;
        # The warning rides on noncontainerPackages — the BUILD path — rather
        # than on the skip list alone: `nix build`'s stderr is streamed to the
        # user (internal/darwinpkg streamStderrTail), while the skip list is
        # read by a separate `nix eval` whose stderr is discarded.  So a user
        # who never reads yoloUnavailablePackages still learns which package
        # was dropped and why, in the same invocation that used to abort.
        noncontainerPackages =
          builtins.foldl'
            (acc: r: pkgs.lib.warn
              "yolo: skipping \"${r.name}\" from `packages` — ${r.skipReason}"
              acc)
            noncontainerProfilePackageOutputs
            noncontainerSkipped;

        # ── The non-container FLOOR (docs/reference/macos-user-provisioning.md) ──
        # OQ-P1, ruled 2026-09-11 AGAINST its leaning: the floor a non-container
        # notch gets is EVERYTHING THE IMAGE BAKES, minus an EXPLICIT exclusion
        # list.  A package that is neither buildable for the target system nor
        # named below is FATAL — never a silent skip.  *"I'd rather pain than
        # something silently skipped […] if we have a fatal error, then we have
        # the opportunity to fix it."*
        #
        # THE EXCLUSION LIST HAS TWO KINDS OF ENTRY AND THE FATAL ONLY PROTECTS
        # ONE OF THEM.  That asymmetry is the whole reason they are two attrs
        # rather than one list:
        #
        #   • ``noncontainerFloorUnbuildable`` — NECESSITY.  Forgetting an entry
        #     here fails the evaluation, naming the package.  The fatal doing
        #     its job.
        #   • ``noncontainerFloorPolicy`` — POLICY (OQ-P2, no GNU userland).
        #     Forgetting an entry here BUILDS FINE AND SHIPS SILENTLY, and the
        #     agent gets GNU `sed` on a Mac — the exact surprise OQ-P2 rules
        #     out.  Nothing in nix can catch that, so it is caught in Go:
        #     internal/darwinpkg/floor_policy_test.go asserts over the DERIVED
        #     floor that no entry is GNU userland, and internal/darwinpkg's
        #     drift gate asserts this file and that one still agree.
        #
        # The unbuildable half is DERIVED, not guessed.  `nix eval` is
        # cross-platform, so the set was enumerated from a Linux jail on
        # 2026-09-12 by reading meta.platforms/meta.available for all 36 names
        # against both darwin systems this flake locks (nixpkgs
        # c043004d for aarch64-darwin, nixpkgs-26.05-darwin c19db427 for
        # x86_64-darwin).  Exactly ONE name came back unavailable on either.
        #
        # ⚠ `procps` is NOT one of them, though every doc said it was: on darwin
        # nixpkgs maps that attr to `unixtools.procps` (name
        # `procps-1003.1-2008`), a wrapper around the Mac's own BSD ps/pgrep —
        # which is also what OQ-P2 wants.
        noncontainerFloorUnbuildable = [
          # Linux netfilter.  meta.unsupported = true on both darwin systems
          # (24 platforms, none of them darwin).  In the image it writes the
          # DNAT rules that fix published ports up to localhost; there is no
          # container and no netns on a non-container notch, so nothing here
          # would have called it either.
          "iptables"
        ];
        # OQ-P2, ruled 2026-09-11: NO GNU USERLAND.  This backend's proposition
        # is *"your Mac, confined"*, and an agent whose `sed -i` behaves
        # differently from the human's is a surprise in the direction that costs
        # more.  yolo's own darwin shims already speak BSD (GNUStat=false).
        #
        # Every entry here builds perfectly well for darwin — that is precisely
        # why the list is needed and why the fatal cannot cover it.
        noncontainerFloorPolicy = [
          "coreutils-full"  # ls, cp, stat, date, …
          "findutils"       # find, xargs
          "gnused"
          "gnugrep"
          "gawk"
          "gnupatch"
          "diffutils"       # diff, cmp
          "gnutar"
          # ⚠ `which` is GNU which, and every doc here said otherwise.  Measured
          # 2026-09-12 against this flake's own locked darwin nixpkgs
          # (c043004d, aarch64-darwin): `pkgs.which` is `which-2.25` with
          # homepage https://www.gnu.org/software/which/, and `which` is NOT an
          # attr of `pkgs.unixtools` (35 attrs, checked).  `procps` really does
          # resolve through unixtools; the two were asserted together and only
          # one of them was true.  macOS ships its own /usr/bin/which, which is
          # on the sandbox PATH (macosuser.SandboxPath), so excluding it is what
          # OQ-P2 asks for rather than a tool removed.
          "which"
        ];
        noncontainerFloorExcluded =
          noncontainerFloorUnbuildable ++ noncontainerFloorPolicy;

        # SUBSTITUTES: a floor name built differently for the non-container
        # floor, under the SAME name, so the names list and its Go drift gate
        # (internal/darwinpkg/floor.go) do not move.
        #
        # mise on darwin is built with its `rustls` feature, not its default
        # `native-tls`.  Under the run-as-you Seatbelt profile, the native-tls
        # build fails every download with "client error (Connect): bad
        # certificate format", whatever SSL_CERT_FILE names, because it needs
        # securityd (com.apple.SecurityServer), which the profile denies by
        # name: securityd is also the way into the keychain.  Measured
        # 2026-10-23 on macOS 26, each run with a fresh mise cache: dropping
        # that one name from the deny made the native-tls build work, and the
        # rustls build lists versions and installs node under the UNCHANGED
        # profile, with or without SSL_CERT_FILE, so the keychain deny stays.
        # Every crate behind mise's TLS features is declared
        # default-features = false, so the build below selects rustls for all
        # of them; the rest of mise's default features are kept.  Linux is
        # untouched: its native-tls is OpenSSL, which reads the CA bundle.
        #
        # NO CHECK PHASE.  No public cache holds this build, so every Mac and
        # every macOS CI runner compiles it, and upstream's check phase added
        # a second compile without testing this build: nixpkgs' mise
        # passes `--all-features` in cargoTestFlags, which overrides any
        # feature selection here, so the check recompiled mise and mise-util
        # (and every dependency whose features moved) with native-tls AND
        # rustls, then ran the nextest suite serially
        # (dontUseCargoParallelTests).  On GitHub's 3-core macos-latest
        # runners the whole build ran past 60 minutes in most jobs from
        # 2026-10-25 on, and past darwin-floor-cache.yml's 75, so the cache
        # was never filled.  Upstream's own build of the default features
        # runs that suite on Hydra.
        noncontainerFloorSubstitutes = pkgs.lib.optionalAttrs pkgs.stdenv.hostPlatform.isDarwin {
          # ⚠ The cargo* names, not buildFeatures/buildNoDefaultFeatures:
          # buildRustPackage turns those into the cargo* variables once, when
          # the package is defined, so overrideAttrs on them changes nothing
          # cargo sees (measured: the derivation kept cargoBuildFeatures = "").
          mise = pkgs.mise.overrideAttrs (_: {
            cargoBuildNoDefaultFeatures = true;
            cargoBuildFeatures = [ "rustls" "vfox/vendored-lua" "self_update" ];
            doCheck = false;
          });
        };

        # The floor's names for THIS system: the image core minus both kinds of
        # exclusion, minus anything the user declared in `packages:`.
        #
        # The LAST filter is not tidiness.  buildEnv dedups two identical store
        # paths but COLLIDES on two different builds of one name, so a user who
        # pins `{"name": "git", "version": …}` would otherwise turn their own
        # declaration into an eval failure.  Dropping the floor's copy lets the
        # user's spec win, which is the only answer that is not a surprise.
        noncontainerDeclaredNames = map (r: r.floorName) noncontainerResolved;
        noncontainerFloorNames = builtins.filter
          (n: !(builtins.elem n noncontainerFloorExcluded)
              && !(builtins.elem n noncontainerDeclaredNames))
          coreFloorNames;

        # FONTCONFIG'S RULE SET (docs/reference/provisioner-sets.md, OQ-NX4): the macos-user
        # launch's generated fonts.conf includes <profile>/etc/fonts/conf.d by its absolute
        # path, because nixpkgs builds fontconfig with --sysconfdir=/etc and the upstream
        # fonts.conf's own include names /etc/fonts/conf.d, which a Mac does not have.  The
        # `out` output is named EXPLICITLY, the trap yoloImageExtras documents: fontconfig's
        # default output is `bin`, and etc/fonts lives in `out`.  Filtered like the floor
        # (noncontainerFloorNames), so a user who pins their own fontconfig in `packages:`
        # gets theirs rather than a buildEnv collision.
        noncontainerFontRules =
          if builtins.elem "fontconfig" noncontainerDeclaredNames then [ ]
          else [ pkgs.fontconfig.out ];

        # The floor, resolved against `pkgs` — and THE FATAL.
        #
        # Each element is lazy, so reading `noncontainerFloorNames` never
        # throws; forcing the list (buildEnv does) is what raises.  That is
        # deliberate: the diagnostic attrs below stay readable even on a system
        # where the floor cannot be built, so the CLI can report the hole.
        noncontainerFloorPackages = map (n:
          let
            present = pkgs ? ${n};
            drv = if present then noncontainerFloorSubstitutes.${n} or pkgs.${n} else null;
            okAttempt =
              if !present then { success = true; value = false; }
              else builtins.tryEval
                (pkgs.lib.meta.availableOn { inherit system; } drv);
            metaAttempt =
              if !present then { success = true; value = false; }
              else builtins.tryEval (drv.meta.available or true);
            ok = present
              && okAttempt.success && okAttempt.value
              && metaAttempt.success && metaAttempt.value;
          in
            if ok then drv
            else throw ("yolo: the non-container package FLOOR has a hole in it: "
              + "\"${n}\" has no ${system} build.\n\n"
              + "The floor is everything the container image bakes, minus an "
              + "EXPLICIT exclusion list\n(docs/reference/macos-user-provisioning.md, "
              + "OQ-P1).  This is FATAL rather than a silent\nskip so the hole gets "
              + "fixed instead of shipped: a floor with a hole in it is not a "
              + "floor.\n\n"
              + "Fix it in flake.nix, in one of two ways:\n"
              + "  • add \"${n}\" to `noncontainerFloorUnbuildable`, with the reason "
              + "it cannot build; or\n"
              + "  • drop it from `coreFloorNames` if the image does not need it "
              + "either.\n"
              + "Then mirror the change in internal/darwinpkg/floor.go — its drift "
              + "gate compares\nthe two and fails if they disagree.")
        ) noncontainerFloorNames;

        # Runtime-library derivations for the /lib farm.  getLib is applied
        # to the BASE derivation of each spec, never the selected outputs:
        # getLib is a no-op on an output-specified entry, so deriving the
        # farm from extraPackages made a ".dev" request — the normal way to
        # make a library *buildable* (headers + .pc) — contribute no
        # runtime .so at all, and every freshly linked binary died at
        # startup with "libfoo.so.N: cannot open shared object file".
        # A dev request also pulls its propagated closure's lib outputs:
        # expandSelected makes those packages linkable (their dev outputs
        # land in the image), so their .so's must be loadable too.
        extraLibPackages = builtins.concatMap (r:
          let
            devRequested = r.outputs != null && builtins.elem "dev" r.outputs;
            propagatedLibs = map (i: imagePkgs.lib.getLib i.pkg)
              (builtins.filter (i: i.key != r.drv.outPath)
                (propagatedClosure r.drv));
          in
            [ (imagePkgs.lib.getLib r.drv) ]
            ++ imagePkgs.lib.optionals devRequested propagatedLibs
        ) (builtins.filter (r: !is32BitGraphicsSpec r) resolvedPackageSpecs);

        # nix-ld as the FHS ELF interpreter (replaces the raw glibc ld.so at
        # /lib64).  Variant A of docs/reference/mise-node-dynamic-linking.md: a
        # custom build with the real loader baked into DEFAULT_NIX_LD (an
        # option_env! in nix-ld's source) so a fully-scrubbed environment still
        # resolves the loader with zero runtime wiring — this is what closes the
        # env-scrub crash class (a mise/FHS node losing libstdc++ when a launcher
        # scrubs LD_LIBRARY_PATH).  The library-path default is a plain source
        # const (NOT an option_env!), so it is retargeted with substituteInPlace
        # to two baked non-store dirs, /usr/share/nix-ld/lib (the trio) and
        # /usr/local/lib/yolo-fhs (the glibc-free FHS farm), both laid down in
        # mkBinPathLinks below, then /run/yolo/packages/fhs-lib, the boot-written
        # twin of yolo-fhs on a store-delivered launch (the lean image's chromium
        # stack from yoloImageExtras; internal/entrypoint/storepackages.go,
        # StorePackagesFHSLib).  On a baked launch that dir does not exist and the
        # loader skips it.  Both defaults are compiled in, so no NIX_LD*
        # env vars and no entrypoint /run wiring are needed.  --replace-fail
        # hard-errors at build time if the upstream const string ever drifts.
        # Nix-built binaries keep their store-path PT_INTERP and never pass
        # through /lib64, so this only affects FHS binaries — a broken nix-ld
        # cannot brick jail boot.
        nixLd = imagePkgs.nix-ld.overrideAttrs (o: {
          env = (o.env or {}) // {
            DEFAULT_NIX_LD = "${imagePkgs.stdenv.cc.bintools.dynamicLinker}";
          };
          # The library-path constant becomes THREE dirs: the trio fallback dir,
          # the glibc-free FHS farm (/usr/local/lib/yolo-fhs, mkBinPathLinks), then
          # the store-delivered FHS farm the boot writes (/run/yolo/packages/fhs-lib).
          # Baked first, so a library both baked and staged loads the baked copy.
          # nix-ld appends this default to LD_LIBRARY_PATH for the FHS binary it
          # loads (and blanks it for that binary's children), so a ":" list is
          # passed to ld.so verbatim.  The quoted constant is replaced first; the
          # second, broader replace then retargets only the unused ld.so fallback.
          postPatch = (o.postPatch or "") + ''
            substituteInPlace src/main.rs \
              --replace-fail 'b"/run/current-system/sw/share/nix-ld/lib"' 'b"/usr/share/nix-ld/lib:/usr/local/lib/yolo-fhs:/run/yolo/packages/fhs-lib"' \
              --replace-fail '/run/current-system/sw/share/nix-ld/lib' '/usr/share/nix-ld/lib'
          '';
        });

        # The chromium GRAPHICS STACK: the shared libraries a non-nix chromium
        # (playwright's downloaded build, and anything else without an RPATH into
        # the store) needs to find by soname.  Spelled once because there are now
        # TWO consumers of the same list — mkBinPathLinks' withChromium /lib loop,
        # which links them when chromium is baked, and `yoloImageExtras`, the
        # buildEnv a C5 launch delivers from the mounted store when it is not.
        #
        # `.out` / `.lib` are explicit where the package's DEFAULT output is
        # something else: glib and pango declare outputs = ["bin" "out" ...], so
        # the bare attr resolves to "bin" and carries no lib/ at all, and
        # fontconfig splits its .so into a separate "lib" output.
        chromiumLibPackages = [
          imagePkgs.fontconfig.lib
          imagePkgs.glib.out
          imagePkgs.pango.out
          imagePkgs.cairo
          imagePkgs.harfbuzz
          imagePkgs.freetype
          imagePkgs.fribidi
          imagePkgs.pixman
          imagePkgs.libpng
          imagePkgs.expat
          imagePkgs.pcre2
          imagePkgs.libffi
        ];

        # Derivation to provide /usr/bin/env and other standard paths.
        # `withChromium` controls whether chromium shims + font links are
        # created.  `withNestedPodman` controls rootless-podman config files
        # under /etc/containers.  Both are opt-out so the minimal image
        # variant can skip the bulky and/or unused plumbing.
        mkBinPathLinks = { withChromium ? true, withNestedPodman ? true }:
          pkgs.runCommand "bin-path-links" {} (''
          mkdir -p $out/usr/bin $out/bin $out/lib64 $out/lib $out/usr/lib $out/etc $out/usr/share/fonts $out/usr/share $out/usr/share/nix-ld/lib $out/usr/local/lib/yolo-ld $out/usr/local/lib/yolo-fhs
          # is_glibc_name NAME: true when glibc itself ships a library of that
          # name.  The two glibc-free farms below (yolo-ld, yolo-fhs) skip every
          # such name, so neither can hand a process the merged tree's libc.
          is_glibc_name() {
            [ -e "${imagePkgs.glibc}/lib/$1" ] && return 0
            case "$1" in ld-linux*|libc.so*|libm.so*|libpthread.so*|libdl.so*|librt.so*|libresolv.so*|libutil.so*|libmvec.so*|libanl.so*|libnsl.so*|libnss_*|libBrokenLocale*|libc_malloc_debug*|libthread_db*) return 0 ;; esac
            return 1
          }
          ln -s ${imagePkgs.coreutils}/bin/env $out/usr/bin/env
          ln -s ${imagePkgs.bashInteractive}/bin/bash $out/bin/bash
          ln -s ${imagePkgs.bashInteractive}/bin/sh $out/bin/sh
          ln -s ${imagePkgs.gawk}/bin/awk $out/bin/awk
          ln -s ${imagePkgs.gnused}/bin/sed $out/bin/sed
          ln -s ${imagePkgs.gnugrep}/bin/grep $out/bin/grep
          ln -s ${imagePkgs.findutils}/bin/find $out/bin/find
          # Nix glibc defaults to store-local cache/config paths. Interactive
          # ldconfig must see the jail's paths; boot still supplies its explicit
          # /run cache path and remains the only boot cache writer.
          cat > $out/bin/ldconfig <<'EOF'
          #!${imagePkgs.bashInteractive}/bin/bash
          has_cache=0
          has_conf=0
          print_cache=0
          operand=0
          for arg in "$@"; do
            if (( operand )); then
              operand=0
              continue
            fi
            case "$arg" in
              --) break ;;
              -C|--cache) has_cache=1; operand=1 ;;
              -C*|--cache=*) has_cache=1 ;;
              -f|--conf) has_conf=1; operand=1 ;;
              -f*|--conf=*) has_conf=1 ;;
              -p|--print-cache) print_cache=1 ;;
              # These options also take operands, which may look like flags.
              -r|--root|-c|--format) operand=1 ;;
            esac
          done
          defaults=()
          if (( ! has_cache )); then
            defaults+=(-C /etc/ld.so.cache)
          fi
          if (( ! print_cache && ! has_conf )); then
            defaults+=(-f /etc/ld.so.conf)
          fi
          exec ${imagePkgs.glibc.bin}/bin/ldconfig "''${defaults[@]}" "$@"
          EOF
          chmod +x $out/bin/ldconfig
          # /usr/share/zoneinfo → tzdata store path.  glibc already
          # reads TZDIR, but Python's ``zoneinfo`` module + other
          # clients search the standard FHS path first, so symlink
          # it so both paths work.
          ln -s ${imagePkgs.tzdata}/share/zoneinfo $out/usr/share/zoneinfo
          # /etc/localtime and /etc/timezone are the FHS paths that
          # tools reach for when ``$TZ`` isn't set (Go's time package,
          # some Java/Ruby paths, ``date`` under ``env -i``).  The root
          # filesystem is mounted --read-only, so /etc can't be written
          # at entrypoint time; point these at /run (tmpfs) and let the
          # entrypoint populate /run/localtime + /run/timezone from the
          # host zone passed in via $TZ.  Without this, those clients
          # silently fall back to UTC and disagree with the host clock.
          ln -s /run/localtime $out/etc/localtime
          ln -s /run/timezone $out/etc/timezone

          # /etc/nix/nix.conf enabling the new CLI, so a plain `nix shell`,
          # `nix build` or `nix eval` typed in the jail works.  Without it
          # every one is refused ("experimental Nix feature 'nix-command' is
          # disabled"); yolo's own nix calls never noticed, since each passes
          # --extra-experimental-features itself.  This is the CLIENT's config
          # only.  Where the launcher mounts the host store (Linux with a nix
          # daemon; macOS only with both opt-in dials; never Apple Container),
          # in-jail nix talks to the host daemon (NIX_REMOTE=daemon), and the
          # daemon keeps its own nix.conf for everything it decides (trust,
          # sandbox, substituters), so nothing else belongs here.  Everywhere
          # else there is no daemon and, the jail root being --read-only, no
          # usable local store either: store-free commands (`nix config show`)
          # work and store-needing ones still fail -- that gap is G21 in
          # docs/plans/setup-support-gaps.md, not this file's.  A user's
          # ~/.config/nix/nix.conf still layers on top.
          # Unconditional: nix is in fullPackages, which the lean
          # variant delivers from the mounted store (yoloImageExtras) rather
          # than dropping, so it needs the same config; in the minimal variant,
          # which has no nix, the file is inert.  Pinned by
          # integration/nixconf_test.go.
          mkdir -p $out/etc/nix
          cat > $out/etc/nix/nix.conf <<NIXCONF
          experimental-features = nix-command flakes
          NIXCONF
        '' + imagePkgs.lib.optionalString withChromium ''
          ln -s ${imagePkgs.chromium}/bin/chromium $out/usr/bin/chromium
          ln -s ${imagePkgs.chromium}/bin/chromium $out/usr/bin/google-chrome
          ln -s ${imagePkgs.chromium}/bin/chromium $out/usr/bin/chrome
          ln -s ${imagePkgs.fontconfig.out}/etc/fonts $out/etc/fonts
        '' + ''

          # The FHS ELF interpreter at the conventional paths (architecture-aware)
          # is nix-ld, NOT the raw glibc ld.so.  nix-ld sits here as the PT_INTERP
          # for stock/FHS binaries (mise node, downloaded tools); it loads the real
          # loader from its baked DEFAULT_NIX_LD and points the library search at
          # the baked /usr/share/nix-ld/lib dir below, so an FHS binary resolves
          # its libs even under a fully scrubbed environment (see the nixLd
          # derivation above).  Redundant /lib + /lib64 placement is kept so the
          # basename resolves on both x86_64 (lib64/ld-linux-x86-64.so.2) and
          # aarch64 (lib/ld-linux-aarch64.so.1).
          LINKER_BASENAME=$(basename "${imagePkgs.stdenv.cc.bintools.dynamicLinker}")
          ln -sf ${nixLd}/libexec/nix-ld $out/lib/$LINKER_BASENAME
          ln -sf ${nixLd}/libexec/nix-ld $out/lib64/$LINKER_BASENAME

          # Link shared libraries to /lib and /usr/lib, the FHS default search dirs.
          # Iterates over all packages with lib outputs, including split-output packages
          # (e.g., fontconfig.lib has .so files separate from fontconfig.out which has etc/).
          # Note: glib and pango define outputs=["bin" "out" ...] so their DEFAULT output
          # is "bin" (no lib/). Must use .out explicitly to get the libraries.
          # /lib and /usr/lib are NOT on LD_LIBRARY_PATH: they carry glibc, and exporting
          # them broke nix binaries built against another glibc (GLIBC_PRIVATE crashes).
          # The same core trio also populates the baked nix-ld fallback lib dir
          # (/usr/share/nix-ld/lib): this is the ONLY library search path an FHS
          # binary gets under a fully scrubbed environment (nix-ld sets
          # LD_LIBRARY_PATH to its compiled-in default — substituted to this dir —
          # when the env carries none).  Keeping it to exactly the trio (glibc,
          # libstdc++/libgcc_s from stdenv.cc.cc.lib, zlib) keeps the shadow
          # surface smaller than the full /lib farm, per the blueprint; grow only
          # on proven need.  ld.so itself is added just below.
          for dir in $out/lib $out/usr/lib $out/usr/share/nix-ld/lib; do
            for pkg in ${imagePkgs.glibc} \
                       ${imagePkgs.stdenv.cc.cc.lib} \
                       ${imagePkgs.zlib}; do
              if [ -d "$pkg/lib" ]; then
                for f in "$pkg"/lib/lib*.so*; do
                  [ -f "$f" ] || [ -L "$f" ] || continue
                  name=$(basename "$f")
                  [ ! -e "$dir/$name" ] && ln -s "$f" "$dir/$name" 2>/dev/null || true
                done
              fi
            done
          done

          # The real glibc loader in the nix-ld fallback dir under the name
          # `ld.so`.  DEFAULT_NIX_LD is already baked to this same store path, so
          # this is belt-and-suspenders (and matches the dir nix-ld is named for);
          # harmless and cheap.
          ln -sf ${imagePkgs.stdenv.cc.bintools.dynamicLinker} $out/usr/share/nix-ld/lib/ld.so

          # Link shared libraries from user-added packages (yolo-jail.jsonc
          # "packages", resolved into extraLibPackages above) so a package
          # added for its .so (zbar, libdmtx, ...) — or added as ".dev" to
          # build against — is in the FHS farm and the ld.so.cache (and, through
          # the yolo-ld farm below, dlopen-able by bare soname).
          # extraLibPackages already went
          # through getLib, which picks each package's conventional
          # shared-lib output: e.g. zbar's .so lives in its separate "-lib"
          # output, and mupdf/openssl/sqlite default to a "-bin" output
          # with no lib/ at all — so a plain pkg/lib glob would find
          # nothing.  A headers-only package contributes no lib/ (the
          # `[ -d "$pkg/lib" ]` guard links nothing), and an empty packages
          # list expands to an empty for-loop.  Same idiom + [ ! -e ]
          # precedence guard as the core loop above, so a user package can
          # never shadow glibc/zlib.  Unconditional (outside withChromium)
          # so the minimal image gets it too, and placed before the
          # ldconfig step below so these libs also land in ld.so.cache.
          for dir in $out/lib $out/usr/lib; do
            for pkg in ${imagePkgs.lib.concatStringsSep " " (imagePkgs.lib.unique (map toString extraLibPackages))}; do
              if [ -d "$pkg/lib" ]; then
                for f in "$pkg"/lib/lib*.so*; do
                  [ -f "$f" ] || [ -L "$f" ] || continue
                  name=$(basename "$f")
                  [ ! -e "$dir/$name" ] && ln -s "$f" "$dir/$name" 2>/dev/null || true
                done
              fi
            done
          done

          # THE LD_LIBRARY_PATH FARM, /usr/local/lib/yolo-ld: the core C++ runtime
          # and zlib (stdenv.cc.cc.lib, zlib) plus the user `packages:` libs, and
          # NOTHING ELSE: no glibc, no chromium stack.  It is the one image
          # directory the entrypoint puts on LD_LIBRARY_PATH
          # (internal/entrypoint/storepackages.go, ImageLDLib), and how a
          # nix-built process (the image's python3: pip wheels needing
          # libstdc++.so.6 / libgcc_s.so.1 / libz.so.1, ctypes.CDLL of a
          # `packages:` lib) finds a library by bare soname: nixpkgs' ld.so never
          # reads /etc/ld.so.cache, only $glibc/etc/ld.so.cache in the store.
          #
          # /lib must NOT go on LD_LIBRARY_PATH: it carries the merged tree's
          # glibc, which LD_LIBRARY_PATH hands to every nix binary built against an
          # older glibc ahead of its own (GLIBC_PRIVATE crashes).  Nor may the rest
          # of the farm: a library built here can need a NEWER glibc symbol version
          # than an older nix program's glibc has (measured: glib 2.88 needs
          # GLIBC_2.43, and a glibc-2.42 slirp4netns that NEEDs libglib fails with
          # "GLIBC_2.43 not found" when this tree's glib is on the path).  The core
          # trio needs at most GLIBC_2.38, so it stays.  Everything else reaches FHS
          # binaries through nix-ld's default path instead (yolo-fhs, below).
          # Outside /usr/lib on purpose: the boot scrubs every /usr/lib/… entry.
          for pkg in ${imagePkgs.stdenv.cc.cc.lib} ${imagePkgs.zlib} ${imagePkgs.lib.concatStringsSep " " (imagePkgs.lib.unique (map toString extraLibPackages))}; do
            if [ -d "$pkg/lib" ]; then
              for f in "$pkg"/lib/lib*.so*; do
                [ -f "$f" ] || [ -L "$f" ] || continue
                name=$(basename "$f")
                is_glibc_name "$name" && continue
                [ ! -e "$out/usr/local/lib/yolo-ld/$name" ] && ln -s "$f" "$out/usr/local/lib/yolo-ld/$name" 2>/dev/null || true
              done
            fi
          done
        '' + imagePkgs.lib.optionalString withChromium ''
          # Chromium graphics stack — only linked when chromium itself is in
          # the image.  The minimal and LEAN variants have neither the binary
          # nor the libs; the lean variant gets both from the mounted nix store
          # instead (C5 — see chromiumLibPackages and yoloImageExtras).
          for dir in $out/lib $out/usr/lib; do
            for pkg in ${imagePkgs.lib.concatStringsSep " " (map toString chromiumLibPackages)}; do
              if [ -d "$pkg/lib" ]; then
                for f in "$pkg"/lib/lib*.so*; do
                  [ -f "$f" ] || [ -L "$f" ] || continue
                  name=$(basename "$f")
                  [ ! -e "$dir/$name" ] && ln -s "$f" "$dir/$name" 2>/dev/null || true
                done
              fi
            done
          done

          # Font directories: symlink into /usr/share/fonts so fontconfig finds them
          # (fontconfig's default fonts.conf includes <dir>/usr/share/fonts</dir>)
          for fontPkg in ${imagePkgs.noto-fonts-color-emoji}; do
            if [ -d "$fontPkg/share/fonts" ]; then
              for d in "$fontPkg"/share/fonts/*; do
                [ -d "$d" ] && ln -s "$d" "$out/usr/share/fonts/$(basename "$d")" 2>/dev/null || true
              done
            fi
          done
        '' + imagePkgs.lib.optionalString withNestedPodman ''
          # Podman nested container support
          echo "root:100000:65536" > $out/etc/subuid
          echo "root:100000:65536" > $out/etc/subgid

          # Podman storage config for rootless operation
          mkdir -p $out/etc/containers
          cat > $out/etc/containers/storage.conf <<STORAGE
          [storage]
          driver = "overlay"
          [storage.options.overlay]
          mount_program = "${imagePkgs.fuse-overlayfs}/bin/fuse-overlayfs"
          STORAGE

          cat > $out/etc/containers/containers.conf <<CONTAINERS
          [containers]
          cgroups = "disabled"
          default_sysctls = []
          [network]
          default_rootless_network_cmd = "slirp4netns"
          [engine]
          cgroup_manager = "cgroupfs"
          events_logger = "file"
          CONTAINERS

          # The subset above the jail REQUIRES, not merely prefers: /sys/fs/cgroup is
          # mounted read-only and nothing runs systemd.  The entrypoint points
          # CONTAINERS_CONF_OVERRIDE at this file (internal/entrypoint/podmanconf.go),
          # which podman reads after every user containers.conf: a user file, even one
          # holding a single [engine] key, otherwise stops the /etc file's
          # `cgroups = "disabled"` from applying, and every `podman run` then fails on
          # cgroup.subtree_control.  The override merges, so user files keep every other key.
          cat > $out/etc/containers/yolo-required.conf <<REQUIRED
          [containers]
          cgroups = "disabled"
          [engine]
          cgroup_manager = "cgroupfs"
          events_logger = "file"
          REQUIRED

          cat > $out/etc/containers/policy.json <<POLICY
          {"default":[{"type":"insecureAcceptAnything"}]}
          POLICY

          cat > $out/etc/containers/registries.conf <<REGISTRIES
          # docker.io is the Docker Hub registry hostname, unrelated to
          # Docker-the-runtime; kept intentionally as the default registry.
          unqualified-search-registries = ["docker.io"]
          REGISTRIES
        '' + ''

          # THE FHS FARM, /usr/local/lib/yolo-fhs: everything the /lib farm links
          # above (core, chromium stack, `packages:`) EXCEPT glibc's own names.
          # nix-ld's compiled-in library path names it after its own fallback dir
          # (see nixLd), so an FHS binary — playwright's downloaded chromium
          # wanting glib/gio/expat, a mise prebuilt — finds the whole farm even
          # under `env -i`.  It is NOT on LD_LIBRARY_PATH, so a nix-built program
          # never sees it (see the yolo-ld comment for why).  FHS binaries already
          # run on this image's glibc through nix-ld, so its libraries match them.
          for f in $out/lib/lib*.so*; do
            [ -L "$f" ] || continue
            name=$(basename "$f")
            is_glibc_name "$name" && continue
            ln -s "$(readlink "$f")" "$out/usr/local/lib/yolo-fhs/$name"
          done

          # /etc/ld.so.cache + /etc/ld.so.conf, populated for tools that
          # read /etc/ld.so.cache directly (`ldconfig -p`, diagnostics, and
          # any non-nix glibc binary built to use the standard cache path).
          #
          # IMPORTANT — this cache is NOT how the *runtime* loader finds
          # libraries in this image.  nixpkgs glibc's ld.so is built to read
          # its cache from `$glibc/etc/ld.so.cache` (a read-only store path
          # we can't write), and verified via `LD_DEBUG=libs` it never
          # consults /etc/ld.so.cache at all.  So runtime discovery of the
          # symlinked libs above by a nix-built process's bare-soname dlopen
          # relies on LD_LIBRARY_PATH, which names the glibc-free yolo-ld farm,
          # never /lib (which carries glibc); FHS binaries get yolo-fhs from nix-ld.
          # A consumer that scrubs LD_LIBRARY_PATH cannot be rescued by this
          # cache; that is a documented limitation, not something ldconfig
          # can fix here.
          #
          # The cache itself is generated at CONTAINER STARTUP by the
          # entrypoint (generate_ld_cache), not at image build time: this
          # derivation builds natively on darwin for macOS hosts (see the
          # eachDefaultSystem mapping above), where the Linux ldconfig
          # binary cannot run — a build-time cache was silently empty for
          # every macOS-built image.  The root fs is read-only at runtime,
          # so /etc/ld.so.cache is a symlink into /run (tmpfs), same
          # pattern as /etc/localtime.
          {
            echo "/lib"
            echo "/usr/lib"
            echo "/usr/lib/${linuxMultilib}"
          } > $out/etc/ld.so.conf
          ln -s /run/ld.so.cache $out/etc/ld.so.cache
        '');

        binPathLinks = mkBinPathLinks { };
        binPathLinksMinimal = mkBinPathLinks {
          withChromium = false;
          withNestedPodman = false;
        };
        # C5's farm: no chromium (its binary, its /etc/fonts, its font links and its
        # graphics-stack .so's all leave the image with fullPackages), but the nested-podman
        # config files STAY.  Those are what make podman-in-podman work, which is the loop
        # AGENTS.md makes mandatory for verifying a Go change — the lean variant is about a
        # smaller package set, not about removing container plumbing, which is exactly the
        # difference between it and `binPathLinksMinimal`.
        #
        # WHY DROPPING THE LINKS IS UNAVOIDABLE, and not merely tidy: nix registers a
        # derivation's references by scanning its output for store-path strings, and a
        # symlink's TARGET is scanned.  So a /lib farm that links ${chromium}/… drags
        # chromium into the image's closure whether or not chromium appears in `contents`.
        # Moving fullPackages out of `contents` while keeping the farm would save nothing.
        binPathLinksLean = mkBinPathLinks { withChromium = false; };

        # ── The install prefix (/opt/yolo-jail) — MOUNTED, NOT BAKED ──────
        # ONE derivation lays down the entire yolo-jail install, mirroring a
        # host install (Homebrew/tarball) so the exe-relative resolver
        # (internal/reporoot) finds the flake bundle the SAME way inside and
        # outside the jail — one layout, one resolution method. Contents:
        #
        #   /opt/yolo-jail/bin/<binary>              REAL FILES (see below)
        #   /opt/yolo-jail/share/yolo-jail/flake.nix
        #   /opt/yolo-jail/share/yolo-jail/flake.lock
        #   /opt/yolo-jail/share/yolo-jail/bin/linux-<arch>/<binary>
        #
        # ⚠ IT IS NO LONGER PART OF THE IMAGE. The launch BIND-MOUNTS this
        # layout in — `-v <host bin dir>:/opt/yolo-jail/bin:ro` plus
        # `-v <host flake bundle>:/opt/yolo-jail/share/yolo-jail:ro`, emitted by
        # internal/cli/run/jailprefix.go — and the container argv names
        # /opt/yolo-jail/bin/yolo-entrypoint by absolute path. That is what takes
        # `goSrc` OUT of the image derivation: a commit touching only cmd/ or
        # internal/ no longer moves .#ociImage's store path, so it costs no image
        # rebuild and no `podman load` (docs/reference/image-staging-vs-baking.md §5).
        # This attr stays as the standalone mounted-prefix package for packaging
        # and validation. Runtime launchers consume the complete helper bundle
        # paired with themselves; they never build this attr to fill a missing
        # helper set.
        #
        # THE SECURITY DELTA, stated rather than slid past: what executes in the
        # jail — pid1 included — used to be immutable image content addressed by
        # the image's own content hash, and is now a host directory that changes
        # with no rebuild and no reload. Editing the host's staged bundle changes
        # the next launch's yolo-entrypoint. That mutability IS the feature being
        # bought (that is what makes a Go-only commit free), and it is a real
        # property traded away: a host that can write ~/.local/share/yolo-jail
        # could already replace the `yolo` that builds the argv, so the boundary
        # this moves is not the host's — it is the reproducibility of the jail's
        # own binaries, which are now only as pinned as the directory mounted in.
        #
        # The binaries under /opt/yolo-jail/bin are COPIED, not symlinked into
        # goBinaries: a symlink would make /proc/self/exe (os.Executable)
        # resolve through to goBinaries' own store path, which has no
        # share/yolo-jail sibling — the bundle would then be undiscoverable.
        # Copying keeps the binary co-located with the flake bundle in ONE
        # store path, so exeDir/../share/yolo-jail always resolves. goprobe is
        # excluded — it is a dev-only deployment tripwire that must never reach
        # the runtime PATH.
        #
        # THIS LIST IS THE FILTER, and a `cmd/` binary missing from it VANISHES
        # from the jail while `go build ./...` stays green — the same silent
        # class as the goSrc fileset trap above, one layer down. goBinaries
        # compiles every cmd/*/ directory; only the names here are copied into
        # the prefix, and only the names here get a /bin/<name> link in the image
        # (jailPrefixLinks below). goprobe is the deliberate omission, which is
        # exactly why an accidental omission looks identical to it. Check with
        # `nix eval .#installPrefix.outPath` — cheap, never a build — and by
        # looking for the binary next to the others in /opt/yolo-jail/bin.
        #
        # yolo-cglimit and yolo-journalctl are the in-jail loophole clients that
        # used to be Python generated into ~/.local/bin at boot
        # (docs/reference/loophole-transport.md §8.4). ~/.local/bin PRECEDES /bin on
        # PATH, so a leftover script shadows the binary named here — retiring the
        # generator has to also unlink the file it used to write, which
        # entrypoint's stale-wrapper cleanup does. Two of the clients here,
        # yolo-serial and yolo-ps, are also built for darwin into the macos-user
        # guest (guestBinaries below), because their loopholes run on a Mac, as is
        # yolo-log, whose macos-log loophole runs ONLY on a Mac: it ships here too
        # because the guest set is a subset of this one by rule.
        shippedBinaries = [ "yolo" "yolo-entrypoint" "yolo-jaild" "yolo-ps" "yolo-cglimit" "yolo-journalctl" "yolo-serial" "yolo-log" "yolo-telemetry" "yolo-sandbox" ];
        installPrefix = pkgs.runCommand "yolo-jail-install-prefix" { } ''
          mkdir -p $out/opt/yolo-jail/bin \
                   $out/opt/yolo-jail/share/yolo-jail/bin/linux-${goArch}

          # The self-contained flake bundle — "two files and a binary" — lets
          # a nested yolo rebuild the image that its mounted prefix runs. The
          # prebuilt short-circuit copies the helpers in this bundle, so the
          # nested launch uses its paired binaries rather than compiling them.
          cp ${./flake.nix} $out/opt/yolo-jail/share/yolo-jail/flake.nix
          cp ${./flake.lock} $out/opt/yolo-jail/share/yolo-jail/flake.lock
          # The bundle's build stamp (buildStamp at the top of this file): the
          # copied bundle is a `path:` flake with no git metadata, so this file
          # carries the version, commit, and optional snapshot/build identity.
          ${pkgs.lib.optionalString (buildStamp.version != "" || buildStamp.commit != "" || buildStamp.snapshotIdentity != "" || buildStamp.buildKind != "") ''
            cp ${builtins.toFile "yolo-build-stamp.json" (builtins.toJSON buildStamp)} \
              $out/opt/yolo-jail/share/yolo-jail/yolo-build-stamp.json
          ''}

          for name in ${builtins.concatStringsSep " " shippedBinaries}; do
            src="${goBinaries}/bin/$name"
            [ -e "$src" ] || continue
            cp "$src" "$out/opt/yolo-jail/bin/$name"
            chmod +x "$out/opt/yolo-jail/bin/$name"
            cp "$src" "$out/opt/yolo-jail/share/yolo-jail/bin/linux-${goArch}/$name"
            chmod +x "$out/opt/yolo-jail/share/yolo-jail/bin/linux-${goArch}/$name"
          done
        '';

        # The macos-user GUEST's in-jail binaries (OQ-DP8) are a subset of the
        # Linux ship set: only what a guest actually RUNS. `yolo-jaild` is the
        # supervisor and every in-jail daemon; the Mac loophole clients are
        # `yolo-serial`, `yolo-ps` and `yolo-log`. `yolo` is staged from the
        # launch's pinned host yolo, and neither the Linux entrypoint nor Linux-only
        # loophole clients belong in the guest set. The canonical list remains
        # pinned against scripts/stage-source-bundle.sh and macosuser.GuestBinaries.
        guestBinaries = [ "yolo-jaild" "yolo-serial" "yolo-ps" "yolo-log" ];

        # ── What the IMAGE bakes for the mounted prefix: NAMES ONLY ────────
        # /bin/<name> → /opt/yolo-jail/bin/<name>, one symlink per shipped
        # binary. This derivation depends on the NAME LIST and nothing else, so
        # it is invariant across every Go change — which is the whole point:
        # `goSrc` feeds the prefix, and the prefix is a mount, so the image's
        # only remaining knowledge of yolo's own binaries is what they are
        # CALLED.
        #
        # WHY SYMLINKS AND NOT A PATH ENTRY. Putting /opt/yolo-jail/bin on PATH
        # would mean editing THREE independently-written copies of one order —
        # BootPath (internal/entrypoint/boot.go, the authority), the .bashrc
        # export (internal/entrypoint/shell.go) and macosuser.SandboxPath — plus
        # the image's own config.Env, for a set of names nothing else in the jail
        # provides. Symlinks reach the same names with zero PATH churn, and they
        # keep working for a consumer that scrubs PATH and spells /bin/yolo.
        #
        # SHADOW HARDENING, INVERTED — deliberately, and this is the one place
        # the old rule is reversed. These links used to target the absolute store
        # path precisely so that a bind mount over /opt/yolo-jail could not dangle
        # them: a dangling /bin/yolo-entrypoint bricked pid1 ("failed to exec
        # pid1") before any Go ran. Now the mount IS the target, so the hazard is
        # answered on the other side instead: the container argv names
        # /opt/yolo-jail/bin/yolo-entrypoint ABSOLUTELY (assemble.go), so pid1
        # never resolves through /bin, and a missing mount fails as a plain "no
        # such file" naming the path rather than as an unattributable brick.
        # Running this image WITHOUT the mount (a bare `podman run
        # localhost/yolo-jail:latest`) leaves /bin/yolo* dangling — that is
        # expected, and `bash`, coreutils and every nixpkgs tool still work.
        jailPrefixDir = "/opt/yolo-jail";
        jailPrefixLinks = pkgs.runCommand "yolo-jail-prefix-links" { } ''
          mkdir -p $out/bin
          for name in ${builtins.concatStringsSep " " shippedBinaries}; do
            ln -s ${jailPrefixDir}/bin/$name $out/bin/$name
          done
        '';

        # Core packages: everything the integration test suite in
        # integration/ actually touches, plus POSIX essentials.
        # Shared between the full and minimal image variants.
        #
        # Split in two on purpose: ``jailPrefixLinks`` is OURS, everything
        # below it comes from nixpkgs.  ``imageClosureRoot`` (below) wants the
        # nixpkgs half ALONE, so the weekly flake.lock diff
        # reports what nixpkgs moved and nothing else.  (It used to say
        # ``installPrefix`` here, and the reason was that a flake.lock bump
        # cannot move our Go binaries and the diff should not pay for two `go
        # build`s.  That argument is now structural: the Go build is not in the
        # image at all — it is mounted in.)
        # ── The image core, BY NAME ────────────────────────────────────────
        # ``coreFloorNames`` is the SINGLE SOURCE OF TRUTH for this list, and it
        # is a list of nixpkgs ATTR NAMES rather than derivations because two
        # consumers need the same list resolved against two different package
        # sets: the image resolves each name against ``imagePkgs`` (the Linux
        # set, possibly cross), and the NON-CONTAINER FLOOR below resolves the
        # same names against ``pkgs`` (this flake's own ``system``).
        #
        # Before 2026-09-12 this was a list of ``imagePkgs.<name>`` derivations
        # and there was no floor at all — macos-user got ``packages:`` and
        # nothing else, so mise, node, git and ripgrep were simply absent
        # (docs/reference/macos-user-provisioning.md, "The floor").  Naming the entries is
        # what lets a second backend take the same list without a second list.
        coreFloorNames = [
          "bashInteractive"
          "coreutils-full"
          "git"
          "ripgrep"
          "fd"
          "curl"          # real curl for host-port-forwarding tests
          "cacert"
          "mise"
          "findutils"
          "which"
          "nodejs_24"
          "python3"
          "go"            # baked so the default go is RPATH-self-contained like node/python — no LD_LIBRARY_PATH dependency, no mise download on first use
          "gh"
          "gnused"
          "gnugrep"
          "gawk"
          "gnupatch"
          "diffutils"
          "gzip"
          "bzip2"
          "xz"
          "gnutar"
          "unzip"
          "zip"
          "zlib"
          "procps"        # ps, pgrep, pkill
          "overmind"      # exercised by overmind isolation tests
          "jq"
          "uv"
          "iptables"      # DNAT rules (published port → localhost fixup)
          "socat"         # host port forwarding into the jail
          "sox"           # Claude Code's `/voice` recorder depends on it
          # ⚠ THE CONSUMER THIS WAS BAKED FOR IS GONE, AND THE ENTRY STAYS.
          # It was added for `internal/oauthbroker`'s EnsureCAAndLeaf, which
          # shelled out to `openssl` to mint the broker CA; that function now
          # mints in-process with crypto/x509 (d5bb1e5d), so nothing in
          # internal/oauthbroker or internal/svcendpoint execs openssl at all.
          # What that bake bought is still worth reading, because it is why the
          # dependency was invisible: without it, every launch whose HOST IS
          # ITSELF A JAIL killed the broker singleton at startup — socket never
          # binds, no endpoint file, and since the reachability witness became
          # fatal, a REFUSED launch of the very nested jail AGENTS.md makes
          # mandatory for verifying Go changes. It hid for months (2,549 dead
          # spawns in one jail) because on a real host openssl is simply always
          # there. See docs/reference/claude-oauth-interposition.md#why-the-image-still-bakes-openssl.
          #
          # TWO LIVE CONSUMERS KEEP IT HERE, and neither appears in this image's
          # argv either, so a closure audit still reads it as unused — it is
          # not. `internal/macosuser/real.go` execs `openssl rand -base64 32`
          # to mint the sandbox identity's password, and the generated
          # sha256sum shim (internal/entrypoint/shims.go) falls back to
          # `openssl dgst`. The first is the load-bearing one and it is NOT
          # about this image: macos-user bakes nothing, so it resolves openssl
          # from the darwin nix profile `coreFloorNames` builds — which is why
          # the name must stay CORE rather than full, and why the pin lives in
          # internal/darwinpkg/opensslfloor_test.go rather than beside a
          # consumer that no longer exists.
          "openssl"
          # Timezone database — without it, glibc can't resolve
          # ``TZ=America/New_York`` etc. and silently falls back to UTC,
          # so `date` inside the jail reports wall-clock time that
          # disagrees with the host.  TZDIR in the image env below
          # points glibc at this store path.
          "tzdata"
        ];
        corePackagesFromNixpkgs = map (n: imagePkgs.${n}) coreFloorNames;
        # NOTE the absence: `installPrefix` is NOT here any more, and that
        # absence is the whole change — it is what removes `goSrc` from the image
        # derivation. What is here in its place carries only names
        # (jailPrefixLinks).  `imageIdentity` used to ride along here too, as a
        # store path whose own name was the identity; it is a plain string now
        # and the root tree writes it as a file (see `postBuild` below), so it is
        # no longer a package and no longer in anyone's closure.
        corePackages = [ jailPrefixLinks ] ++ corePackagesFromNixpkgs;

        # Extras that bulk the image up but aren't exercised by the
        # integration test suite.  Kept out of the minimal variant so CI
        # integration runs don't need to load ~2 GB of unused bytes.
        fullPackages = [
          imagePkgs.openssh
          imagePkgs.strace
          imagePkgs.lsof
          imagePkgs.file
          imagePkgs.gcc
          imagePkgs.gnumake
          imagePkgs.binutils
          imagePkgs.mold
          imagePkgs.sccache
          imagePkgs.chromium                   # For both MCP and Playwright
          imagePkgs.fontconfig
          imagePkgs.noto-fonts-color-emoji     # Emoji font for Chromium rendering
          imagePkgs.glibc.bin                  # ldd
          imagePkgs.net-tools                  # netstat
          imagePkgs.iproute2                   # ss, ip
          imagePkgs.iputils                    # ping
          imagePkgs.dnsutils                   # dig, host, nslookup
          imagePkgs.htop
          imagePkgs.hivemind
          imagePkgs.tmux
          imagePkgs.bat
          imagePkgs.eza
          imagePkgs.delta
          imagePkgs.fzf
          imagePkgs.nix                        # nested nix builds inside jail
          imagePkgs.podman                     # nested container support
          imagePkgs.fuse-overlayfs             # storage driver for rootless podman
          imagePkgs.slirp4netns                # rootless networking for nested podman
          imagePkgs.shadow                     # newuidmap/newgidmap
          imagePkgs.util-linux                 # ionice
        ];

        # ── The image's nixpkgs closure, as one cheap root ────────────────
        # A weekly `flake.lock` bump is three opaque lines — a nixpkgs `rev`,
        # its `narHash`, a `lastModified`.  What a reviewer needs is what
        # MOVED in the image, and `nix store diff-closures` computes exactly
        # that, given two realized closures to compare.  This attr is the root
        # it compares: a text file whose *references* are the nixpkgs half of
        # `mkOciImage`'s `contents`, so its closure is the image's closure
        # minus our own Go build (571 store paths / 3.1 GiB as of writing).
        # Consumed by .github/workflows/update-flake-lock.yml;
        # `nix build .#imageClosureRoot` to look at one by hand.
        #
        # Why not diff `.#ociImage` itself, which would be exact?  Two `go
        # build`s and a layered-tarball stream added to a job whose only
        # question is "what did nixpkgs change" — and a flake.lock bump can
        # move neither of those.  What is left here is substitutable from
        # cache.nixos.org (nixos-unstable only advances once Hydra has built
        # the channel), so both sides of the weekly diff are a DOWNLOAD rather
        # than a build.  That is the property that keeps the job cheap, and
        # it is why `installPrefix` is factored out of `corePackages` above.
        #
        # Why `writeText` and not `buildEnv`?  Nix scans every output for
        # store-path hashes and registers what it finds as references, so
        # printing the paths into a file yields the identical closure for the
        # cost of writing one file — no symlink farm over ~100k paths and no
        # collisions between packages shipping the same `bin/` name.
        #
        # ONE deliberate omission: `binPathLinks`.  Every library it links is
        # already in this closure through the package that owns it (glibc,
        # zlib, gcc's libstdc++, and chromium's glib/pango/cairo/…), so the
        # only package it would ADD to the diff is our `nix-ld` override —
        # which, being an override, is in no binary cache and would put a
        # rustc closure and a Rust compile on the critical path of a report
        # about nixpkgs versions.  The trade is one package of signal against
        # the job's whole cost model.
        imageClosureRoot = pkgs.writeText "yolo-jail-image-closure-root"
          (builtins.concatStringsSep "\n"
            (map (p: "${p}")
              (corePackagesFromNixpkgs ++ fullPackages ++ imageExtraPackages ++ [ imageGraphicsManifest ])) + "\n");

        # `withExtras = false` is C5 (docs/reference/image-staging-vs-baking.md §4 C5): the
        # same image with `fullPackages` and the chromium half of the /lib farm left out,
        # for a launch that delivers them from the mounted nix store instead. Orthogonal to
        # `minimal`, which is CI's variant and also drops the nested-podman config.
        #
        # ── THE LAYER PLAN (docs/reference/image-staging-vs-baking.md#the-layer-plan) ──
        # This used to be `ociTools.streamLayeredImage`, which produced a script
        # whose stdout was a 3.47 GB docker-archive.  A docker-archive is a
        # sequential tar with no protocol for asking the destination which blobs
        # it already holds, so every launch that saw a new store path re-shipped
        # the whole image to move a 27 MB customisation layer — 0.78% of the
        # archive, and 81 s of a 96 s image load (image-staging-vs-baking.md#cost-model).  It also could not
        # express the layer ORDER: `streamLayeredImage` has no `layers` argument,
        # so nixpkgs' popularity contest decided which store path landed where and
        # the first DIFFERING layer measured at position 78 or 79 of 99.
        #
        # nix2container fixes both halves, and neither half works without the
        # other: `buildImage` writes an image.json naming per-layer digests, so
        # `skopeo copy nix:… containers-storage:…` negotiates per blob
        # (internal/image/layercopy.go), and `layers` makes the tier assignment a
        # written plan rather than an emergent property.
        #
        # THERE IS NO SECOND DELIVERY MECHANISM AND NO WAY BACK (OQ-LI5, ruled
        # 2026-09-08).  `streamLayeredImage` is gone from this attr, there is no
        # legacy knob, and a failed copy does not fall back — an escape hatch is
        # for a config the USER broke, not for yolo's own mechanism being broken,
        # and a second path no launch exercises is broken by the time anyone
        # reaches for it.  `YOLO_ALLOW_STALE_IMAGE=1` (launch on the image already
        # loaded) is the hatch that remains, and it is orthogonal to delivery.
        mkOciImage = { minimal ? false, withExtras ? true }:
          let
            variantBinPathLinks =
              if minimal then binPathLinksMinimal
              else if withExtras then binPathLinks
              else binPathLinksLean;
            variantFullPackages = if minimal || !withExtras then [] else fullPackages;

            # TIER 1, THE BOTTOM: the nixpkgs closure.  ~94% of the bytes, and it
            # moves only when `flake.lock` moves or a package is added to this
            # file — never when anything of OURS changes.  That is the property
            # the whole design is buying.
            #
            # `deps`, NOT `copyToRoot`, and the difference is load-bearing: a
            # `copyToRoot` entry carries a REWRITE in its path options, and
            # nix2container's cross-layer dedup is `reflect.DeepEqual` over
            # `{Path, Options}` (`isPathInLayers`, nix/layers.go) rather than over
            # the path.  A store path with a rewrite here and without one in the
            # top tier's closure would therefore NOT dedup — it would be tarred
            # into both, and the top layer would be hundreds of MB that every
            # `flake.nix` edit re-copies.  With `deps` every path in this tier is
            # bare, which is exactly the form the root tree's closure presents.
            #
            # `maxLayers = 90` is a budget, NOT a popularity split: `newLayers`
            # emits `maxLayers - 1` SINGLE-PATH layers in closure-graph
            # (alphabetical) order and dumps the remainder into one tail layer.
            # A real sub-split needs nested `buildLayer`s and is a design question;
            # nothing here depends on it, because image-staging-vs-baking.md#cost-model sets no target for a
            # `flake.lock` bump — that case is SUPPOSED to move the base.
            #
            # `nixLd` and `stdenv.cc.cc.lib` are the two store paths the /lib farm
            # links that NO package list carries (nixLd is an override;
            # libstdc++ reaches the minimal variant without gcc).  Left to be
            # discovered through the root tree's closure they would land in the
            # TOP tier, where every `flake.nix` edit re-tars them.
            baseTier = n2c.buildLayer {
              deps = corePackagesFromNixpkgs ++ variantFullPackages
                ++ [ nixLd imagePkgs.stdenv.cc.cc.lib ];
              maxLayers = 90;
            };

            # TIER 2: the launch's `packages:` closure (YOLO_EXTRA_PACKAGES).
            # ABOVE the base so a `packages:` change cannot move it — podman's
            # overlay store keys a layer by its parent chain, so the more volatile
            # tier belongs higher.  ONE layer regardless of list length, because
            # the list changes as a unit.
            #
            # `extraLibPackages` rides along because the /lib farm links each
            # package's conventional LIB output, which is a different store path
            # from the default output `extraPackages` resolves to (zbar's .so is
            # in its "-lib" output).  Without it those paths surface in the top
            # tier instead.
            #
            # KEPT even though C4/C5 exists (OQ-LI3): store delivery is opt-in AND
            # podman-on-Linux only, so every macOS launch, every Apple Container
            # launch and every un-opted Linux launch still bakes `packages:`.  An
            # opt-in launch simply has an empty extras tier — and an empty tier is
            # OMITTED below rather than emitted as a zero-path layer, which would
            # spend a layer slot and change every digest above it for no content.
            extrasTier = n2c.buildLayer {
              deps = imageExtraPackages ++ extraLibPackages;
              layers = [ baseTier ];
              maxLayers = 1;
            };
            lowerTiers = [ baseTier ]
              ++ pkgs.lib.optional (imageExtraPackages != []) extrasTier;

            # TIER 3, THE TOP: everything of ours, as ONE derivation.
            #
            # It is one `symlinkJoin` over the SAME list, in the SAME order, that
            # `contents` carried — because that is what keeps collision resolution
            # bit-identical across this change, and the polarity flips twice if it
            # is done any other way (image-staging-vs-baking.md#the-layer-plan):
            #
            #   - ACROSS tiers a union filesystem gives the HIGHEST layer the
            #     name, where `lndir` gave it to the FIRST entry.  So the curated
            #     set has to be on top, and `binPathLinks` — whose whole job is
            #     /bin/bash, /bin/sh, /bin/grep, /bin/sed and /usr/bin/env — is
            #     what a `packages:` entry could otherwise shadow.  Shadowing
            #     /bin/bash replaces the shell the boot itself runs through.
            #   - WITHIN a tier, two tar entries for one name is LAST-wins where
            #     `lndir` is FIRST-wins.  `gcc` and `binutils` both ship `bin/ld`
            #     today and gcc wins by sitting earlier in `fullPackages`.
            #
            # Joining everything with `lndir` first, then handing nix2container a
            # single path, sidesteps both: there is exactly one entry, so the
            # union has nothing to arbitrate and the tar has no duplicate names.
            # Precedence stays `binPathLinks` > core > full > extras, spelled by
            # this list's order, exactly as `contents` spelled it.
            #
            # `lndir` also COPIES A SYMLINK BY VALUE (measured 2026-09-09: a
            # source `bin/bash -> /nix/store/…-bash/bin/bash` is recreated with
            # that same target, not pointed at the source link), which is what
            # keeps `readlink /bin/bash` naming the bash store path instead of
            # naming another symlink; a `buildEnv` per tier would have made it a
            # symlink-to-a-symlink.  The image's identity oracle used to depend
            # on the same property — it was a `readlink` of a baked store path —
            # and deliberately no longer does: `postBuild` writes the identity as
            # FILE CONTENTS below, which nothing in the join can indirect.
            #
            # The packages appear here only as symlink TARGETS, so this tree is
            # ~27 MB of links; their content is in the tiers below and dedups out
            # of this layer.
            rootTree = pkgs.symlinkJoin {
              name = "yolo-jail-root";
              paths =
                [ variantBinPathLinks ]
                ++ corePackages
                ++ variantFullPackages
                ++ imageExtraPackages
                ++ [ imageGraphicsManifest ];
              # `fakeRootCommands` lived here until nix2container replaced the
              # generator; `buildImage` has no such hook, so the same directories
              # and /etc files are written into the joined tree instead.  Nothing
              # here needs fakeroot: every entry is a mkdir or an echo, and the
              # tar is written root-owned by nix2container regardless
              # (appendFileToTar forces uid/gid 0).
              #
              # Symptom of dropping one of these: pid1 dies on the read-only
              # rootfs three genSteps in, AFTER a full copy — the a813b865 shape.
              postBuild = ''
                mkdir -p $out/var/tmp $out/var/cache $out/var/log $out/run $out/var/lib/containers

                # Pre-create mountpoint directories for --read-only root filesystem.
                # /opt/yolo-jail/{bin,share/yolo-jail} ARE here now: the install
                # prefix stopped being baked content (installPrefix left
                # corePackages) and became two bind mounts the launch supplies, so
                # the image has to provide the mountpoints. Both levels are spelled
                # out rather than relying on the runtime to create them on demand —
                # podman does (the /ctx note below), Apple Container is not verified
                # to, and this is the one mount whose absence costs pid1.
                mkdir -p $out/home/agent $out/workspace $out/tmp $out/mise
                mkdir -p $out/opt/yolo-jail/bin $out/opt/yolo-jail/share/yolo-jail
                # F8: the ./ctx/* entries are NOT required. podman creates a nested
                # mountpoint under /ctx on demand even with --read-only — verified live:
                # /ctx/host-pi exists and carries a mount while appearing in no image
                # layer and in no mkdir here. Kept only because they are harmless and
                # removing them would be an unrelated image change; the point of
                # recording it is that a NEW /ctx consumer (pack staging at
                # /ctx/packs/<slug>) needs no flake edit, which drops a constraint the
                # pack design had assumed.
                mkdir -p $out/ctx/host-claude
                mkdir -p $out/nix/var/nix/daemon-socket

                # Podman needs /etc/passwd and /etc/group
                mkdir -p $out/etc
                echo 'root:x:0:0:root:/home/agent:/bin/bash' > $out/etc/passwd
                echo 'root:x:0:' > $out/etc/group
                echo 'nixbld:x:30000:' >> $out/etc/group

                # The image's own identity, as CONTENT — see `imageIdentity` at
                # the top of this file.  A plain file holding the hash, read back
                # with `cat`, because the two sides of the staleness check have
                # to agree ACROSS HOSTS and only content does: this was a symlink
                # naming a store path until 2026-09-12, and a store path is a
                # per-system value no second host can compute.
                #
                # Written here rather than carried in by a package on purpose.
                # A package would put the value behind a store path again — the
                # closure would have to hold it, `lndir` would indirect it, and a
                # tier change could dangle it.  This file is image content —
                # one small file in the top layer — and nothing can indirect it.
                printf '%s\n' '${imageIdentity}' > $out/etc/yolo-jail-image-identity
              '';
            };
          in
          n2c.buildImage {
            # NOTHING READS THESE TWO.  nix2container's image.json carries no
            # repo:tag at all (`types.Image` has no name field), so the only name
            # an image gets is the destination ref the copy names on the command
            # line — which is `image.JailImageRef`, the content-addressed
            # `<repo>:<sha16-of-store-path>`.  C2 gets STRONGER by this change,
            # not weaker: there is no baked name left for a post-load retag to
            # race against.  They survive because `buildImage` requires `name` and
            # because its unused passthru copiers interpolate both.
            name = "yolo-jail";
            tag = if minimal then "ci-minimal" else if withExtras then "latest" else "lean";
            arch = imageArch;

            # `created` IS DELIBERATELY ABSENT.  nix2container takes an RFC3339
            # timestamp and `time.Parse`s it, so the `created = "now"` this attr
            # used to pass would fail the NIX BUILD (not the copy); and a
            # build-time timestamp would make the derivation vary per build and
            # destroy content addressing.  The default is the constant
            # `0001-01-01T00:00:00Z`, so every yolo-jail image reports the same
            # `CreatedAt` — which was the sort key prune's keep window ordered by
            # until OQ-LS3 deleted that window outright (internal/prune/probes.go:
            # `protected` is now the entire retention rule and the sort only
            # orders the report). Do not pick a date to feed a sort.

            layers = lowerTiers;
            copyToRoot = [ rootTree ];
            maxLayers = 1;

            # Leave `initializeNixDatabase` at its default false: in-jail nix
            # talks to the HOST daemon (NIX_REMOTE=daemon, the socket is mounted),
            # so an in-image nix DB buys nothing and costs a sqlite layer.

            config = {
              Cmd = [ "/bin/bash" ];
              # Default PATH for anything that runs before the Go entrypoint
              # resets it.  Blocked-tool shims are generated at boot by the
              # entrypoint into $HOME/.yolo/bin/block (config-driven) and prepended
              # to PATH there — there is no baked shim layer any more.
              Env = [
                "PATH=/bin:/usr/bin"
                "SSL_CERT_FILE=${imagePkgs.cacert}/etc/ssl/certs/ca-bundle.crt"
                # FHS-style pkg-config search path for .pc files laid down
                # by any ``.dev`` outputs in the image (gtk4.dev,
                # freetype.dev, ...).  Without this, ``pkg-config --cflags
                # foo`` fails even when /lib/pkgconfig/foo.pc exists,
                # because pkg-config's compiled-in default only looks in
                # its own nix-store path.
                "PKG_CONFIG_PATH=/lib/pkgconfig:/share/pkgconfig:/usr/lib/pkgconfig"
                "FONTCONFIG_FILE=/etc/fonts/fonts.conf"
                "FONTCONFIG_PATH=/etc/fonts"
                # Point glibc at the tzdata store path so ``TZ=<zone>``
                # passed from the host resolves (otherwise date + glibc
                # fall back to UTC, diverging from the host clock).
                "TZDIR=${imagePkgs.tzdata}/share/zoneinfo"
              ];
              WorkingDir = "/workspace";

              # ── OWNERSHIP, so a nameless row is still attributable ───────────
              # minimal-disk-footprint.md OQ-DF3's REACH half, ruled 2026-09-08.
              # An image that loses its tag — a re-stream takes the content tag
              # and leaves the previous image `<none>:<none>` — loses the ONLY
              # evidence it was yolo's, because the repository name is what
              # `podman images yolo-jail` filters on. A label survives untagging
              # and stays filterable (`podman images --filter label=…`), so
              # provenance becomes intrinsic to the image: no side-file, no cap,
              # no dependence on which yolo did the loading.
              #
              # `internal/prune/probes.go` reads these; `JailImageOwnerLabel` /
              # `JailImageOwnerValue` there are the Go half of a TWO-LANGUAGE
              # SPELLING, pinned together by TestOwnerLabelSpellingMatchesTheFlake
              # (internal/prune) and end-to-end by integration/imagelabel_test.go.
              # Once on disk the key is a de facto public name: RENAMING IT
              # SILENTLY UN-OWNS every image already built, so it never changes.
              #
              # WHAT THE VALUES CAN AND CANNOT BE — do not assume more than is
              # here. `owner` is a constant flag; the identity beside it is
              # `imageIdentity`, which is the FINEST identity spellable in this
              # config: nix cannot reference a derivation's own output path, and
              # nix2container's image.json has no name field at all, so nothing
              # per-image or per-launch can be injected. imageIdentity is a hash
              # of flake.nix + flake.lock alone, so the full/minimal/lean trio and
              # every `packages:` variant SHARE ONE VALUE. That is enough for
              # "this is ours" and is not a per-image key — the content tag
              # (image.ImageStoreKey) and the load sentinel remain the
              # liveness/identity keys, and the `podman ps` veto still gates every
              # removal. Ownership is not liveness.
              #
              # It was a `/nix/store/...` path until 2026-09-12 and is a
              # `sha256:...` hash now; nothing keys off the value, so the change
              # costs the label nothing (integration/imagelabel_test.go pins the
              # spelling).
              Labels = {
                "org.yolo-jail.owner" = "yolo";
                "org.yolo-jail.image-identity" = imageIdentity;
              };
            };
          };

        ociImage = mkOciImage { minimal = false; };
        ociImageMinimal = mkOciImage { minimal = true; };
        ociImageLean = mkOciImage { minimal = false; withExtras = false; };

        # ── C5: the image's own bulk extras, as a store profile ──────────────
        # The same `fullPackages` the default image bakes, plus the chromium graphics
        # stack the /lib farm used to link, realized as ONE buildEnv a jail can be handed
        # by store path (internal/entrypoint/storepackages.go links its bin/, its
        # lib/lib*.so* and its lib/pkgconfig into /run/yolo/packages).
        #
        # PURE — no `builtins.getEnv` anywhere in its evaluation — which is the property
        # that makes it worth having. The whole of C4/C5 is taking variability OUT of the
        # image derivation; an extras profile that varied with the environment would
        # multiply exactly the way §1.5 measured the image multiplying.
        #
        # `ignoreCollisions` because this set genuinely collides: binutils and gcc both
        # ship `ld`, `nm`, `strings`; glibc.bin and coreutils overlap. The image's own
        # `contents` resolves the same collisions silently, so refusing them here would
        # make the store path stricter than the thing it replaces.
        #
        # `etc` is in extraOutputsToInstall's company by way of buildEnv linking every
        # top-level dir: fontconfig.out carries etc/fonts, which is what the entrypoint
        # repoints FONTCONFIG_FILE at when the lean image has no /etc/fonts.
        # `fontconfig.out` is listed EXPLICITLY, and it is the same trap the /lib farm
        # documents for glib and pango: fontconfig declares outputs = ["bin" "dev" "lib"
        # "out"], so the bare attr in `fullPackages` resolves to "bin" and carries no
        # etc/fonts at all. The image never noticed because mkBinPathLinks names
        # ${fontconfig.out}/etc/fonts by hand. Measured 2026-09-06: without this line the
        # profile has etc/{login.defs,pam.d,profile.d,ssh} and no fonts config, so the
        # boot's fontconfig repoint finds nothing to point at and a lean jail's chromium
        # renders with one font.
        yoloImageExtras = imagePkgs.buildEnv {
          name = "yolo-image-extras";
          paths = fullPackages ++ chromiumLibPackages ++ [ imagePkgs.fontconfig.out ];
          extraOutputsToInstall = [ "bin" "lib" "dev" ];
          ignoreCollisions = true;
        };

        # ── Container-based Linux builder (macOS container-runtime path) ────
        # On the container runtime (podman/Apple Container), when a `packages:`
        # build isn't cached, nix must offload to Linux.  Instead of a separate
        # QEMU VM (darwin.linux-builder — on the roadmap as a fallback), run a
        # tiny nix+sshd container ON THE RUNTIME THAT'S ALREADY UP: ephemeral,
        # no second hypervisor, zero idle RAM.  nix's ssh-ng remote-builder
        # protocol just runs `nix-daemon --stdio` over ssh, so the image needs
        # exactly: nix, openssh sshd, a `builder` user, and an authorized key.
        #
        # Built with imagePkgs (Linux target: aarch64-linux on a Mac, native in
        # CI) so no Mac ever builds it — CI publishes it to GHCR and the Mac
        # pulls it (no chicken-and-egg).  The image is KEYLESS: the builder's
        # authorized key is injected at container-run time via the
        # YOLO_BUILDER_PUBKEY env var (see the entrypoint), NOT baked in — so
        # the same published image serves every user and the host daemon's
        # private key is generated per-setup and never in the image.
        builderImage =
          let
            ip = imagePkgs;
            # sshd config: key-only, force `nix-daemon --stdio` (ssh-ng), no
            # TTY/agent/forwarding — a build-only endpoint, nothing else.
            sshdConfig = ip.writeText "sshd_config" ''
              Port 22
              Protocol 2
              HostKey /etc/ssh/ssh_host_ed25519_key
              # Key-only root login: the build endpoint runs nix-daemon as root
              # (which owns /nix/store).  This matches the reference nix-builder
              # images (LnL7/nix:ssh) and sidesteps drop-privs key-read issues.
              PermitRootLogin prohibit-password
              PasswordAuthentication no
              KbdInteractiveAuthentication no
              PubkeyAuthentication yes
              AuthorizedKeysFile /etc/ssh/authorized_keys.d/%u
              AllowTcpForwarding no
              X11Forwarding no
              AllowAgentForwarding no
              PermitTTY no
              # Every session is a nix-daemon build channel; nothing else runs.
              ForceCommand ${ip.nix}/bin/nix-daemon --stdio
              Subsystem sftp /dev/null
            '';
            # Entry script: generate a host key on first boot, drop the baked
            # authorized key for root, then exec sshd in the foreground.
            entrypoint = ip.writeShellScript "yolo-builder-entrypoint" ''
              set -eu
              mkdir -p /etc/ssh/authorized_keys.d /nix/var/nix/{profiles,gcroots}
              [ -f /etc/ssh/ssh_host_ed25519_key ] || \
                ${ip.openssh}/bin/ssh-keygen -q -t ed25519 -N "" \
                  -f /etc/ssh/ssh_host_ed25519_key
              printf '%s\n' "$YOLO_BUILDER_PUBKEY" > /etc/ssh/authorized_keys.d/root
              chmod 600 /etc/ssh/authorized_keys.d/root
              exec ${ip.openssh}/bin/sshd -D -e -f ${sshdConfig}
            '';
          in
          ociTools.streamLayeredImage {
            name = "yolo-jail-builder";
            tag = "latest";
            # DELIBERATELY UNLABELLED — do not copy mkOciImage's `config.Labels`
            # here. Podman's positional repository filter matches the name
            # component EXACTLY (`yolo-jail` does not match `yolo-jail-builder`,
            # measured 2026-09-08), so this image has never been inside
            # PruneOldImages' reach. The owner label is that reach's second
            # entrance: labelling this would enrol a whole class the reap was
            # never allowed to touch, and no test would go red.
            # Contents: nix (the builder), sshd, a shell + coreutils for build
            # steps, and CA certs for substituter fetches.  This closure IS the
            # size floor — a nix builder must contain nix; no base distro
            # (alpine included) gets under it.
            contents = [
              ip.nix
              ip.openssh
              ip.bashInteractive
              ip.coreutils
              ip.cacert
              # /etc/passwd + /etc/group with root + a `builder` user so sshd
              # has a real account to run the forced command as.
              (ip.runCommand "yolo-builder-etc" { } ''
                mkdir -p $out/etc/nix $out/etc/ssh/authorized_keys.d \
                         $out/var/empty $out/tmp $out/root $out/home/builder
                cat > $out/etc/passwd <<EOF
                root:x:0:0:root:/root:${ip.bashInteractive}/bin/bash
                builder:x:1000:1000:nix builder:/home/builder:${ip.bashInteractive}/bin/bash
                sshd:x:74:74:sshd privsep:/var/empty:/sbin/nologin
                EOF
                cat > $out/etc/group <<EOF
                root:x:0:
                builder:x:1000:
                nixbld:x:30000:builder
                sshd:x:74:
                EOF
                # A trusted builder user so it may run nix-daemon --stdio.
                cat > $out/etc/nix/nix.conf <<EOF
                experimental-features = nix-command flakes
                trusted-users = root builder
                sandbox = false
                build-users-group =
                EOF
              '')
            ];
            config = {
              Cmd = [ "${entrypoint}" ];
              ExposedPorts = { "22/tcp" = { }; };
              Env = [
                "NIX_PATH=nixpkgs=${ip.path}"
                "USER=root"
                "HOME=/root"
                # CA bundle so substituter fetches (builders-use-substitutes)
                # don't fail with "Problem with the SSL CA cert" during builds.
                "NIX_SSL_CERT_FILE=${ip.cacert}/etc/ssl/certs/ca-bundle.crt"
                "SSL_CERT_FILE=${ip.cacert}/etc/ssl/certs/ca-bundle.crt"
              ];
            };
          };
      in
      {
        packages.default = ociImage;
        packages.ociImage = ociImage;
        packages.ociImageMinimal = ociImageMinimal;
        # C5's run-path variant: no fullPackages, no chromium half of the /lib farm, but
        # the nested-podman config kept. Built INSTEAD of ociImage by a launch that opted
        # into store delivery (image.ImageAttrLean).
        packages.ociImageLean = ociImageLean;
        # …and the profile that carries what it left out.
        packages.yoloImageExtras = yoloImageExtras;
        # ── The copier the launch runs (image.ImageCopierAttr) ───────────────
        # A skopeo carrying nix2container's `nix:` SOURCE TRANSPORT, which reads
        # an image.json and streams only the blobs `containers-storage` says it
        # lacks.  Stock skopeo does not have it, which is exactly why this is an
        # ATTR rather than a `PATH` lookup: internal/image realizes this path and
        # invokes `<storePath>/bin/skopeo`, so an unpatched skopeo on someone's
        # PATH can never be what runs (image-staging-vs-baking.md#delivering-into-the-runtime).
        #
        # A SEPARATE ATTR rather than the image's `passthru.copyTo`, which the
        # design left to the implementer: `copyTo` is a shell wrapper bound to ONE
        # image, so it is a second derivation to realize per image, while this one
        # is realized once per nixpkgs and reused by every image and every
        # variant.  The destination ref is still an argv either way.
        #
        # It is a SOURCE BUILD — the `nix:` transport is a `fetchpatch2` over
        # nixpkgs' skopeo, so it is in no public cache and a `flake.lock` nixpkgs
        # bump rebuilds it.  That cost is simply PAID (OQ-LI1): MEASURED
        # 2026-09-09 at 2m27s cold against our nixpkgs (skopeo 1.24.0), 0s warm.
        # Nothing is wired to a cache miss — a miss means the copier is built, and
        # that is the whole consequence.  `yolo check`'s dry-run probe names this
        # attr too, so a launch never compiles skopeo for minutes after a
        # preflight said "nothing will build".
        packages.imageCopier = n2cAll.skopeo-nix2container;
        packages.builderImage = builderImage;
        # go-port Stage 0 walking skeleton: static Linux Go binaries,
        # cross-compiled with no Linux builder. Buildable in-jail today to
        # prove the channel; baked into the image at Stage 10/11.
        packages.goBinaries = goBinaries;
        # The install prefix is a standalone mounted-prefix package, separate
        # from the OCI image. It preserves the executable-relative flake bundle
        # and Linux helper layout for packaging and validation.
        packages.installPrefix = installPrefix;
        # The /lib symlink farm alone — buildable in seconds, so tests and
        # humans can assert lib discovery (e.g. that a "foo.dev" package
        # spec still lands libfoo.so in /lib) without building an image.
        packages.binPathLinks = binPathLinksMinimal;
        # Read-only input to `yolo check`: reuse the package resolver, but keep
        # explicit output selections intact. This does not alter the image farm.
        packageLibraryDiagnostics = {
          farm_path = toString binPathLinks;
          outputs = builtins.concatLists (pkgs.lib.imap0 (index: r:
            let
              spec = builtins.elemAt extraPackageSpecs index;
              selected = if r.outputs == null then [ (imagePkgs.lib.getLib r.drv) ]
                else map (output: r.drv.${output}) r.outputs;
            in map (output: {
              package = if builtins.isString spec then spec else spec.name;
              store_path = toString output;
            }) selected
          ) resolvedPackageSpecs);
        };
        # Exercise the installed script, substituting only its absolute exec target
        # for argv inspection. Also run the untouched wrapper against real glibc.
        checks = pkgs.lib.optionalAttrs (system == "x86_64-linux") {
          ldconfigWrapper = pkgs.runCommand "ldconfig-wrapper-check" {
            nativeBuildInputs = [ pkgs.python3 ];
          } ''
            export wrapper=${binPathLinksMinimal}/bin/ldconfig
            export real=${imagePkgs.glibc.bin}/bin/ldconfig
            test -x "$wrapper" || { echo "missing installed /bin/ldconfig wrapper" >&2; exit 1; }
            test "$(readlink ${binPathLinksMinimal}/etc/ld.so.cache)" = /run/ld.so.cache
            python3 - <<'PY'
            import json
            import os
            from pathlib import Path
            import subprocess

            wrapper = Path(os.environ["wrapper"])
            real = os.environ["real"]
            source = wrapper.read_text()
            target = "exec " + real + " "
            assert source.count(target) == 1, "wrapper must exec the same glibc once"
            spy = Path.cwd() / "spy"
            spy.write_text("#!${pkgs.python3}/bin/python3\n"
                           "import json, sys\n"
                           "print(json.dumps(sys.argv[1:]))\n"
                           "print('spy stderr', file=sys.stderr)\n"
                           "sys.exit(37)\n")
            spy.chmod(0o755)
            instrumented = Path.cwd() / "ldconfig"
            instrumented.write_text(source.replace(target, "exec " + str(spy) + " "))
            instrumented.chmod(0o755)
            cache = ["-C", "/etc/ld.so.cache"]
            conf = ["-f", "/etc/ld.so.conf"]
            cases = [
                ("no flags", [], cache + conf),
                ("print short", ["-p"], cache),
                ("print long", ["--print-cache"], cache),
                ("positional before option", ["/lib", "-p"], cache),
                ("end of options", ["--", "-p", "-C", "-f"], cache + conf),
                ("bare positional", ["/lib", "print-cache", "cache", "conf"], cache + conf),
                ("missing cache operand", ["-C"], conf),
                ("missing config operand", ["-f"], cache),
                ("explicit boot writer", ["-C", "/run/ld.so.cache", "-f", "/etc/ld.so.conf"], []),
                ("duplicates preserved", ["-C", "one", "--cache=two", "-f", "three", "--conf=four"], []),
            ]
            for flag in ["-C", "--cache"]:
                cases += [
                    (flag + " detached", [flag, "custom cache"], conf),
                    (flag + " detached print", [flag, "custom cache", "-p"], []),
                    (flag + " option-looking operand", [flag, "-p"], conf),
                    (flag + " repeated operand", [flag, flag, "-p"], []),
                ]
            for flag in ["-Ccustom cache", "--cache=custom cache", "--cache="]:
                cases += [(flag, [flag, "-p"], []), (flag + " no print", [flag], conf)]
            for flag in ["-f", "--conf"]:
                cases += [
                    (flag + " detached", [flag, "custom conf"], cache),
                    (flag + " option-looking operand", [flag, "-p"], cache),
                    (flag + " repeated operand", [flag, flag, "-p"], cache),
                ]
            for flag in ["-fcustom conf", "--conf=custom conf", "--conf="]:
                cases += [(flag, [flag], cache), (flag + " print", [flag, "--print-cache"], cache)]
            # Values of other argument-taking ldconfig options are not flags either.
            for flag in ["-r", "--root", "-c", "--format"]:
                cases += [(flag + " operand", [flag, "-p"], cache + conf)]
            for name, args, defaults in cases:
                result = subprocess.run([str(instrumented), *args], capture_output=True, text=True)
                assert result.returncode == 37, (name, result)
                assert json.loads(result.stdout) == defaults + args, (name, result.stdout, defaults + args)
                assert result.stderr == "spy stderr\n", (name, result.stderr)
                print("PASS", name)
            # No spy: a missing explicit cache must reach glibc and fail, with its
            # real stdout, stderr and exit status unchanged by the exec wrapper.
            args = ["-C", "/nonexistent", "-p"]
            direct = subprocess.run([real, *args], capture_output=True)
            wrapped = subprocess.run([str(wrapper), *args], capture_output=True)
            assert direct.returncode != 0, direct
            assert wrapped.returncode == direct.returncode, (wrapped, direct)
            assert wrapped.stdout == direct.stdout, (wrapped, direct)
            assert wrapped.stderr == direct.stderr, (wrapped, direct)
            print("PASS real ldconfig -C /nonexistent -p: status", wrapped.returncode)
            print("PASS argument matrix:", len(cases), "cases; stdout/stderr/status preserved")
            PY
            touch $out
          '';
        };

        # Closure root for the weekly flake.lock bump's package-version diff
        # (see the definition above and .github/workflows/update-flake-lock.yml).
        packages.imageClosureRoot = imageClosureRoot;

        devShells.default = pkgs.mkShell {
          buildInputs = [
            pkgs.just
          ];
        };

        # ── Non-container notches: native package materialization ──────────
        # yoloNoncontainerPackages is a buildEnv (profile) whose single `/bin`
        # holds EXACTLY the NATIVE build of `packages:` for this flake's own
        # `system` (from YOLO_EXTRA_PACKAGES) — NOT a devShell.  A devShell's
        # `print-dev-env` would dump the whole stdenv toolchain (clang, GNU
        # coreutils/sed/grep, make, …) onto the agent PATH ahead of the host
        # userland; a buildEnv contains only the declared packages.  The CLI
        # realizes it with `nix build --out-link --print-out-paths` (the
        # out-link is the GC root) and puts `<out>/bin` on the confined agent's
        # PATH — no VM, no image.  Packages with no build for this system are
        # filtered out and surfaced via yoloUnavailablePackages
        # (warn-and-skip).  See internal/darwinpkg.
        #
        # The NAME carries the axis: this is what every notch BELOW `jail`
        # needs, because "below jail" means "no baked image" and a tool closure
        # has to come from somewhere.  macos-user is the only caller today,
        # which is why it was called yoloDarwinPackages — but the attr resolves
        # for x86_64-linux unchanged, and Linux `guest` (env-manager Phase 7.2)
        # is the next consumer.  "noncontainer", not "host": `host` is one
        # notch and `guest` needs the identical mechanism, so naming it after
        # either one would be the same lie in a new spelling.
        packages.yoloNoncontainerPackages = pkgs.buildEnv {
          name = "yolo-noncontainer-packages";
          paths = noncontainerPackages ++ pkgs.lib.optional (noncontainerGraphicsManifest != null) noncontainerGraphicsManifest;
          # Merge pkg-config metadata so PKG_CONFIG_PATH can point at one dir.
          extraOutputsToInstall = [ "bin" "lib" "dev" ];
        };

        # ── The SAME closure PLUS the floor ────────────────────────────────
        # THE TWO ATTRS ARE NOT A CHOICE OF SPELLING; they serve consumers that
        # differ on exactly one fact — whether the notch already has a floor.
        #
        #   • `yoloNoncontainerPackages` — the DECLARED `packages:` alone.  Its
        #     consumer is the container path's store delivery (C4/C5,
        #     YOLO_STORE_PACKAGES=1, internal/cli/run/storepackages.go), which
        #     runs in a jail whose IMAGE already bakes the core.  Adding the
        #     floor there would write every floor name a second time into
        #     /run/yolo/packages/bin — a directory that sits AHEAD of /bin on
        #     PATH, so every one of them would silently start resolving through
        #     the farm instead of the image (AGENTS.md, "the 'a boot-written dir
        #     cannot shadow the image' invariant genuinely inverts").
        #   • `yoloNoncontainerProfile` — floor ++ declared.  Its consumer is a
        #     notch with NO baked image, which is macos-user today and Linux
        #     `guest` next.  There the floor is the only core there is.
        #
        # ONE buildEnv rather than two, so the launch has one `<out>/bin` to put
        # on PATH and one GC root to keep — a second profile is a second thing a
        # launch can forget.  noncontainerFloorNames already dropped every name
        # the user declared, so the two halves cannot collide inside it.
        packages.yoloNoncontainerProfile = pkgs.buildEnv {
          name = "yolo-noncontainer-profile";
          paths = noncontainerFloorPackages ++ noncontainerFontRules ++ noncontainerPackages;
          extraOutputsToInstall = [ "bin" "lib" "dev" ];
        };
        yoloUnavailablePackages = noncontainerSkippedNames;

        # ── Floor diagnostics, read by `nix eval` and by nothing that builds ──
        # These exist so the floor's composition is INSPECTABLE from outside nix —
        # `nix eval --json .#yoloNoncontainerFloorNames.aarch64-darwin` is what a
        # macOS session reads to see what a notch will actually get, and it is
        # the one thing that answers that question without building anything.
        #
        # ⚠ THEY ARE NOT WHAT THE DRIFT GATE READS, though this comment used to
        # say so.  internal/darwinpkg/floor_drift_test.go parses this file
        # TEXTUALLY and says why ("`go test` cannot evaluate a flake"), and what
        # it parses is the three INTERNAL lists — coreFloorNames,
        # noncontainerFloorUnbuildable, noncontainerFloorPolicy — not these
        # attrs.  Renaming an attr below therefore breaks no test; renaming an
        # internal list does.
        #
        # None of them force noncontainerFloorPackages, so they stay readable on
        # a system where the floor would throw; that is what lets a diagnostic
        # report the hole the fatal refuses to build through.
        yoloImageCoreNames = coreFloorNames;
        yoloNoncontainerFloorExclusions = {
          unbuildable = noncontainerFloorUnbuildable;
          policy = noncontainerFloorPolicy;
        };
        # For THIS system, with YOLO_EXTRA_PACKAGES applied (so a user's own
        # `git` shows up as absent from the floor, which is the correct answer).
        yoloNoncontainerFloorNames = noncontainerFloorNames;
      }
    )
    # ── The one output with NO system in it ──────────────────────────────────
    # What the image was built FROM, as one string: the oracle the integration
    # suite compares against `cat /etc/yolo-jail-image-identity` inside a loaded
    # image, reachable as `nix eval --raw .#imageIdentity` (nix falls back to a
    # bare attribute after `packages.<system>` and `legacyPackages.<system>`).
    #
    # It is OUTSIDE `eachDefaultSystem` because it is the same value on every
    # system and has to stay that way — see its definition at the top for the
    # nightly that a per-system identity cost. Putting it back inside would
    # compile, evaluate, and quietly reintroduce the whole defect.
    #
    # `buildStamp` rides along for the same reason of shape: it is system-free,
    # and `nix eval --json .#buildStamp` is the cheap way to ask which version
    # and commit this flake stamps into its Go builds.
    // { inherit imageIdentity buildStamp; };
}
