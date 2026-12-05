#!/bin/bash
EVID="$SCRATCH/replay.log"
A=http://127.0.0.1:3100; J=http://127.0.0.1:3101
ANON=$(sed -n 1p "$SCRATCH/toks.txt"); BAD=$(sed -n 2p "$SCRATCH/toks.txt"); EXP10=$(sed -n 3p "$SCRATCH/toks.txt"); EXP120=$(sed -n 4p "$SCRATCH/toks.txt"); WSIG=$(sed -n 5p "$SCRATCH/toks.txt")
run(){ echo "=== $*" >> "$EVID"; curl -s -i --max-time 10 "$@" >> "$EVID" 2>&1; echo >> "$EVID"; }
echo "## PUT upsert with ?id=eq (fresh ids, known starting state: no id 9901)" > "$EVID"
run -X PUT -H "Content-Type: application/json" -H "Prefer: return=representation,resolution=merge-duplicates" -d '{"id":9901,"name":"et-put"}' "$A/items?id=eq.9901"
run -X PUT -H "Content-Type: application/json" -H "Prefer: resolution=merge-duplicates" -d '{"id":9902,"name":"et-put"}' "$A/items?id=eq.9902"
run -X PUT -H "Content-Type: application/json" -H "Prefer: resolution=merge-duplicates" -d '{"id":9902,"name":"et-put-2"}' "$A/items?id=eq.9902"
run "$A/items?select=id,name&id=in.(9901,9902)"
run -X DELETE "$A/items?id=in.(9901,9902)"
echo "## tx=rollback under default db-tx-end=commit" >> "$EVID"
run -X POST -H "Content-Type: application/json" -H "Prefer: tx=rollback,return=representation" -d '{"name":"et-rb"}' "$A/items"
run "$A/items?select=id,name&name=eq.et-rb"
run -X DELETE "$A/items?name=eq.et-rb"
echo "## JWT batch (port 3101)" >> "$EVID"
run -H "Authorization: Bearer $ANON" "$J/items?select=id&limit=1"
run -H "Authorization: Bearer $BAD" "$J/items?select=id&limit=1"
run -H "Authorization: Bearer $EXP10" "$J/items?select=id&limit=1"
run -H "Authorization: Bearer $EXP120" "$J/items?select=id&limit=1"
run -H "Authorization: Bearer $WSIG" "$J/items?select=id&limit=1"
run "$J/items?select=id&limit=1"
run -H "Authorization: Bearer " "$J/items?select=id&limit=1"
run -H "Authorization: Basic abc" "$J/items?select=id&limit=1"
