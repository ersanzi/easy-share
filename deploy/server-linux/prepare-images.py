#!/usr/bin/env python3
"""离线镜像运输包：同时记录传输摘要与兼容旧 Docker 的配置摘要。"""
import argparse
import gzip
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import tarfile


def prepare(output: Path, images: list[str]) -> dict:
    output.parent.mkdir(parents=True, exist_ok=True)
    archive_path = output.with_suffix('')
    if output.suffix != '.gz' or archive_path.suffix != '.tar':
        raise ValueError('Output must end in .tar.gz')
    if output.exists() or archive_path.exists():
        raise ValueError('Refusing to overwrite an existing image bundle')
    for reference in images:
        info = json.loads(subprocess.check_output(['docker', 'image', 'inspect', reference]))[0]
        if info['Architecture'] != 'amd64' or info['Os'] != 'linux':
            raise ValueError('Target requires linux/amd64: ' + reference)
    subprocess.run(['docker', 'save', '--output', str(archive_path), *images], check=True)
    with tarfile.open(archive_path) as archive:
        manifest = json.load(archive.extractfile('manifest.json'))
        entries = []
        for entry in manifest:
            config = archive.extractfile(entry['Config']).read()
            identity = 'sha256:' + hashlib.sha256(config).hexdigest()
            parsed = json.loads(config)
            if parsed['architecture'] != 'amd64' or parsed['os'] != 'linux':
                raise ValueError('Saved image architecture mismatch')
            entries.append({'tags': entry['RepoTags'], 'config_id': identity,
                            'architecture': parsed['architecture'], 'os': parsed['os']})
        if len(entries) != len(images):
            raise ValueError('Image bundle inventory mismatch')
    with archive_path.open('rb') as source, output.open('xb') as target:
        with gzip.GzipFile(fileobj=target, mode='wb', compresslevel=1, mtime=0) as packed:
            shutil.copyfileobj(source, packed, 1024 * 1024)
    with output.open('rb') as stream:
        checksum = hashlib.file_digest(stream, 'sha256').hexdigest()
    result = {'format': 1, 'bundle': output.name, 'sha256': checksum,
              'bytes': output.stat().st_size, 'images': entries}
    output.with_suffix('.manifest.json').write_text(json.dumps(result, indent=2) + '\n', encoding='utf8')
    return result


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('images', nargs='+')
    args = parser.parse_args()
    print(json.dumps(prepare(args.output, args.images), indent=2))
