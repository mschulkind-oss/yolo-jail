# macOS

yolo runs on macOS as well as on Linux. [Getting Started](../getting-started.md#quick-install) has
the install steps for every Mac setup; this page explains the choices behind them, what each setup
can and cannot do, and how to fix the problems specific to a Mac.

A Mac cannot run a Linux container directly, so every container setup runs a small Linux
**virtual machine** (VM) for you. On an Apple silicon Mac that VM runs ARM Linux natively, with no
emulation. The only time emulation appears is when you pull an image that exists for Intel Linux
only, such as some database images; that is a property of the image, not of yolo.

The current macOS default is `apple-container-self` on Apple silicon with macOS 26 or later.
`podman-self` is available when Podman is installed, including on Intel Macs and older macOS.
`seatbelt-self` runs directly on macOS under deny-by-default Seatbelt rules; it is a selectable
setup, not the current default. `seatbelt-yolo-account` uses those rules as the separate yolo
account, which you create once with `yolo yolo-account create` (the account is named `_yolojail`).

## Choosing a setup

| Setup | What it is | Choose it when |
|---|---|---|
| `apple-container-self` (default) | Each container runs in its own small Linux VM | You have Apple silicon and macOS 26 or later |
| `podman-self` | Containers run inside one Linux VM, the Podman Machine | You have an Intel Mac, older macOS, or need a feature Apple Container lacks |
| `seatbelt-self` | A Mac process under yolo's deny-by-default Seatbelt rules, as you | You want no Linux VM and accept the features Seatbelt supports |
| `seatbelt-yolo-account` | Seatbelt as the separate yolo account | You want the agent not to run as your account; create the account once |
| `host-self` | No confinement | Only with `yolo host`, which keeps agent permission prompts on |

To choose for one launch, pass a setup name. `yolo setup list` shows available setups; a setup
whose technology is not installed refuses rather than silently picking another. The ordinary
launch defaults to Apple Container on macOS and never falls back to `yolo host`.

```bash
yolo setup list
yolo --setup podman-self -- claude
YOLO_SETUP=seatbelt-self yolo -- claude
yolo config set setup seatbelt-self --user   # lasting user-wide default
```

A project config cannot choose a setup or define one: those are user-scope choices. `yolo setup
new <name> --from <setup>` copies a setup into your user config, and `yolo setup show <name>` shows
its `confinement` and `run_as` fields. See [Where Agents Run](confinement.md#choosing-a-setup).

[Settings per setup](../reference/settings-per-setup.md#what-works-in-each-setup) compares all
setups feature by feature.

### How they compare on speed

A **fresh start** is a `yolo` in a project with no jail running. A second terminal in the same
project instead **joins** the jail already running, where the setup can.

Measured on one Apple silicon Mac in October 2026, each setup against the same Mac doing the same
work outside any jail. The Mac was an M1 Max on macOS 26.5 running CrowdStrike Falcon, a corporate
security tool that may slow the Mac's own file work and program starts but not the work inside a
VM, so a Mac without it may show different ratios.

| | Apple Container | `Seatbelt` |
|---|---|---|
| A fresh start | about 7 s, with install recording off (see below) | about 5.5 s |
| A second terminal in the same project | about 2 s: it joins the running jail | another fresh start, which joins the host services the first one started |
| Work on the project's files: `git status`, searching, `npm ci` | 3 to 5 times slower than on the Mac | as fast as on the Mac |
| One-thread CPU work | as fast as on the Mac | as fast as on the Mac |
| A parallel build | half your cores by default, and about 16% slower on the same number of cores | every core, as fast as on the Mac |
| Starting programs | about 7 times faster than on the Mac, and a program built moments ago starts at once | as on the Mac: a program built moments ago takes about 0.4 s to start the first time |
| Memory the jail used | held until the jail stops | given back once a program frees it |

So `Seatbelt` is faster for work on many project files and gives memory back, and Apple
Container is faster at starting programs and at opening another terminal.

Apple Container's two start figures were measured with install recording switched off
(`YOLO_NO_AUTO_CAPTURE=1`), the step that records an agent's install once per machine. With it on,
Apple Container in yolo 0.11.1 re-runs the claude, codex and agy installers at every start and
every second terminal: about a minute more per start and 14 s per second terminal with all three
selected. A fix is planned for the next release and has not been measured on a Mac yet; until
then, `YOLO_NO_AUTO_CAPTURE=1` avoids the extra time. Podman has not been measured this way yet.
Every figure and its source are in
[the macOS direction](https://github.com/mschulkind-oss/yolo-jail/blob/main/docs/reference/macos-no-vm-direction.md#what-each-macos-path-costs-measured).

## Apple Container

[Apple Container](https://github.com/apple/container) runs each jail in its own lightweight VM,
with its own memory and CPU limits. It needs an Apple silicon Mac on macOS 26 or later, and yolo
needs `container` 1.1.0 or later for read-only folders. Install it with `brew install container`,
then `container system start`, which offers to install a Linux kernel the first time; the full
steps are in [Getting Started](../getting-started.md#macos-apple-container-recommended).

yolo builds the image Apple Container loads by itself; nothing else needs installing.

### Apple Container (`apple-container-self`) — what it does not do

Apple Container is younger than Podman, and several features do not work there yet. Most of them
are announced when a jail starts; the ones that are not are marked **silent**.

**Host services.** A jail on Apple Container cannot connect back to the Mac, so none of yolo's
[loopholes](loopholes.md) work. In practice:

- Two jails sharing one Claude login can log each other out, because the service that takes Claude's
  refreshes one at a time cannot be reached. Claude still logs in and works.
- `codex`, `pi` and `opencode` cannot use a ChatGPT subscription login; they print
  `OpenAI login is required.` Use an API key instead. Claude's `codex` profile needs the same
  login, so it does not work there either.
- AWS Bedrock through `aws-auth`, serial devices and your own host services are skipped, one line
  each at launch.

**Networking.**

- `machine.ports` works for a server bound to `0.0.0.0` in the jail, measured once on a Mac. Open
  `127.0.0.1:3000` on the Mac rather than `localhost:3000`, since the port listens on IPv4 only. If
  a connection is accepted and returns nothing, look under System Settings → Privacy & Security →
  Local Network for Apple Container's helper programs, or connect to the jail's own address, which
  `container ls` shows.
- `machine.forward` stops the launch. Leave it unset on Apple Container.
- `network.mode = "host"` is not supported; leave the key unset.
- The jail has outbound internet. On macOS 15 there are two network faults, fixed below in
  [No outbound internet](#apple-container-no-outbound-internet-macos-15).

**Stopping jails.** `yolo stop` in a project stops its jail. `yolo prune` does not see stopped
Apple Container jails, so remove those with Apple's own commands:

```bash
container ls --all           # stopped jails too
container rm <name>
```

**Limits and storage.**

- With no `resources` setting, a jail still gets a cap: about half your memory (at least 4 GB) and
  half your cores (at least 2). `resources.cpus` must be a whole number here; `1.5` stops the launch.
- There is no process-count limit (**silent**).
- `/tmp` and the other scratch folders are always held in memory, whatever `ephemeral_storage` says
  (**silent**), so a build that writes large temporary files counts against the memory cap.
- `cache_relocations` is skipped with a warning.

**Folders from your Mac.** Read-only `mounts`, `workspace_readonly` and folder sources in
`host_files` need Apple Container 1.1.0 or later (`container --version`); below that each is skipped
with a warning rather than made writable. A read-write `mounts` entry works on any version.

**Not available:** USB devices, GPUs, `/dev/kvm`, containers inside the jail, and `nix` inside the
jail.

## Podman on a Mac

[Podman](https://podman.io/) runs every jail inside one Linux VM, the **Podman Machine**. It
supports the most of yolo's features on a Mac, and it is the runtime to use on an Intel Mac or on
macOS before 26. Install it and create the machine as in
[Getting Started](../getting-started.md#macos-podman).

**The shared folders matter.** A jail can use only a Mac folder the Podman Machine shares. Each
`-v` on `podman machine init` names one, and the list replaces Podman's defaults (`/Users`,
`/private`, `/var/folders`) rather than adding to them, which is why the command in Getting Started
repeats them. A Homebrew install of yolo also needs Homebrew's `Cellar` folder shared, because the
programs yolo hands to each jail live there. The list is fixed when the machine is created; to
change it, run `podman machine rm` and create the machine again. Check a folder with
`podman machine ssh -- test -d <folder> && echo shared`. yolo reads the machine's list too: a
launch that would use a folder the machine does not share stops before the jail starts, and names
the folder and the `podman machine init` command that adds it. `yolo check` reports whether your
project and yolo's own files are shared.

**The machine does not start by itself.** It keeps its settings across restarts; run
`podman machine start` when yolo says the runtime is not running.

**Its size is every jail's ceiling.** A `resources` limit larger than the machine is quietly
reduced to what the machine has. Check the machine with `podman machine inspect`, and resize it
with `podman machine stop`, then `podman machine set --memory 8192 --cpus 4`.

**What differs from Podman on Linux:**

- Loopholes reach the Mac through the machine, at `host.containers.internal`. That connection is
  tested nightly, but the services themselves have not all been run end to end on a Mac.
- A dev server published with `machine.ports` must listen on `0.0.0.0`, not `127.0.0.1`, inside
  the jail.
- USB devices, GPUs, `/dev/kvm` and `nix` inside the jail are not available.
- `resources.io`, the disk-priority setting, has no effect, and the launch says so.
- The first launch copies the jail image into the machine, which can take many minutes.

### Developing on a checkout with Podman

For work on yolo itself, run the checkout's matched development launcher rather than asking the
installed command to select a different flake. From the checkout:

```bash
just dev -- bash
```

To use a PATH command, run `just deploy-dev yolo-dev` in the checkout (or plain `just deploy-dev` to
make `yolo` itself the dev command; `just deploy` switches back). It links `scripts/dev-wrapper.sh`
under that name. The wrapper builds from the link's checkout, preserves your current directory as
the jail workspace, and execs the matched launcher by absolute path. The development bundle lives
under your home directory, so default Podman Machine setup does not need to share `/nix` for these
helpers. The regular image build still uses Nix as usual.

`YOLO_REPO_ROOT` no longer selects a launch source. Remove an old export from your shell profile.
If a PATH alias has a dangling or cyclic symlink, the operating system rejects it before the wrapper
starts. If the alias is in Go's bin directory, run `just deploy-dev <name>` again; otherwise replace it with
`ln -sfn /absolute/path/to/yolo-jail/scripts/dev-wrapper.sh /path/to/yolo-dev`, substituting your
checkout and alias paths.

<a id="the-macos-user-backend"></a>

## Seatbelt setups

`seatbelt-self` runs the agent on macOS as you, inside Apple's built-in Seatbelt sandbox. It does
not need a container runtime, virtual machine or Linux image. `seatbelt-yolo-account` applies the
same deny-by-default rules while running as the separate yolo account. Create that account once
from your normal admin account, without `sudo`:

```bash
yolo yolo-account create
```

The account-management commands are `yolo yolo-account create`, `remove`, `share` and `unshare`.
The `seatbelt-yolo-account` setup needs the account; the `seatbelt-self` setup does not. Run
`yolo setup list` to see which setups are available on this Mac and which is selected.

`seatbelt-self` shares your agent sessions with the project's container setups through links in
the project's `.yolo/unified-home/`, and may run beside one container setup; a second Seatbelt
setup of the same project is refused with the `yolo stop --setup <name>` that frees it.
`seatbelt-yolo-account` keeps a private home for now, and says so at launch.

The `setup` key and `[setups.<name>]` tables belong in your user config only. For example, to make
Seatbelt-as-you the default for your launches, run:

```bash
yolo config set setup seatbelt-self --user
```

Or choose it just once with `yolo --setup seatbelt-self -- claude`. The environment variable
`YOLO_SETUP=seatbelt-self` makes the same choice for commands launched from that shell. No project
config may choose the setup or define one. The project home is currently shared at `.yolo/home`.

`yolo check` checks the local prerequisites, and `yolo --setup seatbelt-self --dry-run` prints the
launch plan without running the agent. Seatbelt has the Mac's network stack; it does not provide a
separate loopback. See [networking](networking.md) and [settings per setup](../reference/settings-per-setup.md)
for limitations before switching from a container.

**Company certificates.** If IT installed a certificate authority in your Mac's System keychain,
for example for a proxy that inspects HTTPS, the sandbox trusts it too, and each launch names the
authorities it took. One you trusted only in your own login keychain is trusted too, and so is
every in-date certificate in the bundle your shell's `SSL_CERT_FILE` names, if you set it. When the
agent runs as the separate yolo account, Go programs such as `gh` trust it only if they were
built with Go 1.27 or later; `go version <path to the program>` tells you, and the launch says so. mise,
in that mode, does not trust it at all: put the authority in the System keychain instead.
To use a bundle of your own instead, put one holding your authority and the public roots in the
project, and in `env_sources` set `SSL_CERT_FILE` to that file, and `NODE_EXTRA_CA_CERTS` too if
you use Node. Setting `SSL_CERT_FILE` is enough for curl, git, Python and the other tools: yolo
points their own variables at the same file.

**Fonts.** Tools in the sandbox that draw text, such as a PDF or chart renderer, find your Mac's
fonts in `/System/Library/Fonts` and `/Library/Fonts`, the fonts macOS downloads on demand, and
any font package in your `install.nix`. A jail running as you also finds the fonts you installed for
yourself in `~/Library/Fonts`. For the separate sandbox user, set `share_host_fonts = true` in
your user config; each launch gives the sandbox a copy of the fonts in `~/Library/Fonts`, refreshed
when they change, and says so. The sandbox user is given no access to your home itself, and the copy
is removed when you turn the setting off. The same
setting shares your fonts, read-only, with a container jail on any host. A project's config cannot
set it.

**Remove it.**

```bash
yolo yolo-account remove                               # removes the yolo account
yolo yolo-account unshare /Users/Shared/yolo/my-project # removes sharing from one project
```

A file you *move* into a project, rather than create there, does not inherit the sharing, and the
next launch stops and names `yolo yolo-account share <dir>`, which repairs it.

### Seatbelt trade-offs

What you gain: no runtime to install, no Linux image to build, a faster fresh start than Apple
Container, native speed on your project's files, and native Mac builds of your `install.nix` packages
([how the setups compare on speed](#how-they-compare-on-speed)).

What you give up:

- **A weaker boundary.** The sandbox confines what the agent can read and write, but there is no VM
  and no separate network: the agent is on your Mac's own network, and a port it opens is open on
  the Mac. A remap in `machine.ports` or `machine.forward` (`{ host = 8000, jail = 3000 }`) is relayed by
  yolo while the command runs, TCP only, and a `machine.ports` remap also publishes whatever else
  listens on the Mac's `127.0.0.1` at that port; `{ host = 8000, jail = 3000, address = "127.0.0.1" }` keeps it on the Mac. Not
  yet tried on a Mac.
- **Named semaphores are the Mac's.** macOS keeps one set of POSIX named semaphores for the whole
  Mac, and the sandbox may use them: Pants and Python's `multiprocessing` lock with them and do
  not run otherwise. A semaphore holds no data, but in a jail running as you, a process that
  knows the name of one of yours can hold or remove it.
- **Soft resource limits.** `resources.memory` stops the session's largest process when the
  session goes over, `resources.cpus` sets common build tools' parallelism, and `resources.io`
  lowers the session's disk priority. None is enforced by the kernel, so a runaway build can still
  slow the whole Mac.
- **Mac tools, not Linux ones.** The agent uses macOS's own `sed`, `grep`, `find` and `tar`, whose
  flags differ from the Linux ones, so a script written for Linux can fail. Without Xcode's command
  line tools (`xcode-select --install`) there is no `cc` or `make`.
- **The Mac's log through the host.** The yolo account cannot read the unified log, so
  `/usr/bin/log` in the sandbox reads nothing. Select the `macos-log` pack and grant the project
  `read` (`yolo request macos-log read`, approved with `yolo config apply`), and `yolo-log show` and
  `yolo-log stream` read it on your Mac for the agent, limited to entries from processes the sandbox runs. If this macOS does not label each entry with its user, `yolo-log show` returns nothing in that default, and `yolo-log stream` while you reproduce a problem is the way in. A `read_all`
  grant (`yolo allow macos-log on_request read_all`, then `yolo request macos-log read_all`) passes
  every `log` argument through unchanged. Not yet
  tried on a Mac. See [the `macos-log` pack](https://github.com/mschulkind-oss/yolo-jail/blob/main/packs/macos-log/README.md).

### Seatbelt (native, no VM) — what it does not do

- **The shared Claude login is not coordinated between sessions.** Host services start on the
  Mac, so the ChatGPT login service and Bedrock through `aws-auth` work: the small helpers the
  agent talks to for them run on the Mac, outside the sandbox, held by one background process per
  project for every session in it, answer only requests that carry the session's token, which any
  program in its sandbox can read, and stop when the project's last session ends. The Claude login's in-jail half needs a container, and
  the launch names it on one `Declined:` line.
- **`mounts` depend on which Seatbelt setup you use.** In `seatbelt-self`, a `mounts` entry or a
  pack's `mount` works for both read-only and read-write folders under `~/`, as well as elsewhere
  on the startup disk (such as `/opt` or `/Users/Shared`), excluding `~/`, its ancestors, and
  `~/.config/yolo-jail` or `~/.local/share/yolo-jail`. In `seatbelt-yolo-account`, a `mounts`
  entry or a pack's `mount` works only from folders outside every home: a read-only folder under
  `/Users/Shared` or elsewhere on the startup disk (such as `/opt`), or a read-write folder under
  `/Users/Shared/yolo`. The agent finds it under `$YOLO_CONTEXT_DIR`, not `/ctx`, as a link to the
  folder itself, so tools that resolve paths show the real path, and in `seatbelt-yolo-account` a
  subfolder the yolo account may not read stays unreadable. Any other folder — including one on
  another disk, in the project, under `/tmp`, or in your home under `seatbelt-yolo-account` — stops
  the launch and says why: move it, mark it optional, or use a container setup for that workspace.
  An optional entry, such as
  `{ host = "~/notes", mode = "ro", optional = true }`, is skipped when undeliverable with one
  `skipped optional mount:` line and the launch goes on; the container setups still mount it.
  This has not yet been tried on a Mac. A pack's `mount` of a single file is copied in at each
  launch instead, and so is a folder in `host_files`, up to 32 MiB (64 MiB across a launch); a
  larger one stops the launch and names the entry.
- **No `per_side_paths`**: a `.venv` or `node_modules` in the project is shared between your Mac and
  the sandbox, and the launch says which. `uv` in the sandbox keeps its own `.venv-macos-user`, so
  your Mac's `.venv` survives it.
- **No `resources.pids_limit`, GPU settings, or USB device entries.** Each is named at launch.
  `resources.memory` and `resources.cpus` work only as far as the launch says: the
  memory check runs every two seconds inside the sandbox, and the CPU number is a default the
  common build tools read, not a cap. A serial device should work: list its `/dev/cu.*` node in
  `devices` (not yet tried on a Mac).
- **`cache_relocations` moves `~/.cache/<subdir>`, and only that.** The sandbox's
  `~/.cache/<subdir>` becomes a link to your folder, which may be on another disk under
  `/Volumes` but not in your home or the project; the launch names it. A folder yolo creates is
  opened to the sandbox as it is created, and one that already holds files needs
  `yolo yolo-account share <folder>` first (the launch says so). A Mac tool that caches under
  `~/Library/Caches`, such as Go's build cache, is not moved. Not yet tried on a Mac.
- **MCP servers**: your own `mcp_servers` work if their commands exist on your Mac. For Chrome
  DevTools, add `"chrome-devtools"` to `packs`: it uses the Chrome or
  Chromium your Mac already has, and `sh ~/.local/share/yolo-chrome-devtools/chrome-devtools-mcp-wrapper --check`
  inside the sandbox says which it found. Not yet tried on a Mac.
- **Language servers**: as on every setup, you bring the server program yourself.

Everything else in your config takes effect at every launch, since each `yolo` starts a fresh
sandbox. Mac GPU programs using Metal should work as they do for any Mac program.

## Building the image on macOS (cache vs. Linux builder)

The jail image is a Linux image, and a Mac cannot build Linux programs itself. Two things make that
a non-event:

1. **yolo's binary cache.** Most of the image comes from Nix's public cache, and the parts built from
   yolo's own source come from yolo's cache, `yolo-jail.cachix.org`, so a Mac downloads them instead
   of building. `yolo check` says "every image path is served from the binary cache" when nothing
   needs building.
2. **A temporary builder.** Anything in neither cache, such as a package you add under `install.nix`,
   is built by a temporary Linux container that yolo starts on your running runtime and removes
   afterwards. You need no VM of your own and no `sudo`; keep the runtime running. `yolo check`
   names any package that must be built this way.

Both need the **Nix daemon to trust your user**: Nix uses a project's own cache, and hands a build
to another machine, only for a trusted user. The recommended Nix install command does this for you;
[Trust your user](../getting-started.md#trust-your-user-required-on-a-mac) has the details.

> [!WARNING]
> **Do not set `extra-platforms = aarch64-linux` in your Nix config.** It tells Nix to run Linux
> programs on the Mac, which fails. `yolo check` warns if it is set.

If you already run your own Linux builder, such as nix-darwin's `linux-builder` or a Linux machine in
`/etc/nix/machines`, Nix uses it and yolo starts no container of its own; `yolo check` shows
"Linux builder configured".

### Nested Nix builds inside the jail (advanced)

On Linux, a jail can run `nix build` through your host's Nix. On a Mac it cannot: your Mac's Nix
store holds Mac programs, and the jail is Linux. This is not planned for now. Instead, add the tool
to `install.nix` and restart the jail, install a language runtime with mise, or use `Seatbelt`, whose
sandbox uses your Mac's own `nix`.

On Podman there is an expert opt-in, for a Podman Machine created with `/nix` shared **and** a Mac
Nix store that really holds the jail's Linux programs, for example because a Linux builder put them
there:

```bash
export YOLO_NIX_HOST_DAEMON=1       # the Podman Machine shares /nix
export YOLO_NIX_HOST_STORE_LINUX=1  # and the store holds the jail's Linux programs
```

> [!WARNING]
> **Set the second variable only if it is true.** The jail's own programs live in its Nix store, and
> this replaces that store with your Mac's. If the Mac's store lacks them, the jail cannot start and
> fails with `exec: "bash": executable file not found`. Apple Container has no such opt-in.

## Stopping a jail and reclaiming space

A jail normally ends when you exit the terminal session that started it. For one left running,
run `yolo stop` from the project folder. On `Seatbelt` it ends every session of the project and
the background process that holds their host services, and removes what one that was killed left
behind; `yolo ps` lists each session that is still running and its project folder. Tried on a Mac:
`yolo ps` lists a live session and `yolo stop` ends it and the host-services process; the cleanup after
a killed one is not yet tried. A `Seatbelt` launch reclaims old loophole state by itself, and offers to clear the
shared build cache that container jails on the same Mac fill once it is large. To reclaim more
disk, use `yolo prune`, a dry run until you add `--apply`; see [Storage](storage.md). On `Seatbelt`, `yolo stores` also
lists what that backend keeps under `/Users/Shared/yolo-staged` and in the yolo account's home,
and anything an older yolo left in `/var/yolo-jail`, and how to remove each one.

## Troubleshooting

Start with `yolo check`. On a Mac it also checks the Nix daemon, whether it trusts you, the Nix
store volume, the runtime, and whether any package must be built from source.

### `yolo check` reports "Nix daemon: connected but user is NOT trusted"

It is only a warning, but fix it before your first launch: an untrusted user cannot use yolo's
binary cache or the temporary builder, so parts of the image cannot be built on a Mac. Add yourself
to the daemon's trusted users and restart it, as in
[Trust your user](../getting-started.md#trust-your-user-required-on-a-mac):

```bash
echo "extra-trusted-users = $(whoami)" | sudo tee -a /etc/nix/nix.conf
sudo launchctl kickstart -k system/org.nixos.nix-daemon
```

The row's note gives the fix for the Nix your Mac runs, with your account name filled in.

### `yolo check` reports "Nix daemon: connection failed"

The Nix daemon did not answer, and the rest of the row is Nix's own error. Restart the daemon:

```bash
sudo launchctl kickstart -k system/org.nixos.nix-daemon
```

Do the same when the row says `store operation timed out` instead, which means the daemon may be
hung. The row's note names the restart for the daemon your Mac runs.

### A build fails or hangs

1. Run `yolo check`. If it says the Nix daemon does not answer,
   [restart the daemon](#yolo-check-reports-nix-daemon-connection-failed).
2. If `yolo check` says a package must be built from source, make sure your runtime is running
   (`container system start` or `podman machine start`) and run `yolo` again.
3. A failed build stops the launch and shows Nix's own error; yolo never falls back to an older
   image.

The first build downloads a lot; later builds reuse what is in your Nix store. Copying the image
into the runtime adds more minutes on a Mac, and a later upgrade copies only what changed.

### Podman Machine won't start

A Mac that is itself a virtual machine, such as a cloud or CI Mac, needs nested virtualization for
the Podman Machine, and not every host offers it. Otherwise, recreate the machine; this deletes it
and every image in it, and the next `yolo` loads the jail image again:

```bash
podman machine stop
podman machine rm
```

Then create and start it with the command in [Getting Started](../getting-started.md#macos-podman).

### Podman: `statfs …: no such file or directory` when a jail starts

The Podman Machine does not share that folder. yolo normally stops before this and names the
folder; you see podman's own error only when yolo could not read the machine's list of shared
folders. Recreate the machine with the shared-folder list in
[Getting Started](../getting-started.md#macos-podman), adding the folder.

### Apple Container: "default kernel not configured for architecture arm64"

Apple Container needs a Linux kernel to boot its VMs. Install the recommended one:

```bash
container system kernel set --recommended
```

### Apple Container: "virtual machine failed to start"

Apple's virtualization framework limits how many folders one VM can share. yolo keeps the jail's
home in a single shared folder to stay under it, but many `mounts` entries can still reach the
limit. Remove some, or use Podman.

### Apple Container: image load fails

Check that the runtime is running (`container system status`) and that the disk has room, then run
`yolo` again. yolo builds its own image copier and needs no image tool on your PATH, so a missing
skopeo is never the cause. On yolo 0.10.0, `yolo check` still warns `No OCI conversion tool for
Apple Container`; ignore it. Later releases no longer check for one.

### Apple Container: no outbound internet (macOS 15)

Apple now supports Apple Container on macOS 26 only; this is for an older install on macOS 15. There,
a jail can start fine and then hang on `npm install` or on the agent's first request: it can reach
the gateway `192.168.64.1` and nothing beyond it. `yolo check` detects both variants below and
prints the fix.

**No forwarding.** macOS 15 fails to route the containers' traffic out. Supply the route yourself,
replacing `en0` with your network interface (`route -n get default | grep interface`):

```bash
sudo sysctl -w net.inet.ip.forwarding=1
echo 'nat on en0 from 192.168.64.0/24 to any -> (en0)' | \
  sudo pfctl -a 'com.apple/yolo-vmnet-nat' -f -
```

Both settings reset at reboot, so run them again after a restart. Upgrading to macOS 26, or using
Podman, fixes it for good.

**Mismatched network.** If a jail cannot reach even `192.168.64.1`, the container network came up
inconsistently. Restart it with `container system stop && container system start`. If it recurs, pin
the network in `~/.config/container/config.toml`, under `[network]`:
`subnet = "192.168.64.1/24"`.

### Loading the image by hand

If a launch cannot load the image and you are working from a clone of yolo's repository, you can
build and load it yourself. There is no `yolo build` command; call Nix directly from the clone:

```bash
nix --extra-experimental-features 'nix-command flakes' build --impure --accept-flake-config .#ociImage .#imageCopier

# Podman:
./result-1/bin/skopeo --insecure-policy copy \
    "nix:$(readlink -f ./result)" "docker-archive:/tmp/jail-image.tar:localhost/yolo-jail:latest"
podman load -i /tmp/jail-image.tar && rm /tmp/jail-image.tar

# Apple Container:
./result-1/bin/skopeo --insecure-policy copy \
    "nix:$(readlink -f ./result)" "oci-archive:/tmp/jail-image.oci:yolo-jail:latest"
container image load -i /tmp/jail-image.oci && rm /tmp/jail-image.oci
```

[Troubleshooting](troubleshooting.md) covers problems common to every platform.
