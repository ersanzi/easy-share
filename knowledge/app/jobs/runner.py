"""进程内任务执行器；本地骨架支持重启恢复，未来由 Java + 队列替换。"""
from __future__ import annotations

import logging
import threading
from concurrent.futures import ThreadPoolExecutor
from typing import Callable

from app.jobs.store import JobStore, ProcessingJob

logger = logging.getLogger(__name__)
ProgressReporter = Callable[[str, int], None]
Processor = Callable[[ProcessingJob, ProgressReporter], dict]


class JobRunner:
    def __init__(self, store: JobStore, processor: Processor, *, workers: int = 2) -> None:
        self.store = store
        self.processor = processor
        self.executor = ThreadPoolExecutor(max_workers=max(1, workers), thread_name_prefix="knowledge-job")
        self.lock = threading.Lock()
        self.active: set[str] = set()
        self.closed = False

    def start(self) -> None:
        for job in self.store.recover_incomplete():
            self.submit(job.id)

    def submit(self, job_id: str) -> None:
        with self.lock:
            if self.closed:
                raise RuntimeError("任务执行器已停止")
            if job_id in self.active:
                return
            self.active.add(job_id)
            try:
                self.executor.submit(self._run, job_id)
            except Exception:
                self.active.discard(job_id)
                raise

    def retry(self, job_id: str, *, expected_retry_count: int | None = None) -> ProcessingJob:
        job = self.store.retry(job_id, expected_retry_count=expected_retry_count)
        if job.status == "queued":
            self.submit(job_id)
        return job

    def shutdown(self) -> None:
        with self.lock:
            self.closed = True
        self.executor.shutdown(wait=True, cancel_futures=False)

    def _run(self, job_id: str) -> None:
        file_id = self.store.get(job_id).file_id
        with self.store.document_lock(file_id):
            self._run_locked(job_id)

    def _run_locked(self, job_id: str) -> None:
        vector_store = getattr(getattr(self.processor, "__self__", None), "vector_store", None)
        previous = None
        try:
            job = self.store.claim(job_id)
            if job is None:
                return
            if vector_store is not None:
                current = vector_store.get_doc(job.file_id)
                previous = self.store.prepare_index_backup(job_id, current)
                if previous != current:
                    vector_store.replace_doc(job.file_id, previous)

            def report(stage: str, progress: int) -> None:
                self.store.update_progress(job_id, stage=stage, progress=progress)

            result = self.processor(job, report)
            self.store.complete(job_id, result)
        except Exception as exc:  # 后台边界必须把异常收敛为可查询任务错误
            if previous is not None:
                try:
                    vector_store.replace_doc(job.file_id, previous)
                except Exception:
                    logger.exception("恢复成功索引失败: job_id=%s", job_id)
                    # 存储故障无法恢复时关闭整篇可见性，不能发布未完成的新版本。
                    self.store.set_withdrawn(job.file_id, True)
            logger.exception("文档处理失败: job_id=%s", job_id)
            try:
                self.store.fail(
                    job_id,
                    error_code=type(exc).__name__,
                    error_message=str(exc) or repr(exc),
                )
            except Exception:
                logger.exception("记录任务失败状态失败: job_id=%s", job_id)
        finally:
            with self.lock:
                self.active.discard(job_id)
                # failed 已提交但 active 尚未清理时收到重试，不能把 queued 永久搁置。
                if not self.closed and self.store.get(job_id).status == "queued":
                    self.active.add(job_id)
                    self.executor.submit(self._run, job_id)
