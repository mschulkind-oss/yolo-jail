# Storage

yolo keeps state on your host for your jails: logins, installed tools, caches and one home folder
per project. This page covers what survives a restart, how to see and reclaim disk, and how to move
a large cache to another disk.

## What persists across restarts

A jail's own files are thrown away when it stops, except for these, which are kept on your host:

| What | Where on the host | Shared by |
|---|---|---|
| Claude and Antigravity (`agy`) logins | `~/.local/share/yolo-jail/home/` | Every project on the machine |
| The ChatGPT login for Codex and pi | Held by yolo's login service; see [Logins](authentication.md) | Every project on the machine |
| `gh`, `copilot`, `opencode` and `omp` logins | `<project>/.yolo/setups/<setup>/home/` | One project, on one setup |
| Tools you install yourself (`npm -g`, `go install`, `uv tool`) | `<project>/.yolo/setups/<setup>/home/` | One project, on one setup |
| Shell history, SSH keys you create | `<project>/.yolo/setups/<setup>/home/` | One project, on one setup |
| Agent sessions, history and plugins | `<project>/.yolo/unified-home/` | One project, on every container setup and on `seatbelt-self` (`seatbelt-yolo-account` keeps its own for now) |
| mise tools and runtimes | `~/.local/share/yolo-jail/mise/` on Linux; a volume inside Podman's VM on a Mac | Every project |
| mise tools and runtimes, on Apple Container | A disk of the project's own, in Apple Container's storage | One project |
| Download and build caches (`~/.cache` in the jail) | `~/.local/share/yolo-jail/cache/` | Every project |

Everything under `<project>/.yolo/` belongs to that project's jail; `yolo init` adds it to
`.gitignore`.

Switching a project between Podman and Apple Container keeps your agent sessions, because both
read the same `<project>/.yolo/unified-home/`. Tools you installed and logins that live in the jail
stay with the setup that made them.
The first launch after upgrading moves the sessions of any older per-setup home into
`unified-home` and prints one line saying how many files moved; nothing is deleted or overwritten,
and a name that two homes both had is kept twice, the second with `.from-<setup>` added. If a jail of
the project is running at that moment, the move waits until you run `yolo stop` and launch again;
`yolo check` says when something is waiting. Because they share one home, Podman and Apple
Container cannot run the same project at once: the second launch stops and names the
`yolo stop --setup <name>` that frees it. `seatbelt-self` shares the same sessions through relative
links, so moving the project folder keeps them, and it may run beside one container setup; a second
Seatbelt setup is refused the same way. `seatbelt-yolo-account` keeps its own home for now.
 The mise store is yolo's own: your host's mise installation is never mounted, so
neither side can break the other's tools.

The rest of the jail's home is rebuilt at every start from your config and packs: agent settings
files, skills, house rules, blocked-tool scripts and the shell profile. Edits to those do not
survive unless they are recorded; see [Settings Across Agents](agent-settings.md).

A folder the jail should keep that is not listed here, such as `~/.bun`, can be made writable and
kept per project with `writable_home_dirs`.

## See and reclaim disk

```bash
yolo stores          # every store yolo keeps: its size, how fast it grows, and what reclaims it
yolo prune           # what yolo would reclaim: old images, stale jails, caches, unused tools; deletes nothing
yolo prune --apply   # reclaim it
```

`yolo stores` never deletes anything. Its last column says who reclaims each store: `yolo` means
yolo does, `human` means you decide, and `not yolo's` means the bytes are another tool's. Container
images that have lost their name are always yours to remove, with `podman image prune`, because yolo
cannot tell they were ever its own.

yolo also reclaims most stores by itself, at most once a day each, after a jail starts, and
runs an hourly user-level maintenance scheduler (`launchd` on macOS, `systemd --user` on Linux)
when available so capture-store cleanup continues even between launches. Routine maintenance stays
quiet; `yolo stores` and `yolo check` report candidate, protected, pinned, unknown, and deferred
bytes, backlog age, and scheduler health (`active`, `opted-out`, or `degraded` event/launch-only),
and changing pressure or admission refusals print rate-limited notices with a next step. Set
`store_maintenance = false` in your user config (`~/.config/yolo-jail/config.toml`) to opt out of
scheduled maintenance without erasing pending state, or `YOLO_NO_AUTO_IMAGE_REAP=1` for a single
launch.

To keep a specific captured program key permanently across automatic cleanup, pin it explicitly:

```bash
yolo capture pin <key>       # protect an exact capture key from automatic eviction
yolo capture pins            # list durable pins (add --all to include unpinned keys)
yolo capture unpin <key>     # release a durable pin
```

Nothing ever deletes a home that `yolo --fresh-home` started a jail on. `yolo stores` lists each
one, under `<project>/.yolo/setups/<setup>/home.fresh-<stamp>`, with its size and the `rm -r` that
deletes it once you no longer need what the session there found.

Two kinds of files yolo will not remove without asking, because getting them back means
downloading them again: shared build-cache files older than 30 days (never a login token or a lock
file, whatever its age), and mise tool versions that no jail on the machine has used for 30 days. A launch in a terminal offers them once there is at least
a gigabyte to reclaim. Answering "yes" removes them and makes that cleanup automatic from then on,
and "never" stops the asking.

Each jail records which tool versions it uses, and yolo keeps a version any jail used in the last
30 days, whichever project it was in. Because it judges from those records, the first tool versions
are offered 30 days after you upgrade. On a Mac yolo does not clean up tool versions yet: the store
lives inside the VM, or with the yolo account used by a Seatbelt setup.

On a Seatbelt setup, a launch reclaims old loophole state by itself, and makes the same offer to clear
the shared build cache, which container jails on the same Mac fill. The container stores are left
to a container launch or `YOLO_SETUP=apple-container-self yolo prune --apply`, and nothing reclaims the
yolo account's own caches yet; `yolo stores` lists them.

On `apple-container-self` each project keeps its own disk for mise's tools, so two projects' jails can
run at once, and a project's first jail downloads its tools again. `yolo stores` lists each disk
with its project and size, and `yolo prune --apply` removes the disk of a project whose folder is
gone. `yolo prune` does not see stopped Apple Container jails; list them with `container ls --all`
and remove one with `container rm <name>`.

## Host Backups and Cache Tags

yolo automatically writes a standard `CACHEDIR.TAG` marker (`Signature: 8a477f597d28d172789f06886806bc55`,
per [bford.info/cachedir](https://bford.info/cachedir/)) inside regeneratable directories it creates or
finds under `<project>/.yolo/setups/<setup>/home/` — including `local/share/yolo-jail`, `local/lib`,
`npm-global`, `go/pkg`, `venv-shadows`, `cache`, `local/share/pnpm`, `local/share/uv`, and
`local/share/Trash`. Backup tools configured with `--exclude-caches` (such as `restic`, `borg`,
`tar`, or `kopia`) skip those directories automatically while still backing up agent sessions
(`unified-home/`), shell history, and logins.

For regeneratable caches or scratch downloads placed inside `<project>/.yolo/durable/`
(`$YOLO_DURABLE_DIR`), create either a `CACHEDIR.TAG` file (starting with
`Signature: 8a477f597d28d172789f06886806bc55`) or an empty `.nobackup` file inside that cache
subdirectory so host backups can exclude caches without excluding irreplaceable durable artifacts.

## Timezone

The jail uses your host's timezone, so `date` and log timestamps match. yolo takes it from `$TZ` if
you set one, then from `/etc/timezone`, then from where `/etc/localtime` points, and falls back to
UTC. To override it for one launch, export `TZ` before running `yolo`.

## Relocating a Cache Subdir to Other Storage

Every jail shares one cache folder, `~/.local/share/yolo-jail/cache`, mounted read-write at `~/.cache`
inside the jail. It lives on the same disk as your home, and some of its subfolders, such as model
downloads, get very large. `cache_relocations` puts one subfolder on a different disk instead:

```toml
# ~/.config/yolo-jail/config.toml — user scope ONLY, never yolo-jail.toml
[cache_relocations]
# cache subdir name = absolute host path
huggingface = "/data/relocated/yolo-jail/cache/huggingface"
```

That mounts the target read-write at `/home/agent/.cache/huggingface`, nested inside the usual cache mount. Inside the jail it is an ordinary writable directory — `HF_HOME` and every other tool's cache path stay exactly as they are.

Two constraints worth knowing before you plan a move:

- **User config only.** A project config is editable from inside the jail, so it must not be able to
  hand out a writable host folder. `yolo check` refuses the key in `yolo-jail.toml`.
- **Podman and the Seatbelt setups.** Apple Container skips the relocation with a warning. In the
  Seatbelt setups only `~/.cache` moves (a tool caching under `~/Library/Caches` stays put), and a
  symlink you make yourself is no workaround on either: yolo's own relocation is what opens the
  target to the sandbox; not yet tried on a Mac. See [macOS](macos.md).

The target's **parent** must already exist; yolo creates only the last folder. That way a typo such as `/data/relcoated/…` fails instead of quietly creating an empty folder on your main disk.

### When it's worth it

Relocate caches that are **large, cold, and write-once/read-sequential** — nothing about them wants to be on NVMe:

| Subdir | Relocate? | Why |
|--------|-----------|-----|
| `huggingface` | **Yes** | Model repos, tens of GiB each, downloaded once and then read sequentially |
| `ms-playwright` | **Yes** | Browser bundles, ~400 MiB apiece, written on install and never again |
| `uv`, `pip`, `go-build` | **No** | Touched on every build and latency-sensitive — moving them to a slow disk makes every build slower |

`yolo prune` prints a `cache/ top 5` panel to help you find your largest cache subfolders.

## Selecting the Shared Jail Tool Store (`mise_store`)

On Linux rootless Podman, every container jail shares one tool store mounted at `/mise`
(`MISE_DATA_DIR=/mise`, `RUSTUP_HOME=/mise/rustup`, `CARGO_HOME=/mise/cargo`). By default that
store lives at `~/.local/share/yolo-jail/mise`. To keep it on another disk without touching your
host's own `~/.local/share/mise`, create the target directory once on the mounted filesystem and
point user-scope `mise_store` at it:

```sh
mkdir -p /mnt/nvme2/yolo-mise
yolo config set --user mise_store /mnt/nvme2/yolo-mise
```

To return to the default store later:

```sh
yolo config unset --user mise_store
```

Key guarantees and rules:

- **User config only, Linux rootless Podman only.** `mise_store` is refused in workspace or pack
  config, and refused on rootful Linux Podman, macOS Podman Machine, Apple Container, Seatbelt
  setups, and `yolo host`. Nested jails keep `/mise` and sealed builds keep their private
  per-workspace `/mise`.
- **Fail-closed mount verification.** Yolo never auto-creates a missing `mise_store` directory. On
  the first host launch it pins the target's Linux mountpoint, filesystem type
  (`/proc/self/mountinfo`), and a `<store>/.yolo-mise-store` marker into
  `~/.local/share/yolo-jail/mise-store-identity.json`. If the drive is later unmounted or replaced,
  launches and `yolo check` refuse instead of writing onto an offline mountpoint. If you
  intentionally reformatted or replaced the drive, remove
  `~/.local/share/yolo-jail/mise-store-identity.json` and run `yolo check`.
- **No automatic migration; live cutover guard.** Setting `mise_store` never copies or deletes the
  old store. To move an existing store, stop all running jails (`yolo stop`), copy the directory
  preserving hardlinks and `.yolo-use` records, set `mise_store`, verify a fresh launch, and remove
  the old directory separately. Fresh launches refuse while any running `yolo-*` container still
  mounts a different `/mise` source (`yolo attach` keeps the live mount and warns).
- **Inventory and pruning.** `yolo stores` reports the external store in its own section with
  version pruning (`PruneUnusedMiseVersions`) and marks any leftover `~/.local/share/yolo-jail/mise`
  as inactive legacy data. `yolo prune --dedup-global` excludes the external store (and inactive
  default `mise/`) and reclaims external tool versions via version pruning instead.

### Migrating an existing cache

Setting the key on a fresh machine needs nothing else. Moving a cache that already has bytes in it is a manual copy for now — do it in this order:

1. **Stop every jail first.** `yolo ps` lists what is running; exit each session, or run `yolo stop` in each project. A running jail keeps the old folder mounted whatever you change, so once step 7 deletes it, the agent inside would see its cache vanish mid-session.

2. **Create the target's parent** (yolo creates the final component itself):

   ```bash
   mkdir -p /data/relocated/yolo-jail/cache
   ```

3. **Copy the bytes.**

   ```bash
   rsync -aH --info=progress2 \
     ~/.local/share/yolo-jail/cache/huggingface/ \
     /data/relocated/yolo-jail/cache/huggingface/
   ```

   `-a` is the load-bearing flag. `huggingface_hub` stores each file once under `blobs/<etag>` and points at it from `snapshots/<rev>/<file>` with a *relative* symlink; `-a` implies `-l`, so the links are copied as links and their targets stay valid at the new location. `-H` is cheap insurance for subdirs that use hard links (an HF cache uses none). What you must **not** add is `-L`/`--copy-links` — nor reach for `cp -aL`, `tar -h`, or a file manager that dereferences — since that writes a full copy behind every snapshot link, roughly doubling the transfer and more when several revisions of a repo are cached. That refills the disk you are trying to empty.

4. **Verify** before you delete anything. A second `rsync` in dry-run mode should have nothing left to do:

   ```bash
   du -sh ~/.local/share/yolo-jail/cache/huggingface /data/relocated/yolo-jail/cache/huggingface
   rsync -aHn --itemize-changes \
     ~/.local/share/yolo-jail/cache/huggingface/ \
     /data/relocated/yolo-jail/cache/huggingface/
   ```

5. **Set the config** in `~/.config/yolo-jail/config.toml` as shown above, then `yolo check` — it validates the key's scope, the subdir names, and that each target's parent exists.

6. **Restart your jails** and confirm from inside one that `~/.cache/huggingface` still has the models and is writable.

7. **Reclaim the space.** Only now delete the original: `rm -rf ~/.local/share/yolo-jail/cache/huggingface`. yolo recreates it as an empty stub mountpoint on the next start.

### Symlinking a cache subdir does not work

It is tempting to skip all of the above and just `ln -s /data/… ~/.local/share/yolo-jail/cache/huggingface`. It does not work, and it fails confusingly.

The whole cache directory is bind-mounted into the container as one unit, and podman resolves the **source path** of that mount — not the symlinks inside it. The container therefore gets a symlink pointing at `/data/…`, a path that does not exist in the container's mount namespace. Every in-jail download then fails on a dangling path, while the same symlink resolves perfectly when you `ls` it on the host.

The one exception is `cache/images`, which only the host reads, so symlinking it is safe. Nothing else in the cache is.

### Relocating `.yolo`

You cannot relocate `<project>/.yolo` (or its per-setup home directories) with a symbolic link. Because a jail can write `/workspace/.yolo`, yolo cannot tell a symlink you created from one a jail left behind, so it refuses to launch with no override.

For large downloads and build caches, use `cache_relocations` above instead of moving `.yolo`. If you still want `<project>/.yolo` itself on another disk on Linux, use a bind mount (`sudo mount --bind /other-disk/project-yolo /path/to/project/.yolo` or an `/etc/fstab` entry): a mountpoint appears as a regular directory rather than a symlink, so yolo accepts it. macOS has no built-in bind mount, so relocating `.yolo` itself is not supported there short of moving the project directory.

