"""词法热查询的修订、排序和外部正文披露边界。"""
from __future__ import annotations

import copy
import math
import random
from collections import Counter

import pytest

from app.kb.bm25 import BM25Retriever, _tokenize
from app.kb.store import VectorStore
from app.rag.orchestrator import QueryOrchestrator


def row(identity="one", text="rarequartz policy"):
    return {"id": identity, "doc_id": identity, "text": text,
            "metadata": {"owner": "old"}, "embedding": [1.0, 0.0]}


def test_warm_lexical_query_does_not_request_full_snapshot(tmp_path, monkeypatch):
    store = VectorStore(str(tmp_path / "vectors.json"))
    store.add([row()])
    bm25 = BM25Retriever()
    bm25.query_store(store, "rarequartz")
    def forbidden():
        raise AssertionError("热查询不应读取全库快照")
    monkeypatch.setattr(store, "snapshot_with_revision", forbidden)
    assert bm25.query_store(store, "rarequartz")


def test_external_reranker_only_receives_reauthorized_candidates():
    class Retriever:
        def retrieve(self, *args, **kwargs):
            return [row()]
    class Lexical:
        def query_store(self, *args, **kwargs):
            return [row()]
    class Reranker:
        def rerank(self, *args):
            raise AssertionError("已撤权正文不得发送给精排")
    orchestrator = QueryOrchestrator(retriever=Retriever(), store=None, bm25=Lexical(),
                                     reranker=Reranker(), strategy="hybrid_rerank")
    outcome = orchestrator.retrieve("policy", authorize_contexts=lambda records: [])
    assert outcome.contexts == []


def test_records_read_snapshot_cannot_mutate_store(tmp_path):
    store = VectorStore(str(tmp_path / "vectors.json"))
    store.add([row()])
    store.records[0]["text"] = "tampered"
    assert store.snapshot_records()[0]["text"] == "rarequartz policy"
    store.query([1.0, 0.0])[0]["metadata"]["owner"] = "tampered"
    assert store.get_doc("one")[0]["metadata"]["owner"] == "old"


def test_lexical_snapshot_isolated_and_failed_commit_keeps_revision(tmp_path, monkeypatch):
    store = VectorStore(str(tmp_path / "vectors.json"))
    original = row()
    store.add([original])
    original["metadata"]["owner"] = "tampered"
    revision, snapshot = store.snapshot_with_revision()
    assert "embedding" not in snapshot[0]
    snapshot[0]["metadata"]["owner"] = "tampered"
    assert store.snapshot_with_revision()[1][0]["metadata"]["owner"] == "old"
    def fail():
        raise OSError("disk full")
    monkeypatch.setattr(store, "_save", fail)
    with pytest.raises(OSError):
        store.replace_doc("one", [row(text="changed")])
    assert store.snapshot_if_changed(revision) is None
    restarted = VectorStore(store.path)
    assert restarted.snapshot_with_revision() == store.snapshot_with_revision()


def test_inverted_scores_match_full_scan_oracle():
    rng = random.Random(27)
    words = ["policy", "travel", "quartz", "报", "销", "1.2%"]
    records = [row(str(index), " ".join(rng.choices(words, k=rng.randrange(1, 40))))
               for index in range(150)]
    records += [row("tie1", "tievalue"), row("tie2", "tievalue")]
    bm25 = BM25Retriever()
    bm25.rebuild(records)
    frequencies = [Counter(_tokenize(record["text"])) for record in records]
    lengths = [sum(freq.values()) for freq in frequencies]
    average = sum(lengths) / len(records)
    df = Counter(term for freq in frequencies for term in freq)
    def oracle(question, top_k, allowed):
        scored = []
        for index, freq in enumerate(frequencies):
            if allowed and records[index]["doc_id"] not in allowed:
                continue
            score = 0.0
            for term in _tokenize(question):
                if term in freq:
                    idf = math.log((len(records) - df[term] + 0.5) / (df[term] + 0.5) + 1)
                    score += idf * freq[term] * 2.5 / (freq[term] + 1.5 * (0.25 + 0.75 * lengths[index] / average))
            if score > 0:
                scored.append((index, score))
        return [(records[index]["id"], round(score, 4))
                for index, score in sorted(scored, key=lambda pair: pair[1], reverse=True)[:top_k]]
    for question in ["tievalue", "missing", "policy policy travel", "报销 1.2%"] + [" ".join(rng.choices(words, k=6)) for _ in range(30)]:
        for allowed in [None, [str(index) for index in range(0, 150, 3)], []]:
            actual = bm25.query(question, 7, allowed)
            assert [(record["id"], record["score"]) for record in actual] == oracle(question, 7, allowed)


def test_multihop_rechecks_collected_contexts_before_each_judge():
    from app.rag.multi_hop import MultiHopRetriever
    class Retriever:
        def retrieve(self, *args, **kwargs):
            return [row()]
    class Lexical:
        def query(self, *args, **kwargs):
            return []
    class Judge:
        def __init__(self):
            self.calls = 0
        def judge(self, question, records):
            self.calls += 1
            assert records
            return {"sufficient": False, "next_query": "policy"}
    checks = []
    def authorize(records):
        checks.append(copy.deepcopy(records))
        return records if len(checks) == 1 else []
    judge = Judge()
    multi = MultiHopRetriever(retriever=Retriever(), bm25=Lexical(), judge=judge, max_hops=3)
    result = multi.retrieve("policy", authorize_contexts=authorize)
    assert len(checks) == 2
    assert judge.calls == 1
    assert result.contexts == []


def test_concurrent_replacement_keeps_text_metadata_and_revision_together(tmp_path):
    from concurrent.futures import ThreadPoolExecutor
    store = VectorStore(str(tmp_path / "vectors.json"))
    store._save = lambda: None
    bm25 = BM25Retriever()
    def replace():
        for index in range(80):
            value = row(text=f"policy version{index}")
            value["metadata"]["version_marker"] = index
            store.replace_doc("one", [value])
    def retrieve():
        for _ in range(100):
            results = bm25.query_store(store, "policy")
            if results:
                marker = results[0]["metadata"]["version_marker"]
                assert results[0]["text"] == f"policy version{marker}"
                results[0]["metadata"]["version_marker"] = -1
    with ThreadPoolExecutor(max_workers=3) as executor:
        tasks = [executor.submit(replace), executor.submit(retrieve), executor.submit(retrieve)]
        for task in tasks:
            task.result()


def test_production_scope_checks_each_document_version_once(tmp_path, monkeypatch):
    from fastapi.testclient import TestClient
    from app.main import create_app
    from tests.helpers import make_services
    services = make_services(tmp_path)
    records = []
    for index in range(100):
        value = row(str(index))
        value.update(doc_id="one", file_id="one", version_id="v1", embedding=[0.1] * 32)
        records.append(value)
    services.vector_store.add(records)
    calls = []
    original = services.job_store.version_published
    def published(*args, **kwargs):
        calls.append(args)
        return original(*args, **kwargs)
    monkeypatch.setattr(services.job_store, "version_published", published)
    def forbidden():
        raise AssertionError("查询权限范围不应复制向量")
    monkeypatch.setattr(services.vector_store, "snapshot_records", forbidden)
    with TestClient(create_app(services)) as client:
        response = client.post("/query", json={"question": "policy", "mode": "search", "top_k": 1})
        assert response.status_code == 200
        assert response.json()["contexts"]
        assert calls == [("one", "v1"), ("one", "v1")]
