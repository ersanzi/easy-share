#!/usr/bin/env bash
# 每日一致性备份；仅操作所选安装的 easysharectl，不启动/重启 Docker。
set -euo pipefail
umask 077
export LC_ALL=C

ROOT=/data/easyshare
BACKUP_ROOT=/data/easyshare-backups
LOG_FILE=
DESTINATION=
COMPLETED=0

usage() {
  printf '%s\n' 'Usage: daily-backup.sh [--root /absolute/install] [--backup-root /absolute/backups]'
}

log() {
  local line
  line="$(date '+%Y-%m-%dT%H:%M:%S%z') easyshare-daily-backup: $*"
  printf '%s\n' "$line"
  if [[ -n "$LOG_FILE" ]]; then printf '%s\n' "$line" >> "$LOG_FILE"; fi
}

fail() { log "ERROR $*" >&2; exit 1; }

on_exit() {
  local status=$?
  trap - EXIT
  if (( status != 0 )); then
    log "FAILED exit=$status destination=${DESTINATION:-not-created}; retained all backups/partial files; inspect maintenance journal and service logs" >&2 || :
  elif (( COMPLETED == 0 )); then
    log 'FAILED backup did not reach verified completion' >&2 || :
    status=1
  fi
  exit "$status"
}

while (( $# )); do
  case "$1" in
    --root|--backup-root)
      (( $# >= 2 )) || { usage >&2; exit 2; }
      [[ "$2" =~ ^/[A-Za-z0-9_./-]+$ && "$2" != / && "$2" != *'/../'* && "$2" != */.. ]] || { usage >&2; exit 2; }
      if [[ "$1" == --root ]]; then ROOT=$2; else BACKUP_ROOT=$2; fi
      shift 2 ;;
    --help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
  esac
done

trap on_exit EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
[[ $(id -u) == 0 ]] || fail 'Run as root to measure local Docker volume data.'
for tool in readlink flock docker du df awk sha256sum date; do
  command -v "$tool" >/dev/null || fail "Missing required tool: $tool"
done
[[ -d "$ROOT" && -d "$BACKUP_ROOT" ]] || fail 'Prepare dedicated installation and backup directories first.'
ROOT=$(readlink -f -- "$ROOT")
BACKUP_ROOT=$(readlink -f -- "$BACKUP_ROOT")
[[ "$ROOT" != / && "$BACKUP_ROOT" != / && "$ROOT" != "$BACKUP_ROOT" ]] || fail 'Unsafe directory selection.'
[[ "$BACKUP_ROOT/" != "$ROOT/"* && "$ROOT/" != "$BACKUP_ROOT/"* ]] || fail 'Installation and backup directories must not overlap.'
[[ "$ROOT" =~ ^/[A-Za-z0-9_/-]+$ && "$BACKUP_ROOT" =~ ^/[A-Za-z0-9_/-]+$ ]] || fail 'Resolved directory contains unsupported characters.'
[[ -x "$ROOT/easysharectl" && -f "$ROOT/control-plane/rustfs.env" ]] || fail 'Missing installed easysharectl/configuration.'
[[ ! -L "$ROOT/operations" ]] || fail 'Operations directory must not be symlinked.'
mkdir -p -- "$ROOT/operations"
LOG_FILE="$ROOT/operations/daily-backup.log"
[[ ! -L "$LOG_FILE" ]] || fail 'Log must not be symlinked.'
[[ ! -L "$ROOT/operations/daily-backup.lock" ]] || fail 'Daily backup lock must not be symlinked.'
exec 9> "$ROOT/operations/daily-backup.lock"
flock -n 9 || fail 'Another daily backup is running.'
[[ ! -e "$ROOT/operations/maintenance.json" ]] || fail 'Unfinished maintenance: inspect services and use easysharectl thaw after fixing them.'
export EASYSHARE_TARGET_ROOT="$ROOT" EASYSHARE_BACKUP_ROOT="$BACKUP_ROOT"
TODAY=$(date '+%Y-%m-%d')
MARKER="$ROOT/operations/daily-backup-last-success"
[[ ! -L "$MARKER" ]] || fail 'Success marker must not be symlinked.'

verify() {
  [[ -d "$1" && ! -L "$1" && -f "$1/manifest.json" && ! -L "$1/manifest.json" ]] || fail 'Published backup manifest is missing or symlinked.'
  # 容器中的现有工具校验完整组件集合、大小、SHA-256、一致性与归档路径。
  "$ROOT/easysharectl" verify-backup --source "$1"
}

if [[ -f "$MARKER" ]]; then
  IFS='|' read -r saved_day saved_path saved_hash extra < "$MARKER" || fail 'Unreadable success marker.'
  [[ -z "$extra" && "$saved_day" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ && "$saved_hash" =~ ^[0-9a-f]{64}$ ]] || fail 'Invalid success marker.'
  [[ "$saved_path" == "$BACKUP_ROOT/${saved_path##*/}" && "$saved_path" == "$BACKUP_ROOT/easyshare-$saved_day"T* && "${saved_path##*/}" =~ ^easyshare-[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{15,}-[0-9]+$ ]] || fail 'Success marker is outside the selected backup directory.'
  if [[ "$saved_day" == "$TODAY" ]]; then
    verify "$saved_path"
    actual_hash=$(sha256sum -- "$saved_path/manifest.json")
    [[ "${actual_hash%% *}" == "$saved_hash" ]] || fail 'Previously verified manifest changed.'
    log "SKIPPED already verified today destination=$saved_path manifest_sha256=$saved_hash"
    COMPLETED=1
    exit 0
  fi
fi

# 不 source 环境文件，不打印凭据；仅解析两个受限身份字段。
config_value() {
  awk -v wanted="$1" '
    /^[[:space:]]*#/ { next }
    { line=$0; sub(/\r$/, "", line); position=index(line,"="); if (!position) next;
      key=substr(line,1,position-1); gsub(/^[[:space:]]+|[[:space:]]+$/, "", key);
      if (key==wanted) { value=substr(line,position+1); gsub(/^[[:space:]]+|[[:space:]]+$/, "", value);
        if (value ~ /^\047.*\047$/ || value ~ /^".*"$/) value=substr(value,2,length(value)-2);
        count++; found=value } }
    END { if (count!=1) exit 1; print found }' "$ROOT/control-plane/rustfs.env"
}
PROJECT=$(config_value COMPOSE_PROJECT_NAME) || fail 'Missing/duplicate Compose project identity.'
RUNTIME=$(config_value KNOWLEDGE_RUNTIME) || fail 'Missing/duplicate knowledge runtime identity.'
STORAGE_MODE=$(config_value STORAGE_MODE) || STORAGE_MODE=managed
[[ "$STORAGE_MODE" == managed || "$STORAGE_MODE" == external ]] || fail 'Invalid storage ownership.'
[[ "$PROJECT" =~ ^[a-z0-9][a-z0-9_-]{0,47}$ && "$RUNTIME" == container ]] || fail 'This entry requires a valid independent container installation.'
docker info >/dev/null 2>&1 || fail 'Docker is unavailable; no daemon restart attempted.'

# 备份为无压缩 tar，稀疏文件也可能展开：采用逻辑大小和占用大小较大者。
# 原始 PG 卷与逻辑导出重复计入：总量乘 2 并加 1 GiB 元数据/增长预算。
# 这是本地常规卷的保守估计，不是空间预留；停写前的持续大额增长仍需管理员控制。
measure() {
  local allocated apparent
  allocated=$(du -s -B1 -- "$1") || fail 'Cannot measure allocated source data.'
  apparent=$(du -s --apparent-size -B1 -- "$1") || fail 'Cannot measure logical source data.'
  allocated=${allocated%%[[:space:]]*}
  apparent=${apparent%%[[:space:]]*}
  [[ "$allocated" =~ ^[0-9]+$ && "$apparent" =~ ^[0-9]+$ ]] || fail 'Unsupported source size result.'
  if (( allocated > apparent )); then printf '%s\n' "$allocated"; else printf '%s\n' "$apparent"; fi
}
SOURCE_BYTES=$(measure "$ROOT")
SERVICES=(postgres redis)
if [[ "$STORAGE_MODE" == managed ]]; then SERVICES+=(rustfs); fi
for service in "${SERVICES[@]}"; do
  case "$service" in postgres) mount_destination=/var/lib/postgresql/data ;; *) mount_destination=/data ;; esac
  ids=$(docker ps -aq --filter "label=com.docker.compose.project=$PROJECT" --filter "label=com.docker.compose.service=$service") || fail 'Cannot inspect selected service identity.'
  [[ "$ids" =~ ^[0-9a-f]{12,64}$ ]] || fail "Expected exactly one selected $service container."
  identity=$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}|{{index .Config.Labels "com.docker.compose.project.working_dir"}}' "$ids") || fail 'Cannot inspect container project labels.'
  [[ "$identity" == "$PROJECT|$ROOT" ]] || fail 'Container belongs to another installation; refusing volume estimate.'
  volume=$(docker inspect --format "{{range .Mounts}}{{if eq .Destination \"$mount_destination\"}}{{.Type}}|{{.Name}}{{println}}{{end}}{{end}}" "$ids") || fail 'Cannot inspect selected service mount.'
  [[ "$volume" =~ ^volume\|[A-Za-z0-9][A-Za-z0-9_.-]+$ ]] || fail 'Expected one named data volume; cannot safely estimate this storage.'
  volume=${volume#volume|}
  details=$(docker volume inspect --format '{{.Driver}}|{{.Mountpoint}}|{{len .Options}}' "$volume") || fail 'Cannot inspect selected data volume.'
  IFS='|' read -r driver mountpoint options extra <<< "$details"
  [[ "$driver" == local && "$options" == 0 && -z "$extra" && "$mountpoint" =~ ^/[A-Za-z0-9_./-]+$ && -d "$mountpoint" && ! -L "$mountpoint" ]] || fail 'Only measurable local volumes without driver options are supported; configure a reviewed size bound for other storage before scheduling.'
  volume_bytes=$(measure "$mountpoint")
  SOURCE_BYTES=$(( SOURCE_BYTES + volume_bytes ))
done
if [[ "$STORAGE_MODE" == external ]]; then
  # 仅估算 EasyShare 自己的桶；不枚举、归档或停止共享 RustFS 的其他业务数据。
  usage=$("$ROOT/easysharectl" storage-usage) || fail 'Cannot measure the selected external object bucket.'
  object_bytes=$(printf '%s\n' "$usage" | awk '/"bytes"[[:space:]]*:/ {line=$0; sub(/^.*"bytes"[[:space:]]*:[[:space:]]*/,"",line); sub(/[^0-9].*$/, "",line); if (line ~ /^[0-9]+$/) {count++; value=line}} END {if(count!=1) exit 1; print value}') || fail 'Invalid external bucket size result.'
  [[ "$object_bytes" =~ ^[0-9]+$ ]] || fail 'Unsupported external bucket size.'
  SOURCE_BYTES=$(( SOURCE_BYTES + object_bytes ))
fi
ESTIMATED_BYTES=$(( SOURCE_BYTES * 2 + 1073741824 ))
(( ESTIMATED_BYTES > SOURCE_BYTES )) || fail 'Source size exceeds supported arithmetic range.'
capacity=$(df -P -B1 -- "$BACKUP_ROOT" | awk 'NR==2 {print $2 " " $4}') || fail 'Cannot inspect backup filesystem capacity.'
read -r TOTAL_BYTES FREE_BYTES extra <<< "$capacity"
[[ "$TOTAL_BYTES" =~ ^[0-9]+$ && "$FREE_BYTES" =~ ^[0-9]+$ && -z "$extra" ]] || fail 'Unsupported backup filesystem capacity result.'
RESERVE_BYTES=$(( (TOTAL_BYTES + 9) / 10 ))
(( RESERVE_BYTES >= 10737418240 )) || RESERVE_BYTES=10737418240
(( FREE_BYTES >= ESTIMATED_BYTES + RESERVE_BYTES )) || fail "Insufficient space before stopping writers: available=$FREE_BYTES estimated_backup=$ESTIMATED_BYTES required_remaining=$RESERVE_BYTES bytes."
log "PREFLIGHT project=$PROJECT source_bytes=$SOURCE_BYTES estimated_backup_bytes=$ESTIMATED_BYTES available_bytes=$FREE_BYTES reserve_bytes=$RESERVE_BYTES"

RUN_STAMP=$(date '+%Y-%m-%dT%H%M%S%N')
TODAY=${RUN_STAMP:0:10}
DESTINATION="$BACKUP_ROOT/easyshare-$RUN_STAMP-$$"
[[ ! -e "$DESTINATION" && ! -L "$DESTINATION" ]] || fail 'Unique backup destination already exists.'
log "START destination=$DESTINATION; writers will stop for consistent capture; duration depends on data size and service shutdown."
"$ROOT/easysharectl" backup --destination "$DESTINATION"
verify "$DESTINATION"
manifest_hash=$(sha256sum -- "$DESTINATION/manifest.json")
manifest_hash=${manifest_hash%% *}
[[ "$manifest_hash" =~ ^[0-9a-f]{64}$ ]] || fail 'Cannot hash verified manifest.'
PENDING_MARKER="$ROOT/operations/.daily-backup-last-success.$$"
[[ ! -e "$PENDING_MARKER" && ! -L "$PENDING_MARKER" ]] || fail 'Pending marker already exists.'
( set -o noclobber; printf '%s|%s|%s\n' "$TODAY" "$DESTINATION" "$manifest_hash" > "$PENDING_MARKER" )
mv -f -- "$PENDING_MARKER" "$MARKER"
log "SUCCESS destination=$DESTINATION manifest_sha256=$manifest_hash; local backup verified, off-host copy and restore drill remain separate."
COMPLETED=1
