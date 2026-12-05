#!/usr/bin/env python3
"""为当前工作区生成明示来源的知识快照；不提交 Git，不携带运行数据和密钥文件。"""
import argparse
import hashlib
import io
import json
from pathlib import Path, PurePosixPath
import subprocess
import tarfile


def prepare(repo: Path, output: Path) -> dict:
    repo = repo.resolve()
    head = subprocess.check_output(['git', '-C', str(repo), 'rev-parse', 'HEAD'], text=True).strip()
    inventory = subprocess.check_output([
        'git', '-C', str(repo), 'ls-files', '-co', '--exclude-standard', '-z', '--',
        'knowledge/app', 'knowledge/requirements.txt', 'engine/minutecraft', 'engine/README.md', 'engine/pyproject.toml',
    ]).decode('utf-8').split('\0')
    files = {}
    for name in sorted(set(inventory) - {''}):
        relative = PurePosixPath(name)
        if '.env' in relative.parts or any(part in ('.venv', '__pycache__') for part in relative.parts):
            raise ValueError('Refusing unmanaged runtime file in source: ' + name)
        path = repo / name
        if path.is_symlink() or not path.is_file() or not path.resolve().is_relative_to(repo):
            raise ValueError('Refusing non-regular or escaped source: ' + name)
        target = name if relative.parts[0] == 'knowledge' else 'knowledge/' + name
        files[target] = path.read_bytes()
    for required in ['knowledge/app/services.py', 'knowledge/requirements.txt', 'knowledge/engine/minutecraft/summarizer.py']:
        if required not in files:
            raise ValueError('Incomplete release source: ' + required)
    source = {'format': 1, 'source_kind': 'workspace-snapshot', 'git_head': head,
              'files': {name: hashlib.sha256(body).hexdigest() for name, body in files.items()}}
    bodies = {'release-source.json': json.dumps(source, ensure_ascii=False, sort_keys=True).encode('utf8'), **files}
    output.parent.mkdir(parents=True, exist_ok=True)
    with output.open('xb') as stream, tarfile.open(fileobj=stream, mode='w') as archive:
        for name, body in sorted(bodies.items()):
            member = tarfile.TarInfo(name)
            member.size = len(body)
            member.mode = 0o644
            member.mtime = 0
            archive.addfile(member, io.BytesIO(body))
    result = {'source_kind': source['source_kind'], 'git_head': head, 'files': len(files),
              'source_sha256': hashlib.file_digest(output.open('rb'), 'sha256').hexdigest(), 'bytes': output.stat().st_size}
    output.with_suffix('.manifest.json').write_text(json.dumps(result, indent=2), encoding='utf8')
    return result


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--repo', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    print(json.dumps(prepare(args.repo, args.output)))
