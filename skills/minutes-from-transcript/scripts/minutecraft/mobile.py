"""手机摘要图与完整议题分图：原文选摘、语义分页，不调用模型。"""
from __future__ import annotations

import html
import json
import math
import re
import shutil
import tempfile
from pathlib import Path

from .styles import get_style

from .render import (
    MAX_SHOT_HEIGHT, REPORT_TEMPLATE_DIR, ReportRenderError, _as_list,
    _build_page, _run_chrome, _shot, _uri, build_report, find_browser,
)

MOBILE_WIDTH = 750
MOBILE_HEIGHT = 2400


def _plain(value) -> str:
    text = re.sub(r"<br\s*/?>", "\n", str(value or ""), flags=re.I)
    text = re.sub(r"</?(?:span|b|strong|em)\b[^>]*>", "", text, flags=re.I)
    return re.sub(r"`([^`\n]+)`", r"\1", html.unescape(text)).strip()


def _block(label: str, title: str, paragraphs: list, meta: str = "", *, status: str = "", details: dict | None = None) -> dict:
    return {"label": _plain(label), "title": _plain(title), "meta": _plain(meta),
            "status": _plain(status),
            "details": {key: _plain(value) for key, value in (details or {}).items()},
            "paragraphs": [_plain(text) for text in paragraphs if _plain(text)]}


def build_mobile_documents(record: dict, *, summary: bool = True, topics: bool = True,
                           style: str | None = None) -> list[dict]:
    """摘要只选取已有内容；完整分图逐项保留报告正文、决策、洞察与待办。"""
    report = build_report(record)
    try:
        preset = get_style(style)
    except ValueError as exc:
        raise ReportRenderError(str(exc)) from exc
    documents = []
    if summary:
        source = record.get("summary") if isinstance(record.get("summary"), dict) else {}
        points = list(_as_list(source.get("key_points")) or _as_list(record.get("key_points")))
        label = "核心要点"
        if not points:
            label = "议题要点"
            for topic in report["topics"]:
                text = topic.get("summary")
                if not text:
                    for section in topic.get("sections", []):
                        for group in section.get("groups") or section.get("items") or []:
                            if isinstance(group, dict):
                                items = group.get("items") or group.get("bullets") or []
                                if items:
                                    text = items[0]
                                    break
                        if text:
                            break
                if text:
                    points.append(text)
        points = list(dict.fromkeys(_plain(text) for text in points if _plain(text)))
        blocks = [_block(label, "", [text]) for text in points[:3]]
        decisions = [item for topic in report["topics"] for decision in topic.get("decisions", [])
                     if decision.get("kind") != "action" for item in decision.get("items", [])]
        blocks.extend(_block("会议决策", "", [text]) for text in decisions[:2])
        for todo in report.get("todos", [])[:4]:
            blocks.append(_block("行动项", "", [todo["task"]], details={
                "负责人": todo["owner_hint"] or "未明确", "期限": todo["due_hint"] or "未明确"}))
        if not blocks and report.get("subtitle"):
            blocks.append(_block("会议概述", "", [report["subtitle"]]))
        selected = []
        if points:
            selected.append(f"{min(3, len(points))} 条要点")
        if decisions:
            selected.append(f"{min(2, len(decisions))} 条决策")
        if report.get("todos"):
            selected.append(f"{min(4, len(report['todos']))} 项待办")
        documents.append({"id": "summary", "title": report["title"], "label": "会议速览 · 摘要选摘",
                          "meta": f"{len(report['topics'])} 个议题 · {len(report.get('todos', []))} 项待办",
                          "note": ("选摘 " + "、".join(selected) + "；" if selected else "摘要选摘；")
                                  + f"完整内容请查看{'议题分图' if topics else '原始纪要'}。",
                          "blocks": blocks})
    if topics:
        blocks = []
        if report.get("subtitle"):
            blocks.append(_block("会议概述", "", [report["subtitle"]]))
        if report.get("participants"):
            blocks.append(_block("参与人", "", ["、".join(report["participants"])]))
        if report.get("tags"):
            blocks.append(_block("关键词", "", ["、".join(report["tags"])]))
        for key, value in report.get("meeting_meta", {}).items():
            blocks.append(_block({"date": "会议日期", "location": "地点 / 方式", "organizer": "组织人"}[key], "", [value]))
        if report.get("key_points"):
            blocks.append(_block("全部会议要点", "", report["key_points"]))
        if blocks:
            documents.append({"id": "overview", "title": report["title"], "label": "完整纪要 · 会议概况",
                              "meta": f"{len(report['topics'])} 个议题 · {len(report.get('todos', []))} 项待办"
                                      + (f" · 时长 {_time(report['duration_seconds'])}" if report["duration_seconds"] else ""),
                              "note": "", "blocks": blocks})
        for index, topic in enumerate(report["topics"], 1):
            blocks = []
            if topic.get("summary"):
                blocks.append(_block("议题结论", "", [topic["summary"]]))
            if topic.get("focus"):
                blocks.append(_block("讨论聚焦", "", topic["focus"]))
            for section in topic.get("sections", []):
                for group in section.get("groups") or section.get("items") or []:
                    if not isinstance(group, dict):
                        continue
                    items = list(group.get("items") or group.get("bullets") or [])
                    if group.get("note"):
                        items.append(group["note"])
                    blocks.append(_block(section.get("title", ""), group.get("title", ""), items,
                                         status=group.get("tag", "")))
            for decision in topic.get("decisions", []):
                if preset["order"] != "actions-first":
                    blocks.append(_block("行动安排" if decision.get("kind") == "action" else "会议决策",
                                         decision.get("title", ""), decision.get("items", [])))
            if topic.get("insights"):
                blocks.append(_block("AI 分析 · 供参考", "", topic["insights"]))
            documents.append({"id": f"topic-{index:02d}", "title": topic["title"],
                              "label": f"完整纪要 · 议题 {index:02d} / {len(report['topics']):02d}",
                              "meta": _time_range(topic['start'], topic['end']),
                              "note": "", "blocks": blocks})
        if report.get("insights"):
            documents.append({"id": "insights", "title": "全场 AI 分析", "label": "完整纪要 · 分析参考",
                              "meta": "由内容推得的判断，与会议原有结论分开展示", "note": "",
                              "blocks": [_block("AI 分析 · 供参考", "", [text]) for text in report["insights"]]})
        if report.get("todos"):
            documents.append({"id": "actions", "title": "全部后续行动", "label": "完整纪要 · 行动清单",
                              "meta": f"共 {len(report['todos'])} 项 · 按原始顺序排列", "note": "",
                              "blocks": [_block(f"行动项 {index:02d}", "", [todo["task"]], details={
                                  "负责人": todo["owner_hint"] or "未明确", "期限": todo["due_hint"] or "未明确"})
                                         for index, todo in enumerate(report["todos"], 1)]})
        if preset["order"] == "actions-first":
            decisions = [_block("行动安排" if decision.get("kind") == "action" else "会议决策",
                                decision.get("title", ""), decision.get("items", []), topic["title"])
                         for topic in report["topics"] for decision in topic.get("decisions", [])]
            if decisions:
                documents.append({"id": "decisions", "title": "全部决策与行动安排", "label": "完整纪要 · 决策索引",
                                  "meta": "按原始议题顺序排列", "note": "", "blocks": decisions})
            documents.sort(key=lambda document: {"summary": 0, "overview": 1, "actions": 2, "decisions": 3}.get(document["id"], 4))
    if preset["order"] == "actions-first":
        for document in documents:
            if document["id"] == "summary":
                document["blocks"].sort(key=lambda block: {"行动项": 0, "会议决策": 1}.get(block["label"], 2))
    for document in documents:
        document["meeting"] = report["title"]
        for index, block in enumerate(document["blocks"]):
            block["paragraphs"] = [{"id": f"{document['id']}-{index}-{y}", "text": text}
                                   for y, text in enumerate(block["paragraphs"])]
    return documents


def _time(value: float) -> str:
    return f"{math.ceil(value / 60)}分钟"


def _time_range(start: float, end: float) -> str:
    return f"第{math.floor(start / 60)}分钟 - 第{math.ceil(end / 60)}分钟" if end > start else ""


def _mobile_plan(chrome: str, page: Path, width: int) -> list[dict]:
    _, dom = _run_chrome(chrome, [f"--window-size={width},2400", "--dump-dom", _uri(page)], timeout=120)
    match = re.search(r'data-mobile-error="([^"]*)"', dom)
    if match:
        raise ReportRenderError(html.unescape(match[1]))
    match = re.search(r'data-mobile-plan="([^"]*)"', dom)
    if not match:
        raise ReportRenderError("手机图分页失败：浏览器没有返回分页结果")
    return json.loads(html.unescape(match[1]))


def render_mobile(record: dict, *, summary_png: str | Path | None = None,
                  topics_dir: str | Path | None = None, width: int = MOBILE_WIDTH,
                  max_height: int = MOBILE_HEIGHT, browser: str | None = None,
                  style: str | None = None) -> dict:
    """750px 手机图，按内容块分页；极长段落按可见行容纳量分割，不裁切文字。"""
    if not summary_png and not topics_dir:
        raise ReportRenderError("请指定 --summary-png 或 --topics-dir")
    if isinstance(width, bool) or not isinstance(width, int) or width < 480:
        raise ReportRenderError("手机图宽度必须是至少 480px 的整数")
    if isinstance(max_height, bool) or not isinstance(max_height, int) or not 1000 <= max_height <= MAX_SHOT_HEIGHT:
        raise ReportRenderError(f"手机图高度必须是 1000 到 {MAX_SHOT_HEIGHT}px 的整数")
    summary_path = Path(summary_png).expanduser().resolve() if summary_png else None
    target = Path(topics_dir).expanduser().resolve() if topics_dir else None
    if summary_path and summary_path.suffix.lower() != ".png":
        raise ReportRenderError("摘要图路径必须以 .png 结尾")
    if summary_path and summary_path.is_dir():
        raise ReportRenderError("摘要图路径不能是文件夹")
    if target and target.exists() and not target.is_dir():
        raise ReportRenderError("议题图输出路径必须是文件夹")
    try:
        preset = get_style(style)
    except ValueError as exc:
        raise ReportRenderError(str(exc)) from exc
    chrome = find_browser(browser)
    documents = build_mobile_documents(record, summary=bool(summary_path), topics=bool(target), style=preset["id"])
    data = {"documents": documents, "max_height": max_height}
    summary_files, topic_files = [], []
    with tempfile.TemporaryDirectory(prefix="minutecraft-mobile-") as tmp:
        work = Path(tmp)
        page = _build_page(REPORT_TEMPLATE_DIR / "mobile.html", data, work, width, style=preset["id"])
        plan = _mobile_plan(chrome, page, width)
        # 先验证所有段落的拼接结果，再生成图片，防止分页漏字或重复正文。
        expected = {paragraph["id"]: paragraph["text"] for document in documents
                    for block in document["blocks"] for paragraph in block["paragraphs"]}
        actual = {key: "" for key in expected}
        for item in plan:
            if not 0 < item["height"] <= max_height:
                raise ReportRenderError("手机图分页高度异常，请检查会议标题与图高设置")
            item["source_ids"] = list(dict.fromkeys(fragment["id"] for fragment in item["fragments"]))
            for fragment in item["fragments"]:
                if fragment["id"] not in actual:
                    raise ReportRenderError("手机图分页返回了未知段落")
                actual[fragment["id"]] += fragment["text"]
        if actual != expected:
            raise ReportRenderError("手机图分页内容校验失败：存在缺失或重复正文")
        for index, item in enumerate(plan, 1):
            if item["document"] == "summary":
                out = summary_path if item["part"] == 1 else summary_path.with_name(f"{summary_path.stem}-{item['part']:02d}.png")
                summary_files.append(str(out))
            else:
                out = target / f"{item['document']}-{item['part']:02d}.png"
                topic_files.append(str(out))
            item["file"] = str(out)
        if len({item["file"] for item in plan}) != len(plan):
            raise ReportRenderError("摘要图和议题分图的输出文件名发生冲突")
        for index, item in enumerate(plan, 1):
            _shot(chrome, page, work / f"{index}.png", width, item["height"], fragment=f"#{index}")
        # 所有截图成功后再写入目标目录；不删除输出目录中的其他文件。
        for index, item in enumerate(plan, 1):
            out = Path(item["file"])
            out.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(work / f"{index}.png", out)
        manifest = ""
        if target:
            target.mkdir(parents=True, exist_ok=True)
            manifest = str(target / "manifest.json")
            (target / "manifest.json").write_text(json.dumps({
                "width": width, "max_height": max_height, "style": preset["id"],
                "pages": [{key: value for key, value in item.items() if key != "fragments"} for item in plan],
            }, ensure_ascii=False, indent=2), encoding="utf-8")
            (target / "explanation.txt").write_text(
                f"手机完整纪要分图；视觉模板：{preset['name']}（{preset['id']}）。\n"
                "overview 为会议概况；topic 为议题；insights 为分析；actions 为全部行动项；decisions 为前置决策索引。\n"
                "manifest.json 列出本次生成的图片、顺序、尺寸和段落编号。摘要为选摘，完整内容在上述分图中。\n"
                "重新生成时不删除其他文件；请按 manifest.json 查看本次有效图片。\n", encoding="utf-8")
    return {"summary_pngs": summary_files, "topic_pngs": topic_files, "mobile_manifest": manifest,
            "mobile_width": width, "max_image_height": max_height, "style": preset["id"], "mobile_style": preset["id"]}
