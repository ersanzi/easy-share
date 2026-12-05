"""目录监听自动入库实现：轮询扫描 + 稳定性判断 + 内容哈希版本去重。"""
from __future__ import annotations

import hashlib
import logging
import mimetypes
import re
import threading
import time
from pathlib import Path

from app.parsing.extractor import SUPPORTED_EXTENSIONS
from app.storage.source_policy import excluded_watch_path

logger = logging.getLogger(__name__)


def _safe_filename(raw: str) -> str:
    """与 lab 上传同规则的文件名净化（Windows 非法字符、控制字符、长度）。"""
    candidate = re.sub(r'[<>:"/\\|?*]+', "_", raw)
    candidate = "".join("_" if ord(char) < 32 else char for char in candidate).strip(" .")
    if not candidate:
        candidate = "watched-file"
    if len(candidate) > 180:
        suffix = Path(candidate).suffix[:20]
        candidate = f"{Path(candidate).stem[: max(1, 180 - len(suffix))]}{suffix}"
    return candidate


def _stable_file_id(path: str) -> str:
    """按路径生成稳定 file_id（SAFE_ID 兼容：ASCII 前缀 + 十六进制）。"""
    return f"watch-{hashlib.sha1(path.lower().encode('utf-8', errors='replace')).hexdigest()[:16]}"


class DirectoryWatcher:
    """完整扫描才确认缺失；成功版本、待处理版本和撤下记录全部持久化。"""

    MAX_AUTO_RETRIES = 3

    def __init__(self, services, *, interval_seconds: int = 30, stable_seconds: int = 5) -> None:
        self.services = services
        self.interval_seconds = max(5, interval_seconds)
        self.stable_seconds = max(0, stable_seconds)
        self._stop = threading.Event()
        self._thread: threading.Thread | None = None
        self._scan_lock = threading.Lock()

    @property
    def directories(self) -> list[Path]:
        raw = getattr(self.services.config, "watch_dirs", "") or ""
        return [Path(part.strip()).absolute() for part in raw.split(";") if part.strip()]

    def start(self) -> None:
        if self._thread is not None:
            return
        self._stop.clear()
        # 先对历史撤下记录重放删除，再恢复普通扫描；不依赖源目录在线。
        self._thread = threading.Thread(target=self._loop, name="dir-watcher", daemon=True)
        self._thread.start()

    def stop(self) -> None:
        self._stop.set()
        if self._thread is not None:
            self._thread.join(timeout=10)
            if self._thread.is_alive():
                raise RuntimeError("目录扫描尚未停止，不能关闭任务存储")
            self._thread = None

    def _loop(self) -> None:
        while not self._stop.is_set():
            try:
                self.scan_once()
            except Exception:
                logger.warning("目录扫描失败", exc_info=True)
            self._stop.wait(self.interval_seconds)

    @staticmethod
    def _snapshot(directory: Path) -> tuple[dict[str, tuple[Path, object]], list[int]]:
        """scandir 的任何错误都使本轮不可用于删库；不跟随目录符号链接。"""
        import os
        if excluded_watch_path(str(directory)) or excluded_watch_path(str(directory.resolve())):
            return {}, []
        before = directory.stat()
        marker = [before.st_dev, before.st_ino]
        files = {}
        def walk(path):
            if excluded_watch_path(str(path.resolve())):
                return
            with os.scandir(path) as entries:
                for entry in entries:
                    if excluded_watch_path(entry.path):
                        continue
                    if entry.is_symlink():
                        continue
                    if entry.is_dir(follow_symlinks=False):
                        walk(Path(entry.path))
                    elif entry.is_file(follow_symlinks=False):
                        item = Path(entry.path)
                        if item.suffix.lower() in SUPPORTED_EXTENSIONS:
                            # Windows DirEntry.stat 的 inode 可为 0；两次都用 Path.stat 比较。
                            files[str(item)] = (item, item.stat())
        walk(directory)
        after = directory.stat()
        if [after.st_dev, after.st_ino] != marker:
            raise OSError("监听根目录在扫描时发生变化")
        return files, marker

    def scan_once(self) -> list[str]:
        with self._scan_lock:
            return self._scan_locked()

    def _scan_locked(self) -> list[str]:
        ingested = []
        store = self.services.job_store
        for directory in self.directories:
            root = str(directory)
            tracked = store.watched_sources(root)
            # 崩溃可能发生在 tombstone 提交后、向量删除前；每轮幂等补齐。
            for key, state in tracked.items():
                # 安全隔离不需要两次缺失证据；离线根目录也必须立即撤下旧内部对象。
                if excluded_watch_path(key) or excluded_watch_path(root):
                    with store.document_lock(state["file_id"]):
                        store.set_withdrawn(state["file_id"], True)
                    state["withdrawn"] = True
                    store.save_watched_source(key, root, state)
                if store.is_withdrawn(state["file_id"]):
                    with store.document_lock(state["file_id"]):
                        self.services.vector_store.delete_doc(state["file_id"])
            try:
                files, marker = self._snapshot(directory)
            except OSError:
                logger.warning("监听目录暂不可完整读取，本轮保留知识")
                # 不可达打断连续缺失证据。
                for key, state in tracked.items():
                    state["missing_scans"] = 0
                    store.save_watched_source(key, root, state)
                continue
            for key, state in tracked.items():
                if key in files:
                    state["missing_scans"] = 0
                    continue
                # 根路径被替换/挂载丢失时不能把新空目录当作旧目录的删除证据。
                if state.get("root_identity") != marker:
                    state["missing_scans"] = 0
                    store.save_watched_source(key, root, state)
                    continue
                state["missing_scans"] = state.get("missing_scans", 0) + 1
                if state["missing_scans"] >= 2:
                    with store.document_lock(state["file_id"]):
                        store.set_withdrawn(state["file_id"], True)
                        self.services.vector_store.delete_doc(state["file_id"])
                    state["withdrawn"] = True
                store.save_watched_source(key, root, state)
            for key, (file_path, stat) in sorted(files.items()):
                state = tracked.get(key) or {"file_id": _stable_file_id(key), "root_identity": marker}
                state["missing_scans"] = 0
                # 内容未成功读取前也写入路径追踪，不把 unreadable 视为消失。
                store.save_watched_source(key, root, state)
                if time.time() - stat.st_mtime < self.stable_seconds:
                    continue
                if stat.st_size <= 0 or stat.st_size > self.services.config.max_source_bytes:
                    continue
                try:
                    with file_path.open("rb") as source:
                        content = source.read(self.services.config.max_source_bytes + 1)
                    after = file_path.stat()
                except OSError:
                    continue
                if (after.st_size, after.st_mtime_ns, after.st_ino) != (stat.st_size, stat.st_mtime_ns, stat.st_ino):
                    continue
                if not content or len(content) > self.services.config.max_source_bytes:
                    continue
                version = hashlib.sha256(content).hexdigest()[:12]
                file_id = state["file_id"]
                active = store.active_completed(file_id)
                if active:
                    state["successful_version"] = active.version_id
                job = store.find_latest(file_id=file_id, version_id=version)
                latest = store.latest_for_file(file_id)
                # 内容回到旧成功版本或撤下后再出现，要重新执行，不能只复用历史任务。
                restore = bool(job and (store.is_withdrawn(file_id) or (
                    latest and latest.id != job.id) or (
                    job.status == "completed" and (not active or active.version_id != version))))
                if job and not restore:
                    state["pending_job_id"] = job.id
                    state["pending_version"] = version
                    if job.status == "failed" and job.error_code not in {"SourceWithdrawn", "Superseded"}:
                        from datetime import datetime
                        failed_at = datetime.fromisoformat(job.finished_at).timestamp()
                        state["next_retry_at"] = failed_at + min(3600, 30 * (2 ** job.retry_count))
                        state["retry_exhausted"] = job.retry_count >= self.MAX_AUTO_RETRIES
                        if not state["retry_exhausted"] and time.time() >= state["next_retry_at"]:
                            try:
                                self.services.job_runner.retry(job.id)
                                ingested.append(file_path.name)
                            except ValueError:
                                pass  # 新版本已接管或来源已撤下，不复活旧失败任务。
                    elif job.status == "queued":
                        self.services.job_runner.submit(job.id)
                    store.save_watched_source(key, root, state)
                    continue
                if self._ingest(file_path, content, version, state, root, force=restore):
                    ingested.append(file_path.name)
        return ingested

    def _ingest(self, file_path, content, version, state, root, *, force=False) -> bool:
        filename = _safe_filename(file_path.name)
        file_id = state["file_id"]
        object_key = f"watched/{file_id}/{version}/{filename}"
        content_type = mimetypes.guess_type(filename)[0] or "application/octet-stream"
        try:
            self.services.storage.write(object_key, content, content_type=content_type)
        except Exception:
            logger.warning("监听源文件写入失败，待下轮重试")
            return False
        store = self.services.job_store
        with store.document_lock(file_id):
            job, created = store.create_or_get(file_id=file_id, version_id=version,
                object_key=object_key, filename=filename, force=force)
            state.update(pending_job_id=job.id, pending_version=version, withdrawn=False,
                         next_retry_at=None, retry_exhausted=False)
            store.save_watched_source(str(file_path), root, state)
            # 撤下后的源重新出现时，只有新任务已持久化才开放执行。
            store.set_withdrawn(file_id, False)
            if job.error_code == "SourceWithdrawn":
                self.services.job_runner.retry(job.id)
            elif created or job.status == "queued":
                self.services.job_runner.submit(job.id)
        return True
