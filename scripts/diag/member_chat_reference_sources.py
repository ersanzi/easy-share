"""保存聊天文件接收的第一方公开材料，供独立复核；不读取本机聊天数据。"""

from __future__ import annotations

import hashlib
import json
from pathlib import Path
from urllib.request import Request, urlopen


SOURCES = {
    "feishu-receive.html": "https://open.feishu.cn/document/server-docs/im-v1/message/events/receive",
    "feishu-resource.html": "https://open.feishu.cn/document/server-docs/im-v1/message-resource/get",
    "feishu-sdk-readme.md": "https://raw.githubusercontent.com/larksuite/oapi-sdk-go/v3_main/README.md",
    "wecom-callback.html": "https://developer.work.weixin.qq.com/document/path/90930",
    "wecom-message-push.html": "https://developer.work.weixin.qq.com/document/path/91770",
    "wecom-receive.html": "https://developer.work.weixin.qq.com/document/path/90238",
    "wecom-media.html": "https://developer.work.weixin.qq.com/document/path/90254",
    "wecom-archive.html": "https://developer.work.weixin.qq.com/document/path/91774",
}


def main() -> None:
    folder = Path(__file__).resolve().parents[2] / "build/diag/member-delivery-references/chat-openapi"
    folder.mkdir(parents=True, exist_ok=True)
    manifest = []
    for name, url in SOURCES.items():
        target = folder / name
        try:
            if not target.exists():
                request = Request(url, headers={"User-Agent": "EasyShare-reference-research/1"})
                with urlopen(request, timeout=30) as response:
                    target.write_bytes(response.read(8 * 1024 * 1024))
            data = target.read_bytes()
            item = {"file": name, "url": url, "bytes": len(data), "sha256": hashlib.sha256(data).hexdigest()}
        except Exception as exc:
            item = {"file": name, "url": url, "error": str(exc)}
        manifest.append(item)
        print(json.dumps(item, ensure_ascii=True), flush=True)
    (folder / "manifest.json").write_text(json.dumps(manifest, indent=2, ensure_ascii=False), encoding="utf-8")


if __name__ == "__main__":
    main()
