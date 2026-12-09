#!/usr/bin/env python3
"""EasyShare 部署工具。只使用标准库；外部命令失败均向调用者传播。"""
from __future__ import annotations
import argparse
import contextlib
import hashlib
import ipaddress
import io
import json
import os
from pathlib import Path, PurePosixPath
import re
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.request
from urllib.parse import urlsplit

HERE = Path(__file__).resolve().parent
BASE_SQL = ['postgres_ry_vue.sql', 'postgres_ry_workflow.sql', 'postgres_ry_job.sql', 'postgres_ry_ai.sql']
# 保留旧迁移的数据语义顺序；新文件动态加入，不能漏发。
LEGACY_SQL = '''space file file-visibility space-member-type upload-session app-release plugin
file-recycle content-hash incremental-list file-mark share file-version client-session directory
user-permission user-profile permission-role file-member permission-hardening'''.split()
BASE_TABLES = ['sys_user', 'sys_config', 'sys_client', 'sys_dept', 'sys_role']
KNOWLEDGE_URL_KEY = 'drive.service.knowledge.url'
SERVICES = ['postgres', 'redis', 'rustfs', 'ruoyi']
VOLUMES = {'postgres': '/var/lib/postgresql/data', 'redis': '/data', 'rustfs': '/data'}
STATE_PATHS = {
    'VECTOR_STORE_PATH': 'vector_store.json', 'JOB_STORE_PATH': 'jobs.db',
    'QUERY_LOG_PATH': 'query_log.db', 'AUTH_DB_PATH': 'auth.db',
    'RUNTIME_CONFIG_PATH': 'runtime_config.json', 'CLEANING_RULES_PATH': 'cleaning_rules.json',
    'ASR_DATA_PATH': 'meetings',
}

class Failure(RuntimeError):
    pass

def require(ok, message):
    if not ok:
        raise Failure(message)

def run(args, *, input=None, env=None, output=None, cwd=None):
    """不用 shell 拼接；二进制导出直接落盘，stderr 不回显凭据。"""
    result = subprocess.run([str(a) for a in args], input=input, env=env, cwd=cwd,
                            stdout=output or subprocess.PIPE, stderr=subprocess.PIPE)
    require(result.returncode == 0, f'{Path(str(args[0])).name} failed (exit {result.returncode}); inspect local service logs')
    return result.stdout or b''

def digest(path):
    with Path(path).open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()

def atomic(path, data, mode=0o600):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp = tempfile.mkstemp(prefix='.' + path.name, dir=path.parent)
    try:
        with os.fdopen(fd, 'wb') as stream:
            stream.write(data.encode('utf-8') if isinstance(data, str) else data)
            stream.flush()
            os.fsync(stream.fileno())
        os.chmod(tmp, mode)
        os.replace(tmp, path)
        if os.name != 'nt':
            directory = os.open(path.parent, os.O_RDONLY | os.O_DIRECTORY)
            try:
                os.fsync(directory)
            finally:
                os.close(directory)
    finally:
        if os.path.exists(tmp):
            os.unlink(tmp)

def save_json(path, data):
    atomic(path, json.dumps(data, ensure_ascii=False, indent=2) + '\n')


def sync_directory(path):
    if os.name != 'nt':
        fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY)
        try:
            os.fsync(fd)
        finally:
            os.close(fd)

def read_env(path):
    require(Path(path).is_file(), f'Missing configuration: {path}; init is for NEW installations only')
    result = {}
    for line in Path(path).read_text(encoding='utf-8-sig').splitlines():
        if not line.strip() or line.lstrip().startswith('#'):
            continue
        match = re.fullmatch(r'([A-Z][A-Z0-9_]*)=(.*)', line.strip())
        require(match, f'Invalid env syntax in {path}; use KEY=value (no shell commands)')
        key, value = match.groups()
        require(key not in result, f'Duplicate configuration: {key}')
        if value.startswith("'") and value.endswith("'"):
            value = value[1:-1]
        require('\n' not in value and "'" not in value and '\r' not in value, f'Unsupported env value: {key}')
        result[key] = value
    return result

def env_text(values):
    for key, value in values.items():
        require(not any(c in str(value) for c in "'\n\r"), f'Invalid configuration value: {key}')
    return ''.join(f"{key}='{value}'\n" for key, value in values.items())

def https_origin(value):
    url = urlsplit(value)
    require(url.scheme == 'https' and url.hostname and url.hostname not in ('localhost', '127.0.0.1', '::1')
            and not url.username and not url.password and url.path in ('', '/') and not url.query and not url.fragment,
            'Production URLs must be HTTPS origins with a reachable DNS name (no path or credentials)')
    require(re.fullmatch(r'[A-Za-z0-9.-]+', url.hostname) and (url.port is None or 1 <= url.port <= 65535), 'Invalid production DNS origin')
    try:
        ipaddress.ip_address(url.hostname)
    except ValueError:
        pass
    else:
        raise Failure('Production URL requires a DNS name with a trusted TLS certificate')
    return value.rstrip('/')

def validate_jwt_signing_key(value):
    """签名密钥使用至少 32 随机字节的十六进制文本，拒绝占位符及明显重复值。"""
    key = value.lower()
    require(re.fullmatch(r'[0-9a-f]{64,}', key) and len(key) % 2 == 0 and len(set(key)) >= 8
            and not any(len(key) % width == 0 and key == key[:width] * (len(key) // width)
                        for width in range(1, 33)),
            'SA_TOKEN_JWT_SECRET_KEY must contain at least 32 random bytes encoded as hex; '
            'generate with secrets.token_hex(32), then explicitly recreate ruoyi for a rotation')


def storage_mode(values):
    mode = values.get('STORAGE_MODE', values.get('storage_mode', 'managed'))
    require(mode in ('managed', 'external'), 'Invalid STORAGE_MODE; use managed or external')
    return mode


def owned_services(values):
    return [service for service in SERVICES if service != 'rustfs' or storage_mode(values) == 'managed']


def backup_files(mode):
    return (BACKUP_FILES - {'rustfs.tar'}) | {'objects.tar'} if mode == 'external' else BACKUP_FILES


def internal_s3_origin(value):
    parsed = urlsplit(value)
    require(parsed.scheme in ('http', 'https') and parsed.hostname and not parsed.username and not parsed.password
            and parsed.path in ('', '/') and not parsed.query and not parsed.fragment,
            'RUSTFS_INTERNAL_ENDPOINT must be an explicit internal HTTP(S) origin')
    return value.rstrip('/')


def lan_s3_origin(value):
    """员工可达入口独立于容器内网；客户端实际连接时再核验私有 DNS 地址。"""
    parsed = urlsplit(value)
    require(parsed.scheme in ('http', 'https') and parsed.hostname and not parsed.username and not parsed.password
            and parsed.path in ('', '/') and not parsed.query and not parsed.fragment,
            'RUSTFS_LAN_ENDPOINT must be an HTTP(S) origin without paths or credentials')
    require(parsed.hostname.lower() != 'localhost', 'RUSTFS_LAN_ENDPOINT cannot use localhost')
    try:
        address = ipaddress.ip_address(parsed.hostname)
    except ValueError:
        require(re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9.-]{0,252}', parsed.hostname), 'Invalid LAN storage hostname')
    else:
        require(address.is_private and not address.is_loopback and not address.is_link_local and not address.is_unspecified,
                'RUSTFS_LAN_ENDPOINT must use a non-loopback private IP')
    require(parsed.port is None or 1 <= parsed.port <= 65535, 'Invalid LAN storage port')
    return value.rstrip('/')


def configuration(root):
    cp = root / 'control-plane'
    values = read_env(cp / 'rustfs.env')
    required = ['COMPOSE_PROJECT_NAME', 'POSTGRES_DB', 'POSTGRES_USER', 'POSTGRES_PASSWORD', 'REDIS_PASSWORD',
                'RUSTFS_ACCESS_KEY', 'RUSTFS_SECRET_KEY', 'RUSTFS_BUCKET', 'RUSTFS_ENDPOINT',
                'PUBLIC_CONTROL_URL', 'PUBLIC_KNOWLEDGE_URL', 'CONTROL_PLANE_SERVICE_SECRET',
                'KNOWLEDGE_PORT', 'CONTROL_PORT', 'ARCHIVE_IMAGE']
    missing = [key for key in required if not values.get(key)]
    require(not missing, 'Upgrade configuration required; preserve old credentials and explicitly add: ' + ', '.join(missing))
    for key in ['POSTGRES_PASSWORD', 'REDIS_PASSWORD', 'RUSTFS_SECRET_KEY', 'CONTROL_PLANE_SERVICE_SECRET']:
        require(len(values[key]) >= 24 and 'please-change' not in values[key] and '<' not in values[key] and '>' not in values[key], f'Upgrade weak credential {key}; rotate in the service BEFORE changing env')
    # 旧备份没有此字段，必须允许按归档内旧 Compose 原样恢复，绝不自动生成/轮换。
    # 新 Compose 用 :? 明确拒绝缺项；已有字段也不能退回公开默认值或弱密钥。
    if 'SA_TOKEN_JWT_SECRET_KEY' in values:
        validate_jwt_signing_key(values['SA_TOKEN_JWT_SECRET_KEY'])
    else:
        compose = root / 'compose.yaml'
        require(not compose.is_file() or '${SA_TOKEN_JWT_SECRET_KEY:?' not in compose.read_text(encoding='utf-8-sig'),
                'Upgrade configuration required: explicitly persist SA_TOKEN_JWT_SECRET_KEY in rustfs.env '
                'before using the new Compose template; recreating ruoyi invalidates old login tokens')
    for key in ['PUBLIC_CONTROL_URL', 'PUBLIC_KNOWLEDGE_URL', 'RUSTFS_ENDPOINT']:
        https_origin(values[key])
    if values.get('RUSTFS_LAN_ENDPOINT'):
        lan_s3_origin(values['RUSTFS_LAN_ENDPOINT'])
        require(urlsplit(values['RUSTFS_LAN_ENDPOINT']).scheme == 'https', 'HTTPS storage requires an HTTPS LAN endpoint')
    for key in ['POSTGRES_DB', 'POSTGRES_USER']:
        require(re.fullmatch(r'[a-z][a-z0-9_]{0,47}', values[key]), f'Invalid identifier: {key}')
    require(re.fullmatch(r'[a-z0-9][a-z0-9_-]{0,47}', values['COMPOSE_PROJECT_NAME']), 'Invalid Compose project name')
    values.setdefault('KNOWLEDGE_RUNTIME', 'systemd')
    values.setdefault('S3_PORT', '9000')
    values.setdefault('STORAGE_MODE', 'managed')
    if storage_mode(values) == 'external':
        require(values.get('RUSTFS_INTERNAL_ENDPOINT'), 'External storage requires RUSTFS_INTERNAL_ENDPOINT')
        internal_s3_origin(values['RUSTFS_INTERNAL_ENDPOINT'])
        require(re.fullmatch(r'/[A-Za-z0-9_./-]+', values.get('RUSTFS_CAPACITY_SOURCE', '')),
                'External same-host storage requires its actual RUSTFS_CAPACITY_SOURCE directory')
        for name in ['compose.yaml', 'image-lock.yaml']:
            path = root / name
            require(not path.is_file() or not re.search(r'(?m)^\s{2,}rustfs\s*:', path.read_text(encoding='utf-8-sig')),
                    'External storage configuration still contains managed RustFS dependencies: ' + name)
    require(values['KNOWLEDGE_RUNTIME'] in ('systemd', 'container'), 'Invalid KNOWLEDGE_RUNTIME; use systemd or container')
    if values['KNOWLEDGE_RUNTIME'] == 'container':
        require(values.get('KNOWLEDGE_IMAGE') and not values['KNOWLEDGE_IMAGE'].startswith('-'), 'Container runtime requires KNOWLEDGE_IMAGE')
    for key in ['KNOWLEDGE_PORT', 'CONTROL_PORT', 'S3_PORT']:
        require(values[key].isdigit() and 1024 <= int(values[key]) <= 65535, f'Invalid port: {key}')
    kn = read_env(cp / 'knowledge.env')
    container = values['KNOWLEDGE_RUNTIME'] == 'container'
    expected = {'AUTH_ENABLED': 'true', 'LOCAL_LAB_ENABLED': 'false', 'HOST': '0.0.0.0' if container else '127.0.0.1',
                'CONTROL_PLANE_URL': 'http://ruoyi:8090' if container else f"http://127.0.0.1:{values['CONTROL_PORT']}",
                'CONTROL_PLANE_SERVICE_SECRET': values['CONTROL_PLANE_SERVICE_SECRET'],
                'RUSTFS_ENDPOINT': (values['RUSTFS_INTERNAL_ENDPOINT'] if storage_mode(values) == 'external'
                                    else 'http://rustfs:9000' if container else f"http://127.0.0.1:{values['S3_PORT']}"),
                'PORT': '8000' if container else values['KNOWLEDGE_PORT']}
    for key in ['RUSTFS_ACCESS_KEY', 'RUSTFS_SECRET_KEY', 'RUSTFS_BUCKET']:
        expected[key] = values[key]
    for key, relative in STATE_PATHS.items():
        expected[key] = str(root / 'state/knowledge' / relative)
    # 外部 Milvus/监听目录需独立一致性协议，本单机方案明确拒绝遗漏它们。
    expected.update({'WATCH_DIRS': '', 'MILVUS_URI': ''})
    mismatch = [key for key, value in expected.items() if kn.get(key) != value]
    require(not mismatch, 'Upgrade knowledge.env explicitly; required values/paths differ: ' + ', '.join(mismatch))
    return values

def initialize(root, args):
    require(root.is_absolute() and root != Path('/') and re.fullmatch(r'/[A-Za-z0-9_./-]+', str(root)), 'Root must be a dedicated absolute Linux path without spaces')
    cp = root / 'control-plane'
    require(not cp.is_symlink() and (not cp.exists() or cp.is_dir()), 'Control-plane must be a regular directory; preserve existing assets and inspect it')
    configs = [cp / name for name in ['rustfs.env', 'knowledge.env']]
    if any(path.exists() or path.is_symlink() for path in configs):
        # 任一旧配置都属于已有安装；缺失或损坏时不能通过重建覆盖凭据。
        require(all(path.is_file() and not path.is_symlink() for path in configs),
                'Existing configuration is incomplete or symlinked; preserve it and migrate explicitly')
        configuration(root)
        return
    if cp.exists():
        # DNS 证书和固定运维镜像可以先于 init 投递，其他内容必须由操作者迁移。
        for path in cp.iterdir():
            allowed = ((path.name in ('acme', 'tls') and path.is_dir())
                       or (path.name == 'ops-image' and path.is_file()))
            require(allowed and not path.is_symlink(), f'Unexpected pre-initialization asset: {path}; preserve it and inspect the directory')
    for name in ['state', 'releases', 'current-knowledge', 'image-lock.yaml']:
        path = root / name
        # 部署准备可以预建空目录；只放行无链接且完全空的 state/releases，保留原目录。
        empty_directory = (name in ('state', 'releases') and not path.is_symlink()
                           and path.is_dir() and not any(path.iterdir()))
        require(empty_directory or (not path.exists() and not path.is_symlink()),
                f'Existing installation data without configuration: {path}; migrate explicitly')
    require(not (root / 'repo/knowledge/.env').exists(), 'Legacy knowledge/.env found; migrate configuration and data explicitly (README)')
    values = {'COMPOSE_PROJECT_NAME': 'easyshare', 'POSTGRES_DB': 'ryvue', 'POSTGRES_USER': 'ruoyi',
        'RUSTFS_BUCKET': os.environ.get('RUSTFS_BUCKET', 'easyshare'), 'KNOWLEDGE_PORT': '8000', 'CONTROL_PORT': '8090',
        'ARCHIVE_IMAGE': os.environ.get('ARCHIVE_IMAGE') or 'busybox:1.37.0', 'PUBLIC_CONTROL_URL': https_origin(args.public_url or ''),
        'PUBLIC_KNOWLEDGE_URL': https_origin(args.knowledge_url or ''),
        'RUSTFS_ENDPOINT': https_origin(args.s3_url or ''), 'RUSTFS_INTERNAL_ENDPOINT': 'http://rustfs:9000',
        'RUSTFS_LAN_ENDPOINT': '',
        'RUSTFS_CAPACITY_PATH': str(root)}
    lan_endpoint = getattr(args, 'lan_s3_url', None) or os.environ.get('RUSTFS_LAN_ENDPOINT', '')
    if lan_endpoint:
        values['RUSTFS_LAN_ENDPOINT'] = lan_s3_origin(lan_endpoint)
        require(urlsplit(values['RUSTFS_LAN_ENDPOINT']).scheme == 'https', 'HTTPS storage requires an HTTPS LAN endpoint')
    values['KNOWLEDGE_RUNTIME'] = getattr(args, 'knowledge_runtime', None) or os.environ.get('KNOWLEDGE_RUNTIME', 'systemd')
    values['S3_PORT'] = str(getattr(args, 's3_port', None) or os.environ.get('S3_PORT', '9000'))
    values['STORAGE_MODE'] = getattr(args, 'storage_mode', None) or os.environ.get('STORAGE_MODE', 'managed')
    if storage_mode(values) == 'external':
        endpoint = getattr(args, 'internal_s3_url', None) or os.environ.get('RUSTFS_INTERNAL_ENDPOINT', '')
        values['RUSTFS_INTERNAL_ENDPOINT'] = internal_s3_origin(endpoint)
        values['RUSTFS_CAPACITY_SOURCE'] = (getattr(args, 'storage_capacity_source', None)
                                           or os.environ.get('RUSTFS_CAPACITY_SOURCE', ''))
        require(os.environ.get('RUSTFS_ACCESS_KEY') and os.environ.get('RUSTFS_SECRET_KEY'),
                'External storage requires existing bucket-scoped credentials; cannot generate a server password')
    if values['KNOWLEDGE_RUNTIME'] == 'container':
        values['KNOWLEDGE_IMAGE'] = getattr(args, 'knowledge_image', None) or os.environ.get('KNOWLEDGE_IMAGE', '')
        require(values['KNOWLEDGE_IMAGE'], 'Container runtime requires --knowledge-image or KNOWLEDGE_IMAGE')
    for key in ['POSTGRES_PASSWORD', 'REDIS_PASSWORD', 'RUSTFS_ACCESS_KEY', 'RUSTFS_SECRET_KEY',
                'CONTROL_PLANE_SERVICE_SECRET']:
        values[key] = os.environ.get(key) or secrets.token_hex(24)
    # 仅新装生成，独立于 AI 服务凭据；显式空值同样拒绝，不能悄悄替换操作者输入。
    values['SA_TOKEN_JWT_SECRET_KEY'] = os.environ.get('SA_TOKEN_JWT_SECRET_KEY', secrets.token_hex(32))
    validate_jwt_signing_key(values['SA_TOKEN_JWT_SECRET_KEY'])
    # RuoYi 登录接口最多接受 30 字符；内部凭据仍保持 48 字符。
    values['INITIAL_ADMIN_PASSWORD'] = os.environ.get('INITIAL_ADMIN_PASSWORD') or secrets.token_hex(15)
    require(24 <= len(values['INITIAL_ADMIN_PASSWORD']) <= 30,
            'INITIAL_ADMIN_PASSWORD must be 24 to 30 characters (RuoYi login limit)')
    kn = {key: values[key] for key in ['RUSTFS_ACCESS_KEY', 'RUSTFS_SECRET_KEY', 'RUSTFS_BUCKET', 'CONTROL_PLANE_SERVICE_SECRET']}
    kn.update({'HOST': '127.0.0.1', 'PORT': '8000', 'AUTH_ENABLED': 'true', 'LOCAL_LAB_ENABLED': 'false',
               'CONTROL_PLANE_URL': 'http://127.0.0.1:8090', 'RUSTFS_ENDPOINT': f"http://127.0.0.1:{values['S3_PORT']}",
               'WATCH_DIRS': '', 'MILVUS_URI': ''})
    if values['KNOWLEDGE_RUNTIME'] == 'container':
        kn.update({'HOST': '0.0.0.0', 'CONTROL_PLANE_URL': 'http://ruoyi:8090', 'RUSTFS_ENDPOINT': 'http://rustfs:9000'})
    if storage_mode(values) == 'external':
        kn['RUSTFS_ENDPOINT'] = values['RUSTFS_INTERNAL_ENDPOINT']
    kn.update({key: str(root / 'state/knowledge' / rel) for key, rel in STATE_PATHS.items()})
    cp.mkdir(parents=True, exist_ok=True)
    os.chmod(cp, 0o700)
    atomic(cp / 'rustfs.env', env_text(values))
    atomic(cp / 'knowledge.env', env_text(kn))
    configuration(root)

def sql_manifest(repo, output):
    base_dir = repo / 'platform/script/sql/postgres'
    found = {p.name: p for p in (repo / 'deploy/ruoyi-db').glob('easyshare-*.sql')}
    legacy = ['easyshare-' + name + '.sql' for name in LEGACY_SQL]
    require(set(legacy) <= found.keys(), 'Required existing SQL is missing: ' + ', '.join(sorted(set(legacy) - found.keys())))
    ordered = legacy + sorted(found.keys() - set(legacy))
    publication = 'easyshare-upload-publication.sql'
    if publication in ordered:
        ordered.remove(publication)
        ordered.insert(ordered.index('easyshare-upload-session.sql') + 1, publication)
    snapshots = {name: path.read_bytes() for name, path in found.items()}
    texts = {name: re.sub(r'--[^\n]*', '', data.decode('utf-8-sig')) for name, data in snapshots.items()}
    creators = {}
    for name, text in texts.items():
        for table in re.findall(r'CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(?:public\.)?(es_\w+)', text, re.I):
            creators.setdefault(table.lower(), name)
    dependencies = {}
    for name, text in texts.items():
        deps = set(re.findall(r'--\s*depends-on:\s*(easyshare-[\w-]+\.sql)', snapshots[name].decode('utf-8-sig'), re.I))
        for table in re.findall(r'(?:ALTER\s+TABLE|REFERENCES|INSERT\s+INTO|UPDATE)\s+(?:public\.)?(es_\w+)', text, re.I):
            if table.lower() in creators and creators[table.lower()] != name:
                deps.add(creators[table.lower()])
        require(deps <= found.keys(), f'Missing SQL dependency in {name}: {deps - found.keys()}')
        dependencies[name] = deps
    result = []
    while ordered:
        eligible = next((name for name in ordered if dependencies[name] <= set(result)), None)
        require(eligible, 'SQL dependency cycle')
        result.append(eligible)
        ordered.remove(eligible)
    entries = []
    for kind, paths in [('base', [base_dir / name for name in BASE_SQL]), ('business', [found[n] for n in result])]:
        for path in paths:
            require(path.is_file() and path.stat().st_size, f'Missing/empty SQL: {path}')
            checksum = hashlib.sha256(snapshots[path.name]).hexdigest() if kind == 'business' else digest(path)
            require(digest(path) == checksum, f'SQL changed while collecting: {path.name}; regenerate manifest')
            entries.append({'name': path.name, 'kind': kind, 'sha256': checksum, 'source': str(path.resolve())})
    require({p.name for p in (repo / 'deploy/ruoyi-db').glob('easyshare-*.sql')} == set(found), 'SQL inventory changed while collecting; regenerate manifest')
    save_json(output, {'format': 1, 'files': entries})
    return entries

def checked_sql(directory):
    manifest = json.loads((directory / 'sql-manifest.json').read_text(encoding='utf-8'))
    entries = manifest['files']
    require(manifest.get('format') == 1 and entries, 'Invalid SQL manifest')
    names = [e['name'] for e in entries]
    require(len(names) == len(set(names)) and set(BASE_SQL) <= set(names), 'SQL manifest missing base files or containing duplicates')
    for entry in entries:
        name = entry['name']
        require(re.fullmatch(r'[a-z][a-z0-9_-]+\.sql', name) and entry['kind'] in ('base', 'business'), 'Unsafe SQL entry')
        path = directory / name
        require(path.is_file() and path.stat().st_size and digest(path) == entry['sha256'], f'Missing/changed SQL: {name}')
    require({p.name for p in directory.glob('*.sql')} == set(names), 'SQL directory differs from manifest; regenerate it')
    return entries

class Stack:
    def __init__(self, root):
        self.root = root.resolve()
        self.config = configuration(self.root)
        self.env = {**os.environ, **self.config}
        # 旧安装不能用终端临时值满足新模板；签名密钥必须来自持久配置。
        if 'SA_TOKEN_JWT_SECRET_KEY' not in self.config:
            self.env.pop('SA_TOKEN_JWT_SECRET_KEY', None)
        release = self.root / 'control-plane/release.json'
        if release.exists():
            self.env['RELEASE_SHA256'] = json.loads(release.read_text())['jar_sha256']
        knowledge = self.root / 'control-plane/knowledge-release.json'
        if knowledge.exists():
            self.set_knowledge_release(self.root / json.loads(knowledge.read_text())['directory'])

    @property
    def container_knowledge(self):
        return self.config.get('KNOWLEDGE_RUNTIME', 'systemd') == 'container'

    @property
    def external_storage(self):
        return storage_mode(self.config) == 'external'

    @property
    def services(self):
        return owned_services(self.config)

    @property
    def volumes(self):
        return {service: path for service, path in VOLUMES.items() if service in self.services}

    @property
    def writers(self):
        return ['ruoyi'] if self.external_storage else ['ruoyi', 'rustfs']

    def storage_command(self, command, path=None):
        require(self.external_storage, 'Bucket operations require external storage ownership')
        values = {key: self.config[key] for key in ('RUSTFS_ACCESS_KEY', 'RUSTFS_SECRET_KEY', 'RUSTFS_BUCKET')}
        values['RUSTFS_ENDPOINT'] = self.config['RUSTFS_INTERNAL_ENDPOINT']
        args = [HERE / 'storage_snapshot.py', command]
        if path is not None:
            args += ['--path', path]
        if self.container_knowledge:
            # 运维镜像保持标准库；用已固定的知识运行时提供 S3 SDK，凭据只传环境键名。
            mounts = ['--mount', f'type=bind,src={HERE},dst={HERE},readonly']
            if path is not None:
                mounts += ['--mount', f'type=bind,src={path.parent},dst={path.parent}']
            inherited = [argument for key in values for argument in ('--env', key)]
            result = run(['docker', 'run', '--rm', '--pull', 'never', '--network', 'host', '--read-only',
                          '--user', '0:0', '--security-opt', 'no-new-privileges:true', '--tmpfs', '/tmp:mode=1777',
                          *mounts, *inherited, '--entrypoint', 'python', self.knowledge_image(), *args],
                         env={**os.environ, **values})
        else:
            release = json.loads((self.root / 'control-plane/knowledge-release.json').read_text())
            result = run([self.root / release['directory'] / '.venv/bin/python', *args], env={**os.environ, **values})
        return json.loads(result)

    def freeze_storage(self):
        if self.external_storage:
            return self.storage_command('freeze', self.root / 'operations/external-storage-freeze.json')

    def thaw_storage(self):
        if self.external_storage and (self.root / 'operations/external-storage-freeze.json').exists():
            return self.storage_command('thaw', self.root / 'operations/external-storage-freeze.json')

    def set_knowledge_release(self, directory):
        self.env['KNOWLEDGE_SOURCE_DIR'] = str(directory.resolve())
        self.env['KNOWLEDGE_STATE_DIR'] = str(self.root / 'state/knowledge')

    def knowledge_image(self):
        image = self.env.get('KNOWLEDGE_IMAGE') or self.config['KNOWLEDGE_IMAGE']
        identity = json.loads(run(['docker', 'image', 'inspect', image]))[0]['Id']
        require(re.fullmatch(r'sha256:[0-9a-f]{64}', identity), 'Invalid knowledge image identity')
        # 本次操作的所有运行/导入/依赖快照使用同一个不可变镜像，不能被可变 tag 漂移替换。
        self.env['KNOWLEDGE_IMAGE'] = identity
        return identity

    def knowledge_python(self, directory, *args, network='none', **kwargs):
        if not self.container_knowledge:
            return run([directory / '.venv/bin/python', *args], **kwargs)
        directory = directory.resolve()
        state = self.root / 'state/knowledge'
        require(directory.is_dir() and state.is_dir(), 'Knowledge source/state directories must exist before container runtime checks')
        # Compose/systemd 的单引号格式不能直接交给 Docker env-file；只传键名，值由 CLI 环境继承。
        values = read_env(self.root / 'control-plane/knowledge.env')
        kwargs['env'] = {**os.environ, **(kwargs.get('env') or {}), **values}
        inherited = [argument for key in values for argument in ('--env', key)]
        return run(['docker', 'run', '--rm', '--pull', 'never', '--network', network, '--read-only', '--user', '10001:10001',
                    '--mount', f'type=bind,src={directory},dst={directory},readonly',
                    '--mount', f'type=bind,src={state},dst={state}',
                    *inherited,
                    '--env', f'PYTHONPATH={directory / "engine"}', '--env', 'PYTHONDONTWRITEBYTECODE=1',
                    '--workdir', directory, '--entrypoint', 'python', self.knowledge_image(), *args], **kwargs)

    def knowledge_freeze(self, directory):
        return self.knowledge_python(directory, '-m', 'pip', 'freeze', '--all')

    def stop_knowledge(self):
        if self.container_knowledge:
            self.compose('stop', '-t', '60', 'knowledge')
            require(not self.service_state(), 'Cannot stop knowledge writer')
        else:
            run(['systemctl', 'stop', 'easyshare-knowledge'])

    def start_knowledge(self):
        if self.container_knowledge:
            self.knowledge_image()
            self.compose('up', '-d', '--no-deps', 'knowledge')
        else:
            run(['systemctl', 'start', 'easyshare-knowledge'])

    def knowledge_identity(self, directory):
        if not self.container_knowledge:
            pid = run(['systemctl', 'show', 'easyshare-knowledge', '--property=MainPID', '--value']).decode().strip()
            require(pid.isdigit() and int(pid) > 0, 'Knowledge PID missing')
            require(Path('/proc', pid, 'cwd').resolve() == directory.resolve(), 'Knowledge process is running another release')
            return
        info = self.container('knowledge')
        require(info['State']['Running'] and not info['State'].get('Restarting'), 'Knowledge container not running')
        require(info['Image'] == self.knowledge_image(), 'Knowledge container image differs from pinned runtime')
        require(info['Config'].get('WorkingDir') == str(directory.resolve()), 'Knowledge container is running another release')
        mounts = [m for m in info['Mounts'] if m['Destination'] == str(directory.resolve())]
        require(len(mounts) == 1 and mounts[0]['Type'] == 'bind' and not mounts[0]['RW']
                and mounts[0]['Source'] == str(directory.resolve()), 'Knowledge source must mount the current release read-only at the same path')
        require(f'PYTHONPATH={directory.resolve() / "engine"}' in info['Config'].get('Env', []), 'Knowledge engine path differs from bundled release')
        state = str(self.root / 'state/knowledge')
        mounts = [m for m in info['Mounts'] if m['Destination'] == state]
        require(len(mounts) == 1 and mounts[0]['Type'] == 'bind' and mounts[0]['RW'] and mounts[0]['Source'] == state,
                'Knowledge persistent state must mount the managed path writable at the same path')
        require(info['Config'].get('User') == '10001:10001', 'Knowledge container runtime user differs from import checks')

    def compose(self, *args, **kwargs):
        files = ['-f', self.root / 'compose.yaml']
        if (self.root / 'image-lock.yaml').exists():
            files += ['-f', self.root / 'image-lock.yaml']
        command = ['docker-compose'] if shutil.which('docker-compose') else ['docker', 'compose']
        # Compose 1.29 没有 create/up --pull never；无 --build 的本地镜像检查由调用方完成。
        if command == ['docker-compose']:
            args = list(args)
            if '--pull' in args and args[args.index('--pull') + 1] == 'never':
                index = args.index('--pull')
                del args[index:index + 2]
        return run([*command, '--project-name', self.config['COMPOSE_PROJECT_NAME'],
                    '--env-file', self.root / 'control-plane/rustfs.env',
                    *files, *args], env=self.env, **kwargs)

    def container(self, service):
        ids = self.compose('ps', '-a', '-q', service).decode().split()
        require(len(ids) == 1, f'Expected exactly one {service} container')
        info = json.loads(run(['docker', 'inspect', ids[0]]))[0]
        require(info['Config']['Labels'].get('com.docker.compose.project') == self.config['COMPOSE_PROJECT_NAME'], 'Wrong compose project')
        return info

    def psql(self, sql):
        return self.compose('exec', '-T', 'postgres', 'psql', '-X', '-q', '-v', 'ON_ERROR_STOP=1',
                            '-U', self.config['POSTGRES_USER'], '-d', self.config['POSTGRES_DB'],
                            '-At', input=('SET search_path TO public;\n' + sql).encode()).decode().strip()

    def volume(self, service):
        info = self.container(service)
        mounts = [m for m in info['Mounts'] if m['Destination'] == VOLUMES[service]]
        require(len(mounts) == 1 and mounts[0]['Type'] == 'volume', f'Unsupported {service} storage; expected one named volume')
        require(not info['State']['Running'], f'{service} still running; refusing inconsistent archive')
        return mounts[0]['Name']

    def archive_volume(self, service, directory, restore=False):
        volume = self.volume(service)
        require(not run(['docker', 'ps', '-q', '--filter', f'volume={volume}']).strip(),
                f'Another running container uses {service} volume; refusing archive/restore')
        image = self.config['ARCHIVE_IMAGE']
        args = ['docker', 'run', '--rm', '--pull', 'never', '--network', 'none', '--read-only',
                '--mount', f'type=volume,src={volume},dst=/data' + ('' if restore else ',readonly'),
                '--mount', f'type=bind,src={directory},dst=/backup' + (',readonly' if restore else ''), image]
        if restore:
            run(args + ['sh', '-ec', 'test -z "$(ls -A /data)"; tar -xpf /backup/' + service + '.tar -C /data'])
        else:
            run(args + ['tar', '-cpf', '/backup/' + service + '.tar', '-C', '/data', '.'])

    def service_state(self):
        if self.container_knowledge:
            ids = self.compose('ps', '-a', '-q', 'knowledge').decode().split()
            if not ids:
                return False
            info = self.container('knowledge')
            require(not info['State'].get('Restarting'), 'Knowledge container is transitioning')
            return info['State']['Running']
        state = run(['systemctl', 'show', 'easyshare-knowledge', '--property=ActiveState', '--value']).decode().strip()
        require(state in ('active', 'inactive', 'failed'), f'Knowledge service is transitioning: {state}')
        return state == 'active'

    def thaw(self, journal):
        # 先恢复本产品桶的策略；共享 RustFS 的容器始终由原部署管理。
        self.thaw_storage()
        errors = []
        for service in self.services:
            if journal['running'].get(service):
                try:
                    self.compose('start', service)
                except Exception as exc:
                    errors.append(f'{service}: {exc}')
        if journal['knowledge']:
            try:
                self.start_knowledge()
            except Exception as exc:
                errors.append(f'knowledge: {exc}')
        require(not errors, 'Thaw failed; run thaw after fixing services: ' + '; '.join(errors))

    @contextlib.contextmanager
    def maintenance(self):
        path = self.root / 'operations/maintenance.json'
        require(not path.exists(), 'Unfinished maintenance journal; inspect and run thaw first')
        journal = {'running': {s: self.container(s)['State']['Running'] for s in self.services},
                   'knowledge': self.service_state(), 'created': time.time()}
        save_json(path, journal)
        try:
            if journal['knowledge']:
                self.stop_knowledge()
            for service in [*self.writers, 'redis']:
                self.compose('stop', '-t', '60', service)
                require(not self.container(service)['State']['Running'], f'Cannot quiesce {service}')
            self.freeze_storage()
            yield journal
        finally:
            self.thaw(journal)
            path.unlink()


def schema_contract(directory):
    tables = set(BASE_TABLES)
    columns = set()
    for entry in checked_sql(directory):
        text = re.sub(r'--[^\n]*', '', (directory / entry['name']).read_text(encoding='utf-8-sig'))
        text = re.sub(r'/\*.*?\*/', '', text, flags=re.S)
        tables.update(t.lower() for t in re.findall(r'CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(?:public\.)?"?([a-z_]\w*)"?\s*\(', text, re.I))
        columns.update((a.lower(), b.lower()) for a, b in re.findall(
            r'ALTER\s+TABLE\s+(?:public\.)?(es_\w+)\s+ADD\s+COLUMN\s+(?:IF\s+NOT\s+EXISTS\s+)?(\w+)', text, re.I))
    return tables, columns


def verify_schema(stack, directory):
    tables, columns = schema_contract(directory)
    actual_tables = set(stack.psql("SELECT tablename FROM pg_tables WHERE schemaname='public';").splitlines())
    actual_columns = set(tuple(row.split('|')) for row in stack.psql(
        "SELECT table_name,column_name FROM information_schema.columns WHERE table_schema='public';").splitlines())
    require(tables <= actual_tables, 'Schema missing tables: ' + ', '.join(sorted(tables - actual_tables)))
    require(columns <= actual_columns, 'Schema missing migrated columns: ' + ', '.join('.'.join(c) for c in sorted(columns - actual_columns)))


def migrate(stack, directory):
    entries = checked_sql(directory)
    require(stack.psql('SELECT current_database();') == stack.config['POSTGRES_DB'], 'Connected to unexpected database')
    existing = set(stack.psql("SELECT tablename FROM pg_tables WHERE schemaname='public';").splitlines())
    require(not existing or set(BASE_TABLES) <= existing, 'Partial base schema; restore/repair explicitly, refusing blind bootstrap')
    # 新装和未完成首装必须在任何写 SQL 前校验登录接口可接受的非默认密码。
    password = stack.config.get('INITIAL_ADMIN_PASSWORD', '')
    bootstrap = stack.root / 'operations/bootstrap-pending.json'
    require((existing and not bootstrap.exists()) or 24 <= len(password) <= 30,
            'New/incomplete bootstrap requires INITIAL_ADMIN_PASSWORD of 24 to 30 characters (RuoYi login limit)')
    if not existing and not bootstrap.exists():
        save_json(bootstrap, {'started': time.time()})
    for entry in entries:
        if entry['kind'] == 'base' and existing:
            continue
        print('Applying SQL:', entry['name'], flush=True)
        try:
            stack.psql((directory / entry['name']).read_text(encoding='utf-8-sig'))
        except Exception as exc:
            raise Failure(f"Migration failed: {entry['name']}; stopped immediately; inspect PG logs") from exc
    verify_schema(stack, directory)
    if bootstrap.exists():
        require(stack.psql("SELECT count(*) FROM sys_user WHERE user_name='admin';") == '1', 'Expected exactly one seeded control-plane administrator')
        stack.psql("CREATE EXTENSION IF NOT EXISTS pgcrypto;\nUPDATE sys_user SET password=crypt('" +
                    password.replace("'", "''") + "', gen_salt('bf',12)) WHERE user_name='admin';\n"
                    "UPDATE sys_user SET status='1', password=crypt(encode(gen_random_bytes(32),'hex'),gen_salt('bf',12)) WHERE user_name <> 'admin';")
        bootstrap.unlink()
    secret = stack.config['CONTROL_PLANE_SERVICE_SECRET']
    current = stack.psql("SELECT config_value FROM sys_config WHERE config_key='drive.service.ai.secret';")
    require(not current or current == secret, 'Existing AI service secret differs; reconcile explicitly, no automatic overwrite')
    if not current:
        stack.psql("INSERT INTO sys_config(config_id,config_name,config_key,config_value,config_type) VALUES "
                    "(1900000000000009001,'AI service secret','drive.service.ai.secret','" + secret.replace("'", "''") + "','N');")
    # 已登记的地址由管理员维护；仅为缺失或空值登记部署时已知的公开地址。
    knowledge_url = https_origin(stack.config['PUBLIC_KNOWLEDGE_URL'])
    current_url = stack.psql("SELECT config_value FROM sys_config WHERE config_key='" + KNOWLEDGE_URL_KEY + "';").strip()
    if not current_url:
        escaped_url = knowledge_url.replace("'", "''")
        stack.psql("BEGIN;\nUPDATE sys_config SET config_value='" + escaped_url + "' WHERE config_key='" +
                    KNOWLEDGE_URL_KEY + "' AND (config_value IS NULL OR btrim(config_value)='');\n"
                    "INSERT INTO sys_config(config_id,config_name,config_key,config_value,config_type) SELECT "
                    "1900000000000009002,'Knowledge service URL','" + KNOWLEDGE_URL_KEY + "','" + escaped_url +
                    "','N' WHERE NOT EXISTS (SELECT 1 FROM sys_config WHERE config_key='" + KNOWLEDGE_URL_KEY + "');\nCOMMIT;")
    elif current_url != knowledge_url:
        print('Keeping existing ' + KNOWLEDGE_URL_KEY + '; PUBLIC_KNOWLEDGE_URL differs. '
              'Manage the registered address in tenant service settings; other migrations continue.', flush=True)


def http_json(url):
    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, *args, **kwargs):
            return None
    opener = urllib.request.build_opener(NoRedirect, urllib.request.ProxyHandler({}))
    with opener.open(urllib.request.Request(url, headers={'Accept': 'application/json'}), timeout=5) as response:
        require(response.status == 200, f'HTTP not ready: {url}')
        return json.load(response)


def health(stack, expected=None, knowledge=True):
    for service in stack.volumes:
        info = stack.container(service)
        require(info['State']['Running'] and info['State'].get('Health', {}).get('Status') == 'healthy', f'{service} not healthy')
    if stack.external_storage:
        require(stack.storage_command('probe').get('ok') is True, 'External object bucket not ready')
    cp = stack.container('ruoyi')
    require(cp['State']['Running'] and not cp['State'].get('Restarting'), 'Control plane not running')
    if expected is None:
        release = json.loads((stack.root / 'control-plane/release.json').read_text(encoding='utf-8'))
        require(release.get('ready') is True, 'Release has not passed publication readiness')
        expected = release['jar_sha256']
    require(re.fullmatch('[0-9a-f]{64}', expected), 'Invalid expected JAR SHA256')
    actual = stack.compose('exec', '-T', 'ruoyi', 'sha256sum', '/app/ruoyi-admin.jar').decode().split()[0]
    require(actual == expected, 'Running container JAR does not match release SHA256')
    require(cp['Config']['Labels'].get('com.easyshare.jar-sha256') == expected, 'Running container release label mismatch')
    url = f"http://127.0.0.1:{stack.config['CONTROL_PORT']}"
    auth = http_json(url + '/auth/code')
    require(auth.get('code') == 200 and isinstance(auth.get('data'), dict)
            and auth['data'].get('captchaEnabled') is False, 'Login business endpoint/configuration not ready')
    market = http_json(url + '/easyshare/plugins')
    require(market.get('code') == 200 and isinstance(market.get('data'), list), 'EasyShare DB business endpoint not ready')
    verify_schema(stack, stack.root / 'control-plane/sql')
    if knowledge:
        kn = http_json(f"http://127.0.0.1:{stack.config['KNOWLEDGE_PORT']}/ready")
        require(isinstance(kn, dict) and kn.get('status') == 'ready', 'Knowledge business state not ready')
        release = json.loads((stack.root / 'control-plane/knowledge-release.json').read_text())
        stack.knowledge_identity(stack.root / release['directory'])
    return {'ok': True, 'jar_sha256': expected, 'checked_at': time.time()}


def wait_ready(check, timeout=120):
    deadline = time.monotonic() + timeout
    while True:
        try:
            return check()
        except (Failure, OSError, ValueError, KeyError) as exc:
            if time.monotonic() >= deadline:
                raise Failure(f'Readiness timed out: {exc}') from exc
            time.sleep(2)

BACKUP_FILES = {'postgres.tar', 'postgres.dump', 'postgres-globals.sql', 'redis.tar', 'rustfs.tar',
                'knowledge.tar', 'configuration.tar', 'knowledge-code.tar', 'knowledge-requirements.txt'}


def checked_tar(path):
    """归档禁止跳目录、链接和设备，避免还原时越过目的地。"""
    with tarfile.open(path) as archive:
        members = archive.getmembers()
        for member in members:
            name = PurePosixPath(member.name)
            require(not name.is_absolute() and '..' not in name.parts and '\\' not in member.name
                    and not re.match(r'^[A-Za-z]:', member.name)
                    and (member.isfile() or member.isdir()), f'Unsafe archive member in {Path(path).name}: {member.name}')
        return members


def pack_tree(source, destination, exclude=()):
    require(source.is_dir(), f'Missing persistent directory: {source}')
    with tarfile.open(destination, 'w') as archive:
        def select(member):
            if any(part in exclude for part in PurePosixPath(member.name).parts):
                return None
            return member
        archive.add(source, arcname='.', filter=select)
    checked_tar(destination)


def unpack(path, destination):
    checked_tar(path)
    destination.mkdir(parents=True, exist_ok=True)
    with tarfile.open(path) as archive:
        archive.extractall(destination, filter='data')


def verify_backup(directory):
    require(directory.is_dir() and not directory.is_symlink(), 'Backup directory missing or symlinked')
    path = directory / 'manifest.json'
    require(path.is_file() and not path.is_symlink(), 'No published backup manifest')
    manifest = json.loads(path.read_text(encoding='utf-8'))
    mode = storage_mode(manifest)
    require(manifest.get('format') == (2 if mode == 'external' else 1)
            and manifest.get('consistent') is True, 'Unsupported/incomplete backup')
    files = backup_files(mode)
    require(set(manifest['files']) == files, 'Backup manifest missing required components')
    require({p.name for p in directory.iterdir()} == files | {'manifest.json'}, 'Backup directory differs from manifest')
    for name, metadata in manifest['files'].items():
        path = directory / name
        require(path.is_file() and not path.is_symlink() and path.stat().st_size == metadata['size']
                and digest(path) == metadata['sha256'], f'Backup checksum/size mismatch: {name}')
        if name.endswith('.tar'):
            checked_tar(path)
    if mode == 'external':
        import importlib.util
        spec = importlib.util.spec_from_file_location('storage_snapshot', HERE / 'storage_snapshot.py')
        snapshot = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(snapshot)
        snapshot.verify_snapshot(directory / 'objects.tar')
    runtime = manifest.get('knowledge_runtime', 'systemd')
    require(runtime in ('systemd', 'container'), 'Invalid backup knowledge runtime')
    require(set(manifest['images']) == set(owned_services(manifest) + (['knowledge'] if runtime == 'container' else [])), 'Missing container image identities')
    require(all(re.fullmatch(r'sha256:[0-9a-f]{64}', v) for v in manifest['images'].values()), 'Invalid image identities')
    require(re.fullmatch(r'[a-z0-9][a-z0-9_-]{0,47}', manifest['project']), 'Invalid backup project')
    return manifest


def archive_control_plane(archive, directory):
    """ACME live 证书链接按已验证的文件内容保存，归档仍不携带任何链接。"""
    require(directory.is_dir() and not directory.is_symlink(), 'Control-plane backup requires a regular directory')
    acme = directory / 'acme'
    link_manifest = '.acme-live-links.json'
    require(not (directory / link_manifest).exists(), 'ACME link restoration is incomplete; inspect control-plane before backup')
    links = {}
    for path in [directory, *sorted(directory.rglob('*'))]:
        source = path
        if path.is_symlink():
            require(path.is_relative_to(acme / 'live'), 'Unsupported control-plane symlink: ' + str(path))
            try:
                source = path.resolve(strict=True)
            except (OSError, RuntimeError) as exc:
                raise Failure('Invalid ACME certificate symlink: ' + str(path)) from exc
            require(source.is_relative_to(acme / 'archive') and source.is_file(), 'ACME certificate symlink must target a regular file inside control-plane/acme/archive')
            links[path.relative_to(directory).as_posix()] = source.relative_to(directory).as_posix()
        name = 'control-plane' + ('/' + path.relative_to(directory).as_posix() if path != directory else '')
        # 只对当前已选定的源取 stat，避免 tarfile 在整个配置树上无条件跟随链接。
        dereference = archive.dereference
        try:
            archive.dereference = True
            member = archive.gettarinfo(source, arcname=name)
        finally:
            archive.dereference = dereference
        require(member.isdir() or member.isfile(), 'Unsupported control-plane backup entry: ' + str(path))
        if member.isfile():
            with source.open('rb') as stream:
                archive.addfile(member, stream)
        else:
            archive.addfile(member)
    if links:
        # 映射也是常规归档成员；恢复后重建链接，Certbot 仍可继续维护同一 lineage。
        data = json.dumps({'format': 1, 'links': links}).encode('utf-8')
        member = tarfile.TarInfo('control-plane/' + link_manifest)
        member.size, member.mode = len(data), 0o600
        archive.addfile(member, io.BytesIO(data))


def restore_acme_links(directory):
    manifest_path = directory / '.acme-live-links.json'
    if not manifest_path.exists():
        return
    manifest = json.loads(manifest_path.read_text(encoding='utf-8'))
    require(manifest.get('format') == 1 and isinstance(manifest.get('links'), dict), 'Invalid ACME link manifest')
    for name, target in manifest['links'].items():
        require(isinstance(name, str) and isinstance(target, str), 'Invalid ACME link mapping')
        relative, target_relative = PurePosixPath(name), PurePosixPath(target)
        require(relative.as_posix() == name and not relative.is_absolute() and '..' not in relative.parts
                and relative.parts[:2] == ('acme', 'live') and len(relative.parts) >= 3,
                'Unsafe ACME live link path')
        require(target_relative.as_posix() == target and not target_relative.is_absolute() and '..' not in target_relative.parts
                and target_relative.parts[:2] == ('acme', 'archive') and len(target_relative.parts) >= 4, 'Unsafe ACME link target')
        path, source = directory / name, (directory / target).resolve(strict=True)
        require(not path.is_symlink() and path.is_file() and source != path
                and source.is_relative_to(directory / 'acme/archive') and source.is_file()
                and digest(path) == digest(source), 'ACME link content/target mismatch')
        pending = path.with_name('.easyshare-link-' + secrets.token_hex(8))
        pending.symlink_to(os.path.relpath(source, path.parent))
        os.replace(pending, path)
    manifest_path.unlink()


def backup(stack, destination):
    require(not destination.exists(), 'Backup destination already exists; use a new path')
    require(not destination.resolve().is_relative_to(stack.root), 'Backup destination must be outside the installation root')
    health(stack)
    run(['docker', 'image', 'inspect', stack.config['ARCHIVE_IMAGE']])
    files = backup_files(storage_mode(stack.config))
    images = {s: stack.container(s)['Image'] for s in stack.services}
    if stack.container_knowledge:
        images['knowledge'] = stack.knowledge_image()
    release = json.loads((stack.root / 'control-plane/knowledge-release.json').read_text())
    code = (stack.root / release['directory']).resolve()
    require(code.is_relative_to(stack.root / 'releases'), 'Knowledge release outside managed releases')
    check_knowledge_runtime(stack, code)
    destination.parent.mkdir(parents=True, exist_ok=True)
    stage = Path(tempfile.mkdtemp(prefix='.' + destination.name + '.partial-', dir=destination.parent))
    os.chmod(stage, 0o700)
    frozen = stack.knowledge_freeze(code)
    require(frozen.strip(), 'Cannot snapshot installed knowledge dependencies')
    require(not re.search(rb'(?im)^\s*(?:-e\s+|[^\r\n]*@\s*file:|file:)', frozen),
            'Knowledge dependencies contain local/editable paths; restore requires relocatable dependencies')
    atomic(stage / 'knowledge-requirements.txt', frozen)
    # 逻辑导出便于审计/跨大版本迁移；正常恢复使用干净关闭后的原始 PG 卷。
    with stack.maintenance():
        with (stage / 'postgres.dump').open('wb') as output:
            stack.compose('exec', '-T', 'postgres', 'pg_dump', '-U', stack.config['POSTGRES_USER'],
                          '-d', stack.config['POSTGRES_DB'], '-Fc', output=output)
        with (stage / 'postgres-globals.sql').open('wb') as output:
            stack.compose('exec', '-T', 'postgres', 'pg_dumpall', '-U', stack.config['POSTGRES_USER'], '--globals-only', output=output)
        stack.compose('stop', '-t', '60', 'postgres')
        for service in stack.volumes:
            stack.archive_volume(service, stage)
        if stack.external_storage:
            stack.storage_command('snapshot', stage / 'objects.tar')
        pack_tree(stack.root / 'state/knowledge', stage / 'knowledge.tar')
        pack_tree(code, stage / 'knowledge-code.tar', exclude=('.venv', '__pycache__'))
        with tarfile.open(stage / 'configuration.tar', 'w') as archive:
            archive.add(stack.root / 'compose.yaml', arcname='compose.yaml')
            archive_control_plane(archive, stack.root / 'control-plane')
            archive.add(HERE, arcname='deployment-kit', filter=lambda m: None if '__pycache__' in m.name else m)
        for name in files:
            if name.endswith('.tar'):
                checked_tar(stage / name)
    wait_ready(lambda: health(stack))
    # 只有服务成功解冻后才发布清单和目录，失败永远留在 .partial。
    for name in files:
        with (stage / name).open('r+b') as stream:
            os.fsync(stream.fileno())
    manifest = {'format': 2 if stack.external_storage else 1, 'consistent': True, 'created': time.time(), 'source_host': socket.gethostname(),
                'source_root': str(stack.root), 'project': stack.config['COMPOSE_PROJECT_NAME'],
                'images': images, 'knowledge_release': release,
                'knowledge_runtime': stack.config.get('KNOWLEDGE_RUNTIME', 'systemd'),
                'files': {name: {'size': (stage / name).stat().st_size, 'sha256': digest(stage / name)} for name in sorted(files)}}
    if stack.external_storage:
        manifest.update({'storage_mode': 'external', 'storage_endpoint': stack.config['RUSTFS_INTERNAL_ENDPOINT'],
                         'storage_bucket': stack.config['RUSTFS_BUCKET']})
    save_json(stage / 'manifest.json', manifest)
    verify_backup(stage)
    os.rename(stage, destination)
    sync_directory(destination.parent)
    return {'backup': str(destination), 'manifest_sha256': digest(destination / 'manifest.json')}


def target_identity(root, project):
    return f'{socket.gethostname()}:{root.resolve()}:{project}'


def restore(root, source, confirmation, project=None, storage_endpoint=None, storage_bucket=None, storage_capacity_source=None):
    manifest = verify_backup(source)
    external = storage_mode(manifest) == 'external'
    if external:
        require(storage_endpoint and storage_bucket and storage_capacity_source,
                'External backup restore requires --storage-endpoint, --storage-bucket and --storage-capacity-source')
        internal_s3_origin(storage_endpoint)
        require((storage_endpoint.rstrip('/'), storage_bucket)
                != (manifest['storage_endpoint'].rstrip('/'), manifest['storage_bucket']),
                'Restore must use a separate empty bucket; never restore over the active source')
        require(os.environ.get('RESTORE_RUSTFS_ACCESS_KEY') and len(os.environ.get('RESTORE_RUSTFS_SECRET_KEY', '')) >= 24,
                'Provide explicit RESTORE_RUSTFS_ACCESS_KEY/RESTORE_RUSTFS_SECRET_KEY for the empty target bucket')
    source_project = manifest['project']
    project = project or source_project
    require(re.fullmatch(r'[a-z0-9][a-z0-9_-]{0,47}', project), 'Invalid restore Compose project name')
    require(project == source_project or manifest.get('knowledge_runtime', 'systemd') == 'container',
            'An alternate restore project requires the container knowledge runtime')
    require(confirmation == target_identity(root, project), 'Explicit --confirm-target required: ' + target_identity(root, project))
    require(root != root.parent, 'Restore requires a dedicated installation directory, never a filesystem root')
    # 无覆写开关：现存容器/卷即拒绝，防止停错服务、覆盖原对象版本。
    require(not run(['docker', 'ps', '-aq', '--filter', f'label=com.docker.compose.project={project}']).strip(), 'Target has existing containers; restore requires an empty target')
    if manifest.get('knowledge_runtime', 'systemd') == 'systemd':
        state = run(['systemctl', 'show', 'easyshare-knowledge', '--property=ActiveState', '--value']).decode().strip()
        require(state in ('', 'inactive', 'failed'), 'Target already has an active knowledge service')
    volumes = run(['docker', 'volume', 'ls', '-q']).decode().splitlines()
    require(not any(v.startswith(project + '_') for v in volumes), 'Target has existing volumes; refusing restore')
    for relative in ['control-plane', 'state', 'releases', 'current-knowledge', 'compose.yaml', 'image-lock.yaml']:
        path = root / relative
        require(not path.exists() and not path.is_symlink(), f'Target is not empty: {path}')
    if root.exists():
        require({p.name for p in root.iterdir()} <= {'repo', 'operations'}, 'Target contains unrelated data; use a dedicated empty directory')
    require(not (root / 'operations/restore-incomplete.json').exists(), 'Previous restore is incomplete; inspect that target before retrying')
    for image in manifest['images'].values():
        run(['docker', 'image', 'inspect', image])
    # 所有校验通过才允许写目标。失败保留隔离标记和数据，绝不启动半套恢复。
    root.mkdir(parents=True, exist_ok=True)
    marker = root / 'operations/restore-incomplete.json'
    save_json(marker, {'source': str(source), 'target': confirmation, 'started': time.time()})
    try:
        # 只恢复清单约定的配置树；不能让归档覆写 operations 或运行中的锁。
        allowed = {'compose.yaml', 'control-plane', 'deployment-kit'}
        for member in checked_tar(source / 'configuration.tar'):
            parts = PurePosixPath(member.name).parts
            require(parts and parts[0] in allowed, 'Unexpected configuration archive path')
        unpack(source / 'configuration.tar', root)
        cp = root / 'control-plane'
        restore_acme_links(cp)
        values = read_env(cp / 'rustfs.env')
        require(values['COMPOSE_PROJECT_NAME'] == source_project, 'Backup project/config mismatch')
        require(values.get('KNOWLEDGE_RUNTIME', 'systemd') == manifest.get('knowledge_runtime', 'systemd'), 'Backup runtime/config mismatch')
        values['COMPOSE_PROJECT_NAME'] = project
        values['RUSTFS_CAPACITY_PATH'] = str(root)
        if external:
            values.update({'STORAGE_MODE': 'external', 'RUSTFS_INTERNAL_ENDPOINT': storage_endpoint.rstrip('/'),
                           'RUSTFS_BUCKET': storage_bucket, 'RUSTFS_CAPACITY_SOURCE': storage_capacity_source,
                           'RUSTFS_ACCESS_KEY': os.environ['RESTORE_RUSTFS_ACCESS_KEY'],
                           'RUSTFS_SECRET_KEY': os.environ['RESTORE_RUSTFS_SECRET_KEY']})
        if manifest.get('knowledge_runtime') == 'container':
            values['KNOWLEDGE_IMAGE'] = manifest['images']['knowledge']
        kn = read_env(cp / 'knowledge.env')
        if external:
            kn.update({key: values[key] for key in ['RUSTFS_ACCESS_KEY', 'RUSTFS_SECRET_KEY', 'RUSTFS_BUCKET']})
            kn['RUSTFS_ENDPOINT'] = values['RUSTFS_INTERNAL_ENDPOINT']
        kn.update({key: str(root / 'state/knowledge' / rel) for key, rel in STATE_PATHS.items()})
        atomic(cp / 'rustfs.env', env_text(values))
        atomic(cp / 'knowledge.env', env_text(kn))
        lock = 'services:\n' + ''.join(f'  {s}:\n    image: {image}\n' for s, image in manifest['images'].items())
        atomic(root / 'image-lock.yaml', lock)
        kit = root / 'deployment-kit'
        require((kit / 'ops.py').is_file() and (kit / 'easysharectl').is_file(), 'Backup deployment toolkit is incomplete')
        tools = root / 'tools/server-linux'
        tools.parent.mkdir(parents=True)
        shutil.move(str(kit), tools)
        atomic(root / 'easysharectl', (tools / 'easysharectl').read_bytes(), 0o755)
        if manifest.get('knowledge_runtime') == 'container' and (tools / 'compose.nps.yaml').is_file():
            atomic(root / 'compose.nps.yaml', (tools / 'compose.nps.yaml').read_bytes())
        stack = Stack(root)
        run(['docker', 'image', 'inspect', stack.config['ARCHIVE_IMAGE']])
        relative = manifest['knowledge_release']['directory']
        require(re.fullmatch(r'releases/[0-9a-f]{40}/knowledge', relative), 'Invalid knowledge release path')
        # 先还原只读源码路径，再 create；Compose 不应替我们建立空的发布源目录。
        unpack(source / 'knowledge-code.tar', root / relative)
        unpack(source / 'knowledge.tar', root / 'state/knowledge')
        stack.set_knowledge_release(root / relative)
        stack.compose('create', '--no-build', '--pull', 'never')
        for service in stack.volumes:
            stack.archive_volume(service, source, restore=True)
        if external:
            stack.storage_command('restore', source / 'objects.tar')
        if stack.container_knowledge:
            install_unit(stack, refresh=True)
        prepare_knowledge_runtime(stack, root / relative, source / 'knowledge-requirements.txt')
        point_knowledge(root, relative)
        if not stack.container_knowledge:
            install_unit(stack, refresh=True)
        # 留在停机状态让管理员先调整 DNS/证书；resume 是独立、显式且可监控的验证动作。
        marker.unlink()
        save_json(root / 'operations/restored.json', {'source': str(source), 'source_project': source_project,
                  'project': project, 'time': time.time(), 'resume_required': True})
        return {'restored': True, 'services_started': False, 'project': project,
                'next': 'review HTTPS/configuration, then easysharectl resume'}
    except BaseException:
        # create 从不启动；仍显式 stop，以覆盖后续步骤将来新增的启动。
        if 'stack' in locals():
            try:
                stack.compose('stop')
            except Exception:
                pass
        raise


def copy_backup(source, target, remote_dir):
    manifest = verify_backup(source)
    require(re.fullmatch(r'[A-Za-z0-9_.@-]+', target) and not target.startswith('-'), 'Invalid SSH target')
    require(re.fullmatch(r'/[A-Za-z0-9_./-]+', remote_dir) and '..' not in PurePosixPath(remote_dir).parts, 'Remote path must be an absolute safe path')
    # SCP 只负责运送，目标端独立重算所有文件并原子发布；失败留下不可恢复的 .partial。
    stage = remote_dir + '.partial-' + secrets.token_hex(8)
    run(['ssh', target, f'test ! -e {remote_dir} && mkdir -m 700 -p {stage}'])
    for name in sorted(set(manifest['files']) | {'manifest.json'}):
        run(['scp', str(source / name), f'{target}:{stage}/{name}'])
    verifier = """import hashlib,json,os,pathlib,sys
p=pathlib.Path(sys.argv[1]); m=json.loads((p/'manifest.json').read_text())
assert set(x.name for x in p.iterdir()) == set(m['files'])|{'manifest.json'}
for n,v in m['files'].items():
 assert pathlib.PurePosixPath(n).name==n and not (p/n).is_symlink()
 with (p/n).open('rb') as f: assert hashlib.file_digest(f,'sha256').hexdigest()==v['sha256']
 assert (p/n).stat().st_size==v['size']
assert not pathlib.Path(sys.argv[2]).exists() and not pathlib.Path(sys.argv[2]).is_symlink()
os.rename(p,sys.argv[2])
fd=os.open(pathlib.Path(sys.argv[2]).parent,os.O_RDONLY|os.O_DIRECTORY)
os.fsync(fd);os.close(fd)
"""
    run(['ssh', target, f'python3 - {stage} {remote_dir}'], input=verifier.encode())
    return {'copied': target + ':' + remote_dir}


def ensure_template(source, target, refresh=False):
    data = source.read_bytes()
    if target.exists() and target.read_bytes() != data:
        require(refresh, f'Existing config differs: {target}; review then --refresh-templates (old file retained)')
        backup_path = target.with_name(target.name + '.before-' + str(time.time_ns()))
        shutil.copy2(target, backup_path)
    if not target.exists() or target.read_bytes() != data:
        atomic(target, data)


def install_unit(stack, refresh=False):
    if stack.container_knowledge:
        state = stack.root / 'state/knowledge'
        state.mkdir(parents=True, exist_ok=True)
        require(not any(path.is_symlink() for path in [state, *state.rglob('*')]), 'Symlinked knowledge state is unsupported')
        # 在镜像内按容器 UID 初始化数据权限，不创建宿主账号，也不触碰 systemd。
        script = 'import os,sys; from pathlib import Path; p=Path(sys.argv[1]); [os.chown(x,10001,10001) for x in [p,*p.rglob("*")]]'
        run(['docker', 'run', '--rm', '--pull', 'never', '--network', 'none', '--read-only', '--user', '0:0',
             '--mount', f'type=bind,src={state},dst={state}', '--entrypoint', 'python',
             stack.knowledge_image(), '-c', script, state])
        return
    import pwd
    try:
        pwd.getpwnam('easyshare')
    except KeyError:
        run(['useradd', '--system', '--home-dir', '/nonexistent', '--shell', '/usr/sbin/nologin', 'easyshare'])
    state = stack.root / 'state/knowledge'
    state.mkdir(parents=True, exist_ok=True)
    for path in [state, *state.rglob('*')]:
        require(not path.is_symlink(), 'Symlinked knowledge state is unsupported')
        shutil.chown(path, user='easyshare', group='easyshare')
    template = (HERE / 'systemd/easyshare-knowledge.service').read_text()
    text = template.replace('@ROOT@', str(stack.root)).replace('@PORT@', stack.config['KNOWLEDGE_PORT'])
    unit = Path('/etc/systemd/system/easyshare-knowledge.service')
    if unit.exists() and unit.read_text() != text:
        require(refresh, 'Existing systemd unit differs; review then --refresh-templates')
        shutil.copy2(unit, stack.root / ('control-plane/knowledge.service.before-' + str(time.time_ns())))
    atomic(unit, text, 0o644)
    run(['systemctl', 'daemon-reload'])
    run(['systemctl', 'enable', 'easyshare-knowledge'])


def prepare_knowledge_runtime(stack, directory, requirements=None):
    require(not (directory / '.env').exists(), 'Release contains an unmanaged .env')
    require((directory / 'engine/minutecraft/summarizer.py').is_file(), 'Knowledge release is missing its bundled engine')
    if stack.container_knowledge:
        stack.set_knowledge_release(directory)
        if requirements:
            actual = stack.knowledge_freeze(directory)
            require(sorted(actual.splitlines()) == sorted(requirements.read_bytes().splitlines()),
                    'Knowledge image dependencies differ from backup snapshot; restore requires the exact image')
        stack.knowledge_python(directory, '-m', 'pip', 'check')
        check_knowledge_runtime(stack, directory)
        return
    run(['python3', '-m', 'venv', directory / '.venv'])
    run([directory / '.venv/bin/python', '-m', 'pip', 'install', '--disable-pip-version-check', '-r', requirements or directory / 'requirements.txt'])
    # 引擎源码属于本次发布，不安装同名 PyPI 包；恢复时重建目标路径，避免保存旧主机的绝对路径。
    script = '''import sys,sysconfig
from pathlib import Path
Path(sysconfig.get_path('purelib'), 'easyshare-engine.pth').write_text(str(Path(sys.argv[1]).resolve())+'\\n', encoding='utf-8')
'''
    run([directory / '.venv/bin/python', '-c', script, directory / 'engine'])
    check_knowledge_runtime(stack, directory)


def check_knowledge_runtime(stack, directory):
    require((directory / 'engine/minutecraft/__init__.py').is_file()
            and (directory / 'engine/minutecraft/summarizer.py').is_file(), 'Knowledge release is missing its bundled engine')
    # 只导入服务组件，不创建应用或启动后台任务；同时拒绝误用别的发布目录或全局同名包。
    script = '''import importlib,sys
from pathlib import Path
root=Path(sys.argv[1]).resolve()
for name,base in [('minutecraft',root/'engine'), ('minutecraft.summarizer',root/'engine'), ('app.services',root/'app')]:
 module=importlib.import_module(name)
 if not Path(module.__file__).resolve().is_relative_to(base):
  raise RuntimeError('Knowledge import outside bundled release: '+name)
'''
    env = {**os.environ, **read_env(stack.root / 'control-plane/knowledge.env')}
    env.pop('PYTHONPATH', None)
    stack.knowledge_python(directory, '-c', script, directory, cwd=directory, env=env)


def point_knowledge(root, relative):
    require(re.fullmatch(r'releases/[0-9a-f]{40}/knowledge', relative), 'Invalid release directory')
    pending = root / ('.knowledge-link-' + secrets.token_hex(8))
    pending.symlink_to(root / relative, target_is_directory=True)
    os.replace(pending, root / 'current-knowledge')


def knowledge_release(stack, repo, revision=None):
    # 对一个明确 commit 建独立运行环境；不 reset、不改共享源码目录。
    commit = run(['git', '-C', repo, 'rev-parse', '--verify', (revision or 'HEAD') + '^{commit}']).decode().strip()
    require(re.fullmatch('[0-9a-f]{40}', commit), 'Expected a full Git commit')
    relative = f'releases/{commit}/knowledge'
    directory = stack.root / relative
    require(not directory.exists(), 'Release directory already exists; use another commit or inspect the previous attempt')
    directory.parent.mkdir(parents=True, exist_ok=True)
    archive_path = directory.parent / 'source.tar'
    with archive_path.open('wb') as output:
        run(['git', '-C', repo, 'archive', commit, 'knowledge', 'engine'], output=output)
    unpack(archive_path, directory.parent)
    archive_path.unlink()
    shutil.move(str(directory.parent / 'engine'), str(directory / 'engine'))
    prepare_knowledge_runtime(stack, directory)
    return {'commit': commit, 'directory': relative}


def knowledge_snapshot(stack, archive_path, expected):
    require(stack.container_knowledge, 'Workspace snapshots require the container knowledge runtime')
    require(re.fullmatch(r'[0-9a-f]{64}', expected or ''), 'Source snapshot requires --source-sha256')
    require(archive_path.is_file() and digest(archive_path) == expected, 'Source snapshot SHA256 mismatch')
    members = checked_tar(archive_path)
    names = [member.name.rstrip('/') for member in members]
    require(all(PurePosixPath(name).as_posix() == name for name in names), 'Noncanonical source snapshot archive path')
    require(len(names) == len(set(names)), 'Duplicate source snapshot archive entry')
    require(all(name == 'release-source.json' or name == 'knowledge' or name.startswith('knowledge/') for name in names),
            'Unexpected source snapshot archive path')
    with tarfile.open(archive_path) as archive:
        metadata = next((m for m in members if m.name == 'release-source.json' and m.isfile()), None)
        require(metadata, 'Source snapshot manifest missing')
        source = json.load(archive.extractfile(metadata))
        require(source.get('format') == 1 and source.get('source_kind') == 'workspace-snapshot'
                and isinstance(source.get('git_head'), str)
                and re.fullmatch(r'[0-9a-f]{40}', source['git_head']), 'Invalid source snapshot provenance')
        files = {m.name: m for m in members if m.isfile() and m.name != 'release-source.json'}
        require(isinstance(source.get('files'), dict) and set(source['files']) == set(files), 'Source snapshot file inventory mismatch')
        require(not any('.env' in PurePosixPath(name).parts for name in files), 'Source snapshot contains an unmanaged .env')
        for name, member in files.items():
            checksum = source['files'][name]
            require(isinstance(checksum, str) and re.fullmatch(r'[0-9a-f]{64}', checksum)
                    and hashlib.file_digest(archive.extractfile(member), 'sha256').hexdigest() == checksum,
                    'Source snapshot file checksum mismatch: ' + name)
        checksums = {**source['files'], 'release-source.json':
                     hashlib.file_digest(archive.extractfile(metadata), 'sha256').hexdigest()}
    relative = f'releases/{expected[:40]}/knowledge'
    directory = stack.root / relative
    require(digest(archive_path) == expected, 'Source snapshot changed while validating')
    require(not directory.parent.parent.is_symlink(), 'Existing source snapshot releases directory is linked; preserve it and inspect')
    if directory.parent.exists() or directory.parent.is_symlink():
        # 首次运行检查失败后保留源码；重试只复用逐项、逐字节一致的快照，绝不覆盖旧文件。
        require(directory.parent.is_dir() and not directory.parent.is_symlink(),
                'Existing source snapshot is not a regular directory; preserve it and inspect')
        directories = {name for name, member in zip(names, members) if member.isdir()}
        for name in names:
            directories.update(parent.as_posix() for parent in PurePosixPath(name).parents if parent != PurePosixPath('.'))
        require(not directories.intersection(checksums), 'Conflicting source snapshot archive entries')
        paths = {path.relative_to(directory.parent).as_posix(): path for path in directory.parent.rglob('*')}
        require(set(paths) == directories | set(checksums),
                'Existing source snapshot inventory differs; preserve it and inspect')
        for name, path in paths.items():
            require(not path.is_symlink() and (path.is_dir() if name in directories else
                    path.is_file() and path.stat().st_nlink == 1 and digest(path) == checksums[name]),
                    'Existing source snapshot changed or linked: ' + name + '; preserve it and inspect')
    else:
        directory.parent.mkdir(parents=True, exist_ok=False)
        unpack(archive_path, directory.parent)
    prepare_knowledge_runtime(stack, directory)
    return {'commit': None, 'directory': relative, 'source_kind': 'workspace-snapshot',
            'source_sha256': expected, 'git_head': source['git_head']}


def install(root, args):
    require(os.geteuid() == 0, 'Install requires root for deployment state ownership')
    initialize(root, args)
    stack = Stack(root)
    template = ('compose' + ('.external' if stack.external_storage else '')
                + ('.container' if stack.container_knowledge else '') + '.yaml')
    ensure_template(HERE / template, root / 'compose.yaml', args.refresh_templates)
    ensure_template(root / 'repo/deploy/ruoyi-db/easyshare-drive.yml', root / 'control-plane/easyshare-drive.yml', args.refresh_templates)
    source_archive = getattr(args, 'source_archive', None)
    require(not source_archive or stack.container_knowledge, 'Workspace snapshots require the container knowledge runtime')
    require(not source_archive or not args.revision, 'Choose --source-archive or --revision, not both')
    require(source_archive or not getattr(args, 'source_sha256', None), '--source-sha256 requires --source-archive')
    archive_image = stack.config['ARCHIVE_IMAGE']
    try:
        inspected = run(['docker', 'image', 'inspect', archive_image])
    except Failure:
        require(not stack.container_knowledge,
                f'Offline container install requires local archive image {archive_image}; load the verified image before retrying')
        run(['docker', 'pull', archive_image])
        inspected = run(['docker', 'image', 'inspect', archive_image])
    images = json.loads(inspected)
    require(isinstance(images, list) and len(images) == 1
            and isinstance(images[0], dict)
            and re.fullmatch(r'sha256:[0-9a-f]{64}', images[0].get('Id', '')), 'Invalid archive image identity')
    # 本次安装使用实际检查过的内容 ID，避免检查之后可变 tag 被替换。
    stack.config['ARCHIVE_IMAGE'] = stack.env['ARCHIVE_IMAGE'] = images[0]['Id']
    if stack.container_knowledge:
        # config 只渲染字符串，不创建挂载目录；先核验镜像再写入发布和数据状态。
        stack.set_knowledge_release(root / 'releases/preflight/knowledge')
        references = stack.compose('config', '--images').decode().splitlines()
        require(references, 'Compose configuration has no local image references')
        for image in dict.fromkeys(references):
            try:
                run(['docker', 'image', 'inspect', image])
            except Failure:
                raise Failure(f'Offline container install requires local service image {image}; load the verified image before retrying') from None
        # 首次生成容器 Compose 配置需要先有发布目录和数据权限。
        install_unit(stack, args.refresh_templates)
        release = (knowledge_snapshot(stack, source_archive, args.source_sha256) if source_archive
                   else knowledge_release(stack, root / 'repo', args.revision))
        stack.set_knowledge_release(root / release['directory'])
    stack.compose('config', '--quiet')
    if stack.container_knowledge:
        # Compose 1.29 没有 --pull never，兼容路径依赖前面的本地镜像预检。
        stack.compose('up', '-d', '--no-build', '--pull', 'never', *stack.volumes)
    else:
        stack.compose('up', '-d', *stack.volumes)
    if not stack.container_knowledge:
        release = knowledge_release(stack, root / 'repo', args.revision)
        install_unit(stack, args.refresh_templates)
    point_knowledge(root, release['directory'])
    save_json(root / 'control-plane/knowledge-release.json', release)
    # 创建桶只接受明确的不存在响应，认证/网络失败不能误判为空桶。
    script = '''import boto3,os
from botocore.exceptions import ClientError
s=boto3.client('s3',endpoint_url=os.environ['RUSTFS_ENDPOINT'],aws_access_key_id=os.environ['RUSTFS_ACCESS_KEY'],aws_secret_access_key=os.environ['RUSTFS_SECRET_KEY'],region_name='us-east-1')
b=os.environ['RUSTFS_BUCKET']
try: s.head_bucket(Bucket=b)
except ClientError as e:
 if e.response['ResponseMetadata']['HTTPStatusCode'] != 404: raise
 s.create_bucket(Bucket=b)
'''
    env = {**stack.env, **read_env(root / 'control-plane/knowledge.env')}
    network = stack.config['COMPOSE_PROJECT_NAME'] + '_default' if stack.container_knowledge else 'none'
    stack.knowledge_python(root / release['directory'], '-c', script, env=env, network=network)
    atomic(root / 'control-plane/USER-GUIDE.txt',
           'Use the EasyShare desktop client with your organization SSO account.\n'
           'Control plane: ' + stack.config['PUBLIC_CONTROL_URL'] + '\n'
           'Knowledge: ' + stack.config['PUBLIC_KNOWLEDGE_URL'] + '\n'
           'Accounts and access are managed by your organization administrator.\n')
    return {'provisioned': True, 'ready': False, 'next': 'configure TLS proxy, ship control plane, then resume'}


def write_hold_deadline(hold):
    ttl = hold.get('confirmed_old_presign_max_ttl_seconds')
    require(type(ttl) is int and ttl >= 900,
            'Missing confirmed old presign maximum TTL; repeat quiesce with --confirm-old-presign-max-ttl-seconds (at least 900)')
    since = hold.get('drained_since')
    require(type(since) in (int, float) and 0 < since <= time.time(), 'Write drain has not completed stopping old writers')
    return since + ttl


def quiesce(stack, confirmed_old_presign_max_ttl_seconds):
    # 操作者确认所有旧实例曾签发的最大 TTL 上界；新版本配置不能证明旧签名的有效期。
    require(type(confirmed_old_presign_max_ttl_seconds) is int and confirmed_old_presign_max_ttl_seconds >= 900,
            'Explicit old presign maximum TTL confirmation required (at least 900 seconds)')
    path = stack.root / 'operations/write-hold.json'
    if path.exists():
        shutil.copy2(path, path.with_name('write-hold.before-' + str(time.time_ns()) + '.json'))
    # 先持久化未完成标记；停写中断绝不能当作已等待满时长。
    journal = {'created': time.time(), 'drained_since': None,
               'confirmed_old_presign_max_ttl_seconds': confirmed_old_presign_max_ttl_seconds}
    save_json(path, journal)
    stack.stop_knowledge()
    for service in stack.writers:
        stack.compose('stop', '-t', '60', service)
        require(not stack.container(service)['State']['Running'], f'Cannot stop old writer: {service}')
    stack.freeze_storage()
    journal['drained_since'] = time.time()
    save_json(path, journal)
    return {'writes_stopped': True, 'release_after': write_hold_deadline(journal),
            'confirmed_old_presign_max_ttl_seconds': confirmed_old_presign_max_ttl_seconds,
            'next': 'wait the entire confirmed old maximum TTL; upgrade clients; ship with explicit client confirmation'}


def check_write_hold(stack, clients_upgraded):
    require(clients_upgraded, 'Upgrade requires --confirm-clients-upgraded; old and new write protocols cannot mix')
    path = stack.root / 'operations/write-hold.json'
    require(path.is_file(), 'Run quiesce first; old signed PUT URLs must expire before release')
    hold = json.loads(path.read_text())
    since = hold.get('drained_since')
    require(time.time() >= write_hold_deadline(hold), 'Old signed PUT URLs have not drained for the confirmed maximum TTL')
    for service in stack.writers:
        info = stack.container(service)
        require(not info['State']['Running'], f'Old writer restarted during maintenance: {service}; repeat quiesce')
        # StartedAt/FinishedAt 防止停写后曾短暂启动再停止；时间由 Docker 记录。
        import datetime
        started = info['State'].get('StartedAt', '')
        if started and not started.startswith('0001'):
            stamp = datetime.datetime.fromisoformat(started.replace('Z', '+00:00')).timestamp()
            require(stamp <= since, f'{service} was restarted after quiesce; repeat the drain window')
    require(not stack.service_state(), 'Knowledge writer restarted during maintenance')


def publish(stack, incoming, expected, clients_upgraded=False, refresh=False):
    require(re.fullmatch('[0-9a-f]{64}', expected), 'Invalid expected JAR SHA256')
    require(digest(incoming / 'ruoyi-admin.jar') == expected, 'Uploaded JAR checksum mismatch')
    checked_sql(incoming / 'sql')
    existing = stack.psql("SELECT count(*) FROM pg_tables WHERE schemaname='public';") != '0'
    if existing:
        check_write_hold(stack, clients_upgraded)
    cp = stack.root / 'control-plane'
    ensure_template(incoming / 'easyshare-drive.yml', cp / 'easyshare-drive.yml', refresh)
    migrate(stack, incoming / 'sql')
    # 失败不偷偷复活旧写协议。DB 增量不可用简单换回 JAR 当成回滚。
    if (cp / 'ruoyi-admin.jar').exists():
        shutil.copy2(cp / 'ruoyi-admin.jar', cp / ('ruoyi-admin.jar.before-' + str(time.time_ns())))
    atomic(cp / 'ruoyi-admin.jar', (incoming / 'ruoyi-admin.jar').read_bytes())
    old_sql = cp / 'sql'
    if old_sql.exists():
        old_sql.rename(cp / ('sql.before-' + str(time.time_ns())))
    shutil.copytree(incoming / 'sql', old_sql)
    # 标签由同一批新建容器持有，配合进程内挂载校验防止旧包误报成功。
    stack.env['RELEASE_SHA256'] = expected
    save_json(cp / 'release.json', {'jar_sha256': expected, 'published': time.time(), 'ready': False})
    try:
        stack.compose('up', '-d', *stack.volumes)
        stack.compose('up', '-d', '--no-deps', '--force-recreate', 'ruoyi')
        wait_ready(lambda: health(stack, expected, knowledge=False))
    except BaseException:
        hold_writers(stack)
        raise
    save_json(cp / 'release.json', {'jar_sha256': expected, 'published': time.time(), 'ready': True})
    # 发布阶段保留 write-hold；全部业务和客户端确认后才 resume 知识服务。
    return {'published': True, 'jar_sha256': expected, 'next': 'ops.py resume --confirm-clients-upgraded'}


def hold_writers(stack):
    errors = []
    try:
        stack.stop_knowledge()
    except Exception as exc:
        errors.append('knowledge: ' + str(exc))
    for service in stack.writers:
        try:
            stack.compose('stop', '-t', '60', service)
        except Exception as exc:
            errors.append(service + ': ' + str(exc))
    try:
        stack.freeze_storage()
    except Exception as exc:
        errors.append('external storage: ' + str(exc))
    require(not errors, 'Release failed and writes could not be fully stopped; isolate traffic immediately: ' + '; '.join(errors))


def resume(stack, clients_upgraded=False):
    require(not (stack.root / 'operations/restore-incomplete.json').exists(), 'Restore incomplete; cannot resume')
    hold = stack.root / 'operations/write-hold.json'
    if hold.exists():
        require(clients_upgraded, 'Explicit client upgrade confirmation required to resume')
    require((stack.root / 'control-plane/release.json').exists(), 'No verified control-plane release')
    release = json.loads((stack.root / 'control-plane/release.json').read_text())
    require(release.get('ready') is True, 'Control-plane release has not passed readiness')
    if hold.exists():
        journal = json.loads(hold.read_text())
        require(release['published'] >= write_hold_deadline(journal),
                'No new verified release after the write drain; cannot resume the old protocol')
    stack.env['RELEASE_SHA256'] = json.loads((stack.root / 'control-plane/release.json').read_text())['jar_sha256']
    try:
        for service in stack.services:
            run(['docker', 'image', 'inspect', stack.container(service)['Image']])
        if stack.container_knowledge:
            stack.knowledge_image()
        stack.thaw_storage()
        stack.compose('up', '-d', '--pull', 'never')
        stack.start_knowledge()
        result = wait_ready(lambda: health(stack))
    except BaseException:
        hold_writers(stack)
        raise
    if hold.exists():
        hold.unlink()
    return result


def update_knowledge(stack, repo, revision=None, source_archive=None, source_sha256=None):
    require(bool(revision) != bool(source_archive), 'Knowledge update requires exactly one of --revision or --source-archive; no implicit pull/reset')
    require(source_archive or not source_sha256, '--source-sha256 requires --source-archive')
    require(not revision or re.fullmatch(r'[0-9a-f]{40}', revision), 'Knowledge update requires --revision <full commit>')
    require(not source_archive or stack.container_knowledge, 'Workspace snapshots require the container knowledge runtime')
    require(not source_archive or re.fullmatch(r'[0-9a-f]{64}', source_sha256 or ''), 'Source snapshot requires --source-sha256')
    old = json.loads((stack.root / 'control-plane/knowledge-release.json').read_text())
    was_running = stack.service_state()
    require(not (stack.root / 'operations/write-hold.json').exists() or not was_running,
            'Knowledge writer restarted during maintenance; repeat quiesce before updating')
    try:
        # 快照与安装共用摘要、路径和安全重试检查；只在隔离容器中校验，不启动业务服务。
        new = (knowledge_snapshot(stack, source_archive, source_sha256) if source_archive
               else knowledge_release(stack, repo, revision))
    except BaseException:
        # 运行环境校验可能切换进程内路径；失败时保留候选源码和旧持久指向。
        stack.set_knowledge_release(stack.root / old['directory'])
        raise
    try:
        stack.stop_knowledge()
        point_knowledge(stack.root, new['directory'])
        save_json(stack.root / 'control-plane/knowledge-release.json', new)
        stack.set_knowledge_release(stack.root / new['directory'])
        if was_running:
            stack.start_knowledge()
            return wait_ready(lambda: health(stack))
        return {'updated': True, 'services_started': False, 'directory': new['directory']}
    except BaseException:
        stack.stop_knowledge()
        point_knowledge(stack.root, old['directory'])
        save_json(stack.root / 'control-plane/knowledge-release.json', old)
        stack.set_knowledge_release(stack.root / old['directory'])
        if was_running:
            stack.start_knowledge()
        raise


@contextlib.contextmanager
def operation(root, name):
    import fcntl
    root.joinpath('operations').mkdir(parents=True, exist_ok=True)
    with (root / 'operations/operation.lock').open('a') as stream:
        try:
            fcntl.flock(stream, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as exc:
            raise Failure('Another deployment/backup/restore operation is running') from exc
        status_path = root / 'operations' / (name + '.json')
        old = json.loads(status_path.read_text()) if status_path.exists() else {}
        started = time.time()
        save_json(status_path, {'ok': False, 'running': True, 'started': started,
                                'last_success': old.get('last_success', 0)})
        try:
            yield
        except BaseException as exc:
            save_json(status_path, {'ok': False, 'running': False, 'started': started, 'finished': time.time(),
                                    'last_success': old.get('last_success', 0), 'error_type': type(exc).__name__})
            raise
        else:
            save_json(status_path, {'ok': True, 'running': False, 'started': started, 'finished': time.time(), 'last_success': time.time()})


def monitor(stack, max_age):
    try:
        readiness = health(stack)
    except Exception as exc:
        readiness = {'ok': False, 'error': str(exc)}
    backup_path = stack.root / 'operations/backup.json'
    backup_status = json.loads(backup_path.read_text()) if backup_path.exists() else {}
    age = time.time() - backup_status.get('last_success', 0)
    maintenance = any((stack.root / 'operations' / name).exists()
                      for name in ['maintenance.json', 'write-hold.json', 'restore-incomplete.json', 'external-storage-freeze.json'])
    backup_ok = backup_status.get('ok') is True and age <= max_age
    return {'ok': readiness['ok'] and backup_ok and not maintenance, 'health': readiness,
            'backup_ok': backup_ok, 'backup_last_success': backup_status.get('last_success', 0),
            'backup_running': backup_status.get('running', False), 'maintenance': maintenance}


def parser():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--root', type=Path, default=Path('/opt/easyshare'))
    sub = p.add_subparsers(dest='command', required=True)
    for cmd in ['init', 'install']:
        s = sub.add_parser(cmd)
        s.add_argument('--public-url')
        s.add_argument('--knowledge-url')
        s.add_argument('--s3-url')
        s.add_argument('--lan-s3-url')
        s.add_argument('--knowledge-runtime', choices=['systemd', 'container'])
        s.add_argument('--knowledge-image')
        s.add_argument('--s3-port', type=int)
        s.add_argument('--storage-mode', choices=['managed', 'external'])
        s.add_argument('--internal-s3-url')
        s.add_argument('--storage-capacity-source')
        s.add_argument('--source-archive', type=Path)
        s.add_argument('--source-sha256')
        s.add_argument('--refresh-templates', action='store_true')
        s.add_argument('--revision')
    s = sub.add_parser('sql-manifest')
    s.add_argument('--repo', type=Path, required=True)
    s.add_argument('--output', type=Path, required=True)
    s = sub.add_parser('publish')
    s.add_argument('--incoming', type=Path, required=True)
    s.add_argument('--sha256', required=True)
    s.add_argument('--confirm-clients-upgraded', action='store_true')
    s.add_argument('--refresh-templates', action='store_true')
    s = sub.add_parser('update-knowledge')
    source = s.add_mutually_exclusive_group(required=True)
    source.add_argument('--revision')
    source.add_argument('--source-archive', type=Path)
    s.add_argument('--source-sha256')
    for name in ['health', 'monitor']:
        s = sub.add_parser(name)
        s.add_argument('--format', choices=['json', 'prometheus'], default='json')
        s.add_argument('--max-backup-age', type=int, default=86400)
    s = sub.add_parser('backup')
    s.add_argument('--destination', type=Path, required=True)
    s = sub.add_parser('restore')
    s.add_argument('--source', type=Path, required=True)
    s.add_argument('--confirm-target', required=True)
    s.add_argument('--project', help='Restore container services into a separate empty Compose project')
    s.add_argument('--storage-endpoint')
    s.add_argument('--storage-bucket')
    s.add_argument('--storage-capacity-source')
    s = sub.add_parser('target')
    s.add_argument('--project', default='easyshare')
    s = sub.add_parser('verify-backup')
    s.add_argument('--source', type=Path, required=True)
    s = sub.add_parser('copy-backup')
    s.add_argument('--source', type=Path, required=True)
    s.add_argument('--ssh-target', required=True)
    s.add_argument('--remote-dir', required=True)
    s = sub.add_parser('resume')
    s.add_argument('--confirm-clients-upgraded', action='store_true')
    s = sub.add_parser('quiesce')
    s.add_argument('--confirm-old-presign-max-ttl-seconds', type=int, required=True,
                   help='Operator-confirmed upper bound for ALL old signed PUT/part URLs; minimum 900, no inferred default')
    for name in ['check-config', 'thaw', 'storage-usage']:
        sub.add_parser(name)
    return p


def main(argv=None):
    args = parser().parse_args(argv)
    root = args.root.resolve()
    command = args.command
    result = None
    try:
        if command == 'sql-manifest':
            result = {'files': sql_manifest(args.repo.resolve(), args.output)}
        elif command == 'verify-backup':
            result = verify_backup(args.source.resolve())
        elif command == 'target':
            result = {'confirm_target': target_identity(root, args.project)}
        elif command == 'copy-backup':
            result = copy_backup(args.source.resolve(), args.ssh_target, args.remote_dir)
        elif command in ('health', 'monitor', 'check-config', 'storage-usage'):
            stack = Stack(root)
            if command == 'monitor':
                result = monitor(stack, args.max_backup_age)
            elif command == 'health':
                result = health(stack)
            elif command == 'storage-usage':
                result = stack.storage_command('usage')
            else:
                result = {'ok': True}
        else:
            require(sys.platform == 'linux', 'Server mutations require Linux; local contract tests use substitutes')
            # SIGTERM/SIGINT 进入 finally 解冻；SIGKILL/断电由持久 journal + thaw 恢复。
            def interrupted(signum, frame):
                raise Failure(f'Interrupted by signal {signum}')
            signal.signal(signal.SIGTERM, interrupted)
            signal.signal(signal.SIGINT, interrupted)
            with operation(root, command):
                if command == 'init':
                    initialize(root, args)
                    result = {'initialized': True}
                elif command == 'install':
                    result = install(root, args)
                elif command == 'restore':
                    result = restore(root, args.source.resolve(), args.confirm_target, args.project,
                                     args.storage_endpoint, args.storage_bucket, args.storage_capacity_source)
                else:
                    stack = Stack(root)
                    if command == 'backup':
                        result = backup(stack, args.destination.resolve())
                    elif command == 'quiesce':
                        result = quiesce(stack, args.confirm_old_presign_max_ttl_seconds)
                    elif command == 'publish':
                        result = publish(stack, args.incoming.resolve(), args.sha256, args.confirm_clients_upgraded, args.refresh_templates)
                    elif command == 'resume':
                        result = resume(stack, args.confirm_clients_upgraded)
                    elif command == 'thaw':
                        path = root / 'operations/maintenance.json'
                        if path.exists():
                            stack.thaw(json.loads(path.read_text()))
                            path.unlink()
                        else:
                            require(not (root / 'operations/write-hold.json').exists(), 'Upgrade write hold must resume through a verified release')
                            require(stack.external_storage and (root / 'operations/external-storage-freeze.json').exists(),
                                    'No interrupted maintenance to thaw')
                            stack.thaw_storage()
                        result = {'thawed': True}
                    elif command == 'update-knowledge':
                        result = update_knowledge(stack, root / 'repo', args.revision,
                                                  args.source_archive.resolve() if args.source_archive else None,
                                                  args.source_sha256)
    except Exception as exc:
        result = {'ok': False, 'error': str(exc)}
    if getattr(args, 'format', '') == 'prometheus':
        ready = result.get('health', result).get('ok', False)
        print(f'easyshare_ready {int(ready)}')
        if command == 'monitor':
            print(f'easyshare_backup_ok {int(result.get("backup_ok", False))}')
            print(f'easyshare_backup_last_success_timestamp_seconds {result.get("backup_last_success", 0)}')
            print(f'easyshare_maintenance {int(result.get("maintenance", False))}')
    else:
        print(json.dumps(result, ensure_ascii=False, indent=2))
    return 1 if result.get('ok') is False else 0


if __name__ == '__main__':
    sys.exit(main())
