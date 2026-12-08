#!/usr/bin/env python3
"""共享 S3 桶的停写、逻辑备份和空桶恢复；不接管存储服务或其他桶。"""
from __future__ import annotations

import argparse
import datetime
import hashlib
import io
import json
import os
from pathlib import Path
import tarfile
import tempfile
import time
from urllib.parse import urlencode

CHUNK = 8 * 1024 * 1024
HEAD_FIELDS = ('ContentType', 'CacheControl', 'ContentDisposition', 'ContentEncoding',
               'ContentLanguage', 'Expires', 'Metadata')
FREEZE_SID = 'EasyShareMaintenanceFreeze'


def require(value, message):
    if not value:
        raise RuntimeError(message)


def error_code(exc):
    return getattr(exc, 'response', {}).get('Error', {}).get('Code')


def atomic_json(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    require(not path.is_symlink(), 'Storage journal must not be a symlink')
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as stream:
        temporary = Path(stream.name)
        os.chmod(temporary, 0o600)
        stream.write(json.dumps(value, sort_keys=True).encode())
        stream.flush()
        os.fsync(stream.fileno())
    os.replace(temporary, path)


def policy(client, bucket):
    try:
        return json.loads(client.get_bucket_policy(Bucket=bucket)['Policy'])
    except Exception as exc:
        if error_code(exc) not in ('NoSuchBucketPolicy', 'NoSuchPolicy'):
            raise
        return None


def normalized_policy(value):
    if value is None:
        return None
    normalized = json.loads(json.dumps(value))
    statements = normalized.get('Statement', [])
    if isinstance(statements, dict):
        statements = [statements]
    for statement in statements:
        for key in ('Action', 'NotAction', 'Resource', 'NotResource'):
            if key in statement:
                items = statement[key] if isinstance(statement[key], list) else [statement[key]]
                statement[key] = sorted(items)
        for key in ('Principal', 'NotPrincipal'):
            if key in statement:
                principal = statement[key]
                if principal == '*':
                    principal = {'AWS': ['*']}
                if isinstance(principal, dict):
                    principal = {name: sorted(items if isinstance(items, list) else [items])
                                 for name, items in principal.items()}
                statement[key] = principal
    normalized['Statement'] = sorted(statements, key=lambda statement: json.dumps(statement, sort_keys=True))
    return normalized


def bucket_check(client, bucket):
    client.head_bucket(Bucket=bucket)
    require(not client.get_bucket_versioning(Bucket=bucket).get('Status'),
            'Logical backup requires a bucket that has never enabled S3 versioning')
    for page in client.get_paginator('list_multipart_uploads').paginate(Bucket=bucket):
        require(not page.get('Uploads'), 'Finish or abort pending multipart uploads before backup')


def freeze(client, bucket, endpoint, journal):
    if journal.exists():
        recorded = json.loads(journal.read_text())
        require(recorded['bucket'] == bucket and recorded['endpoint'] == endpoint,
                'Storage freeze journal belongs to another endpoint/bucket')
        require(normalized_policy(policy(client, bucket)) == normalized_policy(recorded['frozen_policy']),
                'Frozen bucket policy changed; inspect the journal')
        return {'frozen': True, 'reused': True}
    # 原策略先落盘；任何网络或进程中断都能按原值解冻，不猜测旧访问权限。
    previous = policy(client, bucket)
    statements = [] if previous is None else previous.get('Statement', [])
    if isinstance(statements, dict):
        statements = [statements]
    require(not any(statement.get('Sid') == FREEZE_SID for statement in statements),
            'Bucket already has a freeze policy without its journal; inspect it')
    frozen = {**(previous or {'Version': '2012-10-17'}), 'Statement': [*statements, {
        'Sid': FREEZE_SID, 'Effect': 'Deny', 'Principal': '*',
        'Action': ['s3:PutObject', 's3:DeleteObject', 's3:DeleteObjectVersion',
                   's3:PutObjectTagging', 's3:DeleteObjectTagging', 's3:AbortMultipartUpload',
                   's3:PutBucketVersioning', 's3:DeleteBucket'],
        'Resource': [f'arn:aws:s3:::{bucket}', f'arn:aws:s3:::{bucket}/*']}]}
    atomic_json(journal, {'bucket': bucket, 'endpoint': endpoint, 'created': time.time(),
                          'previous_policy': previous, 'frozen_policy': frozen})
    client.put_bucket_policy(Bucket=bucket, Policy=json.dumps(frozen))
    require(normalized_policy(policy(client, bucket)) == normalized_policy(frozen), 'Bucket did not persist the freeze policy')
    return {'frozen': True}


def thaw(client, bucket, endpoint, journal):
    if not journal.exists():
        return {'thawed': True, 'journal_missing': True}
    require(journal.is_file() and not journal.is_symlink(), 'Invalid storage freeze journal')
    recorded = json.loads(journal.read_text())
    require(recorded['bucket'] == bucket and recorded['endpoint'] == endpoint,
            'Storage freeze journal belongs to another endpoint/bucket')
    current = policy(client, bucket)
    previous = recorded['previous_policy']
    # 写策略失败或解冻完成后中断也允许重试；第三方改过策略则保留现场。
    require(normalized_policy(current) in (normalized_policy(recorded['frozen_policy']), normalized_policy(previous)),
            'Bucket policy changed during maintenance; refusing overwrite')
    if normalized_policy(current) != normalized_policy(previous):
        if previous is None:
            client.delete_bucket_policy(Bucket=bucket)
        else:
            client.put_bucket_policy(Bucket=bucket, Policy=json.dumps(previous))
    require(normalized_policy(policy(client, bucket)) == normalized_policy(previous), 'Bucket did not restore its previous policy')
    journal.unlink()
    return {'thawed': True}


def listing(client, bucket):
    objects = []
    for page in client.get_paginator('list_objects_v2').paginate(Bucket=bucket):
        objects.extend({'key': item['Key'], 'size': item['Size'], 'etag': item['ETag']}
                       for item in page.get('Contents', []))
    objects.sort(key=lambda item: item['key'])
    require(len({item['key'] for item in objects}) == len(objects), 'Duplicate keys in object listing')
    return objects


def snapshot(client, bucket, destination):
    bucket_check(client, bucket)
    require(not destination.exists(), 'Snapshot destination must be new')
    before = listing(client, bucket)
    manifest = {'format': 1, 'bucket': bucket, 'created': time.time(), 'objects': []}
    with tarfile.open(destination, 'w') as archive:
        for index, item in enumerate(before):
            response = client.get_object(Bucket=bucket, Key=item['key'], IfMatch=item['etag'])
            require(response['ContentLength'] == item['size'], 'Object size changed during snapshot')
            headers = {key: response[key] for key in HEAD_FIELDS if key in response}
            if isinstance(headers.get('Expires'), datetime.datetime):
                headers['Expires'] = headers['Expires'].isoformat()
            tags = client.get_object_tagging(Bucket=bucket, Key=item['key']).get('TagSet', [])
            checksum = hashlib.sha256()
            size = 0
            # 临时文件有界流式读写，不将大对象塞进内存，也不按对象键创建路径。
            with tempfile.TemporaryFile(dir=destination.parent) as stream:
                body = response['Body']
                try:
                    while data := body.read(CHUNK):
                        size += len(data)
                        checksum.update(data)
                        stream.write(data)
                finally:
                    body.close()
                require(size == item['size'], 'Object response was truncated')
                name = f'objects/{index:012d}'
                member = tarfile.TarInfo(name)
                member.size = size
                member.mode = 0o600
                stream.seek(0)
                archive.addfile(member, stream)
            manifest['objects'].append({**item, 'path': name, 'sha256': checksum.hexdigest(),
                                        'headers': headers, 'tags': tags})
        require(listing(client, bucket) == before, 'Bucket changed during snapshot; discard this incomplete backup')
        data = json.dumps(manifest, sort_keys=True).encode()
        member = tarfile.TarInfo('manifest.json')
        member.size = len(data)
        member.mode = 0o600
        archive.addfile(member, io.BytesIO(data))
    verify_snapshot(destination)
    return {'objects': len(before), 'bytes': sum(item['size'] for item in before)}


def verify_snapshot(source):
    with tarfile.open(source) as archive:
        members = archive.getmembers()
        names = [member.name for member in members]
        require(len(set(names)) == len(names) and all(member.isfile() for member in members),
                'Snapshot contains duplicate paths, links or non-file members')
        require('manifest.json' in names, 'Missing object snapshot manifest')
        manifest = json.load(archive.extractfile('manifest.json'))
        require(manifest.get('format') == 1 and isinstance(manifest.get('objects'), list), 'Invalid object snapshot format')
        keys = set()
        expected = {'manifest.json'}
        for index, item in enumerate(manifest['objects']):
            name = f'objects/{index:012d}'
            require(item.get('path') == name and isinstance(item.get('key'), str) and item['key'] not in keys,
                    'Invalid/duplicate snapshot key or content path')
            keys.add(item['key'])
            expected.add(name)
            require(isinstance(item.get('headers'), dict) and set(item['headers']) <= set(HEAD_FIELDS)
                    and isinstance(item.get('tags'), list), 'Invalid object headers/tags')
            member = archive.getmember(name)
            require(type(item.get('size')) is int and member.size == item['size'] >= 0, 'Snapshot content size mismatch')
            checksum = hashlib.sha256()
            with archive.extractfile(member) as stream:
                while data := stream.read(CHUNK):
                    checksum.update(data)
            require(checksum.hexdigest() == item.get('sha256'), 'Snapshot content checksum mismatch')
        require(set(names) == expected, 'Snapshot contains unlisted or missing content')
        return manifest


def restore(client, bucket, source):
    # 全部内容通过校验，目标确认空且从未启用版本化，才允许第一次写入。
    manifest = verify_snapshot(source)
    bucket_check(client, bucket)
    require(not listing(client, bucket), 'Restore target bucket is not empty; refusing overwrite')
    from boto3.s3.transfer import TransferConfig
    transfer = TransferConfig(multipart_threshold=CHUNK, multipart_chunksize=CHUNK, max_concurrency=2)
    with tarfile.open(source) as archive:
        for item in manifest['objects']:
            headers = dict(item['headers'])
            if 'Expires' in headers:
                headers['Expires'] = datetime.datetime.fromisoformat(headers['Expires'])
            if item['tags']:
                headers['Tagging'] = urlencode([(tag['Key'], tag['Value']) for tag in item['tags']])
            with archive.extractfile(item['path']) as stream:
                client.upload_fileobj(stream, bucket, item['key'], ExtraArgs=headers, Config=transfer)
    verify_contents(client, bucket, source)
    return {'restored': True, 'objects': len(manifest['objects']),
            'bytes': sum(item['size'] for item in manifest['objects'])}


def verify_contents(client, bucket, source):
    manifest = verify_snapshot(source)
    actual = listing(client, bucket)
    require({item['key']: item['size'] for item in actual}
            == {item['key']: item['size'] for item in manifest['objects']}, 'Bucket content set/size differs from snapshot')
    for item in manifest['objects']:
        response = client.get_object(Bucket=bucket, Key=item['key'])
        checksum = hashlib.sha256()
        try:
            while data := response['Body'].read(CHUNK):
                checksum.update(data)
        finally:
            response['Body'].close()
        require(checksum.hexdigest() == item['sha256'], 'Restored object checksum mismatch')
        headers = {key: response[key] for key in HEAD_FIELDS if key in response}
        if isinstance(headers.get('Expires'), datetime.datetime):
            headers['Expires'] = headers['Expires'].isoformat()
        require(headers == item['headers'], 'Restored object headers differ from snapshot')
        tags = client.get_object_tagging(Bucket=bucket, Key=item['key']).get('TagSet', [])
        require(sorted(tags, key=lambda tag: tag['Key']) == sorted(item['tags'], key=lambda tag: tag['Key']),
                'Restored object tags differ from snapshot')
    return {'verified': True, 'objects': len(manifest['objects'])}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('command', choices=['probe', 'usage', 'freeze', 'thaw', 'snapshot', 'restore', 'verify'])
    parser.add_argument('--path', type=Path)
    args = parser.parse_args()
    import boto3
    from botocore.config import Config
    endpoint, bucket = os.environ['RUSTFS_ENDPOINT'], os.environ['RUSTFS_BUCKET']
    client = boto3.client('s3', endpoint_url=endpoint, region_name='us-east-1',
                          aws_access_key_id=os.environ['RUSTFS_ACCESS_KEY'],
                          aws_secret_access_key=os.environ['RUSTFS_SECRET_KEY'],
                          config=Config(signature_version='s3v4', s3={'addressing_style': 'path'},
                                        connect_timeout=5, read_timeout=120, retries={'max_attempts': 2}))
    if args.command == 'probe':
        client.head_bucket(Bucket=bucket)
        result = {'ok': True, 'bucket': bucket}
    elif args.command == 'usage':
        objects = listing(client, bucket)
        result = {'objects': len(objects), 'bytes': sum(item['size'] for item in objects)}
    else:
        require(args.path is not None and args.path.is_absolute(), 'A dedicated absolute --path is required')
        if args.command == 'freeze':
            result = freeze(client, bucket, endpoint, args.path)
        elif args.command == 'thaw':
            result = thaw(client, bucket, endpoint, args.path)
        elif args.command == 'snapshot':
            result = snapshot(client, bucket, args.path)
        elif args.command == 'restore':
            result = restore(client, bucket, args.path)
        else:
            result = verify_contents(client, bucket, args.path)
    print(json.dumps(result, sort_keys=True))


if __name__ == '__main__':
    main()
