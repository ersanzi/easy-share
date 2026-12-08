"""BM25 关键词检索器：与向量检索互补，支持混合检索策略。

轻量实现，无外部依赖：中文按字符分词，英文按空格/标点分词。
索引从向量库记录构建，按需重建（文档变更时调用 rebuild）。
"""
from __future__ import annotations

import math
import copy
import heapq
import re
import threading
from collections import Counter


def _tokenize(text: str) -> list[str]:
    """中英文混合分词：中文逐字、英文按词、数字保留。"""
    tokens: list[str] = []
    # 英文词和数字
    tokens.extend(w.lower() for w in re.findall(r'[a-zA-Z_]\w+|\d+(?:\.\d+)?%?', text))
    # 中文字符逐字
    tokens.extend(re.findall(r'[\u4e00-\u9fff]', text))
    return tokens


class BM25Retriever:
    """BM25 关键词检索，接口与向量 Retriever 对齐。"""

    def __init__(self, k1: float = 1.5, b: float = 0.75) -> None:
        self.k1 = k1
        self.b = b
        self.lock = threading.RLock()
        # 索引数据
        self.records: list[dict] = []  # 原始记录（不含 embedding）
        self.postings: dict[str, list[tuple[int, int]]] = {}  # 词到记录序号与词频的倒排表
        self.doc_lens: list[int] = []  # 每条记录的 token 数
        self.avg_dl: float = 0.0
        self.idf: dict[str, float] = {}  # 逆文档频率
        self.n_docs: int = 0
        self._source_revision: str | None = None

    def ensure_current(self, store) -> None:
        """正常与降级检索共用内容修订，整份快照与修订号来自同一次读取。"""
        with self.lock:
            conditional = getattr(store, "snapshot_if_changed", None)
            snapshot = conditional(self._source_revision) if conditional else store.snapshot_with_revision()
            if snapshot is None:
                return
            revision, records = snapshot
            if revision != self._source_revision:
                self.rebuild(records)
                self._source_revision = revision

    def query_store(self, store, question: str, top_k: int = 5, doc_ids=None) -> list[dict]:
        with self.lock:
            self.ensure_current(store)
            return self.query(question, top_k, doc_ids)

    def rebuild(self, records: list[dict]) -> None:
        """从向量库记录重建 BM25 索引。"""
        with self.lock:
            self._source_revision = None
            self.records = copy.deepcopy([
                {k: v for k, v in r.items() if k != "embedding"} for r in records
            ])
            self.postings = {}
            self.doc_lens = []

            df: Counter = Counter()  # 文档频率

            for index, record in enumerate(self.records):
                tokens = _tokenize(record.get("text", ""))
                freq = Counter(tokens)
                self.doc_lens.append(len(tokens))
                # 每个词只计一次文档频率
                for term in freq:
                    df[term] += 1
                    self.postings.setdefault(term, []).append((index, freq[term]))

            self.n_docs = len(self.records)
            self.avg_dl = sum(self.doc_lens) / max(self.n_docs, 1)

            # IDF: log((N - df + 0.5) / (df + 0.5) + 1)
            self.idf = {
                term: math.log((self.n_docs - freq + 0.5) / (freq + 0.5) + 1.0)
                for term, freq in df.items()
            }

    def query(
        self,
        question: str,
        top_k: int = 5,
        doc_ids: list[str] | None = None,
    ) -> list[dict]:
        """BM25 检索，返回格式与向量检索一致（含 score）。"""
        with self.lock:
            if self.n_docs == 0:
                return []

            query_tokens = _tokenize(question)
            allowed = set(doc_ids) if doc_ids else None
            scores: dict[int, float] = {}
            # 保留查询词顺序及重复次数，保证浮点累加与旧实现一致。
            for term in query_tokens:
                for idx, tf in self.postings.get(term, ()):
                    if allowed and self.records[idx].get("doc_id") not in allowed:
                        continue
                    dl = self.doc_lens[idx]
                    idf = self.idf.get(term, 0.0)
                    numerator = tf * (self.k1 + 1)
                    denominator = tf + self.k1 * (1 - self.b + self.b * dl / self.avg_dl)
                    scores[idx] = scores.get(idx, 0.0) + idf * numerator / denominator
            # 同分按记录原序；先按原始分数选择，输出时才四舍五入。
            ranked = heapq.nsmallest(top_k, ((idx, score) for idx, score in scores.items() if score > 0),
                                     key=lambda item: (-item[1], item[0]))

            results = []
            for idx, score in ranked:
                record = copy.deepcopy(self.records[idx])
                record["score"] = round(score, 4)
                results.append(record)
            return results
