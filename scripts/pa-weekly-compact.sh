#!/usr/bin/env bash
set -Eeuo pipefail

say(){ printf '=== %s %s\n' "$(date -u '+%Y-%m-%d %H:%M:%S UTC')" "$*"; }
root=/opt/new-api/data/prompt-audit-maintenance
FREE_MIN_MIB=${PA_COMPACT_FREE_MIN_MIB:-4096}
LOCK_WAIT_SECONDS=${PA_COMPACT_LOCK_WAIT_SECONDS:-10800}
DRY_RUN=${PA_COMPACT_DRY_RUN:-0}
for value in "$FREE_MIN_MIB" "$LOCK_WAIT_SECONDS" "$DRY_RUN"; do
  case "$value" in ''|*[!0-9]*) say "invalid compaction setting: $value"; exit 2 ;; esac
done
if [ "$DRY_RUN" -gt 1 ]; then say "dry-run must be 0 or 1"; exit 2; fi

say "weekly compaction starting; waiting up to ${LOCK_WAIT_SECONDS}s for maintenance lock"
exec 9>"$root/host-backup.lock"
if ! flock -w "$LOCK_WAIT_SECONDS" 9; then
  say "maintenance lock remained busy; no tables were changed"
  exit 1
fi
exec 8>"$root/.pa-compact.lock"
if ! flock -w "$LOCK_WAIT_SECONDS" 8; then
  say "another compaction remained active; no tables were changed"
  exit 1
fi

PSQL=(docker exec newapi-postgres psql -X -v ON_ERROR_STOP=1 -U newapi -d newapi -qAtc)
missing_live=$("${PSQL[@]}" "SELECT count(*) FROM prompt_audit_contents WHERE data IS NULL AND ref_count > 0")
case "$missing_live" in
  ''|*[!0-9]*) say "cannot verify live prompt-audit content integrity"; exit 1 ;;
esac
if [ "$missing_live" -gt 0 ]; then
  say "$missing_live referenced content blocks have no local body; restore a verified archive before compaction"
  exit 1
fi
say "deleting only audit rows whose content was already evicted after verified archive"
if [ "$DRY_RUN" -eq 1 ]; then
  evicted=$("${PSQL[@]}" "SELECT count(*) FROM prompt_audits WHERE content_evicted = true")
  case "$evicted" in ''|*[!0-9]*) say "cannot count evicted rows"; exit 1 ;; esac
  say "dry-run would delete $evicted already-evicted rows"
else
  /usr/local/bin/pa-delete-evicted.sh 20000
fi

skipped=()
for table in prompt_audits prompt_audit_contents prompt_audit_archives; do
  exists=$("${PSQL[@]}" "SELECT to_regclass('$table') IS NOT NULL")
  if [ "$exists" != t ]; then
    say "$table is absent in this schema; skipping it"
    continue
  fi

  case "$table" in
    prompt_audits)
      estimate_sql='SELECT COALESCE(SUM(pg_column_size(t.*)),0)::bigint/1048576 FROM prompt_audits t' ;;
    prompt_audit_contents)
      estimate_sql='SELECT (COALESCE(SUM(stored_bytes) FILTER (WHERE data IS NOT NULL),0)::bigint + COUNT(*) FILTER (WHERE data IS NOT NULL)::bigint*512)/1048576 FROM prompt_audit_contents' ;;
    prompt_audit_archives)
      estimate_sql='SELECT COALESCE(SUM(COALESCE(pg_column_size(manifest),0)+COALESCE(pg_column_size(volumes),0)+512),0)::bigint/1048576 FROM prompt_audit_archives' ;;
  esac
  live_mib=$("${PSQL[@]}" "$estimate_sql")
  case "$live_mib" in
    ''|*[!0-9]*) say "cannot estimate live size of $table"; exit 1 ;;
  esac
  free_mib=$(df -Pm / | awk 'NR==2 {print $4}')
  required_mib=$((live_mib*13/10+FREE_MIN_MIB))
  say "$table live-size estimate=${live_mib} MiB, free=${free_mib} MiB, required=${required_mib} MiB"
  if [ "$free_mib" -lt "$required_mib" ]; then
    say "insufficient safe headroom to rewrite $table; keeping it intact"
    skipped+=("$table")
    continue
  fi

  if [ "$DRY_RUN" -eq 1 ]; then
    say "dry-run would run VACUUM (FULL, ANALYZE) $table"
  else
    say "VACUUM (FULL, ANALYZE) $table"
    "${PSQL[@]}" "VACUUM (FULL, ANALYZE) $table"
    say "free after $table: $(df -Pm / | awk 'NR==2 {print $4}') MiB"
  fi
done

"${PSQL[@]}" "SELECT relname, pg_size_pretty(pg_total_relation_size(relid)) AS size
              FROM pg_stat_user_tables
              WHERE relname LIKE 'prompt_audit%'
              ORDER BY pg_total_relation_size(relid) DESC LIMIT 8"
df -h /
if [ "${#skipped[@]}" -gt 0 ]; then
  say "compaction incomplete because safe headroom was unavailable for: ${skipped[*]}"
  exit 2
fi
if [ "$DRY_RUN" -eq 1 ]; then
  say "weekly compaction dry-run complete; no rows or relations were changed"
else
  say "weekly compaction complete"
fi
