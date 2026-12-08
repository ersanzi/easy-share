"""启动当前改动的独立活栈；只使用本任务新建的容器、数据库、桶和回环端口。"""
from __future__ import annotations

import argparse
import datetime as dt
import hashlib
import hmac
import importlib.util
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import time
import urllib.request

REPO = Path(__file__).resolve().parents[2]
PRIVATE = Path(tempfile.gettempdir()) / 'easyshare-member-proof-01a24f02'
OUTPUT = REPO / 'build/diag/member-delivery-live'
PROJECT = 'easyshare-member-proof-01a24f02'


def save(path: Path, value: object) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2), encoding='utf-8')
    os.chmod(path, 0o600)


def compose(*args: str, data: bytes | None = None) -> bytes:
    command = ['docker', 'compose', '--project-name', PROJECT, '--env-file', str(PRIVATE / 'stack.env'), '-f', str(PRIVATE / 'compose.yaml'), *args]
    result = subprocess.run(command, input=data, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=180)
    with (OUTPUT / 'compose.log').open('ab') as log:
        log.write(result.stdout)
        log.write(result.stderr)
    if result.returncode:
        raise RuntimeError(f'独立容器步骤失败（退出 {result.returncode}），请查看本机日志')
    return result.stdout


def create_bucket(access: str, secret: str) -> None:
    # 仅活栈编排持有存储凭据；客户端收发测试只使用控制面预签名 URL。
    now = dt.datetime.now(dt.timezone.utc)
    timestamp, day = now.strftime('%Y%m%dT%H%M%SZ'), now.strftime('%Y%m%d')
    digest = hashlib.sha256(b'').hexdigest()
    headers = f'host:127.0.0.1:19000\nx-amz-content-sha256:{digest}\nx-amz-date:{timestamp}\n'
    signed = 'host;x-amz-content-sha256;x-amz-date'
    canonical = f'PUT\n/member-proof\n\n{headers}\n{signed}\n{digest}'
    scope = f'{day}/us-east-1/s3/aws4_request'
    string = f'AWS4-HMAC-SHA256\n{timestamp}\n{scope}\n{hashlib.sha256(canonical.encode()).hexdigest()}'
    key = ('AWS4' + secret).encode()
    for value in [day, 'us-east-1', 's3', 'aws4_request']:
        key = hmac.new(key, value.encode(), hashlib.sha256).digest()
    signature = hmac.new(key, string.encode(), hashlib.sha256).hexdigest()
    request = urllib.request.Request('http://127.0.0.1:19000/member-proof', data=b'', method='PUT', headers={
        'x-amz-content-sha256': digest, 'x-amz-date': timestamp,
        'Authorization': f'AWS4-HMAC-SHA256 Credential={access}/{scope}, SignedHeaders={signed}, Signature={signature}',
    })
    try:
        with urllib.request.urlopen(request, timeout=10) as response:
            if response.status not in (200, 204):
                raise RuntimeError('独立测试桶初始化失败')
    except urllib.error.HTTPError as error:
        if error.code != 409:
            raise RuntimeError(f'独立测试桶初始化失败（HTTP {error.code}）') from None


def setup() -> None:
    PRIVATE.mkdir(parents=True, exist_ok=True)
    OUTPUT.mkdir(parents=True, exist_ok=True)
    credential_path = PRIVATE / 'credentials.json'
    if credential_path.exists():
        credentials = json.loads(credential_path.read_text(encoding='utf-8'))
    else:
        credentials = {key: secrets.token_hex(20) for key in ['db', 'redis', 'storage_access', 'storage_secret']}
        credentials.update({'base': 'http://127.0.0.1:36091', 'admin_user': 'admin', 'admin_password': 'admin123'})
        save(credential_path, credentials)
    values = {'PROOF_DB_PASSWORD': credentials['db'], 'PROOF_REDIS_PASSWORD': credentials['redis'], 'PROOF_STORAGE_ACCESS': credentials['storage_access'], 'PROOF_STORAGE_SECRET': credentials['storage_secret']}
    (PRIVATE / 'stack.env').write_text('\n'.join(f'{key}={value}' for key, value in values.items())+'\n', encoding='utf-8')
    os.chmod(PRIVATE / 'stack.env', 0o600)
    save(PRIVATE / 'compose.yaml', {'services': {
        'postgres': {'image': 'postgres:16', 'environment': {'POSTGRES_USER': 'memberproof', 'POSTGRES_DB': 'member_proof', 'POSTGRES_PASSWORD': '${PROOF_DB_PASSWORD}'}, 'ports': ['127.0.0.1:15433:5432'], 'volumes': ['proof-pg:/var/lib/postgresql/data']},
        'redis': {'image': 'redis:7', 'command': ['redis-server', '--requirepass', '${PROOF_REDIS_PASSWORD}'], 'ports': ['127.0.0.1:16380:6379']},
        'rustfs': {'image': 'rustfs/rustfs:latest', 'user': '0:0', 'environment': {'RUSTFS_ACCESS_KEY': '${PROOF_STORAGE_ACCESS}', 'RUSTFS_SECRET_KEY': '${PROOF_STORAGE_SECRET}', 'RUSTFS_CONSOLE_ENABLE': 'false'}, 'command': ['/data'], 'ports': ['127.0.0.1:19000:9000'], 'volumes': ['proof-store:/data']},
    }, 'volumes': {'proof-pg': {}, 'proof-store': {}}})
    compose('up', '-d')
    print('独立 PostgreSQL、Redis、RustFS 已启动', flush=True)
    for attempt in range(90):
        try:
            result = compose('exec', '-T', 'postgres', 'pg_isready', '-U', 'memberproof', '-d', 'member_proof')
            if b'accepting connections' in result:
                break
        except RuntimeError:
            pass
        time.sleep(1)
    else:
        raise RuntimeError('独立数据库未就绪')
    spec = importlib.util.spec_from_file_location('easyshare_proof_ops', REPO / 'deploy/server-linux/ops.py')
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    entries = module.sql_manifest(REPO, OUTPUT / 'sql-manifest.json')
    initialized = PRIVATE / 'base-initialized'
    for entry in entries:
        if entry['kind'] == 'base' and initialized.exists():
            continue
        compose('exec', '-T', 'postgres', 'psql', '-U', 'memberproof', '-d', 'member_proof', '-v', 'ON_ERROR_STOP=1', data=Path(entry['source']).read_bytes())
    initialized.write_text('本任务独立数据库\n', encoding='utf-8')
    print(f'真实 PostgreSQL 已应用 {len(entries)} 份基线与业务迁移', flush=True)
    for attempt in range(90):
        try:
            create_bucket(credentials['storage_access'], credentials['storage_secret'])
            break
        except (OSError, RuntimeError):
            if attempt == 89:
                raise RuntimeError('独立对象存储未就绪') from None
            time.sleep(1)
    save(PRIVATE / 'application.yaml', {
        'server': {'port': 36091},
        'spring': {'datasource': {'dynamic': {'datasource': {'master': {'url': 'jdbc:postgresql://127.0.0.1:15433/member_proof?reWriteBatchedInserts=true', 'username': 'memberproof', 'password': credentials['db'], 'driverClassName': 'org.postgresql.Driver'}}}}, 'data': {'redis': {'host': '127.0.0.1', 'port': 16380, 'password': credentials['redis'], 'database': 0}}},
        'captcha': {'enable': False}, 'api-decrypt': {'enabled': False}, 'snail-job': {'enabled': False}, 'snail-ai': {'enabled': False}, 'tenant': {'enable': False},
        'easyshare': {'drive': {'endpoint': 'http://127.0.0.1:19000', 'internalEndpoint': 'http://127.0.0.1:19000', 'accessKey': credentials['storage_access'], 'secretKey': credentials['storage_secret'], 'bucket': 'member-proof'}},
    })
    save(OUTPUT / 'stack.json', {'project': PROJECT, 'base': credentials['base'], 'config': str(PRIVATE / 'application.yaml'), 'credentials': str(credential_path), 'source': '本任务新建数据库与存储桶，不连接企业部署'})
    print('独立存储桶就绪；控制面配置已保存在任务私有临时目录', flush=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('action', choices=['setup', 'stop'])
    args = parser.parse_args()
    if args.action == 'setup':
        setup()
    else:
        compose('down')
        print('本任务独立容器已停止；测试数据卷保留', flush=True)
