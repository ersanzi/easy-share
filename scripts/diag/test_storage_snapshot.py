"""共享桶备份的内容、故障和权限策略保护；不访问任何真实存储。"""
import copy
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import tarfile
import tempfile
import types
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location('snapshot', Path(__file__).resolve().parents[2] / 'deploy/server-linux/storage_snapshot.py')
snapshot = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(snapshot)


class MissingPolicy(Exception):
    response = {'Error': {'Code': 'NoSuchBucketPolicy'}}


class S3:
    def __init__(self):
        self.objects = {'users/1/.content/a': b'original', 'derived/1/manifest.json': b'{}', 'empty/': b''}
        self.tags = {'users/1/.content/a': [{'Key': 'owner', 'Value': '1'}]}
        self.bucket_policy = None
        self.versioning = {}
        self.uploads = []
        self.calls = []
        self.fail_put_policy = False
        self.truncate = False
        self.change_listing = False
        self.listings = 0

    def head_bucket(self, **kwargs):
        self.calls.append(('head', kwargs['Bucket']))

    def get_bucket_versioning(self, **kwargs):
        return self.versioning

    def get_bucket_policy(self, **kwargs):
        if self.bucket_policy is None:
            raise MissingPolicy()
        return {'Policy': json.dumps(self.bucket_policy)}

    def put_bucket_policy(self, **kwargs):
        if self.fail_put_policy:
            raise ConnectionError('network error')
        self.bucket_policy = json.loads(kwargs['Policy'])
        self.calls.append(('put-policy', kwargs['Bucket']))

    def delete_bucket_policy(self, **kwargs):
        self.bucket_policy = None
        self.calls.append(('delete-policy', kwargs['Bucket']))

    def get_paginator(self, method):
        def pages(**kwargs):
            if method == 'list_multipart_uploads':
                return [{'Uploads': self.uploads}]
            self.listings += 1
            objects = self.objects.copy()
            if self.change_listing and self.listings > 1:
                objects['new-file'] = b'late'
            # 分页顺序有意不同于对象排序。
            return [{'Contents': [{'Key': key, 'Size': len(value), 'ETag': hashlib.md5(value).hexdigest()}
                                   for key, value in objects.items()]}]
        return types.SimpleNamespace(paginate=pages)

    def get_object(self, **kwargs):
        value = self.objects[kwargs['Key']]
        return {'Body': io.BytesIO(value[:-1] if self.truncate else value), 'ContentLength': len(value),
                'ContentType': 'application/octet-stream', 'Metadata': {'origin': 'test'}}

    def get_object_tagging(self, **kwargs):
        return {'TagSet': copy.deepcopy(self.tags.get(kwargs['Key'], []))}


class SnapshotContracts(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.s3 = S3()
        self.journal = self.root / 'freeze.json'
        self.archive = self.root / 'objects.tar'

    def test_snapshot_preserves_hidden_keys_tags_empty_objects_and_hashes(self):
        result = snapshot.snapshot(self.s3, 'easyshare', self.archive)
        manifest = snapshot.verify_snapshot(self.archive)
        self.assertEqual(result['objects'], 3)
        self.assertEqual({item['key'] for item in manifest['objects']}, set(self.s3.objects))
        self.assertTrue(snapshot.verify_contents(self.s3, 'easyshare', self.archive)['verified'])
        item = next(item for item in manifest['objects'] if item['key'].endswith('/a'))
        self.assertEqual(item['tags'], self.s3.tags[item['key']])

    def test_truncated_response_never_creates_a_verifiable_snapshot(self):
        self.s3.truncate = True
        with self.assertRaisesRegex(RuntimeError, 'truncated'):
            snapshot.snapshot(self.s3, 'easyshare', self.archive)
        with self.assertRaises((RuntimeError, tarfile.ReadError)):
            snapshot.verify_snapshot(self.archive)

    def test_bucket_changed_during_copy_is_rejected(self):
        self.s3.change_listing = True
        with self.assertRaisesRegex(RuntimeError, 'changed'):
            snapshot.snapshot(self.s3, 'easyshare', self.archive)

    def test_version_history_and_pending_parts_are_not_silently_lost(self):
        for version in ['Enabled', 'Suspended']:
            self.s3.versioning = {'Status': version}
            with self.assertRaisesRegex(RuntimeError, 'versioning'):
                snapshot.snapshot(self.s3, 'easyshare', self.archive)
        self.s3.versioning = {}
        self.s3.uploads = [{'UploadId': 'pending'}]
        with self.assertRaisesRegex(RuntimeError, 'multipart'):
            snapshot.snapshot(self.s3, 'easyshare', self.archive)
        self.assertFalse(self.archive.exists())

    def test_freeze_and_thaw_only_change_the_selected_bucket(self):
        original = {'Version': '2012-10-17', 'Statement': [{'Sid': 'original', 'Effect': 'Allow'}]}
        self.s3.bucket_policy = copy.deepcopy(original)
        snapshot.freeze(self.s3, 'easyshare', 'http://shared:9000', self.journal)
        self.assertEqual(self.s3.bucket_policy['Statement'][0], original['Statement'][0])
        self.assertTrue(snapshot.freeze(self.s3, 'easyshare', 'http://shared:9000', self.journal)['reused'])
        snapshot.thaw(self.s3, 'easyshare', 'http://shared:9000', self.journal)
        self.assertEqual(self.s3.bucket_policy, original)
        self.assertFalse(self.journal.exists())
        self.assertTrue(all(bucket == 'easyshare' for operation, bucket in self.s3.calls))

    def test_failed_policy_write_retains_original_policy_and_is_recoverable(self):
        self.s3.fail_put_policy = True
        with self.assertRaises(ConnectionError):
            snapshot.freeze(self.s3, 'easyshare', 'http://shared:9000', self.journal)
        self.assertTrue(self.journal.exists())
        self.s3.fail_put_policy = False
        snapshot.thaw(self.s3, 'easyshare', 'http://shared:9000', self.journal)
        self.assertIsNone(self.s3.bucket_policy)

    def test_thaw_refuses_another_bucket_and_concurrent_admin_policy_changes(self):
        snapshot.freeze(self.s3, 'easyshare', 'http://shared:9000', self.journal)
        with self.assertRaisesRegex(RuntimeError, 'another'):
            snapshot.thaw(self.s3, 'other', 'http://shared:9000', self.journal)
        self.s3.bucket_policy['Statement'].append({'Sid': 'new-administrator-policy'})
        with self.assertRaisesRegex(RuntimeError, 'changed'):
            snapshot.thaw(self.s3, 'easyshare', 'http://shared:9000', self.journal)
        self.assertTrue(self.journal.exists())

    def test_restore_refuses_nonempty_target_before_any_upload(self):
        snapshot.snapshot(self.s3, 'easyshare', self.archive)
        with self.assertRaisesRegex(RuntimeError, 'not empty'):
            snapshot.restore(self.s3, 'target', self.archive)

    def test_unlisted_and_link_members_are_rejected(self):
        snapshot.snapshot(self.s3, 'easyshare', self.archive)
        for kind in [tarfile.REGTYPE, tarfile.SYMTYPE]:
            target = self.root / ('bad-' + str(kind) + '.tar')
            target.write_bytes(self.archive.read_bytes())
            with tarfile.open(target, 'a') as archive:
                member = tarfile.TarInfo('../outside')
                member.type = kind
                member.linkname = 'objects/000000000000'
                archive.addfile(member)
            with self.assertRaises(RuntimeError):
                snapshot.verify_snapshot(target)

    def test_tampered_object_is_rejected_before_restore(self):
        snapshot.snapshot(self.s3, 'easyshare', self.archive)
        data = self.archive.read_bytes().replace(b'original', b'changed!', 1)
        self.archive.write_bytes(data)
        with self.assertRaisesRegex(RuntimeError, 'checksum'):
            snapshot.restore(self.s3, 'target', self.archive)


if __name__ == '__main__':
    unittest.main()
