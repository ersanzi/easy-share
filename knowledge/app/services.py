"""服务组件容器：集中组装依赖，避免路由模块级单例并便于测试注入。"""
from __future__ import annotations

import logging
import threading
from dataclasses import dataclass, field

from app.ai_config import AiConfigStore, apply_overlay
from app.config import Settings, settings
from app.auth.sso import ControlPlaneSSO
from app.auth.store import UserStore
from app.jobs.runner import JobRunner
from app.jobs.store import JobStore
from app.kb.bm25 import BM25Retriever
from app.kb.contextual import DocContextBuilder, build_doc_context_builder
from app.kb.embedder import Embedder, build_embedder, discover_embedding_dim
from app.kb.query_log import QueryLog
from app.kb.reranker import Reranker, NoopReranker, build_reranker
from app.kb.store import VectorStore
from app.meetings.engine import MeetingTranscriber
from app.meetings.hotwords import HotwordStore
from app.meetings.service import MeetingService
from app.meetings.store import MeetingStore
from app.meetings.voiceprint import VoiceprintStore
from app.meetings.stream import StreamingTranscriber
from app.meetings.summarizer import MeetingSummarizer
from app.pipeline.service import DocumentPipeline
from app.ocr import OCRProvider, build_paddle_provider
from app.parsing.mineru import build_mineru_provider
from app.parsing.mineru.base import MinerUProvider
from app.parsing.pdf_router import build_pdf_router
from app.rag.generator import Generator, build_generator
from app.rag.multi_hop import MultiHopRetriever, build_multi_hop_retriever
from app.rag.orchestrator import QueryOrchestrator
from app.rag.retriever import Retriever
from app.storage.base import ObjectStorage
from app.storage.rustfs import RustFSStorage
from app.watcher.service import DirectoryWatcher

logger = logging.getLogger(__name__)


def _query_strategy(config: Settings, reranker: Reranker | NoopReranker) -> str:
    """默认混合检索在精排服务就绪后启用精排，显式其他策略保持原选择。"""
    if config.query_strategy == "hybrid" and isinstance(reranker, Reranker):
        return "hybrid_rerank"
    return config.query_strategy


@dataclass(slots=True)
class AppServices:
    config: Settings
    storage: ObjectStorage
    embedder: Embedder
    vector_store: VectorStore
    bm25: BM25Retriever
    query_log: QueryLog
    reranker: Reranker | NoopReranker
    retriever: Retriever
    orchestrator: QueryOrchestrator
    generator: Generator | None
    job_store: JobStore
    pipeline: DocumentPipeline
    job_runner: JobRunner
    ocr: OCRProvider | None = None
    mineru: MinerUProvider | None = None
    multi_hop: MultiHopRetriever | None = None
    users: UserStore | None = None
    watcher: DirectoryWatcher | None = None
    sso: ControlPlaneSSO | None = None
    meetings: MeetingService | None = None
    hotwords: HotwordStore | None = None
    voiceprints: VoiceprintStore | None = None
    streamer: StreamingTranscriber | None = None
    base_config: Settings | None = None
    ai_config_lock: threading.RLock = field(default_factory=threading.RLock)

    def ensure_streamer(self) -> StreamingTranscriber:
        """流式转写容器全局唯一：模型权重约 1GB，AI 配置热重载也不重新拉起。"""
        if self.streamer is None:
            self.streamer = StreamingTranscriber()
        return self.streamer

    def start(self) -> None:
        self.job_runner.start()
        if self.watcher is not None:
            self.watcher.start()

    def close(self) -> None:
        if self.watcher is not None:
            self.watcher.stop()
        if self.meetings is not None:
            self.meetings.shutdown()
        self.job_runner.shutdown()
        self.job_store.close()

    def reload_ai_components(self, overlay: dict) -> tuple[list[str], list[str]]:
        """校验、组装、持久化后统一切换；失败候选不得写入覆盖层。"""
        with self.ai_config_lock, self.job_runner.lock, self.vector_store.lock:
            store = AiConfigStore(self.config.runtime_config_path)
            saved = store.load() | overlay
            return self._reload_ai_components(saved, store, explicit_embedding_dim=overlay.get("embedding_dim"))

    def _reload_ai_components(self, overlay: dict, store: AiConfigStore,
                              *, explicit_embedding_dim: int | None = None) -> tuple[list[str], list[str]]:
        applied: list[str] = []
        warnings: list[str] = []
        new_config = apply_overlay(self.base_config or self.config, overlay)
        old = self.config
        # 密钥轮换不改变向量空间；从 Hash 切换为语义模型也属于空间变化。
        space_changed = (
            new_config.embedding_base_url, new_config.embedding_model, new_config.embedding_dim,
            bool(new_config.embedding_api_key),
        ) != (
            old.embedding_base_url, old.embedding_model, old.embedding_dim, bool(old.embedding_api_key),
        )
        if space_changed and (self.job_runner.active or self.vector_store.snapshot_records()):
            raise ValueError("知识索引已有内容或入库任务仍在运行，不能切换 Embedding 服务商、模型或维度；请完成索引重建后再配置。密钥轮换可直接保存。")
        semantic_ready = bool(new_config.embedding_base_url and new_config.embedding_model and new_config.embedding_api_key)
        discover_dimension = semantic_ready and (
            not (old.embedding_base_url and old.embedding_model and old.embedding_api_key)
            or (new_config.embedding_base_url, new_config.embedding_model)
            != (old.embedding_base_url, old.embedding_model)
        )
        if discover_dimension:
            dimension = discover_embedding_dim(new_config)
            if explicit_embedding_dim is not None and explicit_embedding_dim != dimension:
                raise ValueError(f"Embedding 实际输出 {dimension} 维，与显式提交的 {explicit_embedding_dim} 维不符；请移除维度覆盖后重新保存")
            new_config = new_config.model_copy(update={"embedding_dim": dimension})
            overlay = overlay | {"embedding_dim": dimension}
        elif semantic_ready and explicit_embedding_dim is not None and explicit_embedding_dim != old.embedding_dim:
            raise ValueError(f"当前 Embedding 模型已识别为 {old.embedding_dim} 维，不能手动改为 {explicit_embedding_dim} 维")
        embedding_changed = (
            new_config.embedding_base_url, new_config.embedding_model,
            new_config.embedding_api_key, new_config.embedding_dim,
        ) != (
            old.embedding_base_url, old.embedding_model, old.embedding_api_key, old.embedding_dim,
        )
        embedder = build_embedder(new_config) if embedding_changed else self.embedder
        vector_store = (
            build_vector_store(new_config)
            if new_config.embedding_dim != old.embedding_dim and new_config.milvus_uri
            else self.vector_store
        )
        retriever = Retriever(embedder, vector_store, bm25=self.bm25) if embedding_changed else self.retriever
        rerank_changed = (
            new_config.rerank_base_url, new_config.rerank_model, new_config.rerank_api_key,
        ) != (old.rerank_base_url, old.rerank_model, old.rerank_api_key)
        reranker = build_reranker(new_config) if rerank_changed else self.reranker

        llm_changed = (
            new_config.llm_base_url,
            new_config.llm_model,
            new_config.llm_api_key,
        ) != (
            self.config.llm_base_url,
            self.config.llm_model,
            self.config.llm_api_key,
        )
        generator = build_generator(new_config) if llm_changed else self.generator
        multi_hop = (
            build_multi_hop_retriever(new_config, retriever, self.bm25, query_log=self.query_log)
            if llm_changed or embedding_changed else self.multi_hop
        )
        context_builder = build_doc_context_builder(new_config) if llm_changed else self.pipeline.context_builder
        summarizer = (
            MeetingSummarizer(new_config.llm_base_url, new_config.llm_api_key, new_config.llm_model,
                              trust_env=new_config.llm_trust_env)
            if llm_changed else None
        )

        asr_changed = (
            new_config.asr_enabled,
            new_config.asr_speaker_enabled,
        ) != (
            self.config.asr_enabled,
            self.config.asr_speaker_enabled,
        )
        meetings, hotwords, voiceprints = self.meetings, self.hotwords, self.voiceprints
        if asr_changed:
            meetings = None
            if new_config.asr_enabled:
                hotwords = HotwordStore(_hotwords_path(new_config.asr_data_path))
                voiceprints = VoiceprintStore(_voiceprints_path(new_config.asr_data_path))
                meetings = MeetingService(
                    store=MeetingStore(new_config.asr_data_path),
                    transcriber=MeetingTranscriber(speaker_enabled=new_config.asr_speaker_enabled),
                    summarizer=MeetingSummarizer(new_config.llm_base_url, new_config.llm_api_key,
                        new_config.llm_model, trust_env=new_config.llm_trust_env),
                    streamer=self.ensure_streamer(), hotwords=hotwords, voiceprints=voiceprints,
                )
        # 组件构造都已成功；落盘失败时仍保留原有模型实例。
        store.save(overlay)
        self.embedder, self.vector_store, self.retriever, self.reranker = embedder, vector_store, retriever, reranker
        self.generator, self.multi_hop = generator, multi_hop
        self.pipeline.embedder, self.pipeline.vector_store = embedder, vector_store
        self.pipeline.context_builder = context_builder
        self.orchestrator = QueryOrchestrator(
            retriever=retriever, store=vector_store, bm25=self.bm25, reranker=reranker,
            multi_hop=multi_hop, query_log=self.query_log, strategy=_query_strategy(new_config, reranker),
        )
        if self.meetings is not None and llm_changed:
            self.meetings.summarizer = summarizer
        if llm_changed:
            applied.append("llm")
        if embedding_changed:
            applied.append("embedding")
        if rerank_changed:
            applied.append("rerank")
        if asr_changed:
            if self.meetings is not None:
                self.meetings.shutdown()
            self.meetings, self.hotwords, self.voiceprints = meetings, hotwords, voiceprints
            applied.append("asr")

        if not applied:
            warnings.append("配置与当前生效值一致，无需重载")
        self.config = new_config
        return applied, warnings


def _sibling_path(asr_data_path: str, filename: str) -> str:
    """听记附属表（热词/声纹）与会议数据同目录，不另开一套存储。"""
    from pathlib import PurePosixPath

    base = PurePosixPath(str(asr_data_path).replace("\\", "/"))
    return str(base.parent / filename)


def _hotwords_path(asr_data_path: str) -> str:
    return _sibling_path(asr_data_path, "hotwords.json")


def _voiceprints_path(asr_data_path: str) -> str:
    return _sibling_path(asr_data_path, "voiceprints.json")


def build_vector_store(config: Settings) -> VectorStore:
    """根据配置选择向量库实现：Milvus（生产）或 JSON 文件（开发/测试）。"""
    if config.milvus_uri:
        from app.kb.milvus_store import MilvusVectorStore

        logger.info("向量库：Milvus（%s, collection=%s）", config.milvus_uri, config.milvus_collection)
        return MilvusVectorStore(
            uri=config.milvus_uri,
            dim=config.embedding_dim,
            collection_name=config.milvus_collection,
        )
    logger.info("向量库：JSON 文件（%s）", config.vector_store_path)
    return VectorStore(config.vector_store_path)


def build_services(config: Settings = settings) -> AppServices:
    # 管理端下发的 AI 配置覆盖层（控制面推送落地的 runtime_config.json）优先于 .env；
    # 覆盖后局部变量指向生效配置，后续组件装配与 .env 直启完全同构。
    base_config = config
    config = apply_overlay(config, AiConfigStore(config.runtime_config_path).load())
    storage = RustFSStorage(
        endpoint=config.rustfs_endpoint,
        access_key=config.rustfs_access_key,
        secret_key=config.rustfs_secret_key,
        bucket=config.rustfs_bucket,
    )
    embedder = build_embedder(config)
    ocr = build_paddle_provider(enabled=config.ocr_enabled, lang=config.ocr_lang)
    mineru = build_mineru_provider(config)
    pdf_router = build_pdf_router(config.pdf_inspector_enabled)
    vector_store = build_vector_store(config)
    bm25 = BM25Retriever()
    query_log = QueryLog(config.query_log_path)
    reranker = build_reranker(config)
    retriever = Retriever(embedder, vector_store, bm25=bm25)
    generator = build_generator(config)
    multi_hop = build_multi_hop_retriever(config, retriever, bm25, query_log=query_log)
    orchestrator = QueryOrchestrator(
        retriever=retriever,
        store=vector_store,
        bm25=bm25,
        reranker=reranker,
        multi_hop=multi_hop,
        query_log=query_log,
        strategy=_query_strategy(config, reranker),
    )
    job_store = JobStore(config.job_store_path)
    users = UserStore(config.auth_db_path, token_expiry_hours=config.auth_token_expiry_hours)
    sso = (
        ControlPlaneSSO(
            config.control_plane_url,
            client_id=config.control_plane_client_id,
            users=users,
        )
        if config.control_plane_url
        else None
    )
    pipeline = DocumentPipeline(
        storage=storage,
        embedder=embedder,
        vector_store=vector_store,
        chunk_size=config.chunk_size,
        chunk_overlap=config.chunk_overlap,
        max_source_bytes=config.max_source_bytes,
        cleaning_rules_path=config.cleaning_rules_path,
        ocr_provider=ocr,
        ocr_min_text_chars=config.ocr_min_text_chars,
        mineru_provider=mineru,
        pdf_router=pdf_router,
        context_builder=build_doc_context_builder(config),
    )
    job_runner = JobRunner(job_store, pipeline.process, workers=config.job_workers)
    app_services = AppServices(
        config=config,
        base_config=base_config,
        storage=storage,
        embedder=embedder,
        vector_store=vector_store,
        bm25=bm25,
        query_log=query_log,
        reranker=reranker,
        retriever=retriever,
        orchestrator=orchestrator,
        generator=generator,
        job_store=job_store,
        pipeline=pipeline,
        job_runner=job_runner,
        ocr=ocr,
        mineru=mineru,
        multi_hop=multi_hop,
        users=users,
        sso=sso,
    )
    if config.watch_dirs:
        # 监听器持 services 引用，须在容器组装完成后创建
        app_services.watcher = DirectoryWatcher(
            app_services,
            interval_seconds=config.watch_interval_seconds,
            stable_seconds=config.watch_stable_seconds,
        )
    if config.asr_enabled:
        # 会议听记：引擎在首个任务时才拉起 FunASR 模型，这里只建轻量容器
        app_services.hotwords = HotwordStore(_hotwords_path(config.asr_data_path))
        app_services.voiceprints = VoiceprintStore(_voiceprints_path(config.asr_data_path))
        app_services.meetings = MeetingService(
            store=MeetingStore(config.asr_data_path),
            transcriber=MeetingTranscriber(speaker_enabled=config.asr_speaker_enabled),
            summarizer=MeetingSummarizer(
                config.llm_base_url,
                config.llm_api_key,
                config.llm_model,
                trust_env=config.llm_trust_env,
            ),
            streamer=app_services.ensure_streamer(),
            hotwords=app_services.hotwords,
            voiceprints=app_services.voiceprints,
        )
        logger.info("会议听记已启用（数据目录 %s）", config.asr_data_path)
    return app_services
