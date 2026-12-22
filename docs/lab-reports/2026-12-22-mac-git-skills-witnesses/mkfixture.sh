#!/bin/bash
# Build the W-GSS synthetic fixture (docs/plans/git-skills-aws-verification.md) at a fresh base.
set -eu
B=$1
[ -e "$B" ] && { echo "refusing: $B exists" >&2; exit 1; }
G=/usr/bin/git
mkdir -p "$B"; cd "$B"
mkdir home workspace origin selected
mkdir -p origin/skills/chosen/scripts origin/skills/hidden origin/shared
printf 'payload-v1\n' > origin/VERSION
printf 'sibling-v1\n' > origin/shared/data
printf '%s\n' '---' 'name: chosen' '---' 'Synthetic chosen skill.' > origin/skills/chosen/SKILL.md
printf 'Hidden marker.\n' > origin/skills/hidden/SKILL.md
printf 'Fixture license.\n' > origin/LICENSE
cat > origin/skills/chosen/scripts/probe.sh <<'SH'
#!/bin/sh
set -eu
here=$(dirname "$0")
cat "$here/../../../VERSION" "$here/../../../shared/data"
SH
chmod +x origin/skills/chosen/scripts/probe.sh
$G -C origin init -q -b main
$G -C origin -c user.name=Fixture -c user.email=fixture@example.invalid add .
$G -C origin -c user.name=Fixture -c user.email=fixture@example.invalid commit -qm fixture
cat > selected/pack.toml <<TOML
[[skills]]
source = "git+file://$B/origin//skills/chosen?ref=main"
as = "probe"
[[skills]]
agent = "fixture"
into = ".fixture/skills"
TOML
mkdir -p home/.config/yolo-jail
cat > home/.config/yolo-jail/config.toml <<TOML
packs = ["fixture/selected"]
update_check = false
[pack_sources]
fixture = {path = "$B", bare = true}
[agent_updates]
"*" = false
TOML
echo "fixture ready at $B"
