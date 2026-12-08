"""对同一合成语料重放原始与当前词法检索，记录耗时和分配峰值。"""
from __future__ import annotations

import argparse
import gc
import hashlib
import importlib.util
import json
import platform
from pathlib import Path
import statistics
import subprocess
import sys
import tempfile
import time
import tracemalloc

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "knowledge"))
from app.kb.bm25 import BM25Retriever
from app.kb.store import VectorStore


def load_class(path, name):
    spec = importlib.util.spec_from_file_location(f"baseline_{name}", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return getattr(module, name)


def measurement(action, repeats):
    samples = []
    for _ in range(repeats):
        started = time.perf_counter()
        action()
        samples.append((time.perf_counter() - started) * 1000)
    return {"median_ms": statistics.median(samples), "samples_ms": samples}


def run(store_class, retriever_class, chunks, repeats):
    records = [{"id": str(index), "doc_id": str(index // 10), "version_id": "v1",
                "text": "ordinary policy business " * 30 + ("rarequartz" if index == 0 else ""),
                "metadata": {"owner": None}, "embedding": [0.1] * 1024}
               for index in range(chunks)]
    temporary = tempfile.TemporaryDirectory(prefix="easyshare-retrieval-benchmark-")
    store = store_class(str(Path(temporary.name) / "vectors.json"))
    store._save = lambda: None
    store.add(records)
    bm25 = retriever_class()
    bm25.ensure_current(store)
    result = {"query_store": measurement(lambda: bm25.query_store(store, "rarequartz"), repeats),
              "rare_query": measurement(lambda: bm25.query("rarequartz"), repeats)}
    # 时间和内存分开测量，避免分配追踪改变报告的查询延迟。
    gc.collect()
    tracemalloc.start()
    bm25.query_store(store, "rarequartz")
    result["warm_query_peak_bytes"] = tracemalloc.get_traced_memory()[1]
    tracemalloc.stop()
    gc.collect()
    tracemalloc.start()
    lexical = retriever_class()
    lexical.rebuild(records)
    result["index_current_bytes"], result["index_build_peak_bytes"] = tracemalloc.get_traced_memory()
    tracemalloc.stop()
    result["result"] = bm25.query("rarequartz")
    temporary.cleanup()
    return result


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--evidence", type=Path, default=ROOT / "build/evidence/engineering-20261208")
    parser.add_argument("--repeats", type=int, default=3)
    parser.add_argument("--sizes", type=int, nargs="+", default=[1000, 10000])
    parser.add_argument("--baseline-ref", default="1c13c10")
    args = parser.parse_args()
    if args.repeats < 1 or any(size < 1 for size in args.sizes):
        parser.error("repeats 和 sizes 必须为正整数")
    args.evidence.mkdir(parents=True, exist_ok=True)
    # 干净检出也能重建旧实现，不依赖本机 gitignore 的历史产物。
    baseline_commit = subprocess.check_output(
        ["git", "rev-parse", "--verify", "--end-of-options", args.baseline_ref], cwd=ROOT, text=True
    ).strip()
    paths = {"store": args.evidence / "python-baseline-store.py",
             "bm25": args.evidence / "python-baseline-bm25.py"}
    for name, baseline_path in paths.items():
        baseline_path.write_bytes(subprocess.check_output(
            ["git", "show", f"{baseline_commit}:knowledge/app/kb/{name}.py"], cwd=ROOT
        ))
    baseline_store = load_class(paths["store"], "VectorStore")
    baseline_bm25 = load_class(paths["bm25"], "BM25Retriever")
    report = {"python": sys.version, "platform": platform.platform(), "repeats": args.repeats,
              "baseline_commit": baseline_commit,
              "baseline_sha256": {name: hashlib.sha256(path.read_bytes()).hexdigest() for name, path in paths.items()},
              "cases": []}
    for chunks in args.sizes:
        case = {"chunks": chunks, "dimensions": 1024}
        case["before"] = run(baseline_store, baseline_bm25, chunks, args.repeats)
        case["after"] = run(VectorStore, BM25Retriever, chunks, args.repeats)
        assert case["before"].pop("result") == case["after"].pop("result")
        case["query_store_speedup"] = case["before"]["query_store"]["median_ms"] / case["after"]["query_store"]["median_ms"]
        case["rare_query_speedup"] = case["before"]["rare_query"]["median_ms"] / case["after"]["rare_query"]["median_ms"]
        report["cases"].append(case)
        print(json.dumps(case), flush=True)
    output = args.evidence / "python-retrieval-benchmark.json"
    output.write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf-8")


if __name__ == "__main__":
    main()
