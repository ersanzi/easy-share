"""为隔离原生测试生成产品清单资源，不改写已有 PE。"""

from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
import subprocess
import xml.etree.ElementTree as ET


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("task_directory", type=Path)
    args = parser.parse_args()
    target = args.task_directory.resolve(strict=True)
    task_root = (Path(os.environ["TEMP"]) / "easyshare-member-proof-01a24f02").resolve()
    if target != task_root:
        raise SystemExit("仅允许本任务私有原生测试目录。")
    root = Path(__file__).resolve().parents[2]
    config = json.loads((root / "wails.json").read_text(encoding="utf-8-sig"))
    source = (root / "build/windows/wails.exe.manifest").read_text(encoding="utf-8-sig")
    source = source.replace("{{.Name}}", config["name"]).replace("{{.Info.ProductVersion}}", config["info"]["productVersion"])
    ET.fromstring(source)
    (target / "native-test.manifest").write_text(source, encoding="utf-8")
    resource = target / "native-test.rc"
    resource.write_text('1 24 "native-test.manifest"\n', encoding="ascii")
    syso = target / "native-test.syso"
    compiler = Path(os.environ.get("CC", "D:/Develop/mingw64/bin/gcc.exe"))
    windres = compiler.parent / "windres.exe"
    subprocess.run([str(windres), "-i", str(resource), "-o", str(syso), "-O", "coff"], cwd=target, check=True)
    print(json.dumps({"resource": str(syso), "manifest": "build/windows/wails.exe.manifest", "productVersion": config["info"]["productVersion"]}))


if __name__ == "__main__":
    main()
