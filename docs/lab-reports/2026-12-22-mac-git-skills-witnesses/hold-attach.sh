#!/bin/bash
# W-GSS step 2: hold a session, drop the owned HOME's mirrors/payload cache, take the origin
# offline, attach, then release, stop, and check liveness. Usage: hold-attach.sh <base> <setup> <probe-path-in-jail>
set -u
B=$1; export YOLO_SETUP=$2; PROBE=$3
S=/Users/Shared/yolo/evidence/2026-12-22/gss/scripts
source $S/env.sh
W=$B/workspace; rm -f $W/ready $W/release; mkfifo $W/ready $W/release
C=$HOME/.local/share/yolo-jail/packs
echo "## hold: launching"
$Y -- sh -c "echo ready > $4/ready; cat $4/release >/dev/null; echo held-session-released" > $B/hold.log 2>&1 &
LP=$!
perl -e 'alarm 600; open F, "<", $ARGV[0] or die; $l=<F>; print "readiness: $l"' $W/ready || { echo "readiness never arrived"; kill $LP; exit 1; }
kill -0 $LP && echo "producer (launcher pid $LP) still running after readiness"
echo "## before removal"; ls $C
chmod -R u+w $C/mirrors $C/skill-payloads; rm -rf $C/mirrors $C/skill-payloads
mv $B/origin $B/origin.offline
echo "## after removal"; ls $C
echo "## attach"
$Y -- sh $PROBE > $B/attach.log 2>&1; echo "attach rc=$?"
sed -n '/bootstrap ok\|^YOLO_PACK_ROOT\|^payload\|^sibling\|scripts-link/p' $B/attach.log | grep -v bootstrap
grep -iE "attach|already running|joined" $B/attach.log | head -3
echo "## caches after attach"; ls $C; [ -e $C/mirrors ] || echo "mirrors: not recreated"; [ -e $C/skill-payloads ] || echo "skill-payloads: not recreated"
echo "## release"
echo go > $W/release; wait $LP; echo "held launcher rc=$?"; tail -2 $B/hold.log
mv $B/origin.offline $B/origin
echo "## stop"; $Y stop 2>&1 | tail -3
echo "## liveness"; $Y ps 2>&1 | tail -5
