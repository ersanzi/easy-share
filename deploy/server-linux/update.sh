#!/usr/bin/env bash
# 必须指定已取得的提交；每版独立 venv，失败切回旧版，不 reset 共享仓库。
set -euo pipefail
ROOT=/opt/easyshare
ARGS=()
while (($#)); do
  case "$1" in
    --root) ROOT="$2"; shift 2 ;;
    *) ARGS+=("$1"); shift ;;
  esac
done
exec python3 "$(dirname "$0")/ops.py" --root "$ROOT" update-knowledge "${ARGS[@]}"
