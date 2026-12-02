# Tools from a private Homebrew tap

Deliver tools from a private GitHub Homebrew tap into your jails without ever copying a GitHub
token, tap clone, or Homebrew installation into a jail.

## How it works

1. **Declare the program in a user-scope pack** (`~/.config/yolo-jail/local/pack.toml` for
   zero-setup personal tools, or a dedicated pack subdirectory of your tap repository):

   ```toml
   [[program]]
   bin = "tool"
   via = "brew"
   formula = "org/tap/tool"
   ```

   - `formula` must be fully qualified as `owner/tap/name` so a bare name never resolves to
     `homebrew/core`.
   - `path` is optional: set it to a clean relative path inside the downloaded archive when the
     archive contains more than one file named `bin` or the binary has a different relative path.
   - `via = "brew"` is honored only from user-scope packs; workspace-selected packs cannot declare
     it.
   - If you keep the pack inside your private tap repository, put it in a dedicated subdirectory
     (e.g. `git+ssh://git@github.com/org/homebrew-tap//yolo-pack?ref=main`) — never select the tap
     repository root as a pack.

2. **Tap the repository once on the host:**

   ```bash
   brew tap org/tap
   ```

   yolo never runs `brew tap` itself; if the tap is missing, launch refuses and prints the exact
   `brew tap` command.

3. **Launch as usual:**

   - **Container jails** (`podman` on Linux/macOS, Apple Container): on a fresh launch, yolo runs
     your host `brew fetch --formula --os=linux --arch=<arch> org/tap/tool`, verifies the ELF
     executable format and interpreter, admits the bytes into
     `~/.local/share/yolo-jail/tap-programs/` (`0555`), and bind-mounts the single file read-only
     at `/run/yolo/tap-programs/<bin>`.
   - **macos-user** (`seatbelt-self` and `seatbelt-yolo-account`): yolo fetches the native
     `darwin/<arch>` Mach-O build and stages it read-only under the sandbox staging root. Every
     macos-user Seatbelt profile statically denies reads of standard Homebrew tap trees and
     `etc/homebrew` directories.
   - **Host launches** (`yolo host --`): uses Homebrew's own copy on your launch `PATH` (running
     `brew install org/tap/tool` automatically if absent).
   - **Nested jails:** never fetch and never inherit tap binaries from an outer jail.

## Credentials, updates, and offline behavior

- **Credentials stay on the host.** yolo runs your `brew` in your launch environment with
  `HOMEBREW_NO_INSTALL_CLEANUP=1` (and `HOMEBREW_NO_AUTO_UPDATE=1` on non-update calls) and never
  injects or forwards credentials. Raw `brew` output is written only to a host-only `0600` log
  under `~/.local/share/yolo-jail/tap-programs/logs/` (`0700`) and never appears in
  `<workspace>/.yolo/logs/launch.log`.
- **Evergreen updates.** Fresh jail launches run `brew update` at most once per hour (without
  upgrading your host Cellar), unless `agent_updates` holds the contributing pack and a last-good
  build already exists.
- **Offline launches.** If a fetch fails and a last-good build exists for `(formula, platform)`,
  the jail starts with that build and prints a one-line notice. On a cold machine with no cached
  build, the launch refuses and offers `YOLO_ALLOW_MISSING_PROGRAMS=1`.
- **Storage.** `yolo stores` lists `~/.local/share/yolo-jail/tap-programs` as yolo's. Retention
  keeps the current and previous build per `(formula, platform)` plus every digest in use by a
  running jail.
