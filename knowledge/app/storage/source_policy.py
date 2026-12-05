"""内部存储对象不能被当作普通共享文件，路径判断不依赖源目录在线。"""
from __future__ import annotations


_DRIVE_INTERNAL = frozenset({".content", ".uploads", ".versions", ".recycle"})
_WATCH_INTERNAL = _DRIVE_INTERNAL | {"uploads", "versions", "derived"}


def _parts(path: str | None):
    # Windows 的大小写与尾随空格/点别名同样不能绕过内部目录限制。
    return [part.casefold().rstrip(" .") for part in (path or "").replace("\\", "/").split("/")]


def internal_object_key(key: str | None) -> bool:
    return any(part in _DRIVE_INTERNAL for part in _parts(key))


def excluded_watch_path(path: str) -> bool:
    return any(part in _WATCH_INTERNAL for part in _parts(path))
