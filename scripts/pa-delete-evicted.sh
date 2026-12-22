#!/usr/bin/env bash
set -Eeuo pipefail

BATCH=${1:-20000}
case "$BATCH" in
  ''|*[!0-9]*) echo "batch size must be an integer" >&2; exit 2 ;;
esac
if [ "$BATCH" -lt 1 ] || [ "$BATCH" -gt 20000 ]; then
  echo "batch size must be between 1 and 20000" >&2
  exit 2
fi

say(){ printf '=== %s %s\n' "$(date -u '+%Y-%m-%d %H:%M:%S UTC')" "$*"; }
PSQL=(docker exec newapi-postgres psql -X -v ON_ERROR_STOP=1 -U newapi -d newapi -qAtc)
total=0
while :; do
  # A row is marked evicted only after a matching verified archive was checked.
  deleted=$("${PSQL[@]}" "WITH doomed AS (
      SELECT id FROM prompt_audits
      WHERE content_evicted = true
      ORDER BY id
      LIMIT $BATCH
      FOR UPDATE SKIP LOCKED
    ), gone AS (
      DELETE FROM prompt_audits a USING doomed d WHERE a.id = d.id
      RETURNING 1
    ) SELECT count(*) FROM gone")
  case "$deleted" in
    ''|*[!0-9]*) say "invalid delete count: $deleted"; exit 1 ;;
  esac
  total=$((total+deleted))
  say "deleted $deleted already-evicted rows (total $total)"
  [ "$deleted" -lt "$BATCH" ] && break
  sleep 1
done
remaining=$("${PSQL[@]}" "SELECT count(*) FROM prompt_audits WHERE content_evicted = true")
case "$remaining" in
  ''|*[!0-9]*) say "invalid remaining count: $remaining"; exit 1 ;;
esac
say "delete pass complete; remaining evicted rows=$remaining"
[ "$remaining" -eq 0 ]
