"""双后端内容修订与失败写入的事务边界。"""
from __future__ import annotations

import copy
import threading

import pytest

from app.kb.bm25 import BM25Retriever
from app.kb.milvus_store import MilvusVectorStore
from app.kb.store import VectorStore


def record(text="oldquartz", **metadata):
    return {"id": "one", "doc_id": "doc", "file_id": "doc", "version_id": "v1", "text": text,
            "embedding": [1.0, 0.0], "metadata": metadata}


def test_metadata_change_invalidates_lexical_snapshot_and_failed_save_keeps_old(tmp_path, monkeypatch):
    store = VectorStore(str(tmp_path / "vectors.json"))
    bm25 = BM25Retriever()
    store.replace_doc("doc", [record(owner="old")])
    assert bm25.query_store(store, "oldquartz")[0]["metadata"]["owner"] == "old"
    store.replace_doc("doc", [record(owner="new")])
    assert bm25.query_store(store, "oldquartz")[0]["metadata"]["owner"] == "new"
    revision, _ = store.snapshot_with_revision()
    def fail():
        raise OSError("disk full")
    monkeypatch.setattr(store, "_save", fail)
    with pytest.raises(OSError):
        store.replace_doc("doc", [record("newzephyr")])
    assert store.snapshot_with_revision()[0] == revision
    assert bm25.query_store(store, "oldquartz")
    assert not bm25.query_store(store, "newzephyr")


class FakeMilvus:
    def __init__(self):
        self.rows = [MilvusVectorStore._to_row(record())]
        self.fail_next_insert = False
        self.iterator_closed = False

    def query_iterator(self, **kwargs):
        assert kwargs["consistency_level"] == "Strong"
        rows = copy.deepcopy(self.rows)
        backend = self
        class Cursor:
            def next(self):
                result = rows[:1]
                del rows[:1]
                return result
            def close(self):
                backend.iterator_closed = True
        return Cursor()

    def delete(self, **kwargs):
        self.rows = []

    def insert(self, *, collection_name, data):
        if self.fail_next_insert:
            self.fail_next_insert = False
            self.rows.extend(data[:1])
            raise OSError("partial insert")
        self.rows.extend(data)


def milvus():
    backend = FakeMilvus()
    store = MilvusVectorStore.__new__(MilvusVectorStore)
    store.lock = threading.RLock()
    store.collection_name = "fixture"
    store._get_client = lambda: backend
    return store, backend


def test_milvus_external_same_count_update_invalidates_bm25():
    store, backend = milvus()
    bm25 = BM25Retriever()
    assert bm25.query_store(store, "oldquartz")
    backend.rows = [MilvusVectorStore._to_row(record("newzephyr"))]
    assert bm25.query_store(store, "newzephyr")
    assert not bm25.query_store(store, "oldquartz")
    assert backend.iterator_closed


def test_milvus_partial_insert_restores_previous_vectors():
    store, backend = milvus()
    before = store.get_doc("doc")
    backend.fail_next_insert = True
    with pytest.raises(OSError):
        store.replace_doc("doc", [record("newzephyr")])
    assert store.get_doc("doc") == before
    assert store.get_doc("doc")[0]["embedding"] == [1.0, 0.0]
