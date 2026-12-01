"""RuoYi 控制面 JSON HTTP 请求的唯一 Python 协议适配层。

供 ``app.auth.sso`` 与 ``app.rag.access`` 共用，统一 ``clientid``、
``Authorization: Bearer`` 鉴权头、JSON 编码与响应解码。
"""
from __future__ import annotations

import json
import urllib.request
from typing import Any


def call_ruoyi_json(
    base_url: str,
    path: str,
    *,
    client_id: str,
    method: str = "GET",
    token: str | None = None,
    body: Any | None = None,
    timeout: float = 5.0,
) -> Any:
    """向 RuoYi 控制面发送 HTTP 请求并解析 JSON 响应体。"""
    headers: dict[str, str] = {"clientid": client_id}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    data: bytes | None = None
    if body is not None:
        data = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"

    request = urllib.request.Request(
        f"{base_url.rstrip('/')}{path}",
        data=data,
        headers=headers,
        method=method,
    )
    with urllib.request.urlopen(request, timeout=timeout) as response:
        return json.loads(response.read())
