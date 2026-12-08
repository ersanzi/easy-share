"""部署契约与故障注入：全部本地替身，禁止调用真实 Docker/SSH/systemctl。"""
import copy
import contextlib
import importlib.util
import io
import json
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import sys
import tarfile
import tempfile
import time
import types
import unittest
from unittest.mock import patch, Mock

REPO = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location('deployment_ops', REPO / 'deploy/server-linux/ops.py')
ops = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(ops)
SPEC2 = importlib.util.spec_from_file_location('deployment_java', REPO / 'deploy/server-linux/prepare-platform.py')
java = importlib.util.module_from_spec(SPEC2)
SPEC2.loader.exec_module(java)
SHA = 'a' * 64


class FakeStack(ops.Stack):
    def __init__(self, root, container_runtime=False):
        self.root = root
        self.config = {'POSTGRES_DB': 'ryvue', 'POSTGRES_USER': 'ruoyi', 'CONTROL_PORT': '8090',
                       'KNOWLEDGE_PORT': '8000', 'COMPOSE_PROJECT_NAME': 'easyshare',
                       'ARCHIVE_IMAGE': 'busybox:1.37.0', 'CONTROL_PLANE_SERVICE_SECRET': 's' * 48,
                       'INITIAL_ADMIN_PASSWORD': 'p' * 30,
                       'PUBLIC_KNOWLEDGE_URL': 'https://knowledge.example.com:11080'}
        if container_runtime:
            self.config.update({'KNOWLEDGE_RUNTIME': 'container', 'KNOWLEDGE_IMAGE': 'easyshare-knowledge:test'})
        self.env = {}
        self.running = {s: True for s in ops.SERVICES}
        if container_runtime:
            self.running['knowledge'] = True
        self.knowledge = True
        self.calls = []
        self.fail_stop = None
        self.fail_start = None
        self.fail_archive = None
        self.fail_sql = None
        self.executed_sql = []
        self.tables = set(ops.BASE_TABLES)
        self.columns = set()
        self.state_started = '2020-01-01T00:00:00Z'
        self.label = SHA

    def container(self, service):
        if service == 'knowledge':
            source = self.env['KNOWLEDGE_SOURCE_DIR']
            state = str(self.root / 'state/knowledge')
            return {'State': {'Running': self.running[service]}, 'Image': 'sha256:' + SHA,
                    'Config': {'WorkingDir': source, 'Env': [f'PYTHONPATH={Path(source) / "engine"}'], 'User': '10001:10001'},
                    'Mounts': [{'Destination': source, 'Source': source, 'Type': 'bind', 'RW': False},
                               {'Destination': state, 'Source': state, 'Type': 'bind', 'RW': True}]}
        return {'State': {'Running': self.running[service], 'Health': {'Status': 'healthy'},
                          'StartedAt': self.state_started}, 'Image': 'sha256:' + SHA,
                'Config': {'Labels': {'com.easyshare.jar-sha256': self.label}},
                'Mounts': [{'Destination': ops.VOLUMES.get(service, '/app'), 'Type': 'volume', 'Name': service}]}

    def compose(self, *args, **kwargs):
        self.calls.append(args)
        if args[0] == 'stop':
            service = args[-1]
            if service == self.fail_stop:
                raise ops.Failure('stop failure')
            if service in self.running:
                self.running[service] = False
        if args[0] == 'start':
            if args[-1] == self.fail_start:
                raise ops.Failure('start failure')
            self.running[args[-1]] = True
        if args[0] == 'up':
            for service in ([args[-1]] if args[-1] in self.running else list(self.running)):
                self.running[service] = True
        if 'sha256sum' in args:
            return (SHA + '  /app/ruoyi-admin.jar').encode()
        if kwargs.get('output'):
            kwargs['output'].write(b'fake PostgreSQL export')
        return b''

    def service_state(self):
        if self.container_knowledge:
            return self.running.get('knowledge', False)
        return self.knowledge

    def stop_knowledge(self):
        if self.container_knowledge:
            return super().stop_knowledge()
        ops.run(['systemctl', 'stop', 'easyshare-knowledge'])
        self.knowledge = False

    def start_knowledge(self):
        if self.container_knowledge:
            return super().start_knowledge()
        ops.run(['systemctl', 'start', 'easyshare-knowledge'])
        self.knowledge = True

    def psql(self, sql):
        self.executed_sql.append(sql)
        if self.fail_sql and self.fail_sql in sql:
            raise ops.Failure('SQL syntax/permission failure')
        if 'current_database' in sql:
            return 'ryvue'
        if 'FROM pg_tables' in sql:
            return '\n'.join(sorted(self.tables))
        if 'information_schema.columns' in sql:
            return '\n'.join('|'.join(pair) for pair in sorted(self.columns))
        if 'SELECT config_value' in sql:
            if ops.KNOWLEDGE_URL_KEY in sql:
                return self.config['PUBLIC_KNOWLEDGE_URL']
            return self.config['CONTROL_PLANE_SERVICE_SECRET']
        return ''

    def archive_volume(self, service, directory, restore=False):
        if service == self.fail_archive:
            raise ops.Failure('archive disk full')
        self.volume(service)
        if restore:
            self.calls.append(('restore-volume', service))
            return
        with tarfile.open(directory / (service + '.tar'), 'w') as archive:
            for name in ['.staging/upload/part', '.content/sealed/object', '.versions/key/v1', '.recycle/key', '.rustfs/system']:
                member = tarfile.TarInfo(name)
                member.size = 4
                archive.addfile(member, io.BytesIO(b'data'))


class DeploymentContracts(unittest.TestCase):
    def setUp(self):
        # 即使测试误调用了底层进程也立即失败，不访问宿主真实服务。
        self.guard = patch.object(ops, 'run', side_effect=AssertionError('real external command forbidden'))
        self.guard.start()
        self.temp = tempfile.TemporaryDirectory(prefix='.deployment-test-', dir=Path(__file__).parent)
        self.root = Path(self.temp.name)
        self.addCleanup(self.temp.cleanup)
        self.addCleanup(self.guard.stop)
        self.root = self.root / 'installation'
        self.root.mkdir()
        self.stack = FakeStack(self.root)

    def bootstrap_args(self, runtime='container'):
        return types.SimpleNamespace(public_url='https://drive.example.com:11080',
            knowledge_url='https://knowledge.example.com:11080', s3_url='https://objects.example.com:11080',
            knowledge_runtime=runtime, knowledge_image='easyshare-knowledge:test', s3_port=19000,
            refresh_templates=False, revision=None, source_archive=None, source_sha256=None)

    def test_external_storage_never_enters_owned_lifecycle_or_volume_sets(self):
        self.stack.config['STORAGE_MODE'] = 'external'
        self.assertEqual(self.stack.services, ['postgres', 'redis', 'ruoyi'])
        self.assertEqual(set(self.stack.volumes), {'postgres', 'redis'})
        self.assertEqual(self.stack.writers, ['ruoyi'])
        self.stack.running.pop('rustfs')
        with patch.object(ops, 'run', return_value=b''), patch.object(self.stack, 'freeze_storage') as freeze, patch.object(self.stack, 'thaw_storage') as thaw:
            with self.stack.maintenance():
                self.assertFalse(self.stack.running['ruoyi'])
                self.assertFalse(self.stack.running['redis'])
            freeze.assert_called_once()
            thaw.assert_called_once()
        self.assertTrue(self.stack.running['ruoyi'])
        self.assertFalse(any('rustfs' in call for call in self.stack.calls))

    def test_external_storage_health_checks_bucket_without_inspecting_shared_container(self):
        self.stack.config['STORAGE_MODE'] = 'external'
        self.stack.running.pop('rustfs')
        with patch.object(self.stack, 'storage_command', return_value={'ok': False}) as check:
            with self.assertRaisesRegex(ops.Failure, 'bucket'):
                ops.health(self.stack)
        check.assert_called_once_with('probe')

    def test_external_restore_requires_separate_bucket_before_touching_docker(self):
        manifest = {'storage_mode': 'external', 'format': 2, 'storage_endpoint': 'http://shared:9000',
                    'storage_bucket': 'easyshare'}
        with patch.object(ops, 'verify_backup', return_value=manifest):
            with self.assertRaisesRegex(ops.Failure, 'requires'):
                ops.restore(self.root, self.root.parent / 'backup', 'unused')
            with self.assertRaisesRegex(ops.Failure, 'active source'):
                ops.restore(self.root, self.root.parent / 'backup', 'unused', storage_endpoint='http://shared:9000',
                            storage_bucket='easyshare', storage_capacity_source='/data/objects')

    def test_external_bootstrap_requires_supplied_scoped_credentials(self):
        args = self.bootstrap_args()
        args.storage_mode = 'external'
        args.internal_s3_url = 'http://192.168.1.209:19000'
        args.storage_capacity_source = '/home/rustfs2/data'
        with self.portable_root(), patch.dict(ops.os.environ, {}, clear=True):
            with self.assertRaisesRegex(ops.Failure, 'bucket-scoped credentials'):
                ops.initialize(self.root, args)
        self.assertFalse((self.root / 'control-plane/rustfs.env').exists())

    def test_external_bootstrap_persists_real_endpoint_and_existing_credentials(self):
        args = self.bootstrap_args()
        args.storage_mode = 'external'
        args.internal_s3_url = 'http://192.168.1.209:19000'
        args.storage_capacity_source = '/home/rustfs2/data'
        credentials = {'RUSTFS_ACCESS_KEY': 'scoped-access', 'RUSTFS_SECRET_KEY': 'q' * 48}
        with self.portable_root(), patch.dict(ops.os.environ, credentials, clear=True):
            ops.initialize(self.root, args)
        values = ops.read_env(self.root / 'control-plane/rustfs.env')
        knowledge = ops.read_env(self.root / 'control-plane/knowledge.env')
        self.assertEqual(values['STORAGE_MODE'], 'external')
        self.assertEqual(values['RUSTFS_ACCESS_KEY'], credentials['RUSTFS_ACCESS_KEY'])
        self.assertEqual(knowledge['RUSTFS_ENDPOINT'], args.internal_s3_url)
        self.assertEqual(values['RUSTFS_CAPACITY_SOURCE'], args.storage_capacity_source)

    def test_external_template_contains_no_managed_storage_dependencies(self):
        for name in ('compose.external.yaml', 'compose.external.container.yaml'):
            source = (ops.HERE / name).read_text(encoding='utf-8')
            self.assertNotIn('\n  rustfs:', source)
            self.assertNotIn('rustfs-data', source)
            self.assertNotIn('http://rustfs:9000', source)
            self.assertIn('${RUSTFS_INTERNAL_ENDPOINT:?required}', source)
            self.assertIn('${RUSTFS_CAPACITY_SOURCE:?required}:/storage-capacity:ro', source)

    def portable_root(self):
        """Windows 仅替换 Linux 路径边界；配置读写和目录保护使用真实文件系统。"""
        match = ops.re.fullmatch
        def accept_fixture(pattern, value, *args, **kwargs):
            if pattern == r'/[A-Za-z0-9_./-]+' and value == str(self.root):
                return True
            return match(pattern, value, *args, **kwargs)
        return patch.object(ops.re, 'fullmatch', side_effect=accept_fixture)

    @contextlib.contextmanager
    def certificate_links(self, links):
        """Linux 创建真实 ACME 链接；Windows 用等价路径边界避免要求管理员权限。"""
        for path, target in links.items():
            path.parent.mkdir(parents=True, exist_ok=True)
            if os.name == 'nt':
                path.write_bytes(target.read_bytes() if target.is_file() else b'linked fixture')
            else:
                path.symlink_to(os.path.relpath(target, path.parent))
        if os.name != 'nt':
            yield
            return
        is_symlink, resolve = Path.is_symlink, Path.resolve
        with patch.object(Path, 'is_symlink', lambda path: path in links or is_symlink(path)), \
             patch.object(Path, 'resolve', lambda path, *args, **kwargs: resolve(links.get(path, path), *args, **kwargs)):
            yield

    def install_fixture(self, runtime='container', missing=None):
        """真实初始化、源码归档解包和 Python 导入，只替换 Docker/系统服务边界。"""
        args = self.bootstrap_args(runtime)
        configuration = self.root / 'repo/deploy/ruoyi-db/easyshare-drive.yml'
        configuration.parent.mkdir(parents=True)
        configuration.write_text('safe fixture')
        if runtime == 'container':
            _, archive = self.snapshot_archive()
            args.source_archive, args.source_sha256 = archive, ops.digest(archive)
        else:
            repository = self.knowledge_repository()
            shutil.move(str(repository / '.git'), self.root / 'repo/.git')
            shutil.move(str(repository / 'knowledge'), self.root / 'repo/knowledge')
            shutil.move(str(repository / 'engine'), self.root / 'repo/engine')
        stack = FakeStack(self.root, container_runtime=runtime == 'container')
        image_references = ['postgres:16', 'redis:7', 'rustfs:test', 'java:test', 'easyshare-knowledge:test']
        compose = stack.compose
        def compose_boundary(*command, **kwargs):
            if command == ('config', '--images'):
                stack.calls.append(command)
                return ('\n'.join(image_references) + '\n').encode()
            return compose(*command, **kwargs)
        def construct(root):
            stack.config = ops.configuration(root)
            stack.env = {**os.environ, **stack.config}
            return stack
        commands = []
        def service_boundary(command, **kwargs):
            command = [str(value) for value in command]
            commands.append(command)
            if command[:3] == ['docker', 'image', 'inspect']:
                if command[-1] == missing:
                    raise ops.Failure('image absent')
                return json.dumps([{'Id': 'sha256:' + SHA}]).encode()
            if '-c' in command and 'import boto3,os' in command[command.index('-c') + 1]:
                if runtime == 'container':
                    self.assertEqual(command[command.index('--network') + 1], 'easyshare_default')
                return b''
            if command[:2] == ['docker', 'pull']:
                return b''
            return (self.container_command(command, **kwargs) if runtime == 'container'
                    else self.local_knowledge_command(command, **kwargs))
        with contextlib.ExitStack() as patches:
            patches.enter_context(self.portable_root())
            identity = iter([0])
            patches.enter_context(patch.object(ops.os, 'geteuid', side_effect=lambda: next(identity, 1000), create=True))
            patches.enter_context(patch.object(ops, 'Stack', side_effect=construct))
            patches.enter_context(patch.object(stack, 'compose', side_effect=compose_boundary))
            patches.enter_context(patch.object(ops, 'run', side_effect=service_boundary))
            if runtime != 'container':
                patches.enter_context(patch.object(ops, 'install_unit', side_effect=lambda *_: (self.root / 'state/knowledge').mkdir(parents=True)))
            if os.name == 'nt':
                patches.enter_context(patch.object(ops, 'point_knowledge'))
            try:
                return ops.install(self.root, args), stack, commands
            except ops.Failure:
                self.failed_install = (stack, commands)
                raise

    def test_initialize_preserves_preinstalled_tls_acme_and_ops_image_and_is_idempotent(self):
        cp = self.root / 'control-plane'
        (cp / 'tls').mkdir(parents=True)
        (cp / 'acme/account').mkdir(parents=True)
        assets = {cp / 'tls/fullchain.pem': b'certificate', cp / 'tls/privkey.pem': b'private key',
                  cp / 'acme/account/account.json': b'ACME account', cp / 'ops-image': ('sha256:' + SHA).encode()}
        for path, data in assets.items():
            path.write_bytes(data)
        args = self.bootstrap_args()
        with self.portable_root():
            ops.initialize(self.root, args)
            secrets = {cp / name: (cp / name).read_bytes() for name in ['rustfs.env', 'knowledge.env']}
            args.public_url = 'https://replacement.example.com'
            ops.initialize(self.root, args)
        for path, expected in {**assets, **secrets}.items():
            self.assertEqual(path.read_bytes(), expected)
        config = ops.configuration(self.root)
        self.assertEqual(config['PUBLIC_CONTROL_URL'], 'https://drive.example.com:11080')
        self.assertEqual(config['KNOWLEDGE_RUNTIME'], 'container')

    def test_initialize_preserves_partial_old_environment_without_generating_missing_credentials(self):
        cp = self.root / 'control-plane'
        cp.mkdir()
        for name in ['rustfs.env', 'knowledge.env']:
            with self.subTest(name=name):
                path = cp / name
                path.write_bytes(b'LEGACY_SECRET=keep-this-value\n')
                with self.portable_root(), self.assertRaises(ops.Failure):
                    ops.initialize(self.root, self.bootstrap_args())
                self.assertEqual(path.read_bytes(), b'LEGACY_SECRET=keep-this-value\n')
                self.assertEqual([entry.name for entry in cp.iterdir()], [name])
                path.unlink()

    def test_initialize_generates_admin_password_accepted_by_ruoyi_without_shortening_internal_secrets(self):
        # RuoYi PasswordLoginBody 接受 5..30；部署仍要求至少 24 字符。
        with self.portable_root(), patch.dict(ops.os.environ, {}, clear=True):
            ops.initialize(self.root, self.bootstrap_args())
        config = ops.configuration(self.root)
        self.assertEqual(len(config['INITIAL_ADMIN_PASSWORD']), 30)
        for key in ['POSTGRES_PASSWORD', 'REDIS_PASSWORD', 'RUSTFS_ACCESS_KEY', 'RUSTFS_SECRET_KEY',
                    'CONTROL_PLANE_SERVICE_SECRET']:
            self.assertEqual(len(config[key]), 48, key)

    def test_initialize_rejects_admin_password_outside_24_to_30_before_writing_configuration(self):
        for length in [1, 23, 31, 48]:
            with self.subTest(length=length), self.portable_root(), \
                 patch.dict(ops.os.environ, {'INITIAL_ADMIN_PASSWORD': 'p' * length}, clear=True), \
                 self.assertRaisesRegex(ops.Failure, '24 to 30'):
                ops.initialize(self.root, self.bootstrap_args())
            self.assertFalse((self.root / 'control-plane/rustfs.env').exists())
            self.assertFalse((self.root / 'control-plane/knowledge.env').exists())

    def test_new_installations_get_distinct_private_jwt_signing_keys(self):
        generated = []
        original_root = self.root
        for name in ['first-installation', 'second-installation']:
            self.root = original_root.parent / name
            self.root.mkdir()
            with self.portable_root(), patch.dict(ops.os.environ, {}, clear=True):
                ops.initialize(self.root, self.bootstrap_args())
            path = self.root / 'control-plane/rustfs.env'
            values = ops.configuration(self.root)
            key = values['SA_TOKEN_JWT_SECRET_KEY']
            self.assertRegex(key, r'^[0-9a-f]{64}$')
            self.assertNotEqual(key, values['CONTROL_PLANE_SERVICE_SECRET'])
            self.assertNotIn('SA_TOKEN_JWT_SECRET_KEY', ops.read_env(self.root / 'control-plane/knowledge.env'))
            if os.name != 'nt':
                self.assertEqual(path.stat().st_mode & 0o777, 0o600)
                self.assertEqual(path.parent.stat().st_mode & 0o777, 0o700)
            generated.append(key)
        self.assertNotEqual(*generated)
        self.root = original_root

    def test_existing_initialization_preserves_jwt_key_despite_new_environment_value(self):
        key = ops.secrets.token_hex(32)
        with self.portable_root(), patch.dict(ops.os.environ, {'SA_TOKEN_JWT_SECRET_KEY': key}, clear=True):
            ops.initialize(self.root, self.bootstrap_args())
        path = self.root / 'control-plane/rustfs.env'
        before = path.read_bytes()
        self.assertEqual(ops.read_env(path)['SA_TOKEN_JWT_SECRET_KEY'], key)
        with self.portable_root(), patch.dict(ops.os.environ, {'SA_TOKEN_JWT_SECRET_KEY': ops.secrets.token_hex(32)}, clear=True):
            ops.initialize(self.root, self.bootstrap_args())
        self.assertEqual(path.read_bytes(), before)

    def test_new_initialization_rejects_explicit_weak_jwt_keys_before_writing_credentials(self):
        for key in ['', 'abcdefghijklmnopqrstuvwxyz', 'a' * 64, '0123456789abcdef' * 4,
                    '<64-or-more-random-hex-characters>', ops.secrets.token_hex(31), 'g' * 64,
                    ops.secrets.token_hex(32) + 'a']:
            with self.subTest(key=key), self.portable_root(), \
                 patch.dict(ops.os.environ, {'SA_TOKEN_JWT_SECRET_KEY': key}, clear=True), \
                 self.assertRaisesRegex(ops.Failure, 'SA_TOKEN_JWT_SECRET_KEY'):
                ops.initialize(self.root, self.bootstrap_args())
            self.assertFalse((self.root / 'control-plane/rustfs.env').exists())
            self.assertFalse((self.root / 'control-plane/knowledge.env').exists())

    def test_legacy_configuration_without_jwt_key_is_preserved_for_recovery(self):
        with self.portable_root(), patch.dict(ops.os.environ, {}, clear=True):
            ops.initialize(self.root, self.bootstrap_args())
        path = self.root / 'control-plane/rustfs.env'
        values = ops.read_env(path)
        del values['SA_TOKEN_JWT_SECRET_KEY']
        ops.atomic(path, ops.env_text(values))
        before = path.read_bytes()
        with self.portable_root(), patch.dict(ops.os.environ, {'SA_TOKEN_JWT_SECRET_KEY': ops.secrets.token_hex(32)}, clear=True):
            ops.initialize(self.root, self.bootstrap_args())
            self.assertNotIn('SA_TOKEN_JWT_SECRET_KEY', ops.Stack(self.root).env)
        self.assertNotIn('SA_TOKEN_JWT_SECRET_KEY', ops.configuration(self.root))
        self.assertEqual(path.read_bytes(), before)

    def test_new_compose_requires_explicit_legacy_jwt_upgrade_without_changing_credentials(self):
        with self.portable_root(), patch.dict(ops.os.environ, {}, clear=True):
            ops.initialize(self.root, self.bootstrap_args())
        path = self.root / 'control-plane/rustfs.env'
        values = ops.read_env(path)
        del values['SA_TOKEN_JWT_SECRET_KEY']
        ops.atomic(path, ops.env_text(values))
        shutil.copy2(REPO / 'deploy/server-linux/compose.container.yaml', self.root / 'compose.yaml')
        before = path.read_bytes()
        with patch.dict(ops.os.environ, {'SA_TOKEN_JWT_SECRET_KEY': ops.secrets.token_hex(32)}, clear=True), \
             self.assertRaisesRegex(ops.Failure, 'explicitly persist SA_TOKEN_JWT_SECRET_KEY'):
            ops.configuration(self.root)
        self.assertEqual(path.read_bytes(), before)

    def test_configuration_rejects_explicit_weak_jwt_key_without_rewriting_it(self):
        with self.portable_root(), patch.dict(ops.os.environ, {}, clear=True):
            ops.initialize(self.root, self.bootstrap_args())
        path = self.root / 'control-plane/rustfs.env'
        values = ops.read_env(path)
        values['SA_TOKEN_JWT_SECRET_KEY'] = 'abcdefghijklmnopqrstuvwxyz'
        ops.atomic(path, ops.env_text(values))
        before = path.read_bytes()
        with self.assertRaisesRegex(ops.Failure, 'SA_TOKEN_JWT_SECRET_KEY'):
            ops.configuration(self.root)
        self.assertEqual(path.read_bytes(), before)

    def test_both_compose_modes_bind_the_required_jwt_key_to_spring_environment(self):
        for name in ['compose.yaml', 'compose.container.yaml']:
            text = (REPO / 'deploy/server-linux' / name).read_text(encoding='utf-8')
            ruoyi = text.split('  ruoyi:\n', 1)[1].split('\n  knowledge:', 1)[0]
            with self.subTest(name=name):
                self.assertIn('SATOKEN_JWTSECRETKEY: ${SA_TOKEN_JWT_SECRET_KEY:?explicit JWT signing key required}', ruoyi)
                self.assertNotIn('${SA_TOKEN_JWT_SECRET_KEY:-', text)
                self.assertNotIn('abcdefghijklmnopqrstuvwxyz', text)
                self.assertNotIn('--sa-token.jwt-secret-key=', text)
        with self.portable_root(), patch.dict(ops.os.environ, {}, clear=True):
            ops.initialize(self.root, self.bootstrap_args())
        stack = ops.Stack(self.root)
        with patch.object(ops.shutil, 'which', return_value=None), patch.object(ops, 'run', return_value=b'') as command:
            stack.compose('config', '--quiet')
        self.assertEqual(command.call_args.kwargs['env']['SA_TOKEN_JWT_SECRET_KEY'], stack.config['SA_TOKEN_JWT_SECRET_KEY'])
        self.assertNotIn(stack.config['SA_TOKEN_JWT_SECRET_KEY'], ' '.join(map(str, command.call_args.args[0])))

    def test_initialize_accepts_admin_password_boundary_values_and_preserves_old_initial_password(self):
        for length in [24, 30]:
            with self.subTest(length=length), self.portable_root(), \
                 patch.dict(ops.os.environ, {'INITIAL_ADMIN_PASSWORD': 'p' * length}, clear=True):
                ops.initialize(self.root, self.bootstrap_args())
            cp = self.root / 'control-plane'
            config = ops.read_env(cp / 'rustfs.env')
            self.assertEqual(config['INITIAL_ADMIN_PASSWORD'], 'p' * length)
            # 已安装且无 bootstrap-pending 的旧 48 字符初始口令不能被重建或新验证挡住。
            config['INITIAL_ADMIN_PASSWORD'] = 'old' * 16
            ops.atomic(cp / 'rustfs.env', ops.env_text(config))
            before = {path: path.read_bytes() for path in cp.iterdir()}
            with self.portable_root():
                ops.initialize(self.root, self.bootstrap_args())
            self.assertEqual({path: path.read_bytes() for path in cp.iterdir()}, before)
            shutil.rmtree(cp)

    def test_initialize_accepts_and_preserves_precreated_empty_runtime_directories(self):
        directories = [self.root / name for name in ['state', 'releases']]
        for path in directories:
            path.mkdir()
        original = {path: path.stat() for path in directories}
        with self.portable_root():
            ops.initialize(self.root, self.bootstrap_args())
        self.assertEqual(ops.configuration(self.root)['KNOWLEDGE_RUNTIME'], 'container')
        for path in directories:
            self.assertEqual(list(path.iterdir()), [])
            self.assertEqual(path.stat().st_ino, original[path].st_ino)
            self.assertEqual(path.stat().st_mtime_ns, original[path].st_mtime_ns)

    def test_initialize_refuses_nonempty_runtime_directories_without_writing_credentials(self):
        for name in ['state', 'releases']:
            for entry, directory in [('previous-data', False), ('.hidden', False), ('empty-child', True)]:
                with self.subTest(name=name, entry=entry):
                    path = self.root / name
                    path.mkdir()
                    child = path / entry
                    if directory:
                        child.mkdir()
                    else:
                        child.write_bytes(b'preserve previous data')
                    with self.portable_root(), self.assertRaisesRegex(ops.Failure, 'Existing installation data'):
                        ops.initialize(self.root, self.bootstrap_args())
                    self.assertFalse((self.root / 'control-plane/rustfs.env').exists())
                    self.assertFalse((self.root / 'control-plane/knowledge.env').exists())
                    if directory:
                        self.assertTrue(child.is_dir())
                    else:
                        self.assertEqual(child.read_bytes(), b'preserve previous data')
                    shutil.rmtree(path)

    def test_initialize_validates_existing_credentials_before_runtime_directory_handling(self):
        cp = self.root / 'control-plane'
        args = self.bootstrap_args()
        with self.portable_root():
            ops.initialize(self.root, args)
            for name in ['state', 'releases']:
                path = self.root / name
                path.mkdir()
                (path / 'previous-data').write_bytes(b'preserve previous data')
            credentials = {path: path.read_bytes() for path in [cp / 'rustfs.env', cp / 'knowledge.env']}
            args.public_url = 'https://replacement.example.com'
            ops.initialize(self.root, args)
            for path, data in credentials.items():
                self.assertEqual(path.read_bytes(), data)
            invalid = ops.read_env(cp / 'rustfs.env')
            invalid['POSTGRES_PASSWORD'] = 'weak'
            ops.atomic(cp / 'rustfs.env', ops.env_text(invalid))
            credentials[cp / 'rustfs.env'] = (cp / 'rustfs.env').read_bytes()
            with self.assertRaisesRegex(ops.Failure, 'Upgrade weak credential'):
                ops.initialize(self.root, args)
        for path, data in credentials.items():
            self.assertEqual(path.read_bytes(), data)
        for name in ['state', 'releases']:
            self.assertEqual((self.root / name / 'previous-data').read_bytes(), b'preserve previous data')

    def test_initialize_refuses_symlinked_empty_runtime_directories(self):
        target = self.root / 'empty-target'
        target.mkdir()
        is_symlink = Path.is_symlink
        for name in ['state', 'releases']:
            with self.subTest(name=name):
                path = self.root / name
                if os.name == 'nt':
                    path.mkdir()
                else:
                    path.symlink_to(target, target_is_directory=True)
                with patch.object(Path, 'is_symlink', lambda candidate: candidate == path or is_symlink(candidate)), \
                     self.portable_root(), self.assertRaisesRegex(ops.Failure, 'Existing installation data'):
                    ops.initialize(self.root, self.bootstrap_args())
                self.assertEqual(list(target.iterdir()), [])
                self.assertFalse((self.root / 'control-plane/rustfs.env').exists())
                if os.name == 'nt':
                    path.rmdir()
                else:
                    path.unlink()

    def test_initialize_refuses_current_release_and_image_lock_even_if_empty(self):
        for name in ['current-knowledge', 'image-lock.yaml']:
            with self.subTest(name=name):
                path = self.root / name
                if name == 'current-knowledge':
                    path.mkdir()
                else:
                    path.write_bytes(b'')
                with self.portable_root(), self.assertRaisesRegex(ops.Failure, 'Existing installation data'):
                    ops.initialize(self.root, self.bootstrap_args())
                self.assertTrue(path.exists())
                self.assertFalse((self.root / 'control-plane/rustfs.env').exists())
                if path.is_dir():
                    path.rmdir()
                else:
                    path.unlink()

    def test_initialize_refuses_unknown_preinstalled_files_and_directories(self):
        cp = self.root / 'control-plane'
        cp.mkdir()
        for name, directory in [('previous-backup', True), ('credentials.env', False), ('tls', False)]:
            with self.subTest(name=name):
                path = cp / name
                if directory:
                    path.mkdir()
                else:
                    path.write_bytes(b'preserve')
                with self.portable_root(), self.assertRaises(ops.Failure):
                    ops.initialize(self.root, self.bootstrap_args())
                self.assertFalse((cp / 'rustfs.env').exists())
                if directory:
                    self.assertTrue(path.is_dir())
                    path.rmdir()
                else:
                    self.assertEqual(path.read_bytes(), b'preserve')
                    path.unlink()

    def test_initialize_refuses_symlinked_preinstallation_assets_and_orphaned_runtime_data(self):
        cp = self.root / 'control-plane'
        cp.mkdir()
        link = cp / 'ops-image'
        link.write_bytes(b'preserve linked asset')
        is_symlink = Path.is_symlink
        with patch.object(Path, 'is_symlink', lambda path: path == link or is_symlink(path)), \
             self.portable_root(), self.assertRaises(ops.Failure):
            ops.initialize(self.root, self.bootstrap_args())
        self.assertEqual(link.read_bytes(), b'preserve linked asset')
        link.unlink()
        state = self.root / 'state'
        state.mkdir()
        (state / 'previous-data').write_bytes(b'keep state')
        with self.portable_root(), self.assertRaises(ops.Failure):
            ops.initialize(self.root, self.bootstrap_args())
        self.assertEqual((state / 'previous-data').read_bytes(), b'keep state')
        self.assertFalse((cp / 'rustfs.env').exists())

    def test_initialize_accepts_a_pinned_archive_image_from_offline_input(self):
        with self.portable_root(), patch.dict(os.environ, {'ARCHIVE_IMAGE': 'sha256:' + SHA}):
            ops.initialize(self.root, self.bootstrap_args())
        self.assertEqual(ops.configuration(self.root)['ARCHIVE_IMAGE'], 'sha256:' + SHA)

    def test_offline_install_uses_local_images_and_publishes_actual_source_without_pull(self):
        result, stack, commands = self.install_fixture()
        self.assertTrue(result['provisioned'])
        self.assertFalse(result['ready'])
        self.assertFalse(any(command[:2] == ['docker', 'pull'] for command in commands))
        release = json.loads((self.root / 'control-plane/knowledge-release.json').read_text())
        self.assertEqual(release['source_kind'], 'workspace-snapshot')
        if os.name != 'nt':
            self.assertEqual((self.root / 'current-knowledge').resolve(), (self.root / release['directory']).resolve())
        self.assertIn('workspace-fix', (self.root / release['directory'] / 'engine/minutecraft/__init__.py').read_text())
        self.assertIn(('up', '-d', '--no-build', '--pull', 'never', 'postgres', 'redis', 'rustfs'), stack.calls)
        inspected = {command[-1] for command in commands if command[:3] == ['docker', 'image', 'inspect']}
        self.assertTrue({'busybox:1.37.0', 'postgres:16', 'redis:7', 'rustfs:test', 'java:test', 'easyshare-knowledge:test'} <= inspected)

    def test_offline_install_refuses_missing_archive_before_starting_or_extracting_release(self):
        with self.assertRaisesRegex(ops.Failure, 'local archive image'):
            self.install_fixture(missing='busybox:1.37.0')
        stack, commands = self.failed_install
        self.assertFalse(any(command[:2] == ['docker', 'pull'] for command in commands))
        self.assertFalse(any(command[0] == 'up' for command in stack.calls))
        self.assertFalse((self.root / 'releases').exists())

    def test_offline_install_refuses_missing_service_image_without_starting_any_services(self):
        with self.assertRaisesRegex(ops.Failure, 'local service image java:test'):
            self.install_fixture(missing='java:test')
        stack, commands = self.failed_install
        self.assertFalse(any(command[:2] == ['docker', 'pull'] for command in commands))
        self.assertFalse(any(command[0] == 'up' for command in stack.calls))
        self.assertFalse((self.root / 'control-plane/knowledge-release.json').exists())
        self.assertFalse((self.root / 'releases').exists())
        self.assertFalse((self.root / 'state').exists())

    def test_native_install_also_uses_an_existing_local_archive_image(self):
        result, _, commands = self.install_fixture(runtime='systemd')
        self.assertTrue(result['provisioned'])
        self.assertFalse(any(command[:2] == ['docker', 'pull'] for command in commands))

    def test_native_install_pulls_only_when_archive_image_is_missing_and_checks_it_again(self):
        with self.assertRaises(ops.Failure):
            self.install_fixture(runtime='systemd', missing='busybox:1.37.0')
        stack, commands = self.failed_install
        self.assertEqual([command for command in commands if command[:2] == ['docker', 'pull']],
                         [['docker', 'pull', 'busybox:1.37.0']])
        self.assertEqual(sum(command == ['docker', 'image', 'inspect', 'busybox:1.37.0'] for command in commands), 2)
        self.assertFalse(any(command[0] == 'up' for command in stack.calls))

    def test_compose_v1_preflight_and_v2_pull_never_arguments(self):
        for legacy in [True, False]:
            with self.subTest(legacy=legacy), patch.object(ops.shutil, 'which', return_value='docker-compose' if legacy else None), \
                 patch.object(ops, 'run', return_value=b'') as command:
                ops.Stack.compose(self.stack, 'up', '-d', '--no-build', '--pull', 'never', 'postgres')
            emitted = command.call_args.args[0]
            self.assertIn('--no-build', emitted)
            if legacy:
                self.assertEqual(emitted[0], 'docker-compose')
                self.assertNotIn('--pull', emitted)
            else:
                self.assertEqual(emitted[:2], ['docker', 'compose'])
                self.assertEqual(emitted[emitted.index('--pull') + 1], 'never')

    def test_backup_restores_safe_acme_live_links_as_regular_certificate_files(self):
        self.backup_fixture()
        cp = self.root / 'control-plane'
        target = cp / 'acme/archive/example/fullchain1.pem'
        target.parent.mkdir(parents=True)
        target.write_bytes(b'certificate content')
        live = cp / 'acme/live/example/fullchain.pem'
        with self.certificate_links({live: target}), patch.object(ops, 'health', return_value={'ok': True}), \
             patch.object(ops, 'run', return_value=b'example==1.0\n'):
            destination = self.root.parent / 'backup'
            ops.backup(self.stack, destination)
        ops.verify_backup(destination)
        with tarfile.open(destination / 'configuration.tar') as archive:
            member = archive.getmember('control-plane/acme/live/example/fullchain.pem')
            self.assertTrue(member.isfile())
            self.assertEqual(archive.extractfile(member).read(), b'certificate content')
            self.assertFalse(any(member.issym() or member.islnk() for member in archive.getmembers()))
        restored = self.root.parent / 'certificates-restored'
        ops.unpack(destination / 'configuration.tar', restored)
        cert = restored / 'control-plane/acme/live/example/fullchain.pem'
        self.assertFalse(cert.is_symlink())
        self.assertEqual(cert.read_bytes(), b'certificate content')
        mapping = json.loads((restored / 'control-plane/.acme-live-links.json').read_text())
        self.assertEqual(mapping['links'], {'acme/live/example/fullchain.pem': 'acme/archive/example/fullchain1.pem'})
        if os.name != 'nt':
            ops.restore_acme_links(restored / 'control-plane')
            self.assertTrue(cert.is_symlink())
            self.assertEqual(cert.read_bytes(), b'certificate content')
            self.assertFalse((restored / 'control-plane/.acme-live-links.json').exists())

    def test_backup_refuses_certificate_links_outside_acme_and_other_configuration_links(self):
        cp = self.root / 'control-plane'
        cp.mkdir()
        outside = self.root / 'outside-secret'
        outside.write_bytes(b'must not be read into backup')
        account = cp / 'acme/account.json'
        account.parent.mkdir()
        account.write_bytes(b'ACME account must not become a live certificate')
        for name, target in [('acme/live/escape.pem', outside), ('acme/live/missing.pem', cp / 'acme/missing'),
                             ('acme/live/directory', cp), ('acme/live/account.pem', account), ('credentials.env', outside)]:
            path = cp / name
            with self.subTest(name=name), self.certificate_links({path: target}), \
                 tarfile.open(fileobj=io.BytesIO(), mode='w') as archive, self.assertRaises(ops.Failure):
                ops.archive_control_plane(archive, cp)
            path.unlink()

    def test_restore_acme_links_refuses_escaping_or_mismatched_link_metadata(self):
        cp = self.root / 'control-plane'
        cert = cp / 'acme/live/example/fullchain.pem'
        cert.parent.mkdir(parents=True)
        cert.write_bytes(b'preserve certificate')
        source = cp / 'acme/archive/example/fullchain1.pem'
        source.parent.mkdir(parents=True)
        source.write_bytes(b'different bytes')
        for name, target in [('../credentials.env', 'acme/archive/example/fullchain1.pem'),
                             ('acme/live/example/fullchain.pem', '../outside-secret'),
                             ('acme/live/example/fullchain.pem', 'acme/live/example/fullchain.pem'),
                             ('acme/live/example/fullchain.pem', 'acme/account.json'),
                             ('acme/live/example/fullchain.pem', 'acme/archive/example/fullchain1.pem')]:
            ops.save_json(cp / '.acme-live-links.json', {'format': 1, 'links': {name: target}})
            with self.subTest(name=name, target=target), self.assertRaises(ops.Failure):
                ops.restore_acme_links(cp)
            self.assertEqual(cert.read_bytes(), b'preserve certificate')
            self.assertFalse(cert.is_symlink())

    def test_same_host_restore_uses_a_separate_project_and_installs_a_portable_toolkit(self):
        release = self.backup_fixture()
        self.stack = FakeStack(self.root, container_runtime=True)
        self.stack.set_knowledge_release(self.root / release['directory'])
        cp = self.root / 'control-plane'
        (cp / 'rustfs.env').write_text('COMPOSE_PROJECT_NAME=easyshare\nKNOWLEDGE_RUNTIME=container\nKNOWLEDGE_IMAGE=mutable:tag\n')
        with patch.object(ops, 'health', return_value={'ok': True}), patch.object(ops, 'run', side_effect=self.container_command):
            source = self.root.parent / 'backup'
            ops.backup(self.stack, source)
        target = self.root.parent / 'recovery'
        restored = FakeStack(target, container_runtime=True)
        restored.running = {service: False for service in [*ops.SERVICES, 'knowledge']}
        calls = []
        def daemon_boundary(command, **kwargs):
            calls.append([str(value) for value in command])
            if command[:3] == ['docker', 'ps', '-aq']:
                return b'original-running-container' if command[-1].endswith('=easyshare') else b''
            if command[:4] == ['docker', 'volume', 'ls', '-q']:
                return b'easyshare_original-data\n'
            return b''
        with patch.object(ops, 'run', side_effect=daemon_boundary), patch.object(ops, 'Stack', return_value=restored), \
             patch.object(ops, 'prepare_knowledge_runtime'), patch.object(ops, 'point_knowledge'), patch.object(ops, 'install_unit'):
            result = ops.restore(target, source, ops.target_identity(target, 'easyshare-recovery'), 'easyshare-recovery')
        self.assertEqual(result['project'], 'easyshare-recovery')
        self.assertFalse(result['services_started'])
        self.assertEqual(ops.read_env(target / 'control-plane/rustfs.env')['COMPOSE_PROJECT_NAME'], 'easyshare-recovery')
        self.assertTrue(any(command[-1] == 'label=com.docker.compose.project=easyshare-recovery' for command in calls))
        self.assertFalse(any(command[0] in ('start', 'up') for command in restored.calls))
        self.assertEqual((target / 'tools/server-linux/ops.py').read_bytes(), (REPO / 'deploy/server-linux/ops.py').read_bytes())
        self.assertEqual((target / 'easysharectl').read_bytes(), (target / 'tools/server-linux/easysharectl').read_bytes())
        self.assertEqual((target / 'compose.nps.yaml').read_bytes(), (REPO / 'deploy/server-linux/compose.nps.yaml').read_bytes())
        self.assertFalse((target / 'deployment-kit').exists())
        self.assertEqual((target / 'state/knowledge/jobs.db').read_bytes(), b'sqlite state')

    def test_restore_project_requires_matching_confirmation_and_empty_project_resources(self):
        manifest = {'project': 'easyshare', 'knowledge_runtime': 'container', 'images': {}}
        with patch.object(ops, 'verify_backup', return_value=manifest), patch.object(ops, 'run', return_value=b'') as run:
            for project, confirmation in [('../unsafe', 'irrelevant'), ('easyshare-recovery', ops.target_identity(self.root, 'easyshare'))]:
                with self.subTest(project=project), self.assertRaises(ops.Failure):
                    ops.restore(self.root, self.root.parent / 'backup', confirmation, project)
            run.assert_not_called()
        for conflict in ['container', 'volume']:
            def daemon_boundary(command, **kwargs):
                if command[:3] == ['docker', 'ps', '-aq']:
                    return b'existing' if conflict == 'container' else b''
                return b'easyshare-recovery_previous-data\n'
            with self.subTest(conflict=conflict), patch.object(ops, 'verify_backup', return_value=manifest), \
                 patch.object(ops, 'run', side_effect=daemon_boundary), self.assertRaises(ops.Failure):
                ops.restore(self.root, self.root.parent / 'backup', ops.target_identity(self.root, 'easyshare-recovery'), 'easyshare-recovery')
        self.assertFalse((self.root / 'control-plane').exists())
        parsed = ops.parser().parse_args(['restore', '--source', 'backup', '--confirm-target', 'confirmation', '--project', 'easyshare-recovery'])
        self.assertEqual(parsed.project, 'easyshare-recovery')

    def bundle(self):
        directory = self.root / 'sql'
        directory.mkdir()
        files = []
        bodies = [(name, 'base', '-- base\n') for name in ops.BASE_SQL]
        bodies += [('easyshare-first.sql', 'business', 'CREATE TABLE IF NOT EXISTS es_first(id bigint);'),
                   ('easyshare-second.sql', 'business', 'ALTER TABLE es_first ADD COLUMN IF NOT EXISTS stamp TEXT;'),
                   ('easyshare-third.sql', 'business', '-- must not run after second failure')]
        for name, kind, body in bodies:
            path = directory / name
            path.write_text(body)
            files.append({'name': name, 'kind': kind, 'sha256': ops.digest(path)})
        ops.save_json(directory / 'sql-manifest.json', {'format': 1, 'files': files})
        self.stack.tables.add('es_first')
        self.stack.columns.add(('es_first', 'stamp'))
        return directory

    def backup_fixture(self):
        cp = self.root / 'control-plane'
        cp.mkdir()
        (self.root / 'compose.yaml').write_text('services: {}')
        release = {'directory': 'releases/' + 'a' * 40 + '/knowledge', 'commit': 'a' * 40}
        ops.save_json(cp / 'knowledge-release.json', release)
        (cp / 'rustfs.env').write_text('COMPOSE_PROJECT_NAME=easyshare\nSECRET=private\n')
        (cp / 'knowledge.env').write_text('AUTH_ENABLED=true\n')
        source = self.root / release['directory']
        source.mkdir(parents=True)
        (source / 'requirements.txt').write_text('')
        engine = source / 'engine/minutecraft'
        engine.mkdir(parents=True)
        (engine / '__init__.py').write_text('')
        (engine / 'summarizer.py').write_text('class MeetingSummarizer: pass\n')
        (source / 'app').mkdir()
        (source / 'app/__init__.py').write_text('')
        (source / 'app/services.py').write_text('from minutecraft.summarizer import MeetingSummarizer\n')
        state = self.root / 'state/knowledge'
        state.mkdir(parents=True)
        (state / 'jobs.db').write_bytes(b'sqlite state')
        return release

    def knowledge_repository(self):
        """真实 Git 提交和调用方薄壳，依赖只用标准库，不下载模型或第三方包。"""
        repo = self.root / 'fixture-repo'
        meetings = repo / 'knowledge/app/meetings'
        meetings.mkdir(parents=True)
        (repo / 'knowledge/requirements.txt').write_text('')
        (repo / 'knowledge/app/__init__.py').write_text('')
        (meetings / '__init__.py').write_text('')
        shutil.copy2(REPO / 'knowledge/app/meetings/summarizer.py', meetings / 'summarizer.py')
        (repo / 'knowledge/app/services.py').write_text('from app.meetings.summarizer import MeetingSummarizer\n')
        engine = repo / 'engine/minutecraft'
        engine.mkdir(parents=True)
        (engine / '__init__.py').write_text("RELEASE = 'pinned-v1'\n")
        (engine / 'summarizer.py').write_text("class MeetingSummarizer:\n    release = 'pinned-v1'\n")
        (engine / 'template.html').write_text('pinned template bytes')
        for command in [['init', '-q'], ['add', '.'], ['-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid',
                                                   'commit', '-qm', 'fixture']]:
            subprocess.run(['git', '-C', str(repo), *command], check=True, capture_output=True)
        # 修改工作区不能污染已固定 commit 的引擎和数据文件。
        (engine / 'summarizer.py').write_text("raise RuntimeError('uncommitted engine must not ship')\n")
        return repo

    def local_knowledge_command(self, args, **kwargs):
        """只放行真实 Git、venv 和 Python 导入；服务命令保持本地替身。"""
        args = [str(value) for value in args]
        if args[0] == 'git':
            pass
        elif args[:3] == ['python3', '-m', 'venv']:
            args = [sys.executable, '-m', 'venv', '--without-pip', *args[3:]]
        elif args[0].replace('\\', '/').endswith('/.venv/bin/python'):
            directory = Path(args[0]).parents[2]
            args[0] = str(directory / '.venv' / ('Scripts/python.exe' if os.name == 'nt' else 'bin/python'))
            if args[1:4] == ['-m', 'pip', 'install']:
                self.assertIn(Path(args[-1]).read_text(), ('', 'fixture-runtime==1.0\n'))
                return b''
            if args[1:4] == ['-m', 'pip', 'freeze']:
                return b'fixture-runtime==1.0\n'
        elif args[0] in ('docker', 'systemctl'):
            return b''
        else:
            self.fail('Unexpected external command: ' + repr(args))
        env = {**(kwargs.get('env') or os.environ), 'PYTHONIOENCODING': 'utf-8'}
        result = subprocess.run(args, input=kwargs.get('input'), env=env, cwd=kwargs.get('cwd'),
                                stdout=kwargs.get('output') or subprocess.PIPE, stderr=subprocess.PIPE)
        if result.returncode:
            raise ops.Failure(result.stderr.decode(errors='replace'))
        return result.stdout or b''

    def container_command(self, args, **kwargs):
        """核验容器参数，真实运行其中的纯导入代码；绝不连接 Docker 或服务。"""
        args = [str(value) for value in args]
        self.assertEqual(args[0], 'docker', 'container mode must not call native Python/systemctl')
        if args[1:3] == ['image', 'inspect']:
            return json.dumps([{'Id': 'sha256:' + SHA}]).encode()
        if args[1] in ('ps', 'volume'):
            return b''
        self.assertEqual(args[1], 'run')
        self.assertEqual(args[args.index('--network') + 1], 'none')
        self.assertIn('--read-only', args)
        entry = args.index('--entrypoint')
        self.assertEqual(args[entry + 1:entry + 3], ['python', 'sha256:' + SHA])
        command = args[entry + 3:]
        if command[:3] == ['-m', 'pip', 'freeze']:
            return b'fixture-runtime==1.0\n'
        if command[:3] == ['-m', 'pip', 'check'] or args[args.index('--user') + 1] == '0:0':
            return b''
        directory = Path(args[args.index('--workdir') + 1])
        self.assertIn(f'type=bind,src={directory},dst={directory},readonly', args)
        self.assertIn(f'PYTHONPATH={directory / "engine"}', args)
        env = {**os.environ, 'PYTHONIOENCODING': 'utf-8'}
        # 按 Docker 实际规则解释环境参数，不能替生产代码自动去掉单引号。
        for index, value in enumerate(args[:entry]):
            if value == '--env-file':
                for line in Path(args[index + 1]).read_text().splitlines():
                    if line and not line.startswith('#'):
                        key, value = line.split('=', 1)
                        env[key] = value
            elif value == '--env':
                key, separator, value = args[index + 1].partition('=')
                env[key] = value if separator else kwargs['env'][key]
        result = subprocess.run([sys.executable, '-S', *command], cwd=directory, env=env, capture_output=True)
        if result.returncode:
            raise ops.Failure(result.stderr.decode(errors='replace'))
        return result.stdout

    def snapshot_archive(self, name='snapshot'):
        source = self.root.parent / (name + '-source')
        code = source / 'knowledge'
        (code / 'app').mkdir(parents=True)
        (code / 'app/__init__.py').write_text('')
        (code / 'app/services.py').write_text('from minutecraft.summarizer import MeetingSummarizer\n')
        (code / 'requirements.txt').write_text('')
        (code / 'engine/minutecraft').mkdir(parents=True)
        (code / 'engine/minutecraft/__init__.py').write_text("RELEASE = 'workspace-fix'\n")
        (code / 'engine/minutecraft/summarizer.py').write_text('class MeetingSummarizer: pass\n')
        files = {path.relative_to(source).as_posix(): ops.digest(path) for path in code.rglob('*') if path.is_file()}
        ops.save_json(source / 'release-source.json', {'format': 1, 'source_kind': 'workspace-snapshot',
                                                      'git_head': 'b' * 40, 'files': files})
        archive = self.root.parent / (name + '.tar')
        with tarfile.open(archive, 'w') as packed:
            packed.add(code, arcname='knowledge')
            packed.add(source / 'release-source.json', arcname='release-source.json')
        return source, archive

    def test_container_python_decodes_env_without_putting_credentials_in_argv(self):
        self.stack = FakeStack(self.root, container_runtime=True)
        cp = self.root / 'control-plane'
        cp.mkdir()
        values = {'PORT': '8000', 'AUTH_ENABLED': 'true', 'LOCAL_LAB_ENABLED': 'false',
                  'CONTROL_PLANE_SERVICE_SECRET': 'fixture-secret-$-with spaces', 'PYTHONPATH': '/wrong/engine'}
        (cp / 'knowledge.env').write_text(ops.env_text(values))
        (self.root / 'state/knowledge').mkdir(parents=True)
        directory = self.root / 'knowledge'
        (directory / 'engine').mkdir(parents=True)
        script = """import os,sys
assert int(os.environ['PORT']) == 8000
assert os.environ['AUTH_ENABLED'] == 'true'
assert os.environ['LOCAL_LAB_ENABLED'] == 'false'
assert os.environ['CONTROL_PLANE_SERVICE_SECRET'] == 'fixture-secret-$-with spaces'
assert os.environ['PYTHONPATH'] == sys.argv[1]
"""
        with patch.object(ops, 'run', side_effect=self.container_command) as commands:
            self.stack.knowledge_python(directory, '-c', script, str(directory / 'engine'))
        command = [str(value) for value in commands.call_args.args[0]]
        self.assertNotIn('--env-file', command)
        self.assertNotIn(values['CONTROL_PLANE_SERVICE_SECRET'], command)
        self.assertEqual(commands.call_args.kwargs['env']['CONTROL_PLANE_SERVICE_SECRET'],
                         values['CONTROL_PLANE_SERVICE_SECRET'])

    def test_container_snapshot_retry_reuses_exact_files_and_rechecks_runtime(self):
        self.stack = FakeStack(self.root, container_runtime=True)
        (self.root / 'control-plane').mkdir()
        (self.root / 'control-plane/knowledge.env').write_text(ops.env_text({'AUTH_ENABLED': 'true'}))
        (self.root / 'state/knowledge').mkdir(parents=True)
        _, archive = self.snapshot_archive()
        expected = ops.digest(archive)
        attempts = 0
        def fail_first_import(args, **kwargs):
            nonlocal attempts
            if '-c' in args:
                attempts += 1
                if attempts == 1:
                    raise ops.Failure('first runtime import failed')
            return self.container_command(args, **kwargs)
        with patch.object(ops, 'run', side_effect=fail_first_import):
            with self.assertRaisesRegex(ops.Failure, 'first runtime import failed'):
                ops.knowledge_snapshot(self.stack, archive, expected)
            directory = self.root / f'releases/{expected[:40]}'
            before = {path: (path.stat().st_mtime_ns, path.read_bytes())
                      for path in directory.rglob('*') if path.is_file()}
            release = ops.knowledge_snapshot(self.stack, archive, expected)
        self.assertEqual(attempts, 2)
        self.assertEqual(release['source_sha256'], expected)
        self.assertEqual(before, {path: (path.stat().st_mtime_ns, path.read_bytes()) for path in before})

    def test_container_snapshot_retry_rejects_changed_missing_unknown_and_linked_files(self):
        self.stack = FakeStack(self.root, container_runtime=True)
        for name, mutate in [
            ('changed', lambda root: (root / 'knowledge/app/services.py').write_text('changed')),
            ('missing', lambda root: (root / 'knowledge/app/services.py').unlink()),
            ('unknown', lambda root: (root / 'knowledge/unknown.py').write_text('unknown')),
            ('empty-dir', lambda root: (root / 'knowledge/unknown').mkdir()),
            ('metadata', lambda root: (root / 'release-source.json').write_text('{}')),
            ('hardlinked', lambda root: os.link(root / 'knowledge/app/services.py', root.parent / 'external-hardlink')),
            ('linked', lambda root: (root / 'knowledge/app/services.py').symlink_to(root / 'release-source.json')),
        ]:
            with self.subTest(name=name):
                _, archive = self.snapshot_archive(name)
                expected = ops.digest(archive)
                directory = self.root / f'releases/{expected[:40]}'
                ops.unpack(archive, directory)
                links = {}
                if name == 'linked':
                    path = directory / 'knowledge/app/services.py'
                    path.unlink()
                    links[path] = directory / 'release-source.json'
                else:
                    mutate(directory)
                with self.certificate_links(links), patch.object(ops, 'prepare_knowledge_runtime') as runtime:
                    with self.assertRaisesRegex(ops.Failure, 'Existing source snapshot'):
                        ops.knowledge_snapshot(self.stack, archive, expected)
                runtime.assert_not_called()
                self.assertTrue(directory.is_dir(), 'Rejected old source must remain available for inspection')

    def test_container_snapshot_validates_actual_source_inventory_before_release(self):
        self.stack = FakeStack(self.root, container_runtime=True)
        (self.root / 'control-plane').mkdir()
        (self.root / 'control-plane/knowledge.env').write_text('AUTH_ENABLED=true\n')
        (self.root / 'state/knowledge').mkdir(parents=True)
        source, archive = self.snapshot_archive()
        with patch.object(ops, 'run', side_effect=self.container_command) as commands:
            release = ops.knowledge_snapshot(self.stack, archive, ops.digest(archive))
        self.assertEqual(release['source_kind'], 'workspace-snapshot')
        self.assertIsNone(release['commit'])
        self.assertEqual(release['git_head'], 'b' * 40)
        self.assertEqual(release['source_sha256'], ops.digest(archive))
        self.assertIn('workspace-fix', (self.root / release['directory'] / 'engine/minutecraft/__init__.py').read_text())
        self.assertFalse((self.root / release['directory'] / '.venv').exists())
        self.assertTrue(any('-c' in call.args[0] for call in commands.call_args_list))
        # 外部整体摘要匹配也不能掩盖内部代码清单被改变或文件遗漏。
        for name, mutate in [('changed', lambda path: (path / 'knowledge/app/services.py').write_text('changed')),
                             ('missing', lambda path: (path / 'knowledge/app/services.py').unlink())]:
            changed, broken = self.snapshot_archive(name)
            mutate(changed)
            with tarfile.open(broken, 'w') as packed:
                packed.add(changed / 'knowledge', arcname='knowledge')
                packed.add(changed / 'release-source.json', arcname='release-source.json')
            with self.assertRaisesRegex(ops.Failure, 'checksum mismatch|inventory mismatch'):
                ops.knowledge_snapshot(self.stack, broken, ops.digest(broken))
        with self.assertRaisesRegex(ops.Failure, 'SHA256 mismatch'):
            ops.knowledge_snapshot(self.stack, archive, '0' * 64)

    def test_container_backup_restore_pins_image_and_remains_stopped(self):
        release = self.backup_fixture()
        self.stack = FakeStack(self.root, container_runtime=True)
        self.stack.set_knowledge_release(self.root / release['directory'])
        cp = self.root / 'control-plane'
        (cp / 'rustfs.env').write_text('COMPOSE_PROJECT_NAME=easyshare\nKNOWLEDGE_RUNTIME=container\nKNOWLEDGE_IMAGE=mutable:tag\n')
        with patch.object(ops, 'health', return_value={'ok': True}), patch.object(ops, 'run', side_effect=self.container_command):
            ops.backup(self.stack, self.root.parent / 'backup')
            manifest = ops.verify_backup(self.root.parent / 'backup')
            self.assertEqual(manifest['images']['knowledge'], 'sha256:' + SHA)
            self.assertEqual(manifest['knowledge_runtime'], 'container')
            self.assertTrue(self.stack.running['knowledge'])
            target = self.root.parent / 'container-target'
            restored = FakeStack(target, container_runtime=True)
            restored.running = {service: False for service in restored.running}
            with patch.object(ops, 'Stack', return_value=restored), patch.object(ops, 'point_knowledge'):
                result = ops.restore(target, self.root.parent / 'backup', ops.target_identity(target, 'easyshare'))
            self.assertFalse(result['services_started'])
            self.assertFalse(any(restored.running.values()))
            self.assertEqual(ops.read_env(target / 'control-plane/rustfs.env')['KNOWLEDGE_IMAGE'], 'sha256:' + SHA)
            self.assertIn('knowledge:\n    image: sha256:' + SHA, (target / 'image-lock.yaml').read_text())
            self.assertEqual(ops.read_env(target / 'control-plane/knowledge.env')['JOB_STORE_PATH'], str(target / 'state/knowledge/jobs.db'))
            self.assertFalse((target / release['directory'] / '.venv').exists())

    def test_container_restore_freeze_mismatch_keeps_marker_and_stops_all_services(self):
        release = self.backup_fixture()
        self.stack = FakeStack(self.root, container_runtime=True)
        self.stack.set_knowledge_release(self.root / release['directory'])
        (self.root / 'control-plane/rustfs.env').write_text('COMPOSE_PROJECT_NAME=easyshare\nKNOWLEDGE_RUNTIME=container\n')
        with patch.object(ops, 'health', return_value={'ok': True}), patch.object(ops, 'run', side_effect=self.container_command):
            ops.backup(self.stack, self.root.parent / 'backup')
        target = self.root.parent / 'failed-container-target'
        restored = FakeStack(target, container_runtime=True)
        restored.running = {service: False for service in restored.running}
        def mismatch(args, **kwargs):
            if 'freeze' in args:
                return b'another-runtime==9.0\n'
            return self.container_command(args, **kwargs)
        with patch.object(ops, 'run', side_effect=mismatch), patch.object(ops, 'Stack', return_value=restored):
            with self.assertRaisesRegex(ops.Failure, 'dependencies differ'):
                ops.restore(target, self.root.parent / 'backup', ops.target_identity(target, 'easyshare'))
        self.assertTrue((target / 'operations/restore-incomplete.json').exists())
        self.assertFalse((target / 'operations/restored.json').exists())
        self.assertIn(('stop',), restored.calls)
        self.assertFalse(any(call[0] in ('start', 'up') for call in restored.calls))

    def test_container_maintenance_restores_original_knowledge_state_on_failure(self):
        for originally_running in (False, True):
            with self.subTest(originally_running=originally_running):
                stack = FakeStack(self.root, container_runtime=True)
                stack.running['knowledge'] = originally_running
                stack.fail_stop = 'rustfs'
                with patch.object(ops, 'run', side_effect=self.container_command):
                    with self.assertRaisesRegex(ops.Failure, 'stop failure'):
                        with stack.maintenance():
                            self.fail('Cannot archive an active object store')
                self.assertEqual(stack.running['knowledge'], originally_running)
                self.assertFalse((self.root / 'operations/maintenance.json').exists())

    def test_container_health_checks_real_mount_working_dir_and_image_identity(self):
        release = self.backup_fixture()
        self.stack = FakeStack(self.root, container_runtime=True)
        source = self.root / release['directory']
        self.stack.set_knowledge_release(source)
        self.bundle().rename(self.root / 'control-plane/sql')
        def business(url):
            if url.endswith('/auth/code'):
                return {'code': 200, 'data': {'captchaEnabled': False}}
            if url.endswith('/easyshare/plugins'):
                return {'code': 200, 'data': []}
            return {'status': 'ready'}
        with patch.object(ops, 'run', side_effect=self.container_command), patch.object(ops, 'http_json', side_effect=business):
            self.assertTrue(ops.health(self.stack, SHA)['ok'])
            original = self.stack.container
            for mutate in [lambda info: info.update({'Image': 'sha256:' + 'b' * 64}),
                           lambda info: info['Config'].update({'WorkingDir': '/old/release'}),
                           lambda info: info['Mounts'][0].update({'RW': True}),
                           lambda info: info['Mounts'][0].update({'Source': '/old/release'}),
                           lambda info: info['Config'].update({'Env': ['PYTHONPATH=/global/engine']}),
                           lambda info: info['Mounts'][1].update({'Source': '/old/state'}),
                           lambda info: info['Config'].update({'User': '0:0'})]:
                def wrong(service):
                    info = original(service)
                    if service == 'knowledge':
                        mutate(info)
                    return info
                with patch.object(self.stack, 'container', side_effect=wrong):
                    with self.assertRaises(ops.Failure):
                        ops.health(self.stack, SHA)

    def test_update_knowledge_parser_requires_one_explicit_source(self):
        for arguments in [[], ['--source-sha256', SHA],
                          ['--revision', 'b' * 40, '--source-archive', 'source.tar']]:
            with self.subTest(arguments=arguments), contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
                ops.parser().parse_args(['update-knowledge', *arguments])
        revision = ops.parser().parse_args(['update-knowledge', '--revision', 'b' * 40])
        self.assertEqual(revision.revision, 'b' * 40)
        snapshot = ops.parser().parse_args(['update-knowledge', '--source-archive', 'source.tar', '--source-sha256', SHA])
        self.assertEqual(snapshot.source_archive, Path('source.tar'))
        self.assertEqual(snapshot.source_sha256, SHA)

    def test_update_knowledge_rejects_unpinned_or_conflicting_source_before_runtime(self):
        archive = self.root / 'source.tar'
        self.stack = FakeStack(self.root, container_runtime=True)
        arguments = [dict(), dict(revision='HEAD'), dict(revision='b' * 7),
                     dict(source_archive=archive), dict(source_archive=archive, source_sha256='bad'),
                     dict(revision='b' * 40, source_sha256=SHA),
                     dict(revision='b' * 40, source_archive=archive, source_sha256=SHA)]
        with patch.object(ops, 'knowledge_snapshot') as snapshot, patch.object(ops, 'knowledge_release') as revision:
            for values in arguments:
                with self.subTest(values=values), self.assertRaises(ops.Failure):
                    ops.update_knowledge(self.stack, self.root / 'repo', **values)
            self.stack.config['KNOWLEDGE_RUNTIME'] = 'systemd'
            with self.assertRaisesRegex(ops.Failure, 'container knowledge runtime'):
                ops.update_knowledge(self.stack, self.root / 'repo', source_archive=archive, source_sha256=SHA)
        snapshot.assert_not_called()
        revision.assert_not_called()
        self.assertEqual(self.stack.calls, [])

    def test_update_knowledge_source_cli_preserves_quiesce_and_uses_exact_archive(self):
        old = self.backup_fixture()
        self.stack = FakeStack(self.root, container_runtime=True)
        self.stack.running = {service: False for service in self.stack.running}
        self.stack.set_knowledge_release(self.root / old['directory'])
        hold = self.root / 'operations/write-hold.json'
        ops.save_json(hold, {'drained_since': time.time(), 'confirmed_old_presign_max_ttl_seconds': 900})
        evidence = hold.read_bytes()
        source, archive = self.snapshot_archive()
        expected = ops.digest(archive)
        pointer = self.root / 'current-knowledge'
        pointer.write_text(old['directory'])
        # Windows 不要求创建符号链接权限；真实持久指向替身仍验证成功/失败的切换结果。
        with patch.object(ops.sys, 'platform', 'linux'), patch.object(ops.signal, 'signal'), \
             patch.object(ops, 'operation', return_value=contextlib.nullcontext()), \
             patch.object(ops, 'Stack', return_value=self.stack), \
             patch.object(ops, 'point_knowledge', side_effect=lambda root, relative: pointer.write_text(relative)), \
             patch.object(ops, 'run', side_effect=self.container_command) as commands, \
             patch.object(ops, 'knowledge_release', side_effect=AssertionError('snapshot update must not use Git')), \
             patch.object(ops, 'health', side_effect=AssertionError('stopped services have no readiness probe')), \
             contextlib.redirect_stdout(io.StringIO()) as output:
            status = ops.main(['--root', str(self.root), 'update-knowledge', '--source-archive', str(archive),
                               '--source-sha256', expected])
        self.assertEqual(status, 0)
        result = json.loads(output.getvalue())
        self.assertFalse(result['services_started'])
        release = json.loads((self.root / 'control-plane/knowledge-release.json').read_text())
        self.assertEqual(release['source_sha256'], expected)
        self.assertEqual(release['source_kind'], 'workspace-snapshot')
        self.assertIsNone(release['commit'])
        self.assertEqual(pointer.read_text(), release['directory'])
        self.assertEqual(self.stack.env['KNOWLEDGE_SOURCE_DIR'], str(self.root / release['directory']))
        manifest = json.loads((source / 'release-source.json').read_text())
        for name, checksum in manifest['files'].items():
            deployed = self.root / Path(release['directory']).parent / name
            self.assertEqual(ops.digest(deployed), checksum)
            self.assertEqual(deployed.read_bytes(), (source / name).read_bytes())
        self.assertTrue(any('-c' in call.args[0] for call in commands.call_args_list), 'Source imports must be checked')
        self.assertFalse(any(call[0] in ('start', 'up') for call in self.stack.calls))
        self.assertFalse(any(self.stack.running.values()))
        self.assertEqual(hold.read_bytes(), evidence)

    def test_update_knowledge_source_runtime_failure_preserves_old_pointer_candidate_and_hold(self):
        old = self.backup_fixture()
        self.stack = FakeStack(self.root, container_runtime=True)
        self.stack.running = {service: False for service in self.stack.running}
        self.stack.set_knowledge_release(self.root / old['directory'])
        hold = self.root / 'operations/write-hold.json'
        ops.save_json(hold, {'drained_since': time.time(), 'confirmed_old_presign_max_ttl_seconds': 900})
        evidence = hold.read_bytes()
        source, archive = self.snapshot_archive()
        expected = ops.digest(archive)
        def failed_import(args, **kwargs):
            if '-c' in args:
                raise ops.Failure('candidate import failed')
            return self.container_command(args, **kwargs)
        with patch.object(ops, 'run', side_effect=failed_import), patch.object(ops, 'point_knowledge') as pointer:
            with self.assertRaisesRegex(ops.Failure, 'candidate import failed'):
                ops.update_knowledge(self.stack, self.root / 'repo', source_archive=archive, source_sha256=expected)
        pointer.assert_not_called()
        self.assertEqual(json.loads((self.root / 'control-plane/knowledge-release.json').read_text()), old)
        self.assertEqual(self.stack.env['KNOWLEDGE_SOURCE_DIR'], str(self.root / old['directory']))
        candidate = self.root / f'releases/{expected[:40]}'
        self.assertEqual((candidate / 'knowledge/app/services.py').read_bytes(), (source / 'knowledge/app/services.py').read_bytes())
        self.assertTrue((candidate / 'release-source.json').is_file())
        self.assertEqual(hold.read_bytes(), evidence)
        self.assertFalse(any(call[0] in ('start', 'up') for call in self.stack.calls))
        self.assertFalse(any(self.stack.running.values()))

    def test_update_knowledge_source_live_failure_rolls_back_pointer_and_only_restarts_knowledge(self):
        old = self.backup_fixture()
        self.stack = FakeStack(self.root, container_runtime=True)
        self.stack.set_knowledge_release(self.root / old['directory'])
        _, archive = self.snapshot_archive()
        expected = ops.digest(archive)
        pointer = self.root / 'current-knowledge'
        pointer.write_text(old['directory'])
        with patch.object(ops, 'run', side_effect=self.container_command), \
             patch.object(ops, 'point_knowledge', side_effect=lambda root, relative: pointer.write_text(relative)), \
             patch.object(ops, 'wait_ready', side_effect=ops.Failure('candidate readiness failed')):
            with self.assertRaisesRegex(ops.Failure, 'candidate readiness failed'):
                ops.update_knowledge(self.stack, self.root / 'repo', source_archive=archive, source_sha256=expected)
        self.assertEqual(pointer.read_text(), old['directory'])
        self.assertEqual(json.loads((self.root / 'control-plane/knowledge-release.json').read_text()), old)
        self.assertEqual(self.stack.env['KNOWLEDGE_SOURCE_DIR'], str(self.root / old['directory']))
        self.assertTrue(self.stack.running['knowledge'])
        self.assertTrue((self.root / f'releases/{expected[:40]}/release-source.json').is_file())
        self.assertEqual(self.stack.calls, [('stop', '-t', '60', 'knowledge'), ('up', '-d', '--no-deps', 'knowledge'),
                                          ('stop', '-t', '60', 'knowledge'), ('up', '-d', '--no-deps', 'knowledge')])

    def test_update_knowledge_rejects_restarted_writer_while_write_hold_exists(self):
        old = self.backup_fixture()
        self.stack = FakeStack(self.root, container_runtime=True)
        self.stack.set_knowledge_release(self.root / old['directory'])
        ops.save_json(self.root / 'operations/write-hold.json', {'drained_since': time.time()})
        with patch.object(ops, 'knowledge_snapshot') as snapshot, self.assertRaisesRegex(ops.Failure, 'repeat quiesce'):
            ops.update_knowledge(self.stack, self.root / 'repo', source_archive=self.root / 'source.tar', source_sha256=SHA)
        snapshot.assert_not_called()
        self.assertEqual(self.stack.calls, [])
        self.assertEqual(json.loads((self.root / 'control-plane/knowledge-release.json').read_text()), old)

    def test_container_update_stopped_service_stays_stopped_and_failed_update_restores_source(self):
        release = self.backup_fixture()
        self.stack = FakeStack(self.root, container_runtime=True)
        self.stack.set_knowledge_release(self.root / release['directory'])
        new = {'directory': 'releases/' + 'b' * 40 + '/knowledge', 'commit': 'b' * 40}
        for originally_running in (False, True):
            self.stack.running['knowledge'] = originally_running
            ops.save_json(self.root / 'control-plane/knowledge-release.json', release)
            with patch.object(ops, 'run', side_effect=self.container_command), patch.object(ops, 'knowledge_release', return_value=new), \
                 patch.object(ops, 'point_knowledge'), patch.object(ops, 'wait_ready', side_effect=ops.Failure('not ready')):
                if originally_running:
                    with self.assertRaisesRegex(ops.Failure, 'not ready'):
                        ops.update_knowledge(self.stack, self.root / 'repo', 'b' * 40)
                    self.assertEqual(json.loads((self.root / 'control-plane/knowledge-release.json').read_text()), release)
                    self.assertEqual(self.stack.env['KNOWLEDGE_SOURCE_DIR'], str(self.root / release['directory']))
                else:
                    result = ops.update_knowledge(self.stack, self.root / 'repo', 'b' * 40)
                    self.assertFalse(result['services_started'])
            self.assertEqual(self.stack.running['knowledge'], originally_running)

    def test_compose_v1_supported_arguments_and_missing_runtime_image_fail(self):
        with patch.object(ops.shutil, 'which', return_value='/usr/local/bin/docker-compose'), \
             patch.object(ops, 'run', return_value=b'') as command:
            ops.Stack.compose(self.stack, 'create', '--no-build', '--pull', 'never')
        self.assertEqual(command.call_args.args[0][0], 'docker-compose')
        self.assertNotIn('--pull', command.call_args.args[0])
        self.assertIn('--no-build', command.call_args.args[0])
        stack = FakeStack(self.root, container_runtime=True)
        with patch.object(ops, 'run', side_effect=ops.Failure('image missing')):
            with self.assertRaisesRegex(ops.Failure, 'image missing'):
                stack.start_knowledge()
        self.assertEqual(stack.calls, [])

    def test_git_release_bundles_pinned_engine_and_empty_target_restore_relocates_imports(self):
        self.backup_fixture()
        repo = self.knowledge_repository()
        # 旧 knowledge-only 归档在干净路径下无法导入，即便没有启用 ASR。
        archive = self.root / 'legacy.tar'
        with archive.open('wb') as output:
            subprocess.run(['git', '-C', str(repo), 'archive', 'HEAD', 'knowledge'], stdout=output, check=True)
        ops.unpack(archive, self.root / 'legacy')
        legacy = self.root / 'legacy/knowledge'
        old = subprocess.run([sys.executable, '-S', '-c', 'import app.services'], cwd=legacy,
                             env={key: value for key, value in os.environ.items() if key != 'PYTHONPATH'}, capture_output=True)
        self.assertNotEqual(old.returncode, 0)
        self.assertIn(b"No module named 'minutecraft'", old.stderr)
        with patch.object(ops, 'run', side_effect=self.local_knowledge_command):
            release = ops.knowledge_release(self.stack, repo)
            source = self.root / release['directory']
            self.assertEqual((source / 'engine/minutecraft/template.html').read_text(), 'pinned template bytes')
            self.assertIn("release = 'pinned-v1'", (source / 'engine/minutecraft/summarizer.py').read_text())
            ops.save_json(self.root / 'control-plane/knowledge-release.json', release)
            with patch.object(ops, 'health', return_value={'ok': True}):
                ops.backup(self.stack, self.root.parent / 'backup')
            target = self.root.parent / 'relocated-installation'
            restored = FakeStack(target)
            restored.running = {s: False for s in ops.SERVICES}
            with patch.object(ops, 'Stack', return_value=restored), patch.object(ops, 'point_knowledge'), \
                 patch.object(ops, 'install_unit'):
                result = ops.restore(target, self.root.parent / 'backup', ops.target_identity(target, 'easyshare'))
            self.assertFalse(result['services_started'])
            relocated = target / release['directory']
            # 原安装消失后仍从还原的源码导入；旧绝对路径不能提供任何包。
            shutil.rmtree(source)
            imported = self.local_knowledge_command([relocated / '.venv/bin/python', '-c',
                'import app.services, minutecraft; print(app.services.MeetingSummarizer.release); print(minutecraft.__file__)'],
                cwd=relocated)
            self.assertIn(b'pinned-v1', imported)
            self.assertIn(str(relocated / 'engine/minutecraft/__init__.py').encode(), imported)
            self.assertEqual((relocated / 'engine/minutecraft/template.html').read_text(), 'pinned template bytes')
            self.assertNotIn(str(source).encode(), (self.root.parent / 'backup/knowledge-requirements.txt').read_bytes())

    def test_missing_sql_rejected_before_any_database_command(self):
        directory = self.bundle()
        (directory / 'easyshare-second.sql').unlink()
        with self.assertRaisesRegex(ops.Failure, 'Missing/changed'):
            ops.migrate(self.stack, directory)
        self.assertEqual(self.stack.executed_sql, [])

    def test_changed_sql_rejected(self):
        directory = self.bundle()
        (directory / 'easyshare-first.sql').write_text('malformed new bytes')
        with self.assertRaises(ops.Failure):
            ops.checked_sql(directory)

    def test_migration_stops_at_first_failure(self):
        directory = self.bundle()
        self.stack.fail_sql = 'ADD COLUMN'
        with self.assertRaisesRegex(ops.Failure, 'easyshare-second.sql'):
            ops.migrate(self.stack, directory)
        self.assertFalse(any('must not run' in sql for sql in self.stack.executed_sql))

    def test_partial_base_schema_rejected(self):
        directory = self.bundle()
        self.stack.tables = {'sys_user'}
        with self.assertRaisesRegex(ops.Failure, 'Partial base schema'):
            ops.migrate(self.stack, directory)

    def test_migration_rejects_invalid_new_or_pending_admin_password_before_any_write_sql(self):
        directory = self.bundle()
        original_tables = self.stack.tables.copy()
        marker = self.root / 'operations/bootstrap-pending.json'
        for pending in [False, True]:
            for length in [0, 23, 31, 48]:
                with self.subTest(pending=pending, length=length):
                    self.stack.tables = original_tables if pending else set()
                    self.stack.config['INITIAL_ADMIN_PASSWORD'] = 'p' * length
                    self.stack.executed_sql.clear()
                    if pending:
                        ops.save_json(marker, {'started': 0})
                    with self.assertRaisesRegex(ops.Failure, '24 to 30'):
                        ops.migrate(self.stack, directory)
                    self.assertTrue(all(sql.startswith('SELECT ') for sql in self.stack.executed_sql))
                    self.assertEqual(marker.exists(), pending)
                    if pending:
                        self.assertEqual(json.loads(marker.read_text()), {'started': 0})
                        marker.unlink()

    def test_migration_accepts_bootstrap_password_boundaries_and_skips_old_completed_password(self):
        directory = self.bundle()
        original_tables = self.stack.tables.copy()
        original = self.stack.psql
        marker = self.root / 'operations/bootstrap-pending.json'
        def query(sql):
            if 'count(*) FROM sys_user' in sql:
                return '1'
            return original(sql)
        for pending in [False, True]:
            for length in [24, 30]:
                with self.subTest(pending=pending, length=length):
                    self.stack.tables = original_tables if pending else set()
                    self.stack.config['INITIAL_ADMIN_PASSWORD'] = 'p' * length
                    self.stack.executed_sql.clear()
                    if pending:
                        ops.save_json(marker, {'started': 0})
                    with patch.object(self.stack, 'psql', side_effect=query), patch.object(ops, 'verify_schema'):
                        ops.migrate(self.stack, directory)
                    self.assertFalse(marker.exists())
                    self.assertTrue(any('CREATE EXTENSION IF NOT EXISTS pgcrypto' in sql for sql in self.stack.executed_sql))
        self.stack.tables = original_tables
        for password in ['', 'p' * 48]:
            with self.subTest(old_password_length=len(password)):
                self.stack.config['INITIAL_ADMIN_PASSWORD'] = password
                self.stack.executed_sql.clear()
                ops.migrate(self.stack, directory)
                self.assertFalse(any('UPDATE sys_user' in sql for sql in self.stack.executed_sql))

    def test_migration_registers_known_knowledge_origin_only_for_missing_or_blank_tenant_config(self):
        directory = self.bundle()
        controller = (REPO / 'platform-drive/src/main/java/org/dromara/easyshare/drive/ServiceConfigController.java').read_text(encoding='utf-8')
        self.assertIn('KNOWLEDGE_URL_KEY = "' + ops.KNOWLEDGE_URL_KEY + '"', controller)
        original = self.stack.psql
        expected = self.stack.config['PUBLIC_KNOWLEDGE_URL']
        for present, existing in [(False, None), (True, None), (True, ''), (True, '  '),
                                  (True, expected), (True, 'https://managed.example.com:10443')]:
            with self.subTest(present=present, existing=existing), contextlib.closing(sqlite3.connect(':memory:')) as database:
                database.create_function('btrim', 1, lambda value: value.strip())
                database.execute('CREATE TABLE sys_config(config_id INTEGER PRIMARY KEY, config_name TEXT, '
                                 'config_key TEXT UNIQUE, config_value TEXT, config_type TEXT)')
                if present:
                    database.execute('INSERT INTO sys_config VALUES(42,?, ?, ?, ?)',
                                     ('Managed knowledge URL', ops.KNOWLEDGE_URL_KEY, existing, 'N'))
                database.commit()
                def query(sql):
                    if ops.KNOWLEDGE_URL_KEY in sql:
                        self.stack.executed_sql.append(sql)
                        if sql.startswith('SELECT '):
                            row = database.execute(sql).fetchone()
                            return row[0] if row and row[0] is not None else ''
                        database.executescript(sql)
                        return ''
                    return original(sql)
                output = io.StringIO()
                with patch.object(self.stack, 'psql', side_effect=query), contextlib.redirect_stdout(output):
                    ops.migrate(self.stack, directory)
                    ops.migrate(self.stack, directory)
                rows = database.execute('SELECT config_id,config_value FROM sys_config WHERE config_key=?',
                                        (ops.KNOWLEDGE_URL_KEY,)).fetchall()
                self.assertEqual(len(rows), 1)
                self.assertEqual(rows[0][1], existing if existing and existing.strip() else expected)
                if present:
                    self.assertEqual(rows[0][0], 42)
                self.assertEqual('PUBLIC_KNOWLEDGE_URL differs' in output.getvalue(),
                                 bool(existing and existing.strip() and existing != expected))

    def test_schema_missing_column_rejected(self):
        directory = self.bundle()
        self.stack.columns.clear()
        with self.assertRaisesRegex(ops.Failure, 'missing migrated columns'):
            ops.verify_schema(self.stack, directory)

    def test_dynamic_new_migration_and_upload_publication_order(self):
        repo = self.root / 'repo'
        sql = repo / 'deploy/ruoyi-db'
        sql.mkdir(parents=True)
        base = repo / 'platform/script/sql/postgres'
        base.mkdir(parents=True)
        for name in ops.BASE_SQL:
            (base / name).write_text('-- base')
        for name in ops.LEGACY_SQL:
            (sql / ('easyshare-' + name + '.sql')).write_text('-- old')
        (sql / 'easyshare-upload-publication.sql').write_text('-- publication')
        (sql / 'easyshare-new-later.sql').write_text('-- new migration')
        files = ops.sql_manifest(repo, self.root / 'manifest.json')
        names = [e['name'] for e in files]
        self.assertEqual(names.index('easyshare-upload-session.sql') + 1, names.index('easyshare-upload-publication.sql'))
        self.assertIn('easyshare-new-later.sql', names)
        (sql / 'easyshare-space.sql').unlink()
        with self.assertRaisesRegex(ops.Failure, 'missing'):
            ops.sql_manifest(repo, self.root / 'manifest.json')

    def test_backup_failure_thaws_every_previously_running_service(self):
        self.backup_fixture()
        self.stack.fail_archive = 'rustfs'
        with patch.object(ops, 'health', return_value={'ok': True}), patch.object(ops, 'run', return_value=b'example==1.0\n'):
            with self.assertRaisesRegex(ops.Failure, 'disk full'):
                ops.backup(self.stack, self.root.parent / 'backup')
        self.assertTrue(all(self.stack.running.values()))
        self.assertFalse((self.root.parent / 'backup').exists())
        self.assertFalse((self.root / 'operations/maintenance.json').exists())
        self.assertEqual(list(self.root.parent.glob('.backup.partial-*/manifest.json')), [])

    def test_stop_failure_still_thaws_and_does_not_resume_originally_stopped_service(self):
        self.stack.running['redis'] = False
        self.stack.fail_stop = 'rustfs'
        with patch.object(ops, 'run', return_value=b''):
            with self.assertRaisesRegex(ops.Failure, 'stop failure'):
                with self.stack.maintenance():
                    self.fail('body must not run')
        self.assertNotIn(('start', 'redis'), self.stack.calls)
        self.assertTrue(self.stack.running['ruoyi'])

    def test_thaw_failure_keeps_recovery_journal_and_tries_other_services(self):
        self.stack.fail_start = 'postgres'
        with patch.object(ops, 'run', return_value=b''):
            with self.assertRaisesRegex(ops.Failure, 'Thaw failed'):
                with self.stack.maintenance():
                    pass
        self.assertTrue((self.root / 'operations/maintenance.json').exists())
        self.assertIn(('start', 'rustfs'), self.stack.calls)

    def test_backup_manifest_and_all_internal_object_paths(self):
        self.backup_fixture()
        with patch.object(ops, 'health', return_value={'ok': True}), patch.object(ops, 'run', return_value=b'example==1.0\n'):
            ops.backup(self.stack, self.root.parent / 'backup')
        manifest = ops.verify_backup(self.root.parent / 'backup')
        self.assertEqual(set(manifest['files']), ops.BACKUP_FILES)
        names = [m.name for m in ops.checked_tar(self.root.parent / 'backup/rustfs.tar')]
        self.assertIn('.staging/upload/part', names)
        self.assertIn('.content/sealed/object', names)
        self.assertIn('.versions/key/v1', names)
        (self.root.parent / 'backup/postgres.dump').write_bytes(b'corrupted')
        with self.assertRaisesRegex(ops.Failure, 'checksum/size'):
            ops.verify_backup(self.root.parent / 'backup')

    def test_external_backup_uses_verified_object_archive_without_shared_volume_or_image(self):
        from scripts.diag.test_storage_snapshot import S3, snapshot
        self.backup_fixture()
        self.stack.config.update({'STORAGE_MODE': 'external', 'RUSTFS_INTERNAL_ENDPOINT': 'http://shared:9000',
                                  'RUSTFS_BUCKET': 'easyshare'})
        self.stack.running.pop('rustfs')
        def storage(command, path=None):
            if command == 'snapshot':
                return snapshot.snapshot(S3(), 'easyshare', path)
            return {'ok': True}
        with patch.object(ops, 'health', return_value={'ok': True}), patch.object(ops, 'run', return_value=b'example==1.0\n'), \
                patch.object(self.stack, 'storage_command', side_effect=storage):
            ops.backup(self.stack, self.root.parent / 'backup')
        manifest = ops.verify_backup(self.root.parent / 'backup')
        self.assertEqual(manifest['format'], 2)
        self.assertEqual(manifest['storage_mode'], 'external')
        self.assertIn('objects.tar', manifest['files'])
        self.assertNotIn('rustfs.tar', manifest['files'])
        self.assertNotIn('rustfs', manifest['images'])
        self.assertEqual(len(snapshot.verify_snapshot(self.root.parent / 'backup/objects.tar')['objects']), 3)
        self.assertFalse(any('rustfs' in call for call in self.stack.calls))

    def test_copy_external_backup_transports_its_actual_manifest_component_set(self):
        files = ops.backup_files('external')
        with patch.object(ops, 'verify_backup', return_value={'files': dict.fromkeys(files)}), \
                patch.object(ops, 'run', return_value=b'') as command:
            ops.copy_backup(self.root.parent / 'source', 'backup-host', '/backups/empty')
        paths = [Path(call.args[0][1]).name for call in command.call_args_list if call.args[0][0] == 'scp']
        self.assertEqual(set(paths), files | {'manifest.json'})
        self.assertIn('objects.tar', paths)
        self.assertNotIn('rustfs.tar', paths)

    def test_missing_engine_backup_fails_before_maintenance_or_publication(self):
        release = self.backup_fixture()
        shutil.rmtree(self.root / release['directory'] / 'engine')
        destination = self.root.parent / 'backup'
        with patch.object(ops, 'health', return_value={'ok': True}), patch.object(ops, 'run', return_value=b'example==1.0\n'):
            with self.assertRaisesRegex(ops.Failure, 'missing its bundled engine'):
                ops.backup(self.stack, destination)
        self.assertFalse(destination.exists())
        self.assertEqual(self.stack.calls, [])
        self.assertTrue(all(self.stack.running.values()))

    def test_backup_rejects_nonrelocatable_dependency_snapshots(self):
        self.backup_fixture()
        for index, frozen in enumerate([b'minutecraft @ file:///old-host/engine\n', b'-e /old-host/engine\n']):
            with self.subTest(frozen=frozen), patch.object(ops, 'health', return_value={'ok': True}), \
                 patch.object(ops, 'run', return_value=frozen):
                destination = self.root.parent / f'backup-{index}'
                with self.assertRaisesRegex(ops.Failure, 'local/editable paths'):
                    ops.backup(self.stack, destination)
                self.assertFalse(destination.exists())
        self.assertEqual(self.stack.calls, [])

    def test_archive_traversal_links_and_devices_are_rejected(self):
        for index, (name, kind) in enumerate([('../escape', tarfile.REGTYPE), ('/absolute', tarfile.REGTYPE),
                                             ('link', tarfile.SYMTYPE), ('hard', tarfile.LNKTYPE), ('dev', tarfile.CHRTYPE)]):
            path = self.root / f'unsafe-{index}.tar'
            with tarfile.open(path, 'w') as archive:
                member = tarfile.TarInfo(name)
                member.type = kind
                member.linkname = '/etc/passwd'
                archive.addfile(member)
            with self.assertRaisesRegex(ops.Failure, 'Unsafe'):
                ops.checked_tar(path)

    def test_restore_requires_exact_target_before_any_mutation(self):
        with patch.object(ops, 'verify_backup', return_value={'project': 'easyshare'}):
            with self.assertRaisesRegex(ops.Failure, 'confirm-target'):
                ops.restore(self.root, self.root.parent / 'backup', 'other-host:/wrong:easyshare')

    def test_restore_refuses_existing_containers_and_volumes(self):
        for response in [b'existing-container', b'']:
            def fake_run(args, **kwargs):
                if args[:3] == ['docker', 'ps', '-aq']:
                    return response
                if args[0] == 'systemctl':
                    return b'inactive'
                return b'easyshare_rustfs-data\n'
            with patch.object(ops, 'verify_backup', return_value={'project': 'easyshare'}), patch.object(ops, 'run', side_effect=fake_run):
                with self.assertRaisesRegex(ops.Failure, 'existing'):
                    ops.restore(self.root, self.root.parent / 'backup', ops.target_identity(self.root, 'easyshare'))
        self.assertFalse((self.root / 'control-plane').exists())

    def test_restore_refuses_nonempty_filesystem(self):
        (self.root / 'state').mkdir()
        with patch.object(ops, 'verify_backup', return_value={'project': 'easyshare'}), patch.object(ops, 'run', return_value=b''):
            with self.assertRaisesRegex(ops.Failure, 'not empty'):
                ops.restore(self.root, self.root.parent / 'backup', ops.target_identity(self.root, 'easyshare'))

    def test_restore_success_stays_stopped_and_restores_state(self):
        self.backup_fixture()
        with patch.object(ops, 'health', return_value={'ok': True}), patch.object(ops, 'run', return_value=b'example==1.0\n'):
            ops.backup(self.stack, self.root.parent / 'backup')
        target = self.root / 'target'
        restored = FakeStack(target)
        restored.running = {s: False for s in ops.SERVICES}
        with patch.object(ops, 'run', return_value=b''), patch.object(ops, 'Stack', return_value=restored), \
             patch.object(ops, 'prepare_knowledge_runtime'), patch.object(ops, 'point_knowledge'), patch.object(ops, 'install_unit'):
            result = ops.restore(target, self.root.parent / 'backup', ops.target_identity(target, 'easyshare'))
        self.assertFalse(result['services_started'])
        self.assertEqual((target / 'state/knowledge/jobs.db').read_bytes(), b'sqlite state')
        self.assertFalse((target / 'operations/restore-incomplete.json').exists())
        self.assertTrue((target / 'image-lock.yaml').exists())
        self.assertEqual([c[1] for c in restored.calls if c[0] == 'restore-volume'], ['postgres', 'redis', 'rustfs'])
        self.assertFalse(any(c[0] in ('start', 'up') for c in restored.calls))

    def restore_jwt_configuration_fixture(self, legacy):
        """恢复使用真实 configuration 校验，服务与数据卷仍全部隔离在本地替身。"""
        with self.portable_root(), patch.dict(ops.os.environ, {}, clear=True):
            ops.initialize(self.root, self.bootstrap_args('systemd'))
        cp = self.root / 'control-plane'
        values = ops.read_env(cp / 'rustfs.env')
        knowledge = (cp / 'knowledge.env').read_bytes()
        if legacy:
            del values['SA_TOKEN_JWT_SECRET_KEY']
        shutil.rmtree(cp)
        self.backup_fixture()
        ops.atomic(cp / 'rustfs.env', ops.env_text(values))
        ops.atomic(cp / 'knowledge.env', knowledge)
        self.stack.config.update(values)
        source = self.root.parent / 'jwt-backup'
        with patch.object(ops, 'health', return_value={'ok': True}), patch.object(ops, 'run', return_value=b'example==1.0\n'):
            ops.backup(self.stack, source)
        target = self.root.parent / 'jwt-recovery'
        restored = FakeStack(target)
        restored.running = {service: False for service in ops.SERVICES}
        restored.knowledge = False
        def restored_stack(root):
            restored.config = ops.configuration(root)
            restored.env = {**os.environ, **restored.config}
            return restored
        with patch.dict(ops.os.environ, {'SA_TOKEN_JWT_SECRET_KEY': ops.secrets.token_hex(32)}), \
             patch.object(ops, 'run', return_value=b''), patch.object(ops, 'Stack', side_effect=restored_stack), \
             patch.object(ops, 'prepare_knowledge_runtime'), patch.object(ops, 'point_knowledge'), patch.object(ops, 'install_unit'):
            result = ops.restore(target, source, ops.target_identity(target, 'easyshare'))
        recovered = ops.read_env(target / 'control-plane/rustfs.env')
        self.assertFalse(result['services_started'])
        self.assertFalse(any(call[0] in ('start', 'up') for call in restored.calls))
        self.assertEqual((target / 'compose.yaml').read_bytes(), (self.root / 'compose.yaml').read_bytes())
        self.assertEqual(recovered.get('SA_TOKEN_JWT_SECRET_KEY'), values.get('SA_TOKEN_JWT_SECRET_KEY'))
        self.assertEqual(recovered['CONTROL_PLANE_SERVICE_SECRET'], values['CONTROL_PLANE_SERVICE_SECRET'])

    def test_restore_preserves_existing_jwt_signing_key_without_ambient_rotation(self):
        self.restore_jwt_configuration_fixture(legacy=False)

    def test_legacy_backup_without_jwt_key_restores_stopped_with_its_original_compose(self):
        self.restore_jwt_configuration_fixture(legacy=True)

    def test_restore_failure_retains_marker_and_never_starts_half_restored_stack(self):
        self.backup_fixture()
        with patch.object(ops, 'health', return_value={'ok': True}), patch.object(ops, 'run', return_value=b'example==1.0\n'):
            ops.backup(self.stack, self.root.parent / 'backup')
        target = self.root / 'target'
        restored = FakeStack(target)
        restored.running = {s: False for s in ops.SERVICES}
        restored.fail_archive = 'rustfs'
        with patch.object(ops, 'run', return_value=b''), patch.object(ops, 'Stack', return_value=restored):
            with self.assertRaisesRegex(ops.Failure, 'disk full'):
                ops.restore(target, self.root.parent / 'backup', ops.target_identity(target, 'easyshare'))
        self.assertTrue((target / 'operations/restore-incomplete.json').exists())
        self.assertIn(('stop',), restored.calls)
        self.assertFalse(any(c[0] in ('start', 'up') for c in restored.calls))

    def test_legacy_knowledge_only_backup_cannot_publish_restored_runtime(self):
        release = self.backup_fixture()
        backup = self.root.parent / 'backup'
        with patch.object(ops, 'health', return_value={'ok': True}), patch.object(ops, 'run', return_value=b'example==1.0\n'):
            ops.backup(self.stack, backup)
        # 模拟仍满足旧格式校验和、但没有引擎的历史备份，不能靠 manifest 通过就认为已恢复。
        shutil.rmtree(self.root / release['directory'] / 'engine')
        code = backup / 'knowledge-code.tar'
        ops.pack_tree(self.root / release['directory'], code)
        manifest = json.loads((backup / 'manifest.json').read_text(encoding='utf-8'))
        manifest['files'][code.name] = {'size': code.stat().st_size, 'sha256': ops.digest(code)}
        ops.save_json(backup / 'manifest.json', manifest)
        target = self.root.parent / 'legacy-restore'
        restored = FakeStack(target)
        restored.running = {s: False for s in ops.SERVICES}
        with patch.object(ops, 'run', return_value=b''), patch.object(ops, 'Stack', return_value=restored), \
             patch.object(ops, 'point_knowledge') as point, patch.object(ops, 'install_unit') as install:
            with self.assertRaisesRegex(ops.Failure, 'missing its bundled engine'):
                ops.restore(target, backup, ops.target_identity(target, 'easyshare'))
        self.assertTrue((target / 'operations/restore-incomplete.json').exists())
        self.assertFalse((target / 'operations/restored.json').exists())
        point.assert_not_called()
        install.assert_not_called()
        self.assertFalse(any(c[0] in ('start', 'up') for c in restored.calls))

    def test_bootstrap_retry_rotates_admin_by_name_and_disables_seed_accounts(self):
        directory = self.bundle()
        marker = self.root / 'operations/bootstrap-pending.json'
        ops.save_json(marker, {'started': 0})
        original = self.stack.psql
        def query(sql):
            if "count(*) FROM sys_user" in sql:
                return '1'
            return original(sql)
        with patch.object(self.stack, 'psql', side_effect=query):
            ops.migrate(self.stack, directory)
        self.assertFalse(marker.exists())
        combined = '\n'.join(self.stack.executed_sql)
        self.assertIn("WHERE user_name='admin'", combined)
        self.assertIn("WHERE user_name <> 'admin'", combined)
        self.assertNotIn('WHERE user_id=1', combined)

    def test_knowledge_readiness_requires_http_200_and_ready_only(self):
        release = self.backup_fixture()
        self.bundle().rename(self.root / 'control-plane/sql')
        source = self.root / release['directory']
        scenarios = [
            (200, {'status': 'ready'}, True),
            (200, {'status': 'ready', 'checks': {'jobs': 'ok', 'index': 'ok', 'storage': 'ok', 'runner': 'ok'}}, True),
            (200, {'status': 'not_ready', 'checks': {'runner': 'unavailable'}}, False),
            (200, {'status': 'ok', 'auth': True, 'jobs': {}}, False),
            (200, {}, False), (200, [], False),
            (503, {'status': 'ready'}, False), (404, {'status': 'ready'}, False),
            (302, {'status': 'ready'}, False), (201, {'status': 'ready'}, False),
        ]
        for status, payload, success in scenarios:
            with self.subTest(status=status, payload=payload):
                requests = []
                def open_response(request, timeout):
                    url = request.full_url
                    requests.append(url)
                    if url.endswith('/auth/code'):
                        body, code = {'code': 200, 'data': {'captchaEnabled': False}}, 200
                    elif url.endswith('/easyshare/plugins'):
                        body, code = {'code': 200, 'data': []}, 200
                    else:
                        self.assertTrue(url.endswith('/ready'), 'must not fall back to liveness /health')
                        body, code = payload, status
                    response = io.BytesIO(json.dumps(body).encode())
                    response.status = code
                    return response
                def fake_path(*parts):
                    return source if parts == ('/proc', '123', 'cwd') else Path(*parts)
                with patch.object(ops.urllib.request, 'build_opener', return_value=Mock(open=open_response)), \
                     patch.object(ops, 'run', return_value=b'123\n'), patch.object(ops, 'Path', side_effect=fake_path):
                    if success:
                        self.assertTrue(ops.health(self.stack, SHA)['ok'])
                    else:
                        with self.assertRaises(ops.Failure):
                            ops.health(self.stack, SHA)
                self.assertEqual(requests[-1], 'http://127.0.0.1:8000/ready')
                self.assertFalse(any(url.endswith('/health') for url in requests))

    def test_business_error_and_wrong_release_fail_readiness(self):
        with patch.object(ops, 'http_json', return_value={'code': 500, 'data': {}}):
            with self.assertRaisesRegex(ops.Failure, 'business endpoint'):
                ops.health(self.stack, SHA, knowledge=False)
        self.stack.label = 'b' * 64
        with self.assertRaisesRegex(ops.Failure, 'release label'):
            ops.health(self.stack, SHA, knowledge=False)

    def test_404_is_never_ready(self):
        import urllib.error
        with patch.object(ops, 'http_json', side_effect=urllib.error.HTTPError('http://localhost', 404, 'missing', {}, None)):
            with self.assertRaisesRegex(ops.Failure, 'Readiness timed out'):
                ops.wait_ready(lambda: ops.health(self.stack, SHA, knowledge=False), timeout=0)

    def test_write_protocol_drain_and_client_confirmation(self):
        self.stack.running['ruoyi'] = self.stack.running['rustfs'] = False
        self.stack.knowledge = False
        path = self.root / 'operations/write-hold.json'
        ops.save_json(path, {'drained_since': time.time() - 899, 'confirmed_old_presign_max_ttl_seconds': 900})
        with self.assertRaisesRegex(ops.Failure, 'clients-upgraded'):
            ops.check_write_hold(self.stack, False)
        with self.assertRaisesRegex(ops.Failure, 'maximum TTL'):
            ops.check_write_hold(self.stack, True)
        ops.save_json(path, {'drained_since': time.time() - 901, 'confirmed_old_presign_max_ttl_seconds': 900})
        ops.check_write_hold(self.stack, True)
        self.stack.running['rustfs'] = True
        with self.assertRaisesRegex(ops.Failure, 'restarted'):
            ops.check_write_hold(self.stack, True)

    def test_old_presign_ttl_is_explicit_and_may_exceed_fifteen_minutes(self):
        self.stack.running['ruoyi'] = self.stack.running['rustfs'] = False
        self.stack.knowledge = False
        path = self.root / 'operations/write-hold.json'
        for ttl in [None, 0, 899, True, '3600']:
            with self.subTest(ttl=ttl):
                ops.save_json(path, {'drained_since': time.time() - 7200, 'confirmed_old_presign_max_ttl_seconds': ttl})
                with self.assertRaisesRegex(ops.Failure, 'confirmed old presign'):
                    ops.check_write_hold(self.stack, True)
                with self.assertRaisesRegex(ops.Failure, 'Explicit old presign'):
                    ops.quiesce(self.stack, ttl)
        ops.save_json(path, {'drained_since': time.time() - 7200})
        with self.assertRaisesRegex(ops.Failure, 'confirmed old presign'):
            ops.check_write_hold(self.stack, True)
        ops.save_json(path, {'drained_since': time.time() - 901, 'confirmed_old_presign_max_ttl_seconds': 3600})
        with self.assertRaisesRegex(ops.Failure, 'maximum TTL'):
            ops.check_write_hold(self.stack, True)
        ops.save_json(path, {'drained_since': time.time() - 3601, 'confirmed_old_presign_max_ttl_seconds': 3600})
        ops.check_write_hold(self.stack, True)
        self.assertEqual(self.stack.calls, [])
        with patch('sys.stderr', io.StringIO()), self.assertRaises(SystemExit) as error:
            ops.parser().parse_args(['quiesce'])
        self.assertEqual(error.exception.code, 2)

    def test_resume_requires_publication_after_the_confirmed_old_maximum_ttl(self):
        now = time.time()
        ops.save_json(self.root / 'operations/write-hold.json',
                      {'drained_since': now - 7200, 'confirmed_old_presign_max_ttl_seconds': 3600})
        ops.save_json(self.root / 'control-plane/release.json',
                      {'ready': True, 'published': now - 6200, 'jar_sha256': SHA})
        with self.assertRaisesRegex(ops.Failure, 'after the write drain'):
            ops.resume(self.stack, True)
        self.assertEqual(self.stack.calls, [])

    def test_config_upgrade_is_explicit_and_does_not_rewrite_old_secrets(self):
        cp = self.root / 'control-plane'
        cp.mkdir()
        path = cp / 'rustfs.env'
        path.write_text('RUSTFS_SECRET_KEY=old-secret\n')
        original = path.read_bytes()
        with self.assertRaisesRegex(ops.Failure, 'Upgrade configuration required'):
            ops.configuration(self.root)
        self.assertEqual(path.read_bytes(), original)

    def test_monitor_reports_failed_and_stale_backup(self):
        with patch.object(ops, 'health', return_value={'ok': True}):
            report = ops.monitor(self.stack, 3600)
            self.assertFalse(report['backup_ok'])
            ops.save_json(self.root / 'operations/backup.json', {'ok': False, 'last_success': time.time()})
            self.assertFalse(ops.monitor(self.stack, 3600)['ok'])
            ops.save_json(self.root / 'operations/backup.json', {'ok': True, 'last_success': time.time() - 4000})
            self.assertFalse(ops.monitor(self.stack, 3600)['ok'])

    def test_failed_operation_persists_monitor_state_and_last_success(self):
        path = self.root / 'operations/backup.json'
        ops.save_json(path, {'ok': True, 'last_success': 123})
        fake_fcntl = types.SimpleNamespace(LOCK_EX=1, LOCK_NB=2, flock=Mock())
        with patch.dict('sys.modules', {'fcntl': fake_fcntl}):
            with self.assertRaisesRegex(ops.Failure, 'disk full'):
                with ops.operation(self.root, 'backup'):
                    raise ops.Failure('disk full')
        status = json.loads(path.read_text())
        self.assertFalse(status['ok'])
        self.assertFalse(status['running'])
        self.assertEqual(status['last_success'], 123)

    def test_monitor_cli_is_callable_and_exits_nonzero_for_failed_backup(self):
        output = io.StringIO()
        with patch.object(ops, 'Stack', return_value=self.stack), patch.object(ops, 'health', return_value={'ok': True}), patch('sys.stdout', output):
            code = ops.main(['--root', str(self.root), 'monitor', '--format', 'prometheus'])
        self.assertEqual(code, 1)
        self.assertIn('easyshare_ready 1', output.getvalue())
        self.assertIn('easyshare_backup_ok 0', output.getvalue())

    def test_ssh_copy_checks_every_file_and_remote_verification(self):
        calls = []
        with patch.object(ops, 'verify_backup', return_value={'files': dict.fromkeys(ops.BACKUP_FILES)}), patch.object(ops, 'run', side_effect=lambda args, **kw: calls.append(args) or b''):
            ops.copy_backup(self.root, 'backup@host', '/backups/run-1')
        self.assertEqual(sum(call[0] == 'scp' for call in calls), len(ops.BACKUP_FILES) + 1)
        self.assertIn('python3 -', calls[-1][-1])

    def test_no_java_report_or_all_skipped_is_failure(self):
        with self.assertRaisesRegex(RuntimeError, 'No Java'):
            java.verify_reports(self.root)
        report = self.root / 'TEST-unit.xml'
        report.write_text('<testsuite tests="2" skipped="2" failures="0" errors="0"/>')
        with self.assertRaisesRegex(RuntimeError, 'executed=0'):
            java.verify_reports(self.root)
        report.write_text('<testsuite tests="2" skipped="0" failures="0" errors="0"/>')
        with patch('sys.stdout', new=io.StringIO()):
            java.verify_reports(self.root)

    def test_pinned_java_checkout_rejects_dirty_or_wrong_revision(self):
        with patch.object(java.subprocess, 'check_output', return_value='0' * 40):
            with self.assertRaisesRegex(RuntimeError, 'Unexpected upstream'):
                java.wire(self.root)
        with patch.object(java.subprocess, 'check_output', side_effect=[java.UPSTREAM_COMMIT, ' M pom.xml']):
            with self.assertRaisesRegex(RuntimeError, 'dirty'):
                java.wire(self.root)

    def test_pinned_java_wiring_uses_fresh_source(self):
        pom = '<project xmlns="http://maven.apache.org/POM/4.0.0"><properties><revision>6.0.0</revision></properties><modules><module>ruoyi-admin</module></modules></project>'
        (self.root / 'pom.xml').write_text(pom)
        (self.root / 'ruoyi-admin').mkdir()
        (self.root / 'ruoyi-admin/pom.xml').write_text('<project><dependencies></dependencies></project>')
        with patch.object(java.subprocess, 'check_output', side_effect=[java.UPSTREAM_COMMIT, '']):
            java.wire(self.root)
        self.assertIn('../platform-drive', (self.root / 'pom.xml').read_text())
        admin = (self.root / 'ruoyi-admin/pom.xml').read_text()
        self.assertIn('easyshare-drive', admin)
        self.assertIn('postgresql', admin)

    def test_quiesce_retry_preserves_evidence_and_restarts_full_wait(self):
        path = self.root / 'operations/write-hold.json'
        ops.save_json(path, {'drained_since': 1})
        with patch.object(ops, 'run', return_value=b''):
            result = ops.quiesce(self.stack, 3600)
        self.assertGreaterEqual(result['release_after'], time.time() + 3598)
        self.assertEqual(result['confirmed_old_presign_max_ttl_seconds'], 3600)
        self.assertEqual(len(list(path.parent.glob('write-hold.before-*.json'))), 1)
        self.assertFalse(self.stack.running['ruoyi'])
        self.assertFalse(self.stack.running['rustfs'])

    def test_native_command_failure_is_not_swallowed(self):
        self.guard.stop()
        try:
            with patch.object(ops.subprocess, 'run', return_value=subprocess.CompletedProcess(['docker'], 29, b'', b'private error')):
                with self.assertRaisesRegex(ops.Failure, 'exit 29') as caught:
                    ops.run(['docker', 'placeholder'])
                self.assertNotIn('private error', str(caught.exception))
        finally:
            self.guard.start()

    def test_volume_archive_uses_entire_raw_volume_and_refuses_other_writers(self):
        self.stack.running['rustfs'] = False
        calls = []
        with patch.object(ops, 'run', side_effect=lambda args, **kw: calls.append(args) or b''):
            ops.Stack.archive_volume(self.stack, 'rustfs', self.root.parent)
        command = calls[-1]
        self.assertEqual(command[-6:], ['tar', '-cpf', '/backup/rustfs.tar', '-C', '/data', '.'])
        self.assertIn('--network', command)
        self.assertIn('type=volume,src=rustfs,dst=/data,readonly', command)
        with patch.object(ops, 'run', return_value=b'other-running-writer'):
            with self.assertRaisesRegex(ops.Failure, 'Another running container'):
                ops.Stack.archive_volume(self.stack, 'rustfs', self.root.parent)

    def test_psql_always_uses_stop_on_error_and_explicit_public_schema(self):
        with patch.object(self.stack, 'compose', return_value=b'ryvue\n') as command:
            self.assertEqual(ops.Stack.psql(self.stack, 'SELECT current_database();'), 'ryvue')
        self.assertIn('ON_ERROR_STOP=1', command.call_args.args)
        self.assertIn('-X', command.call_args.args)
        self.assertIn('-q', command.call_args.args)
        self.assertTrue(command.call_args.kwargs['input'].startswith(b'SET search_path TO public;'))
        with patch.object(self.stack, 'compose', return_value=b''):
            self.assertEqual(ops.Stack.psql(self.stack, 'SELECT tablename FROM pg_tables WHERE false;'), '')

    def test_resume_failure_stops_every_writer(self):
        ops.save_json(self.root / 'control-plane/release.json', {'ready': True, 'jar_sha256': SHA})
        with patch.object(ops, 'run', return_value=b''), patch.object(ops, 'wait_ready', side_effect=ops.Failure('not ready')):
            with self.assertRaisesRegex(ops.Failure, 'not ready'):
                ops.resume(self.stack)
        self.assertFalse(self.stack.running['ruoyi'])
        self.assertFalse(self.stack.running['rustfs'])

    def test_declared_dependency_cycles_and_missing_dependencies_fail(self):
        repo = self.root / 'repo'
        directory = repo / 'deploy/ruoyi-db'
        directory.mkdir(parents=True)
        for name in ops.LEGACY_SQL:
            (directory / ('easyshare-' + name + '.sql')).write_text('-- old')
        first = directory / 'easyshare-new.sql'
        first.write_text('-- depends-on: easyshare-absent.sql')
        with self.assertRaisesRegex(ops.Failure, 'Missing SQL dependency'):
            ops.sql_manifest(repo, self.root / 'manifest.json')
        first.write_text('-- depends-on: easyshare-new.sql')
        with self.assertRaisesRegex(ops.Failure, 'cycle'):
            ops.sql_manifest(repo, self.root / 'manifest.json')

    def test_configuration_defaults_and_ship_failure_contracts(self):
        compose = (REPO / 'deploy/server-linux/compose.yaml').read_text(encoding='utf-8')
        self.assertNotIn('ruoyi123', compose)
        for port in ['5433', '6380', '9000', '9001']:
            self.assertIn('127.0.0.1:' + port, compose)
        unit = (REPO / 'deploy/server-linux/systemd/easyshare-knowledge.service').read_text()
        self.assertIn('User=easyshare', unit)
        self.assertIn('--host 127.0.0.1', unit)
        ship = (REPO / 'scripts/ship-control-plane.ps1').read_text(encoding='utf-8-sig')
        self.assertIn('Invoke-Checked', ship)
        self.assertIn('sql-manifest', ship)
        self.assertNotIn('|| echo skip', ship)
        self.assertNotIn('"404"', ship)
        self.assertNotIn('reset --hard', (REPO / 'deploy/server-linux/update.sh').read_text(encoding='utf-8'))


if __name__ == '__main__':
    unittest.main()
