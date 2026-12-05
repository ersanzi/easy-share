"""SQLite 任务存储：提供幂等提交、状态迁移、失败重试与重启恢复。"""
from __future__ import annotations

import json
import sqlite3
import threading
import uuid
from dataclasses import asdict, dataclass
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

from app.storage.source_policy import excluded_watch_path

TERMINAL_STATES = {"completed", "failed"}


class JobConflict(ValueError):
    """幂等身份已被其他归属或来源占用，调用方须使用新文档/版本标识。"""


def _now() -> str:
    return datetime.now(UTC).isoformat()


@dataclass(slots=True)
class ProcessingJob:
    id: str
    file_id: str
    version_id: str
    object_key: str
    filename: str
    status: str
    stage: str
    progress: int
    retry_count: int
    error_code: str | None
    error_message: str | None
    result: dict[str, Any] | None
    created_at: str
    updated_at: str
    started_at: str | None
    finished_at: str | None
    # 2b 文件归属：默认 None（共享文档）——放末尾带默认值，保证旧构造点零改动
    owner: str | None = None
    # 文档可见部门（CSV，部门 ID 串；NULL/空=共享空间全体可见）
    visible_depts: str | None = None
    # 服务端钉住的来源与冻结正文；不保存用户令牌或 ACL 快照。
    source_binding: dict | None = None
    source_snapshot_key: str | None = None
    owner_authority: str | None = None
    owner_subject: str | None = None
    owner_issuer: str | None = None

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)


class JobStore:
    def __init__(self, path: str) -> None:
        self.path = path
        self.lock = threading.RLock()
        self._document_locks: dict[str, threading.RLock] = {}
        if path != ":memory:":
            Path(path).parent.mkdir(parents=True, exist_ok=True)
        self.connection = sqlite3.connect(path, check_same_thread=False)
        self.connection.row_factory = sqlite3.Row
        self.connection.execute("PRAGMA journal_mode=WAL")
        self.connection.execute("PRAGMA busy_timeout=5000")
        self._migrate()

    def _migrate(self) -> None:
        with self.connection:
            self.connection.execute(
                """
                CREATE TABLE IF NOT EXISTS processing_jobs (
                    id TEXT PRIMARY KEY,
                    file_id TEXT NOT NULL,
                    version_id TEXT NOT NULL,
                    object_key TEXT NOT NULL,
                    filename TEXT NOT NULL,
                    owner TEXT,
                    status TEXT NOT NULL,
                    stage TEXT NOT NULL,
                    progress INTEGER NOT NULL DEFAULT 0,
                    retry_count INTEGER NOT NULL DEFAULT 0,
                    error_code TEXT,
                    error_message TEXT,
                    result_json TEXT,
                    created_at TEXT NOT NULL,
                    updated_at TEXT NOT NULL,
                    started_at TEXT,
                    finished_at TEXT
                )
                """
            )
            self.connection.execute(
                "CREATE INDEX IF NOT EXISTS idx_processing_jobs_file_version ON processing_jobs(file_id, version_id, created_at DESC)"
            )
            self.connection.execute(
                "CREATE INDEX IF NOT EXISTS idx_processing_jobs_status ON processing_jobs(status, created_at)"
            )
            # 2b 文件归属：旧库无 owner 列时补列（NULL = 共享文档），存量任务无需回填
            columns = {
                row["name"]
                for row in self.connection.execute("PRAGMA table_info(processing_jobs)").fetchall()
            }
            if "owner" not in columns:
                self.connection.execute("ALTER TABLE processing_jobs ADD COLUMN owner TEXT")
            # 片 2b 文档级可见性：旧库补列（NULL/空 = 全体可见）
            if "visible_depts" not in columns:
                self.connection.execute("ALTER TABLE processing_jobs ADD COLUMN visible_depts TEXT")
            for column in ("source_binding_json", "source_snapshot_key", "owner_authority", "owner_subject", "owner_issuer", "index_backup_json"):
                if column not in columns:
                    self.connection.execute(f"ALTER TABLE processing_jobs ADD COLUMN {column} TEXT")
            self.connection.execute("""CREATE TABLE IF NOT EXISTS document_lifecycle (
                file_id TEXT PRIMARY KEY, withdrawn INTEGER NOT NULL DEFAULT 0,
                active_job_id TEXT, updated_at TEXT NOT NULL)""")
            self.connection.execute("""CREATE TABLE IF NOT EXISTS watched_sources (
                path TEXT PRIMARY KEY, root TEXT NOT NULL, file_id TEXT NOT NULL,
                state_json TEXT NOT NULL)""")
            # 旧 watcher 没有路径账本，无法证明删除与当前根目录的关系；先隔离，
            # 实际扫描到同一路径并重新入库后才恢复，不从用户名/文件名推断认领。
            self.connection.execute("""INSERT OR IGNORE INTO document_lifecycle(file_id, withdrawn, updated_at)
                SELECT DISTINCT file_id, 1, ? FROM processing_jobs WHERE file_id LIKE 'watch-%'
                AND file_id NOT IN (SELECT file_id FROM watched_sources)""", (_now(),))
            # 升级前可能已把内部目录存成公共 watch 文档；恢复 worker 前先隔离，
            # 不等待首次扫描或网络盘恢复，也不依赖当前 watch_dirs 仍包含旧根目录。
            for row in self.connection.execute("SELECT path, root, file_id FROM watched_sources").fetchall():
                if excluded_watch_path(row["path"]) or excluded_watch_path(row["root"]):
                    self.connection.execute("""INSERT INTO document_lifecycle(file_id, withdrawn, updated_at)
                        VALUES (?, 1, ?) ON CONFLICT(file_id) DO UPDATE SET withdrawn=1,
                        updated_at=excluded.updated_at""", (row["file_id"], _now()))

    def document_lock(self, file_id: str):
        """同一文档的执行/撤下串行，避免删除与后台完成相互覆盖。"""
        with self.lock:
            return self._document_locks.setdefault(file_id, threading.RLock())

    def is_withdrawn(self, file_id: str) -> bool:
        with self.lock:
            row = self.connection.execute(
                "SELECT withdrawn FROM document_lifecycle WHERE file_id = ?", (file_id,)).fetchone()
        return bool(row and row[0])

    def set_withdrawn(self, file_id: str, withdrawn: bool) -> None:
        with self.lock, self.connection:
            self.connection.execute("""INSERT INTO document_lifecycle(file_id, withdrawn, updated_at)
                VALUES (?, ?, ?) ON CONFLICT(file_id) DO UPDATE SET
                withdrawn=excluded.withdrawn, updated_at=excluded.updated_at""", (file_id, int(withdrawn), _now()))
            if withdrawn:
                self.connection.execute("""UPDATE processing_jobs SET status='failed', stage='withdrawn',
                    error_code='SourceWithdrawn', error_message='来源已撤下', finished_at=?, updated_at=?
                    WHERE file_id=? AND status='queued'""", (_now(), _now(), file_id))

    def watched_sources(self, root: str) -> dict[str, dict]:
        with self.lock:
            rows = self.connection.execute("SELECT path, state_json FROM watched_sources WHERE root=?", (root,)).fetchall()
        return {row["path"]: json.loads(row["state_json"]) for row in rows}

    def save_watched_source(self, path: str, root: str, state: dict) -> None:
        with self.lock, self.connection:
            self.connection.execute("""INSERT INTO watched_sources(path, root, file_id, state_json)
                VALUES (?, ?, ?, ?) ON CONFLICT(path) DO UPDATE SET root=excluded.root,
                file_id=excluded.file_id, state_json=excluded.state_json""",
                (path, root, state["file_id"], json.dumps(state, ensure_ascii=False)))

    def active_completed(self, file_id: str) -> ProcessingJob | None:
        """成功指针优先；旧库只读回退，不把失败更新当成成功版本。"""
        with self.lock:
            if self.is_withdrawn(file_id):
                return None
            row = self.connection.execute("""SELECT p.* FROM processing_jobs p JOIN document_lifecycle d
                ON d.active_job_id=p.id WHERE d.file_id=? AND p.status='completed'""", (file_id,)).fetchone()
            if row is None:
                row = self.connection.execute("""SELECT * FROM processing_jobs WHERE file_id=? AND status='completed'
                    ORDER BY finished_at DESC, created_at DESC LIMIT 1""", (file_id,)).fetchone()
        return self._from_row(row) if row else None

    def close(self) -> None:
        with self.lock:
            self.connection.close()

    def create_or_get(
        self,
        *,
        file_id: str,
        version_id: str,
        object_key: str,
        filename: str,
        owner: str | None = None,
        visible_depts: str | None = None,
        source_binding: dict | None = None,
        source_snapshot_key: str | None = None,
        owner_authority: str | None = None,
        owner_subject: str | None = None,
        owner_issuer: str | None = None,
        force: bool = False,
    ) -> tuple[ProcessingJob, bool]:
        with self.lock, self.connection:
            # BEGIN IMMEDIATE 将幂等查找与插入合为一次 SQLite 写事务，跨连接也不重复。
            self.connection.execute("BEGIN IMMEDIATE")
            prior = self.connection.execute("SELECT * FROM processing_jobs WHERE file_id=? ORDER BY created_at DESC LIMIT 1",
                (file_id,)).fetchone()
            if prior and (prior["owner"] is not None or owner is not None):
                previous_identity = (prior["owner_authority"] or "local", prior["owner_subject"], prior["owner_issuer"])
                identity = (owner_authority or "local", owner_subject, owner_issuer)
                if previous_identity != identity or (identity[0] != "ruoyi" and prior["owner"] != owner):
                    raise JobConflict("文档归属不匹配，请使用新的文档标识")
            if force:
                active = self.connection.execute("""SELECT * FROM processing_jobs WHERE file_id=?
                    AND version_id=? AND status IN ('queued','processing') ORDER BY created_at DESC LIMIT 1""",
                    (file_id, version_id)).fetchone()
                if active:
                    return self._from_row(active), False
            if not force:
                row = self.connection.execute(
                    """
                    SELECT * FROM processing_jobs
                    WHERE file_id = ? AND version_id = ?
                    ORDER BY created_at DESC LIMIT 1
                    """,
                    (file_id, version_id),
                ).fetchone()
                if row is not None:
                    if row["object_key"] != object_key:
                        raise JobConflict("同一版本不能改变来源，请使用新的版本标识")
                    return self._from_row(row), False

            job_id = str(uuid.uuid4())
            now = _now()
            self.connection.execute(
                """
                INSERT INTO processing_jobs (
                    id, file_id, version_id, object_key, filename, owner, visible_depts,
                    status, stage, progress, retry_count, created_at, updated_at
                ) VALUES (?, ?, ?, ?, ?, ?, ?, 'queued', 'queued', 0, 0, ?, ?)
                """,
                (job_id, file_id, version_id, object_key, filename, owner, visible_depts, now, now),
            )
            self.connection.execute(
                "UPDATE processing_jobs SET source_binding_json = ?, source_snapshot_key = ?, owner_authority = ? WHERE id = ?",
                (json.dumps(source_binding) if source_binding else None, source_snapshot_key, owner_authority, job_id))
            self.connection.execute(
                "UPDATE processing_jobs SET owner_subject = ?, owner_issuer = ? WHERE id = ?",
                (owner_subject, owner_issuer, job_id))
            return self.get(job_id), True

    def source_binding(self, file_id: str, version_id: str | None = None) -> dict | None:
        """版本级来源映射；权限结果永不落库。"""
        with self.lock:
            row = self.connection.execute(
                "SELECT source_binding_json FROM processing_jobs WHERE file_id = ? "
                "AND (? IS NULL OR version_id = ?) AND source_binding_json IS NOT NULL "
                "ORDER BY created_at DESC LIMIT 1", (file_id, version_id, version_id)).fetchone()
        return json.loads(row[0]) if row else None

    def pin_source(self, job_id: str, binding: dict, snapshot_key: str) -> None:
        with self.lock, self.connection:
            self.connection.execute(
                "UPDATE processing_jobs SET source_binding_json = ?, source_snapshot_key = ? WHERE id = ?",
                (json.dumps(binding), snapshot_key, job_id))

    def get(self, job_id: str) -> ProcessingJob:
        with self.lock:
            row = self.connection.execute(
                "SELECT * FROM processing_jobs WHERE id = ?", (job_id,)
            ).fetchone()
        if row is None:
            raise KeyError(job_id)
        return self._from_row(row)

    def find_latest(self, *, file_id: str, version_id: str) -> ProcessingJob | None:
        """返回指定文件版本最近创建的任务，不存在时返回 None。"""
        with self.lock:
            row = self.connection.execute(
                """
                SELECT * FROM processing_jobs
                WHERE file_id = ? AND version_id = ?
                ORDER BY created_at DESC LIMIT 1
                """,
                (file_id, version_id),
            ).fetchone()
        return self._from_row(row) if row is not None else None

    def latest_for_file(self, file_id: str) -> ProcessingJob | None:
        with self.lock:
            row = self.connection.execute("SELECT * FROM processing_jobs WHERE file_id=? ORDER BY created_at DESC LIMIT 1",
                (file_id,)).fetchone()
        return self._from_row(row) if row else None

    def prepare_index_backup(self, job_id: str, records: list[dict]) -> list[dict]:
        """发布前持久保存旧索引；进程中断后也能恢复上一成功版本。"""
        with self.lock, self.connection:
            row = self.connection.execute("SELECT index_backup_json FROM processing_jobs WHERE id=?", (job_id,)).fetchone()
            if row[0] is not None:
                return json.loads(row[0])
            self.connection.execute("UPDATE processing_jobs SET index_backup_json=? WHERE id=?",
                (json.dumps(records, ensure_ascii=False), job_id))
        return records

    def version_published(self, file_id: str, version_id: str | None, *, current: bool = False) -> bool:
        """查询正文只使用已成功发布的版本；无任务的历史索引保留原兼容口径。"""
        if self.is_withdrawn(file_id):
            return False
        if self.latest_for_file(file_id) is None:
            return True
        if current:
            active = self.active_completed(file_id)
            return bool(active and active.version_id == version_id)
        with self.lock:
            return self.connection.execute("SELECT 1 FROM processing_jobs WHERE file_id=? AND version_id=? AND status='completed'",
                (file_id, version_id)).fetchone() is not None

    def latest_completed_docs(self) -> list[tuple[str, str]]:
        """每个 file_id 取最新一次 completed 的 (file_id, version_id)。

        索引重建（app/kb/rebuild.py）的权威文档清单：只认 completed——
        失败/进行中的任务不代表 derived 产物完整可用。同文件多版本时
        created_at 最近的胜出（ISO 时间串按字典序即时间序）。
        """
        with self.lock:
            rows = self.connection.execute(
                """
                SELECT file_id, version_id
                FROM processing_jobs
                WHERE status = 'completed'
                ORDER BY file_id, created_at DESC
                """
            ).fetchall()
        picked: list[tuple[str, str]] = []
        seen: set[str] = set()
        for row in rows:
            if row["file_id"] in seen:
                continue
            seen.add(row["file_id"])
            active = self.active_completed(row["file_id"])
            if active:
                picked.append((active.file_id, active.version_id))
        return picked

    def list_recent(self, *, limit: int = 20) -> list[ProcessingJob]:
        """按创建时间倒序返回最近任务，并限制查询数量。"""
        bounded_limit = max(1, min(limit, 100))
        with self.lock:
            rows = self.connection.execute(
                "SELECT * FROM processing_jobs ORDER BY created_at DESC LIMIT ?",
                (bounded_limit,),
            ).fetchall()
        return [self._from_row(row) for row in rows]

    def list_documents(self, *, limit: int = 200) -> list[list[ProcessingJob]]:
        """按 file_id 聚合任务历史，返回最近更新的若干文档。

        每个文档返回其全部任务（created_at 倒序），路由据此取「最近一次任务」
        与「最近一次成功版本」——两者分开，才能在更新失败时继续读上一版。
        """
        bounded = max(1, min(limit, 2000))
        with self.lock:
            rows = self.connection.execute(
                """
                SELECT * FROM processing_jobs
                WHERE file_id IN (
                    SELECT file_id FROM processing_jobs
                    WHERE file_id NOT IN (SELECT file_id FROM document_lifecycle WHERE withdrawn != 0)
                    GROUP BY file_id
                    ORDER BY MAX(updated_at) DESC
                    LIMIT ?
                )
                ORDER BY created_at DESC, id DESC
                """,
                (bounded,),
            ).fetchall()
        groups: dict[str, list[ProcessingJob]] = {}
        for row in rows:
            job = self._from_row(row)
            if self.is_withdrawn(job.file_id):
                continue
            groups.setdefault(job.file_id, []).append(job)
        return list(groups.values())

    def claim(self, job_id: str) -> ProcessingJob | None:
        now = _now()
        with self.lock, self.connection:
            job = self.get(job_id)
            if self.is_withdrawn(job.file_id):
                return None
            newer = self.connection.execute(
                "SELECT 1 FROM processing_jobs WHERE file_id=? AND created_at>? LIMIT 1",
                (job.file_id, job.created_at)).fetchone()
            if newer and job.status == "queued":
                self.connection.execute("""UPDATE processing_jobs SET status='failed', stage='superseded',
                    error_code='Superseded', error_message='已有更新的入库任务', updated_at=?, finished_at=? WHERE id=?""",
                    (now, now, job_id))
                return None
            cursor = self.connection.execute(
                """
                UPDATE processing_jobs
                SET status = 'processing', stage = 'starting', progress = 1,
                    started_at = ?, finished_at = NULL, updated_at = ?,
                    error_code = NULL, error_message = NULL
                WHERE id = ? AND status = 'queued'
                """,
                (now, now, job_id),
            )
            if cursor.rowcount != 1:
                return None
        return self.get(job_id)

    def update_progress(self, job_id: str, *, stage: str, progress: int) -> None:
        progress = max(1, min(progress, 99))
        with self.lock, self.connection:
            cursor = self.connection.execute(
                """
                UPDATE processing_jobs
                SET stage = ?, progress = ?, updated_at = ?
                WHERE id = ? AND status = 'processing'
                """,
                (stage, progress, _now(), job_id),
            )
            if cursor.rowcount != 1:
                raise ValueError("只有 processing 状态的任务可以更新进度")

    def complete(self, job_id: str, result: dict[str, Any]) -> None:
        now = _now()
        with self.lock, self.connection:
            cursor = self.connection.execute(
                """
                UPDATE processing_jobs
                SET status = 'completed', stage = 'completed', progress = 100,
                    result_json = ?, error_code = NULL, error_message = NULL, index_backup_json = NULL,
                    updated_at = ?, finished_at = ?
                WHERE id = ? AND status = 'processing'
                """,
                (json.dumps(result, ensure_ascii=False), now, now, job_id),
            )
            if cursor.rowcount != 1:
                raise ValueError("只有 processing 状态的任务可以完成")
            job = self.get(job_id)
            self.connection.execute("""INSERT INTO document_lifecycle(file_id, active_job_id, updated_at)
                VALUES (?, ?, ?) ON CONFLICT(file_id) DO UPDATE SET
                active_job_id=excluded.active_job_id, updated_at=excluded.updated_at""", (job.file_id, job_id, now))

    def fail(self, job_id: str, *, error_code: str, error_message: str) -> None:
        now = _now()
        with self.lock, self.connection:
            cursor = self.connection.execute(
                """
                UPDATE processing_jobs
                SET status = 'failed', stage = 'failed', error_code = ?, error_message = ?,
                    updated_at = ?, finished_at = ?
                WHERE id = ? AND status = 'processing'
                """,
                (error_code, error_message[:4000], now, now, job_id),
            )
            if cursor.rowcount != 1:
                raise ValueError("只有 processing 状态的任务可以标记失败")

    def retry(self, job_id: str, *, expected_retry_count: int | None = None) -> ProcessingJob:
        with self.lock, self.connection:
            self.connection.execute("BEGIN IMMEDIATE")
            job = self.get(job_id)
            if self.is_withdrawn(job.file_id):
                raise ValueError("来源已撤下，不能重试")
            if expected_retry_count is not None:
                if expected_retry_count < job.retry_count:
                    return job
                if expected_retry_count > job.retry_count:
                    raise ValueError("重试次数已变化，请刷新任务")
            if self.connection.execute("SELECT 1 FROM processing_jobs WHERE file_id=? AND created_at>? LIMIT 1",
                    (job.file_id, job.created_at)).fetchone():
                raise ValueError("已有更新版本，请重试最新任务")
            if job.status in {"queued", "processing"}:
                return job  # 重复请求只返回同一次执行，不增加重试计数。
            cursor = self.connection.execute(
                """
                UPDATE processing_jobs
                SET status = 'queued', stage = 'queued', progress = 0,
                    retry_count = retry_count + 1, error_code = NULL, error_message = NULL,
                    result_json = NULL, started_at = NULL, finished_at = NULL, updated_at = ?
                WHERE id = ? AND status = 'failed'
                """,
                (_now(), job_id),
            )
            if cursor.rowcount != 1:
                raise ValueError("只有 failed 状态的任务可以重试")
        return self.get(job_id)

    def recover_incomplete(self) -> list[ProcessingJob]:
        with self.lock, self.connection:
            self.connection.execute(
                """
                UPDATE processing_jobs
                SET status = 'queued', stage = 'recovered', progress = 0,
                    started_at = NULL, finished_at = NULL, updated_at = ?
                WHERE status = 'processing'
                """,
                (_now(),),
            )
            rows = self.connection.execute(
                "SELECT * FROM processing_jobs WHERE status = 'queued' ORDER BY created_at"
            ).fetchall()
        return [self._from_row(row) for row in rows]

    def counts(self) -> dict[str, int]:
        with self.lock:
            rows = self.connection.execute(
                "SELECT status, COUNT(*) AS count FROM processing_jobs GROUP BY status"
            ).fetchall()
        return {row["status"]: row["count"] for row in rows}

    @staticmethod
    def _from_row(row: sqlite3.Row) -> ProcessingJob:
        return ProcessingJob(
            id=row["id"],
            file_id=row["file_id"],
            version_id=row["version_id"],
            object_key=row["object_key"],
            filename=row["filename"],
            owner=row["owner"],
            visible_depts=row["visible_depts"],
            source_binding=json.loads(row["source_binding_json"]) if row["source_binding_json"] else None,
            source_snapshot_key=row["source_snapshot_key"],
            owner_authority=row["owner_authority"],
            owner_subject=row["owner_subject"],
            owner_issuer=row["owner_issuer"],
            status=row["status"],
            stage=row["stage"],
            progress=row["progress"],
            retry_count=row["retry_count"],
            error_code=row["error_code"],
            error_message=row["error_message"],
            result=json.loads(row["result_json"]) if row["result_json"] else None,
            created_at=row["created_at"],
            updated_at=row["updated_at"],
            started_at=row["started_at"],
            finished_at=row["finished_at"],
        )
