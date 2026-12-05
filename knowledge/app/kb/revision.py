"""派生词法索引的内容修订号；覆盖正文、身份、来源和权限元数据。"""
from __future__ import annotations

import hashlib
import json


def content_revision(records: list[dict]) -> str:
    # 向量值不参与词法索引；排序消除远端分页顺序变化造成的无效重建。
    rows = [{k: v for k, v in row.items() if k != "embedding"} for row in records]
    encoded = [json.dumps(row, ensure_ascii=False, sort_keys=True, separators=(",", ":")) for row in rows]
    return hashlib.sha256("\n".join(sorted(encoded)).encode("utf-8")).hexdigest()
