#!/bin/bash
# W-UH8: a container and a guest write at once; a second guest is refused.
# Deviation from the witness text: loops run 30 x 2 s (not 5) so the writers overlap,
# since each launch takes 80-90 s on this Mac. Starts are gated on file events, not timers.
E=/Users/Shared/yolo/evidence/2026-12-16/v023
W=/Users/Shared/yolo/uh-v023
U=$W/.yolo/unified-home/.claude/projects
cd "$W" || exit 1
export YOLO_ALLOW_MISSING_PROGRAMS=1
rm -f "$U/c.jsonl" "$U/g.jsonl"

waitfor() { # file pattern pid-of-writer
  while ! grep -q "$2" "$1" 2>/dev/null; do
    kill -0 "$3" 2>/dev/null || { echo "writer $3 exited before $2 appeared in $1"; return 1; }
    perl -e 'select(undef,undef,undef,0.5)'
  done
}

for s in podman-self podman-self seatbelt-self seatbelt-self; do
  yolo --setup $s -- true </dev/null > $E/w-uh8-pre-$s.txt 2>&1; echo "pre $s rc=$?"
done

yolo --setup podman-self -- sh -c 'for i in $(seq 1 30); do echo c$i >> ~/.claude/projects/c.jsonl; sleep 2; done' </dev/null > $E/w-uh8-t1.txt 2>&1 &
T1=$!
waitfor "$U/c.jsonl" '^c1$' $T1 || exit 1
echo "t1 writing at $(date +%T)"

yolo --setup seatbelt-self -- sh -c 'for i in $(seq 1 30); do echo g$i >> ~/.claude/projects/g.jsonl; sleep 2; done' </dev/null > $E/w-uh8-t2.txt 2>&1 &
T2=$!
waitfor "$U/g.jsonl" '^g1$' $T2 || exit 1
echo "t2 writing at $(date +%T); t1 last line: $(tail -1 $U/c.jsonl)"

yolo --setup seatbelt-yolo-account -- true </dev/null > $E/w-uh8-t3.txt 2>&1
echo "t3 rc=$? at $(date +%T); t2 alive: $(kill -0 $T2 2>/dev/null && echo yes || echo no)"

wait $T1; echo "t1 rc=$?"
wait $T2; echo "t2 rc=$?"
echo "== cat"
cat "$U/c.jsonl" "$U/g.jsonl"
echo "== counts"; wc -l "$U/c.jsonl" "$U/g.jsonl"
echo "== stray"; grep -l '^g' "$U/c.jsonl"; grep -l '^c' "$U/g.jsonl"; /usr/bin/find .yolo/setups -name 'c.jsonl' -o -name 'g.jsonl' | grep -v unified
