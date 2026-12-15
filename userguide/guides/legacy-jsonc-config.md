# Older JSONC Configs

yolo's config is TOML. Files written in the older JSONC format (JSON with comments) are still
read, so a project you have not converted keeps working. This page is for those files. Every other
page shows TOML only.

## Files still read

| Old file | TOML file that replaces it |
|---|---|
| `~/.config/yolo-jail/config.jsonc` (or `config.json`) | `~/.config/yolo-jail/config.toml` |
| `yolo-jail.jsonc` (or `yolo-jail.json`) | `yolo-jail.toml` |
| `yolo-jail.local.jsonc` (or `yolo-jail.local.json`) | `yolo-jail.local.toml` |
| a pack's `pack.json` | `pack.toml` |
| a loophole's `manifest.jsonc` | `loophole.toml` |

Keep one format per scope. A TOML file beside an old file for the same role is refused, not
merged. If a `.jsonc` file and a `.json` file of the same name both exist, yolo reads the `.jsonc`
file and ignores the other.

## Convert them

Run this in a project, or on the host for your user config as well:

```bash
yolo config migrate
```

It rewrites the old files as TOML, checks that the result means exactly what the old files did, and
writes nothing otherwise. Each original is kept as `<name>.pre-migrate` (under `.yolo/pre-migrate/` for
workspace files, beside the original for user files). Add `--dry-run` to see
what it would do. In a jail it converts only the project's files.

To convert a pack you wrote, or a loophole's manifest, run:

```bash
yolo pack migrate <dir>
```

Convert only once every machine that shares the files runs a yolo that reads TOML. An older yolo
finds no `config.jsonc` and starts with no packs.

A launch that finds an old file offers the conversion. Setting `"convert_later": true` in your old
user file stops that offer.

A file you pass with `--user-layer` is not part of your config, so the plain command leaves it
alone. Name it to convert it, as in `yolo config migrate ~/work.jsonc`, which writes `~/work.toml`
beside it.

## Renamed keys

| Old key | TOML spelling |
|---|---|
| `packages` | `install.nix` |
| `mise_tools` | `install.mise` |
| `gpu` | `machine.gpu` |
| `resources` | `machine.resources` |
| `network.ports` (`HOST:JAIL`) | `machine.ports`, as `{ host = 3000, jail = 3000 }` |
| `network.forward_host_ports` (`JAIL:HOST`) | `machine.forward`, as `{ jail = 5432, host = 5432 }` |
| `env_sources` | `env.sources` |
| `brokered` | `allow.<source>` in your config, `requests.<source>` in a project's |
| `profile` | `active_provider` |
| `profiles` | `providers.<provider>.variants.<name>` |
| `loopholes` | `allow.<pack>` |

A null value in an old file removed what a lower file set. TOML has no null, so the conversion
writes an empty list for a list, and `"off"` for one server, tool or mise entry.

`yolo config-ref` ends with a section that lists every old spelling, and `yolo config why <key>`
names the file that set a key.
