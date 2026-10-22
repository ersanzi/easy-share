"""视觉模板目录；与 templates.py 的内容场景互相独立。"""
from __future__ import annotations

from copy import deepcopy

DEFAULT_STYLE_ID = "pastel-topics"
BUILTIN_STYLES = (
    {"id": "modern-business", "name": "现代商务", "description": "纵向报告与分组卡片，适合日常会议。",
     "scenes": ["日常会议", "团队周会"], "order": "discussion-first", "layout": "report", "pdf_orientation": "portrait"},
    {"id": "formal-record", "name": "正式归档", "description": "黑白文书、全篇表格记录，适合打印存档。",
     "scenes": ["正式评审", "行政会议", "打印归档"], "order": "discussion-first", "layout": "record-table", "pdf_orientation": "portrait"},
    {"id": "executive-brief", "name": "管理简报", "description": "大标题、分栏速览与阅读式正文，后接完整纪要。",
     "scenes": ["负责人汇报", "快速阅读"], "order": "brief-first", "layout": "editorial", "pdf_orientation": "portrait"},
    {"id": "action-review", "name": "行动复盘", "description": "横向 A4 行动台账，待办、决策与讨论依据表格化呈现。",
     "scenes": ["项目推进", "交付协调", "复盘会议"], "order": "actions-first", "layout": "action-ledger", "pdf_orientation": "landscape"},
    {"id": "pastel-topics", "name": "柔彩分章", "description": "浅色纸面与白色卡片，按议题轮换六种柔和配色，PDF 分章起页。",
     "scenes": ["彩色纪要", "分章阅读", "分享长图"], "order": "discussion-first", "layout": "report", "pdf_orientation": "portrait",
     "topic_palettes": ["sage", "slate", "sand", "rose", "lavender", "teal"]},
)


def get_style(style_id: str | None = None) -> dict:
    """返回副本；未知模板明确报错，不静默替换用户的选择。"""
    for preset in BUILTIN_STYLES:
        if preset["id"] == (style_id or DEFAULT_STYLE_ID):
            return deepcopy(preset)
    raise ValueError(f"未知视觉模板：{style_id}；使用 minutecraft styles 查看可用模板")


def list_styles() -> list[dict]:
    return [{**deepcopy(preset), "outputs": ["pdf", "long-png", "summary-png", "topic-pngs"],
             "preview": f"output/png/style-gallery/{preset['id']}-page-01.png",
             "sample_pdf": f"output/pdf/style-{preset['id']}.pdf",
             "version": 5, "default": preset["id"] == DEFAULT_STYLE_ID}
            for preset in BUILTIN_STYLES]
