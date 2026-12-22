#!/opt/homebrew/bin/bash
# W-GSS1 step 2 on Apple Container: a held session signals readiness on its stdout and waits on its
# stdin; the host drops the owned HOME's mirrors/payload cache, takes the origin offline, attaches,
# then releases the session and checks liveness.
set -u
B=$1; export YOLO_SETUP=apple-container-self
source /Users/Shared/yolo/evidence/2026-12-22/gss/scripts/env.sh
unset YOLO_JAIL
C=$HOME/.local/share/yolo-jail/packs
rm -f $B/rel; mkfifo $B/rel; exec 3<>$B/rel
coproc HELD { $Y -- sh -c 'echo READY-HELD; read x; echo held-session-released' <&3 2>$B/hold.err; }
HP=$HELD_PID
while IFS= read -r -t 900 line <&"${HELD[0]}"; do echo "held> $line" >> $B/hold.out; [ "$line" = READY-HELD ] && break; done
[ "${line:-}" = READY-HELD ] || { echo "readiness never arrived"; tail -5 $B/hold.err; exit 1; }
echo "readiness: READY-HELD; held producer pid $HP alive: $(kill -0 $HP 2>/dev/null && echo yes || echo no)"
echo "## jail"; container list | awk 'NR>1 && $1 ~ /^yolo-/ && $1 != "yolo-ac-builder" {print $1, $4}'
echo "## before removal"; ls $C
chmod -R u+w $C/mirrors $C/skill-payloads; rm -rf $C/mirrors $C/skill-payloads
mv $B/origin $B/origin.offline
echo "## after removal"; ls $C
echo "## attach"
$Y -- sh /workspace/probe.sh > $B/attach.log 2>&1 </dev/null; echo "attach rc=$?"
grep -E "^HOME=|^payload|^sibling|^scripts-link" $B/attach.log
grep -iE "attach|already running|joining|Refusing" $B/attach.log | head -4 | cut -c1-200
echo "## caches after attach"; ls $C; [ -e $C/mirrors ] || echo "mirrors: not recreated"; [ -e $C/skill-payloads ] || echo "skill-payloads: not recreated"
echo "## release"; echo go >&3
while IFS= read -r -t 120 line <&"${HELD[0]}"; do echo "held> $line" >> $B/hold.out; done
wait $HP; echo "held launcher rc=$?"; grep -c held-session-released $B/hold.out
mv $B/origin.offline $B/origin
echo "## stop"; $Y stop 2>&1 | grep -vi podman | tail -2
echo "## liveness"; container list | awk 'NR>1 && $1 ~ /^yolo-/ && $1 != "yolo-ac-builder" {print $1, $4}'; echo "(end of jail list)"
echo "## capture/install markers"; ls -A $HOME/.local/share/yolo-jail/captures 2>/dev/null | wc -l
