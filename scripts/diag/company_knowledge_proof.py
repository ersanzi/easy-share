"""真实 Python 知识入口对接本迭代控制面/RustFS，验证项目入库与即时撤权。"""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import secrets
import sys
import time
import urllib.request

import company_collaboration_live as collaboration


def main() -> None:
    stack = collaboration.stack
    credentials = json.loads((stack.PRIVATE / "credentials.json").read_text(encoding="utf-8"))
    base = credentials["base"]
    if base != "http://127.0.0.1:36091":
        raise RuntimeError("仅允许公司协同专用活栈")
    client_id = "e5cd7e4891bf95d1d19206ce24a7b32e"
    token = ""

    def call(method, route, body=None):
        data = json.dumps(body).encode() if body is not None else None
        headers = {"Content-Type": "application/json", "clientid": client_id}
        if token:
            headers["Authorization"] = "Bearer " + token
        request = urllib.request.Request(base + route, data=data, headers=headers, method=method)
        with urllib.request.urlopen(request, timeout=30) as response:
            result = json.loads(response.read())
        if result.get("code") != 200:
            raise RuntimeError("独立控制面步骤失败：" + route + " / " + str(result.get("msg", "")))
        return result.get("data")

    login = call("POST", "/auth/login", {"username": credentials["admin_user"], "password": credentials["admin_password"],
        "clientId": client_id, "grantType": "password", "tenantId": "000000"})
    token = login["access_token"]
    secret = secrets.token_hex(24)
    # 私有数据库的服务密钥只用于这次正文签发，不打印也不写入仓库。
    sql = ("UPDATE sys_config SET config_value='" + secret + "' WHERE config_key='drive.service.ai.secret';\n"
        "INSERT INTO sys_config(config_id,config_name,config_key,config_value,config_type) "
        "SELECT COALESCE(MAX(config_id),0)+1,'company proof','drive.service.ai.secret','" + secret + "','Y' "
        "FROM sys_config HAVING NOT EXISTS (SELECT 1 FROM sys_config WHERE config_key='drive.service.ai.secret');")
    stack.compose("exec", "-T", "postgres", "psql", "-U", "memberproof", "-d", "member_proof", "-v", "ON_ERROR_STOP=1", data=sql.encode())
    nonce = secrets.token_hex(8)
    name = "知识协同验收-" + nonce
    space = call("POST", "/easyshare/space/admin/collaboration", {"spaceType": "team", "spaceName": name, "description": "独立知识权限验收", "quotaBytes": 10485760})
    content = b"company collaboration policy proof: department documents remain private after revocation."
    path = "collaboration-policy.txt"
    digest = hashlib.md5(content).hexdigest()
    signed = call("POST", "/easyshare/drive/presign-put", {"space": space["spaceId"], "path": path, "size": len(content), "contentMd5": digest, "commitProtocol": 2})
    if not signed["url"].startswith("http://127.0.0.1:19000/"):
        raise RuntimeError("独立存储地址不匹配")
    with urllib.request.urlopen(urllib.request.Request(signed["url"], data=content, method="PUT"), timeout=30) as response:
        if response.status // 100 != 2:
            raise RuntimeError("独立对象上传失败")
    published = call("POST", "/easyshare/drive/upload-session/complete", {"sessionId": signed["sessionId"], "parts": [], "contentMd5": digest})
    rows = call("GET", "/easyshare/drive/objects?space=" + space["spaceId"])
    row = next(item for item in rows if item["path"] == path)
    if str(row["fileId"]) != str(published["fileId"]):
        raise RuntimeError("知识来源文件身份不匹配")
    os.chdir(stack.PRIVATE)
    sys.path.insert(0, str(stack.REPO / "knowledge"))
    from app.config import Settings
    from app.services import build_services
    from app.main import create_app
    from fastapi.testclient import TestClient
    root = stack.PRIVATE / ("knowledge-proof-" + nonce)
    root.mkdir(parents=True)
    config = Settings(_env_file=None, auth_enabled=True, control_plane_url=base,
        control_plane_client_id=client_id, control_plane_service_secret=secret,
        auth_db_path=str(root / "auth.db"), vector_store_path=str(root / "vectors.json"),
        job_store_path=str(root / "jobs.db"), query_log_path=str(root / "queries.db"),
        cleaning_rules_path=str(root / "cleaning.json"), runtime_config_path=str(root / "runtime.json"),
        asr_data_path=str(root / "meetings"), rustfs_endpoint="http://127.0.0.1:19000",
        rustfs_access_key=credentials["storage_access"], rustfs_secret_key=credentials["storage_secret"],
        rustfs_bucket="member-proof", watch_dirs="", llm_base_url="", llm_api_key="", embedding_base_url="",
        embedding_api_key="", rerank_base_url="", rerank_api_key="", milvus_uri="", ocr_enabled=False,
        asr_enabled=False, mineru_enabled=False)
    services = build_services(config)
    headers = {"Authorization": "Bearer " + token}
    try:
        with TestClient(create_app(services)) as client:
            submitted = client.post("/documents/process-drive", json={"file_id": str(row["fileId"]), "version_id": str(row["versionId"])}, headers=headers)
            if submitted.status_code != 202:
                raise RuntimeError("协同知识入库失败：" + submitted.text)
            job = submitted.json()
            for _ in range(120):
                result = client.get("/jobs/" + job["id"], headers=headers)
                if result.status_code != 200:
                    raise RuntimeError("知识任务读取失败")
                job = result.json()
                if job["status"] == "completed":
                    break
                if job["status"] == "failed":
                    raise RuntimeError("知识解析失败")
                time.sleep(.25)
            else:
                raise RuntimeError("知识任务超时")
            endpoint = "/documents/" + job["file_id"] + "/versions/" + job["version_id"]
            source = client.get(endpoint + "/source", headers=headers)
            if source.status_code != 200 or hashlib.sha256(source.content).digest() != hashlib.sha256(content).digest():
                raise RuntimeError("真实知识原件摘要不一致")
            query = client.post("/query", json={"question": "collaboration policy", "mode": "search"}, headers=headers)
            if not query.json()["contexts"]:
                raise RuntimeError("协同文档不能检索")
            call("PUT", "/easyshare/space/" + space["spaceId"], {"spaceName": name, "description": "独立知识权限验收", "status": "1"})
            for suffix in ("/view", "/source", "/artifacts", "/artifacts/clean.md"):
                if client.get(endpoint + suffix, headers=headers).status_code != 403:
                    raise RuntimeError("暂停项目后知识内容仍可读取")
            if client.post("/query", json={"question": "collaboration policy", "mode": "search"}, headers=headers).json()["contexts"]:
                raise RuntimeError("暂停项目后仍能检索知识内容")
            if client.get("/documents", headers=headers).json()["documents"]:
                raise RuntimeError("暂停项目后知识清单仍可见")
            stack.save(stack.OUTPUT / "knowledge-proof.json", {"source": "真实 Python API + RuoYi + RustFS", "processDrive": True,
                "sourceSHA256": hashlib.sha256(content).hexdigest(), "search": True, "revokedViewSourceArtifacts": True,
                "revokedSearchAndList": True, "spaceId": space["spaceId"]})
    finally:
        call("PUT", "/easyshare/space/" + space["spaceId"], {"spaceName": name, "description": "独立知识权限验收", "status": "0"})
    print("真实协同知识入库、正文摘要、检索与暂停后的阅读/原件/产物/清单撤权通过")


if __name__ == "__main__":
    main()
