#!/usr/bin/env bash
# 每日 SQLite 热备份（WAL 安全），保留 14 天；建议再加一份异地。
set -euo pipefail
DB="${PIVOTPATH_DB:-/opt/pivotpath/data/pivotpath.db}"
DEST="${PIVOTPATH_BACKUP_DIR:-/var/backups/pivotpath}"
RETAIN_DAYS="${PIVOTPATH_BACKUP_RETAIN_DAYS:-14}"
mkdir -p "$DEST"; chmod 700 "$DEST"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
TMP="$DEST/pivotpath-$STAMP.db"
sqlite3 "$DB" ".backup '$TMP'"
gzip -9 "$TMP"
chmod 600 "$DEST/pivotpath-$STAMP.db.gz"
find "$DEST" -name 'pivotpath-*.db.gz' -type f -mtime +"$RETAIN_DAYS" -delete
echo "backup ok: $DEST/pivotpath-$STAMP.db.gz"
