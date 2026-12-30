#!/usr/bin/env bash
# In the backup service: a copy of the whole database now, or each day. A copy that cannot be read is not one, so it is looked at before it counts.
set -euo pipefail
now() {
  rm -rf /backup/base/new.part
  pg_basebackup -D /backup/base/new.part --checkpoint=fast --compress=server-zstd --format=tar --wal-method=fetch
  pg_verifybackup --no-parse-wal /backup/base/new.part
  # called by when it ended: it has no moment before that
  name=$(date -u +%Y%m%dT%H%M%SZ)
  mv /backup/base/new.part "/backup/base/$name"
  echo "copied: $name, $(du -sh "/backup/base/$name" | cut -f1)"
  ls -d /backup/base/*Z | head -n "-$KEEP" | while read -r old; do rm -rf "$old"; echo "gone: $old"; done
  # what was written before the oldest that is left began is of no use
  oldest=$(ls -d /backup/base/*Z | head -1)
  first=$(tar -xOf "$oldest/base.tar.zst" --zstd backup_label 2>/dev/null | sed -n 's/^START WAL LOCATION.*file \([0-9A-F]*\)).*/\1/p')
  [ -z "$first" ] || pg_archivecleanup /backup/wal "$first"
}
case ${1:-now} in
  now) now ;;
  daily) while :; do
      # the one of today, if it is not there
      ls -d "/backup/base/$(date -u +%Y%m%d)T"*Z >/dev/null 2>&1 || now || echo "THE COPY FAILED"
      sleep 600
    done ;;
esac
