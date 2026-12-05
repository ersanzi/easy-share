"""个人知识只认服务端解析的企业主体，用户名仅用于展示。"""
from __future__ import annotations

from fastapi import HTTPException


def personal_identity(user: dict | None, fallback_owner: str | None = None) -> dict:
    user = user or {}
    if user.get("authority") == "ruoyi":
        subject = user.get("subject_id")
        issuer = user.get("issuer")
        if not subject or not issuer:
            raise HTTPException(403, "无法确认企业主体，请重新登录")
        return {"owner": user.get("username"), "owner_authority": "ruoyi",
                "owner_subject": str(subject), "owner_issuer": issuer}
    return {"owner": user.get("username") or fallback_owner, "owner_authority": "local",
            "owner_subject": None, "owner_issuer": None}
