"""回归测试：向量记录构造、RuoYi HTTP 协议层与 SQLite 连接初始化的唯一权威实现。"""
from __future__ import annotations

import json
import urllib.request
from pathlib import Path

import pytest

from app.auth.ruoyi_http import call_ruoyi_json
from app.db import open_sqlite, sqlite_transaction
from app.kb.chunker import DocumentChunk
from app.kb.embedder import HashEmbedder
from app.kb.indexing import build_document_items, build_text_items


def test_build_document_items_produces_stable_schema_and_checks_length():
    embedder = HashEmbedder(dim=8)
    chunks = [
        DocumentChunk(text="第一段正文", block_ids=["b1"]),
        DocumentChunk(text="第二段正文", block_ids=["b2"]),
    ]
    items = build_document_items(
        file_id="f-1",
        version_id="v-2",
        chunks=chunks,
        embedder=embedder,
        base_metadata={"filename": "spec.md", "owner": "alice"},
    )
    assert len(items) == 2
    assert items[0]["id"] == "f-1:v-2:0"
    assert items[0]["doc_id"] == "f-1"
    assert items[0]["file_id"] == "f-1"
    assert items[0]["version_id"] == "v-2"
    assert items[0]["metadata"]["filename"] == "spec.md"
    assert items[0]["metadata"]["block_ids"] == ["b1"]
    assert len(items[0]["embedding"]) == 8

    class BrokenEmbedder:
        def embed(self, texts):
            return [[0.1] * 8]  # 少于 len(chunks)

    with pytest.raises(ValueError, match="数量"):
        build_document_items(
            file_id="f-1",
            version_id="v-2",
            chunks=chunks,
            embedder=BrokenEmbedder(),
            base_metadata={},
        )


def test_build_text_items_empty_and_normal():
    embedder = HashEmbedder(dim=8)
    assert build_text_items(
        doc_id="m-1", text="   ", embedder=embedder, chunk_size=100, chunk_overlap=20, metadata={}
    ) == []

    items = build_text_items(
        doc_id="m-1",
        text="这是一段会议归档摘要内容。",
        embedder=embedder,
        chunk_size=100,
        chunk_overlap=20,
        metadata={"filename": "meeting.md", "owner": "bob"},
    )
    assert len(items) == 1
    assert items[0]["id"] == "m-1:0"
    assert items[0]["metadata"] == {"filename": "meeting.md", "owner": "bob"}


def test_call_ruoyi_json_sets_headers_and_decodes_json(monkeypatch):
    seen = {}

    class DummyResp:
        def __enter__(self):
            return self

        def __exit__(self, *args):
            return False

        def read(self):
            return json.dumps({"code": 200, "data": {"ok": True}}).encode()

    def fake_urlopen(req, timeout=0):
        seen["url"] = req.full_url
        seen["method"] = req.get_method()
        seen["auth"] = req.get_header("Authorization")
        seen["clientid"] = req.get_header("Clientid")
        seen["timeout"] = timeout
        seen["body"] = req.data
        return DummyResp()

    monkeypatch.setattr(urllib.request, "urlopen", fake_urlopen)
    payload = call_ruoyi_json(
        "http://ruoyi.local/",
        "/easyshare/test",
        client_id="cid-1",
        method="POST",
        token="jwt-1",
        body={"k": "v"},
        timeout=3.5,
    )
    assert payload == {"code": 200, "data": {"ok": True}}
    assert seen["url"] == "http://ruoyi.local/easyshare/test"
    assert seen["method"] == "POST"
    assert seen["auth"] == "Bearer jwt-1"
    assert seen["clientid"] == "cid-1"
    assert seen["timeout"] == 3.5
    assert json.loads(seen["body"].decode()) == {"k": "v"}


def test_sqlite_helpers_enable_wal_and_close(tmp_path: Path):
    db_path = str(tmp_path / "nested" / "test.db")
    with sqlite_transaction(db_path) as conn:
        mode = conn.execute("PRAGMA journal_mode").fetchone()[0]
        assert str(mode).lower() == "wal"
        conn.execute("CREATE TABLE kv (k TEXT PRIMARY KEY, v TEXT)")
        conn.execute("INSERT INTO kv VALUES ('a', '1')")

    conn2 = open_sqlite(db_path)
    try:
        row = conn2.execute("SELECT v FROM kv WHERE k='a'").fetchone()
        assert row["v"] == "1"
    finally:
        conn2.close()
