"""在 x64 PE 可执行段中定位 RIP 相对寻址候选，供已有 Ghidra 工程定向验证。

这只是字节扫描：不保证指令边界，不声称已观察到回调执行，也不读取运行中聊天进程。
"""

from __future__ import annotations

import argparse
import bisect
import hashlib
import json
import mmap
import re
import struct
from pathlib import Path


def scan(binary: Path, targets: list[int]) -> dict:
    with binary.open("rb") as source:
        digest = hashlib.file_digest(source, "sha256").hexdigest()
    with binary.open("rb") as stream, mmap.mmap(stream.fileno(), 0, access=mmap.ACCESS_READ) as image:
        pe = struct.unpack_from("<I", image, 0x3C)[0]
        if image[pe:pe + 4] != b"PE\0\0" or struct.unpack_from("<H", image, pe + 4)[0] != 0x8664:
            raise ValueError("只支持 Windows AMD64 PE")
        optional = pe + 24
        if struct.unpack_from("<H", image, optional)[0] != 0x20B:
            raise ValueError("只支持 PE32+ 可选头")
        image_base = struct.unpack_from("<Q", image, optional + 24)[0]
        section_count = struct.unpack_from("<H", image, pe + 6)[0]
        section_start = optional + struct.unpack_from("<H", image, pe + 20)[0]
        sections = []
        for index in range(section_count):
            offset = section_start + index * 40
            name = image[offset:offset + 8].split(b"\0", 1)[0].decode("ascii", "replace")
            virtual_size, rva, raw_size, raw = struct.unpack_from("<IIII", image, offset + 8)
            flags = struct.unpack_from("<I", image, offset + 36)[0]
            sections.append((name, rva, virtual_size, raw, raw_size, flags))

        def file_offset(rva: int) -> int:
            for _, section_rva, _, raw, raw_size, _ in sections:
                if section_rva <= rva < section_rva + raw_size:
                    return raw + rva - section_rva
            raise ValueError("RVA 没有对应的文件字节")

        exception_rva, exception_size = struct.unpack_from("<II", image, optional + 112 + 3 * 8)
        functions = []
        if exception_rva and exception_size:
            exception_raw = file_offset(exception_rva)
            for offset in range(exception_raw, exception_raw + exception_size - 11, 12):
                start, end, _ = struct.unpack_from("<III", image, offset)
                if start < end:
                    functions.append((image_base + start, image_base + end))
        functions.sort()
        function_starts = [start for start, _ in functions]
        targets_set = set(targets)
        pattern = re.compile(rb"[\x40-\x4f]?[\x8b\x89\x8d\x3b\x39\xff][\x05\x0d\x15\x1d\x25\x2d\x35\x3d].{4}", re.S)
        candidates = []
        scanned = []
        for name, rva, _, raw, raw_size, flags in sections:
            if not flags & 0x20000000:
                continue
            scanned.append({"section": name, "bytes": raw_size})
            for match in pattern.finditer(image, raw, min(raw + raw_size, len(image))):
                instruction = match.group()
                address = image_base + rva + match.start() - raw
                displacement = struct.unpack_from("<i", instruction, len(instruction) - 4)[0]
                destination = address + len(instruction) + displacement
                if destination not in targets_set:
                    continue
                owner_index = bisect.bisect_right(function_starts, address) - 1
                owner = functions[owner_index] if owner_index >= 0 and address < functions[owner_index][1] else None
                candidates.append({"address": hex(address), "target": hex(destination), "bytes": instruction.hex(),
                                   "runtimeFunction": hex(owner[0]) if owner else None})
    return {"source": str(binary.resolve()), "sha256": digest, "imageBase": hex(image_base),
            "targets": [hex(value) for value in targets], "scanned": scanned, "candidates": candidates,
            "limitations": ["字节候选尚未核验指令边界", "仅覆盖列出的 RIP 相对寻址编码", "没有观察运行时回调或文件消息"]}


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("binary", type=Path)
    parser.add_argument("targets", nargs="+", type=lambda value: int(value, 0))
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    report = scan(args.binary, args.targets)
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf-8")
    print(json.dumps({"sha256": report["sha256"], "candidates": report["candidates"], "output": str(args.output)}, ensure_ascii=True))


if __name__ == "__main__":
    main()
