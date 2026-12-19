#!/bin/sh
# The command line by hand, with the real binary: the same request three
# times, then the map's views. Exit codes: 0 done, 3 the AI must continue.
set -eu
ROOT=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
sh "$ROOT/scripts/build.sh" >/dev/null
BIN=$ROOT/dist/host/scriptmesh
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT INT TERM
export SCRIPTMESH_HOME="$WORK/mesh"
cd "$WORK"
check() { if [ "$1" = "$2" ]; then echo "ok    $3"; else echo "FAIL  $3 ($1 != $2)"; exit 1; fi; }
run_id() { python3 -c 'import json,sys; print(json.load(sys.stdin)["run_id"])'; }

"$BIN" init >/dev/null
for n in 1 2; do
	set +e
	"$BIN" run "make a report" --json >run.json
	code=$?
	set -e
	check "$code" 3 "run $n: the map does not run it alone yet (exit 3)"
	id=$(run_id <run.json)
	"$BIN" exec "$id" -- "echo data > report.txt" >/dev/null
	"$BIN" exec "$id" -- "wc -c report.txt" >/dev/null
	"$BIN" finish "$id" --tokens 500 >/dev/null
done
rm -f report.txt
"$BIN" run "Make a report." >out.txt
check "$?" 0 "run 3: done by ScriptMesh alone (exit 0)"
check "$(grep -c '^\[scriptmesh' out.txt)" 2 "both steps were run from the map"
check "$(test -f report.txt && echo yes)" yes "the scripts really ran"
check "$("$BIN" explain "make a report" | grep -c '\[trusted\]')" 3 "explain shows three trusted edges"
check "$("$BIN" graph | head -1)" "flowchart TD" "graph prints Mermaid"
check "$("$BIN" stats --json | python3 -c 'import json,sys; s=json.load(sys.stdin); print(s["replayed_runs"], s["saved_tokens"])')" "1 500" "stats: one run alone, 500 tokens saved"
check "$("$BIN" stats --json | python3 -c 'import json,sys; s=json.load(sys.stdin); print(s["steps_by_ai"], s["steps_by_scriptmesh"])')" "4 2" "stats: four steps decided by the AI, two run from the map"
set +e
"$BIN" teach "call the api" --trust -- 'curl -H "Authorization: Bearer abc123def456ghi789" https://api.example/v1' >/dev/null 2>err.txt
code=$?
set -e
check "$([ "$code" -ne 0 ] && ! grep -q abc123def456ghi789 err.txt && echo refused)" refused "a script with a secret written into it is not stored"
check "$(stat -c %a "$SCRIPTMESH_HOME/mesh.json" 2>/dev/null || stat -f %Lp "$SCRIPTMESH_HOME/mesh.json")" 600 "the map is readable by its owner only"
"$BIN" teach "say {word}" --trust -- "echo {{word}}" >/dev/null
check "$("$BIN" run "say hello" | grep -c '| hello')" 1 "a taught template runs with a new value"
set +e
"$BIN" run "say x;y" >/dev/null
code=$?
set -e
check "$code" 3 "an unsafe value is not put into a script"
id=$("$BIN" intents | grep 'say {word}' | cut -d' ' -f1)
check "$("$BIN" forget "$id")" forgotten "forget removes an intent"
echo "smoke: all checks passed"
