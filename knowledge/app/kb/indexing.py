"""向量索引条目构造的唯一真相源。

收口原本散落在 ``pipeline/service.py``、``kb/rebuild.py``、``api/routes.py``、
``meetings/routes.py`` 四处的切块→嵌入→向量记录组装逻辑，确保线上入库、
离线重建与会议归档严格遵循同一数据结构和数量核验契约。
"""
from __future__ import annotations

from typing import Any, Sequence

from app.kb.chunker import DocumentChunk, chunk_text
from app.kb.embedder import Embedder


def build_document_items(
    *,
    file_id: str,
    version_id: str,
    chunks: Sequence[DocumentChunk],
    embedder: Embedder,
    base_metadata: dict[str, Any],
    mismatch_message: str = "Embedding 返回数量与文本块数量不一致",
) -> list[dict[str, Any]]:
    """把结构化切块嵌入并封装为 VectorStore 记录列表（管线入库与离线重建共用）。"""
    embeddings = embedder.embed([chunk.text for chunk in chunks])
    if len(embeddings) != len(chunks):
        raise ValueError(mismatch_message)
    return [
        {
            "id": f"{file_id}:{version_id}:{index}",
            "doc_id": file_id,
            "file_id": file_id,
            "version_id": version_id,
            "text": chunk.text,
            "metadata": {
                **base_metadata,
                **chunk.metadata(),
            },
            "embedding": embedding,
        }
        for index, (chunk, embedding) in enumerate(zip(chunks, embeddings))
    ]


def build_text_items(
    *,
    doc_id: str,
    text: str,
    embedder: Embedder,
    chunk_size: int,
    chunk_overlap: int,
    metadata: dict[str, Any],
) -> list[dict[str, Any]]:
    """把纯文本切块、嵌入并封装为 VectorStore 记录列表（直传入库与会议归档共用）。

    若切块为空返回空列表，由调用方按业务语义返回 422；嵌入数量不匹配抛 ValueError。
    """
    chunks = chunk_text(text, chunk_size, chunk_overlap)
    if not chunks:
        return []
    embeddings = embedder.embed(chunks)
    if len(embeddings) != len(chunks):
        raise ValueError("Embedding 返回数量不正确")
    return [
        {
            "id": f"{doc_id}:{index}",
            "doc_id": doc_id,
            "text": chunk,
            "metadata": dict(metadata),
            "embedding": embedding,
        }
        for index, (chunk, embedding) in enumerate(zip(chunks, embeddings))
    ]
