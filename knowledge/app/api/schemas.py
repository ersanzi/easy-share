"""请求/响应模型。"""
from __future__ import annotations

from typing import Any, Literal

from pydantic import BaseModel, Field

SAFE_ID_PATTERN = r"^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$"


class IngestRequest(BaseModel):
    source: Literal["rustfs", "text"] = "rustfs"
    key: str | None = None
    filename: str | None = None
    content: str | None = None
    doc_id: str | None = None


class IngestResponse(BaseModel):
    doc_id: str
    filename: str
    chunks: int
    chars: int


class QueryRequest(BaseModel):
    question: str = Field(min_length=1)
    top_k: int = Field(default=5, ge=1, le=100)
    doc_ids: list[str] | None = None
    # ask=检索+生成（默认）；search=仅检索（快搜面板用，跳过生成与生成日志）
    mode: str = Field(default="ask", pattern="^(ask|search)$")


class SourceRef(BaseModel):
    doc_id: str | None = None
    score: float | None = None
    ingested_at: str | None = None


class RetrievedChunk(BaseModel):
    doc_id: str | None = None
    file_id: str | None = None
    version_id: str | None = None
    filename: str | None = None
    score: float | None = None
    ingested_at: str | None = None
    text: str
    block_ids: list[str] = Field(default_factory=list)
    source_locations: list[dict[str, Any]] = Field(default_factory=list)
    extraction_methods: list[str] = Field(default_factory=list)


class QueryResponse(BaseModel):
    answer: str
    sources: list[SourceRef] = Field(default_factory=list)
    contexts: list[RetrievedChunk] = Field(default_factory=list)
    strategy: str = ""  # 实际执行的检索策略（vector/hybrid/hybrid_rerank/multi_hop，含降级后的实际值）
    degraded: str | None = None  # 配置策略不可用时的降级说明


class ProcessDocumentRequest(BaseModel):
    file_id: str = Field(pattern=SAFE_ID_PATTERN)
    version_id: str = Field(pattern=SAFE_ID_PATTERN)
    object_key: str = Field(min_length=1, max_length=1024)
    filename: str | None = Field(default=None, min_length=1, max_length=255)
    # 文档归属（用户名）。仅未携带令牌的内部调用生效；带令牌时以令牌用户为准，防止伪造他人归属
    owner: str | None = Field(default=None, min_length=1, max_length=64)
    # 文档可见部门（部门 ID 字符串列表；空/缺省=共享空间全体可见）。
    # 声明者即入库归属者（owner 已被令牌锁定），伪造声明只能"藏自己的文件"，无越权面
    visible_depts: list[str] | None = None
    force: bool = False


class ProcessDriveDocumentRequest(BaseModel):
    # 仅定位参数，必须由控制面按登录身份核验，不接受客户端来源键与归属。
    file_id: str = Field(pattern=r"^[1-9][0-9]{0,18}$")
    version_id: str = Field(pattern=r"^[0-9]{1,19}$")


class ProcessingJobResponse(BaseModel):
    id: str
    file_id: str
    version_id: str
    object_key: str
    filename: str
    owner: str | None = None
    status: Literal["queued", "processing", "completed", "failed"]
    stage: str
    progress: int
    retry_count: int
    error_code: str | None = None
    error_message: str | None = None
    result: dict[str, Any] | None = None
    created_at: str
    updated_at: str
    started_at: str | None = None
    finished_at: str | None = None


class RetryJobRequest(BaseModel):
    """以页面看到的失败次数作为幂等前置条件，重复点击不会启动下一次重试。"""

    expected_retry_count: int | None = Field(default=None, ge=0)


class DocumentSummary(BaseModel):
    """知识库清单一行：最新任务状态 + 最近一次成功版本。"""

    job_id: str
    file_id: str
    version_id: str
    filename: str
    status: Literal["queued", "processing", "completed", "failed"]
    stage: str
    progress: int
    error_code: str | None = None
    error_message: str | None = None
    owner: str | None = None
    updated_at: str
    # ready 看的是“有没有成功版本”，不是“最新任务是否成功”：
    # 更新失败时仍可读上一版，清单必须把这两件事分开表达。
    ready: bool
    read_version_id: str | None = None
    chunks: int = 0
    characters: int = 0
    processed_at: str | None = None
    source_bytes: int = 0
    can_download: bool = True
    retry_count: int = 0
    can_retry: bool = False


class DocumentListResponse(BaseModel):
    documents: list[DocumentSummary] = Field(default_factory=list)


class ArtifactManifestResponse(BaseModel):
    schema_version: int
    pipeline_version: str
    status: str
    file_id: str
    version_id: str
    filename: str
    object_key: str
    owner: str | None = None
    source_sha256: str
    source_bytes: int
    media_type: str
    blocks: int
    characters: int
    chunks: int
    warnings: list[str] = Field(default_factory=list)
    cleaning: dict[str, Any] | None = None
    ocr: dict[str, Any] | None = None
    artifacts: dict[str, str]
    source_binding: dict[str, Any] | None = None
    source_snapshot_key: str | None = None
    can_download: bool = True
    processed_at: str
