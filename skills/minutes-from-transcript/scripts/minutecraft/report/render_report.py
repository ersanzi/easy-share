"""兼容旧的独立脚本入口；所有渲染统一交给 minutecraft render。

用法：python render_report.py data.json -o report.png --pdf report.pdf
只导出 PDF：python render_report.py data.json --pdf report.pdf
旧参数 --chrome 继续可用，与 --browser 等价。
"""
from __future__ import annotations

import sys
from pathlib import Path

# 直接执行该脚本时，也能从 scripts/ 找到 minutecraft，无需预先 pip install。
if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from minutecraft.cli import main as engine_main


def main() -> int:
    return engine_main(["render", *sys.argv[1:]])


if __name__ == "__main__":
    raise SystemExit(main())
