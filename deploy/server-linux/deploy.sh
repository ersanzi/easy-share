#!/usr/bin/env bash
# 新装/显式配置升级入口；不拉取、不重置源码，不创建知识本地账号。
set -euo pipefail
ROOT=/opt/easyshare
ARGS=()
while (($#)); do
  case "$1" in
    --root) ROOT="$2"; shift 2 ;;
    *) ARGS+=("$1"); shift ;;
  esac
done
exec python3 "$(dirname "$0")/ops.py" --root "$ROOT" install "${ARGS[@]}"
