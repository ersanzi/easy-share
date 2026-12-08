"""本任务独立知识服务：不读取仓库 .env，不接触企业索引或监听目录。"""
from __future__ import annotations

import argparse
import json
import os
from pathlib import Path

import uvicorn


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--private-root", required=True, type=Path)
    args = parser.parse_args()
    root = args.private_root.resolve()
    credentials = json.loads((root / "credentials.json").read_text(encoding="utf-8"))
    if credentials["base"] != "http://127.0.0.1:36091":
        raise SystemExit("只允许本任务独立控制面")
    # app.main 的模块入口也会初始化默认服务；先固定私有 cwd，再导入任何应用模块。
    os.chdir(root)
    from app.config import Settings
    from app.services import build_services
    from app.main import create_app
    data = root / "knowledge"
    data.mkdir(parents=True, exist_ok=True)
    config = Settings(
        _env_file=None,
        auth_enabled=True,
        control_plane_url=credentials["base"],
        auth_db_path=str(data / "auth.db"),
        vector_store_path=str(data / "vectors.json"),
        job_store_path=str(data / "jobs.db"),
        query_log_path=str(data / "queries.db"),
        cleaning_rules_path=str(data / "cleaning.json"),
        runtime_config_path=str(data / "runtime.json"),
        asr_data_path=str(data / "meetings"),
        rustfs_endpoint="http://127.0.0.1:19000",
        rustfs_access_key=credentials["storage_access"],
        rustfs_secret_key=credentials["storage_secret"],
        rustfs_bucket="member-proof",
        watch_dirs="",
        llm_base_url="", llm_api_key="", embedding_base_url="", rerank_base_url="",
        milvus_uri="", ocr_enabled=False, asr_enabled=False, mineru_enabled=False,
    )
    uvicorn.run(create_app(build_services(config)), host="127.0.0.1", port=36102, log_level="warning")


if __name__ == "__main__":
    main()
