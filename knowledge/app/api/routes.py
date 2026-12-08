"""知识服务 API：异步文档处理、产物读取、兼容入库和检索。"""
from __future__ import annotations

import json
import logging
import uuid
from pathlib import PurePosixPath
from urllib.parse import quote

from botocore.exceptions import ClientError
from fastapi import APIRouter, HTTPException, Request, Response, status
from fastapi.responses import JSONResponse

from app.api.schemas import (
    ArtifactManifestResponse,
    DocumentListResponse,
    IngestRequest,
    IngestResponse,
    ProcessDocumentRequest,
    ProcessDriveDocumentRequest,
    ProcessingJobResponse,
    RetryJobRequest,
    QueryRequest,
    QueryResponse,
    RetrievedChunk,
)
from app.kb.chunker import chunk_text
from app.auth.identity import personal_identity
from app.parsing.extractor import extract_text
from app.parsing.rules import load_rules
from app.rag.access import KnowledgeAccess, managed_key
from app.rag.permissions import can_view_document, effective_doc_ids, visible_doc_ids
from app.services import AppServices

logger = logging.getLogger(__name__)
router = APIRouter()


def _services(request: Request) -> AppServices:
    return request.app.state.services


def _job_response(job) -> ProcessingJobResponse:
    return ProcessingJobResponse.model_validate(job.to_dict())


def _is_missing_object(exc: ClientError) -> bool:
    code = str(exc.response.get("Error", {}).get("Code", ""))
    return code in {"404", "NoSuchKey", "NoSuchObject", "NotFound"}


def _visible_manifest(request: Request, file_id: str, version_id: str) -> dict:
    """读取 manifest 并校验当前登录用户的文档可见性。

    产物体与检索走同一套归属/部门语义；未登录（本地 lab、auth 关闭）保持
    历史行为不过滤。
    """
    services = _services(request)
    if not services.job_store.version_published(file_id, version_id):
        raise HTTPException(404, "该版本尚未成功发布或已撤下")
    try:
        manifest = services.pipeline.read_manifest(file_id, version_id)
    except FileNotFoundError as exc:
        raise HTTPException(status.HTTP_404_NOT_FOUND, "派生产物不存在") from exc
    except ClientError as exc:
        if _is_missing_object(exc):
            raise HTTPException(status.HTTP_404_NOT_FOUND, "派生产物不存在") from exc
        raise
    KnowledgeAccess(services, request).require(manifest)
    manifest["can_download"] = KnowledgeAccess(services, request).decisions([manifest], "download")[0]
    return manifest


@router.get("/stats")
def stats(request: Request, days: int = 30) -> dict:
    """管理员汇总页的聚合统计（QueryLog + 文档规模）。

    刻意只出聚合计数与文档 ID 热度，不返回盲区问题明细——问题文本的可见性
    沿用驾驶舱口径（回环 only），这里的数字走桌面端管理页（可能跨网段）。
    """
    services = _services(request)
    days = max(1, min(days, 90))
    summary = services.query_log.stats(days=days)
    return {
        "days": days,
        "total_queries": summary["total_queries"],
        "recent_queries": summary["recent_queries"],
        "blind_spot_count": len(summary["blind_spots"]),
        "generation": summary["generation"],
        "most_cited_docs": summary["most_cited_docs"],
        "documents": services.vector_store.count(),
        "llm": "configured" if services.generator else "absent",
    }


@router.get("/health")
def health(request: Request) -> dict:
    services = _services(request)
    # liveness 不读远端索引/对象存储/SQLite；可选能力探测也不能使进程探针失败。
    try:
        asr_capability = _asr_capability(services)
    except Exception:
        asr_capability = {"available": False, "provider": "funasr", "reason": "能力暂不可确认"}
    try:
        ocr = services.ocr.capability().to_dict() if services.ocr else {"available": False, "provider": "unknown"}
        if ocr.get("reason"):
            ocr["reason"] = "能力暂不可用"
    except Exception:
        ocr = {"available": False, "provider": "unknown", "reason": "能力暂不可确认"}
    records = getattr(services.vector_store, "records", None)
    return {
        "status": "ok",
        "embedder": type(services.embedder).__name__,
        "llm": "configured" if services.generator else "absent",
        "auth": bool(services.config.auth_enabled),
        "watch_dirs": len(services.watcher.directories) if services.watcher else 0,
        "ocr": ocr,
        "asr": asr_capability,
        "records": len(records) if records is not None else None,
        # 文档数与索引块数分开：面板上的“多少份文档”过去误用了 records（块数）
        "documents": len({r.get("doc_id") for r in records}) if records is not None else None,
        "jobs": None,
    }


@router.get("/ready")
def readiness(request: Request):
    """只读必需依赖探针，不生成向量、不调用 LLM、不返回异常/地址/桶/凭据。"""
    services = _services(request)
    checks = {}
    def check(name, probe):
        try:
            probe()
            checks[name] = "ok"
        except Exception:
            checks[name] = "unavailable"
    check("jobs", services.job_store.counts)
    check("index", services.vector_store.count)
    probe_storage = getattr(services.storage, "check_ready", None)
    if callable(probe_storage):
        check("storage", probe_storage)
    else:
        checks["storage"] = "unsupported"
    checks["runner"] = "unavailable" if services.job_runner.closed else "ok"
    ready = all(value == "ok" for value in checks.values())
    return JSONResponse({"status": "ready" if ready else "not_ready", "checks": checks},
                        status_code=200 if ready else 503)


def _asr_capability(services: AppServices) -> dict:
    """/health 声明听记能力（照 OCR 模式）；funasr 探测不真正 import（避免拉起 torch）。"""
    from app.meetings.engine import funasr_importable

    if services.meetings is None:
        return {"available": False, "provider": "funasr", "reason": "未启用（ASR_ENABLED=false）"}
    if not funasr_importable():
        return {"available": False, "provider": "funasr", "reason": "funasr 未安装（requirements-asr.txt）"}
    return {"available": True, "provider": "funasr", "reason": ""}


@router.get("/documents", response_model=DocumentListResponse)
def list_documents(request: Request, limit: int = 200) -> dict:
    """知识库文档清单：最新任务状态 + 最近一次成功版本。

    与 /query 同一套可见性判据；ready 与 status 分开，更新失败时仍能读上一版。
    """
    services = _services(request)
    user = getattr(request.state, "user", None)
    documents = []
    groups = services.job_store.list_documents(limit=limit)
    access = KnowledgeAccess(services, request)
    metadata = [jobs[0].to_dict() for jobs in groups]
    readable = access.decisions(metadata)
    downloadable = access.decisions(metadata, "download")
    for index, jobs in enumerate(groups):
        latest = jobs[0]
        if not readable[index]:
            continue
        last_completed = services.job_store.active_completed(latest.file_id)
        result = (last_completed.result if last_completed else None) or {}
        documents.append({
            "job_id": latest.id,
            "file_id": latest.file_id,
            "version_id": latest.version_id,
            "filename": latest.filename,
            "status": latest.status,
            "stage": latest.stage,
            "progress": latest.progress,
            "error_code": latest.error_code,
            "error_message": latest.error_message,
            "owner": latest.owner,
            "can_download": downloadable[index],
            "retry_count": latest.retry_count,
            "can_retry": latest.status == "failed" and downloadable[index]
                and _can_retry_watched(latest, user)
                and latest.error_code not in {"SourceWithdrawn", "Superseded"},
            "updated_at": latest.updated_at,
            "ready": last_completed is not None,
            "read_version_id": last_completed.version_id if last_completed else None,
            "chunks": int(result.get("chunks") or 0),
            "characters": int(result.get("characters") or 0),
            "processed_at": result.get("processed_at"),
            "source_bytes": int(result.get("source_bytes") or 0),
        })
    return {"documents": documents}


def _guard_legacy_write(services, request, file_id, object_key=None):
    """非网盘入口不得占用受管身份，也不得覆盖他人的知识文档。"""
    from app.storage.source_policy import internal_object_key
    if internal_object_key(object_key):
        raise HTTPException(403, "内部存储对象不能直接入库，请按网盘文件身份提交")
    if file_id.startswith("drive-") or services.job_store.source_binding(file_id):
        raise HTTPException(403, "网盘文档只能经可信来源入口更新")
    if file_id.startswith("watch-") or (object_key and object_key.startswith("watched/")):
        raise HTTPException(403, "监听来源由目录监听器管理")
    if object_key:
        if (object_key != object_key.strip() or "\\" in object_key or object_key.startswith("/")
            or any(part in ("", ".", "..") for part in object_key.split("/"))):
            raise HTTPException(403, "来源键不是规范路径")
        if object_key.split("/", 1)[0].lower() in ("derived", ".recycle", ".versions"):
            raise HTTPException(403, "派生产物不能充当入库来源")
    access = KnowledgeAccess(services, request)
    for record in services.vector_store.get_doc(file_id):
        metadata = record.get("metadata") or {}
        if metadata.get("source_binding") or managed_key(metadata.get("object_key")):
            raise HTTPException(403, "不能替换受管知识来源")
        access.require(metadata)
    latest = services.job_store.latest_for_file(file_id)
    if latest:
        if latest.source_binding or managed_key(latest.object_key):
            raise HTTPException(403, "不能替换受管知识来源")
        access.require(latest.to_dict())


@router.post(
    "/documents/process",
    response_model=ProcessingJobResponse,
    status_code=status.HTTP_202_ACCEPTED,
)
def process_document(req: ProcessDocumentRequest, request: Request) -> ProcessingJobResponse:
    services = _services(request)
    _guard_legacy_write(services, request, req.file_id, req.object_key)
    if managed_key(req.object_key):
        # 历史入口只按完整源键由控制面解析，知识 ID 不参与权限绑定。
        access = KnowledgeAccess(services, request)
        binding, _ = access.bind(object_key=req.object_key)
        return process_drive_document(ProcessDriveDocumentRequest(file_id=binding["file_id"],
            version_id=binding["version_id"]), request)
    filename = req.filename or PurePosixPath(req.object_key.replace("\\", "/")).name
    if not filename:
        raise HTTPException(status.HTTP_422_UNPROCESSABLE_ENTITY, "无法从 object_key 推断文件名")

    # 2b 文件归属：带令牌时以令牌用户为准（防伪造他人归属）；仅无令牌的
    # 内部/测试调用可显式指定 owner；两者皆无为共享文档（None）
    token_user = getattr(request.state, "user", None)
    # 受管命名空间不能沿用匿名共享口径；后续绑定只信控制面身份。
    if managed_key(req.object_key) and not (token_user or {}).get("authority") == "ruoyi":
        raise HTTPException(status.HTTP_403_FORBIDDEN, "网盘来源需要控制面登录和可信绑定")
    owner = (token_user or {}).get("username") or req.owner
    if token_user and req.owner and req.owner != owner:
        logger.info("入库归属以令牌用户为准: token=%s 请求 owner=%s 被忽略", owner, req.owner)

    job, created = services.job_store.create_or_get(
        file_id=req.file_id,
        version_id=req.version_id,
        object_key=req.object_key,
        filename=filename,
        **personal_identity(token_user, req.owner),
        # 声明者即归属者（owner 已被令牌锁定），部门串归一为逗号分隔
        visible_depts=",".join(req.visible_depts) if req.visible_depts else None,
        force=req.force,
    )
    if created or job.status == "queued":
        services.job_runner.submit(job.id)
    return _job_response(job)


@router.post("/documents/process-drive", response_model=ProcessingJobResponse, status_code=202)
def process_drive_document(req: ProcessDriveDocumentRequest, request: Request):
    """网盘入库：定位参数由控制面验身份、版本与来源，入队前冻结核验正文。"""
    services = _services(request)
    access = KnowledgeAccess(services, request)
    binding, filename = access.bind(file_id=req.file_id, version_id=req.version_id)
    file_id = f"drive-{binding['file_id']}"
    version_id = f"v{binding['version_id']}-{binding['source_sha256'][:16]}"
    snapshot = access.freeze(binding, file_id, version_id)
    job, created = services.job_store.create_or_get(file_id=file_id, version_id=version_id,
        object_key=binding["object_key"], filename=filename or PurePosixPath(binding["object_key"]).name,
        source_binding=binding, source_snapshot_key=snapshot)
    if created or job.status == "queued":
        services.job_runner.submit(job.id)
    return _job_response(job)


@router.get("/jobs/{job_id}", response_model=ProcessingJobResponse)
def get_job(job_id: str, request: Request) -> ProcessingJobResponse:
    try:
        job = _services(request).job_store.get(job_id)
    except KeyError as exc:
        raise HTTPException(status.HTTP_404_NOT_FOUND, "任务不存在") from exc
    KnowledgeAccess(_services(request), request).require(job.to_dict())
    return _job_response(job)


def _can_retry_watched(job, user) -> bool:
    if not job.file_id.startswith("watch-"):
        return True
    user = user or {}
    role = user.get("authorization_role") if user.get("authority") == "ruoyi" else user.get("role")
    return role == "admin"


@router.post("/jobs/{job_id}/retry", response_model=ProcessingJobResponse, status_code=202)
def retry_job(job_id: str, request: Request, body: RetryJobRequest | None = None) -> ProcessingJobResponse:
    services = _services(request)
    try:
        existing = services.job_store.get(job_id)
        if not _can_retry_watched(existing, getattr(request.state, "user", None)):
            raise HTTPException(403, "监听任务重试需要管理员权限")
        KnowledgeAccess(services, request).require(existing.to_dict(), "download")
    except KeyError as exc:
        raise HTTPException(status.HTTP_404_NOT_FOUND, "任务不存在") from exc
    try:
        job = services.job_runner.retry(job_id, expected_retry_count=body.expected_retry_count if body else None)
    except ValueError as exc:
        raise HTTPException(status.HTTP_409_CONFLICT, str(exc)) from exc
    return _job_response(job)


@router.get(
    "/documents/{file_id}/versions/{version_id}/artifacts",
    response_model=ArtifactManifestResponse,
)
def get_artifact_manifest(file_id: str, version_id: str, request: Request) -> dict:
    return _visible_manifest(request, file_id, version_id)


@router.get("/documents/{file_id}/versions/{version_id}/view")
def get_document_view(file_id: str, version_id: str, request: Request) -> dict:
    """阅读页数据：manifest + 结构化正文（document.json）。

    正文按块返回，块内自带 source（页码/工作表/幻灯片/段落），前端据此做
    引用定位与高亮，不需要再解析 Markdown。
    """
    manifest = _visible_manifest(request, file_id, version_id)
    try:
        content, _ = _services(request).pipeline.read_artifact(file_id, version_id, "document.json")
    except (KeyError, FileNotFoundError) as exc:
        raise HTTPException(status.HTTP_404_NOT_FOUND, "正文产物不存在") from exc
    except ClientError as exc:
        if _is_missing_object(exc):
            raise HTTPException(status.HTTP_404_NOT_FOUND, "正文产物不存在") from exc
        raise
    return {"manifest": manifest, "document": json.loads(content.decode("utf-8"))}


@router.get("/documents/{file_id}/versions/{version_id}/source")
def get_document_source(file_id: str, version_id: str, request: Request) -> Response:
    """下载入库原件；可见性判据与阅读页一致。"""
    services = _services(request)
    manifest = _visible_manifest(request, file_id, version_id)
    KnowledgeAccess(services, request).require(manifest, "download")
    binding = KnowledgeAccess(services, request).binding_of(manifest)
    object_key = manifest.get("source_snapshot_key") or manifest.get("object_key")
    if binding and not manifest.get("source_snapshot_key"):
        raise HTTPException(403, "来源快照缺失，请重新入库")
    if not object_key:
        raise HTTPException(status.HTTP_404_NOT_FOUND, "原件不存在")
    try:
        content = services.storage.read(object_key, max_bytes=services.config.max_source_bytes)
    except FileNotFoundError as exc:
        raise HTTPException(status.HTTP_404_NOT_FOUND, "原件不存在") from exc
    except ValueError as exc:
        # max_source_bytes 超限（RustFSStorage/FakeStorage 都抛 ValueError）
        raise HTTPException(status.HTTP_413_REQUEST_ENTITY_TOO_LARGE, str(exc)) from exc
    except ClientError as exc:
        if _is_missing_object(exc):
            raise HTTPException(status.HTTP_404_NOT_FOUND, "原件不存在") from exc
        raise
    filename = manifest.get("filename") or f"{file_id}.bin"
    media_type = manifest.get("media_type") or "application/octet-stream"
    return Response(
        content=content,
        media_type=media_type,
        headers={"Content-Disposition": f"attachment; filename*=UTF-8''{quote(filename, safe='')}"},
    )


@router.get("/documents/{file_id}/versions/{version_id}/artifacts/{name}")
def get_artifact(file_id: str, version_id: str, name: str, request: Request) -> Response:
    _visible_manifest(request, file_id, version_id)
    try:
        content, content_type = _services(request).pipeline.read_artifact(file_id, version_id, name)
    except KeyError as exc:
        raise HTTPException(status.HTTP_404_NOT_FOUND, "不支持的派生产物名称") from exc
    except FileNotFoundError as exc:
        raise HTTPException(status.HTTP_404_NOT_FOUND, "派生产物不存在") from exc
    except ClientError as exc:
        if _is_missing_object(exc):
            raise HTTPException(status.HTTP_404_NOT_FOUND, "派生产物不存在") from exc
        raise
    return Response(content=content, media_type=content_type)


@router.get("/cleaning/rules")
def cleaning_rules(request: Request) -> dict:
    """当前生效的清洗规则集（只读）。规则治理（按租户配置、审计）属于里程碑 2 的
    Java 控制面；当前通过 data/cleaning_rules.json 覆盖内置默认。"""
    services = _services(request)
    engine = load_rules(services.config.cleaning_rules_path)
    return {
        "source": services.config.cleaning_rules_path,
        "rules": [rule.to_dict() for rule in engine.rules],
        "warnings": engine.load_warnings,
    }


@router.post("/ingest", response_model=IngestResponse)
def ingest(req: IngestRequest, request: Request) -> IngestResponse:
    """保留旧同步接口供手工验证；正式文件管线使用 /documents/process。"""
    services = _services(request)
    doc_id = req.doc_id or str(uuid.uuid4())
    _guard_legacy_write(services, request, doc_id, req.key)
    if services.job_store.latest_for_file(doc_id):
        raise HTTPException(409, "已有版本化任务，请通过 documents/process 更新")
    if managed_key(req.key):
        # 同步接口不接收受管来源正文；迁移到异步可信绑定入口，避免洗掉 ACL。
        raise HTTPException(403, "网盘来源请使用 documents/process-drive 入库")

    if req.source == "text":
        if not req.content:
            raise HTTPException(status.HTTP_400_BAD_REQUEST, "source=text 需要 content")
        filename = req.filename or f"{doc_id}.txt"
        text = req.content
    else:
        if not req.key:
            raise HTTPException(status.HTTP_400_BAD_REQUEST, "source=rustfs 需要 key")
        filename = req.filename or PurePosixPath(req.key.replace("\\", "/")).name
        content = services.storage.read(req.key, max_bytes=services.config.max_source_bytes)
        text = extract_text(filename, content)

    chunks = chunk_text(text, services.config.chunk_size, services.config.chunk_overlap)
    if not chunks:
        raise HTTPException(status.HTTP_422_UNPROCESSABLE_ENTITY, "文档解析后无可用文本")

    # 与首次模型配置互斥，避免旧模型在配置切换后写入新向量空间。
    with services.ai_config_lock:
        embeddings = services.embedder.embed(chunks)
        if len(embeddings) != len(chunks):
            raise HTTPException(status.HTTP_502_BAD_GATEWAY, "Embedding 返回数量不正确")
        items = [
            {
                "id": f"{doc_id}:{index}",
                "doc_id": doc_id,
                "text": chunk,
                "metadata": {"filename": filename, "object_key": req.key,
                    **personal_identity(getattr(request.state, "user", None))},
                "embedding": embedding,
            }
            for index, (chunk, embedding) in enumerate(zip(chunks, embeddings))
        ]
        services.vector_store.replace_doc(doc_id, items)
    logger.info("入库完成: doc_id=%s filename=%s chunks=%d", doc_id, filename, len(chunks))
    return IngestResponse(doc_id=doc_id, filename=filename, chunks=len(chunks), chars=len(text))


@router.post("/query", response_model=QueryResponse)
def query(req: QueryRequest, request: Request) -> QueryResponse:
    services = _services(request)
    # 2c 权限感知：从请求令牌解析用户，服务端裁剪可见文档集合；
    # 与显式 doc_ids 求交集，交集为空时短路（不进检索层，避免空列表被当作不过滤）
    user = getattr(request.state, "user", None)
    access = KnowledgeAccess(services, request)
    # 双索引后端共用元数据快照；绑定按文档/版本查，绝不只看 owner 快照。
    scope = {}
    published = {}
    metadata_snapshot = getattr(services.vector_store, "snapshot_metadata", services.vector_store.snapshot_records)
    for record in metadata_snapshot():
        identity = (record["doc_id"], record.get("version_id"))
        if identity not in published:
            published[identity] = services.job_store.version_published(*identity, current=True)
        if not published[identity]:
            continue
        scope[record["doc_id"]] = {**(record.get("metadata") or {}), "file_id": record.get("file_id") or record["doc_id"],
            "version_id": record.get("version_id")}
    allowed = [doc_id for doc_id, visible in zip(scope, access.decisions(list(scope.values()))) if visible]
    doc_ids = effective_doc_ids(req.doc_ids, allowed)
    def authorize_contexts(contexts):
        # 检索期间可能撤权或换版，向外部精排/裁判发送正文之前再次实时裁决。
        candidates = [context for context in contexts if context.get("doc_id") in scope
                      and services.job_store.version_published(context.get("doc_id"), context.get("version_id"), current=True)]
        documents = [{**(context.get("metadata") or {}),
                      "file_id": context.get("file_id") or context.get("doc_id"),
                      "version_id": context.get("version_id")} for context in candidates]
        return [context for context, readable in zip(candidates, access.decisions(documents)) if readable]
    outcome = (
        services.orchestrator.retrieve(req.question, top_k=req.top_k, doc_ids=doc_ids,
                                       authorize_contexts=authorize_contexts)
        if doc_ids != []
        else None
    )
    contexts = outcome.contexts if outcome else []
    # 快搜与未配置 LLM 的分支同样可能经历耗时检索，返回正文前统一复核。
    checked = [{**(c.get("metadata") or {}), "file_id": c.get("file_id") or c.get("doc_id"),
                "version_id": c.get("version_id")} if c.get("doc_id") in scope else None for c in contexts]
    if any(not services.job_store.version_published(c.get("doc_id"), c.get("version_id"), current=True) for c in contexts):
        return QueryResponse(answer="知识内容已更新，请重新查询。")
    if any(document is None for document in checked) or not all(access.decisions(checked)):
        return QueryResponse(answer="知识来源权限已变化，请重新查询。")
    chunks = [
        RetrievedChunk(
            doc_id=context.get("doc_id"),
            file_id=context.get("file_id"),
            version_id=context.get("version_id"),
            filename=(context.get("metadata") or {}).get("filename"),
            score=context.get("score"),
            ingested_at=(context.get("metadata") or {}).get("ingested_at"),
            text=context["text"],
            block_ids=(context.get("metadata") or {}).get("block_ids", []),
            source_locations=(context.get("metadata") or {}).get("source_locations", []),
            extraction_methods=(context.get("metadata") or {}).get("extraction_methods", []),
        )
        for context in contexts
    ]
    strategy = outcome.strategy if outcome else ""
    degraded = outcome.degraded if outcome else None
    # 快搜模式（全局搜索面板）：只做检索，跳过生成与生成日志——响应即时
    if req.mode == "search":
        return QueryResponse(answer="", contexts=chunks, strategy=strategy, degraded=degraded)
    if not contexts:
        return QueryResponse(answer="知识库中没有找到与该问题相关的内容。", strategy=strategy, degraded=degraded)
    if services.generator is None:
        return QueryResponse(
            answer="（未配置 LLM，以下为检索到的相关片段）", contexts=chunks, strategy=strategy, degraded=degraded
        )
    result = services.generator.generate(req.question, contexts)
    # 生成可能耗时，响应前再实时复核；撤权后的正文不进入回答或引用。
    if (not all(access.decisions(checked)) or any(not services.job_store.version_published(
            c.get("doc_id"), c.get("version_id"), current=True) for c in contexts)):
        return QueryResponse(answer="知识来源权限已变化，请重新查询。", strategy=strategy, degraded=degraded)
    # 生产生成日志：用量与命中可观测（逐句忠实度分析属驾驶舱职责，生产链路不重复调 LLM）
    try:
        services.query_log.log_generation(
            question=req.question,
            strategy=strategy,
            top_k=req.top_k,
            result_count=len(contexts),
            top_score=contexts[0].get("score") or 0.0,
            file_ids_hit=[c.get("file_id", "") for c in contexts if c.get("file_id")],
            answer_length=len(result.get("answer", "")),
            faithfulness_avg=None,
            unsupported_ratio=None,
        )
    except Exception:  # 日志失败不影响问答主流程
        logger.warning("生产生成日志写入失败", exc_info=True)
    return QueryResponse(
        answer=result["answer"], sources=result["sources"], contexts=chunks, strategy=strategy, degraded=degraded
    )
