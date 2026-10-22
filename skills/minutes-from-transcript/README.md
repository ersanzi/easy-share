# 会议纪要 Skill · 精简版

输入 TXT、FunASR 已有转写 JSON 或字幕，由 WorkBuddy 整理内容，导出 PDF 和 PNG。
默认使用已确认的多色柔彩分章主题，以及现代商务、正式归档、管理简报、行动复盘，共五种模板。

## 在 WorkBuddy 中使用

1. 解压整个 minutes-from-transcript 文件夹，在 WorkBuddy 中打开它。
2. 将转写文件放入此文件夹，先让 WorkBuddy 读取 SKILL.md。
3. 直接说：根据这个 Skill，把根目录的“会议转写.txt”整理成会议纪要，生成 PDF 和 PNG。

默认即为柔彩分章（pastel-topics），无需另行指定多色。只有明确要求其他模板时才切换。
升级旧包后，请在 WorkBuddy 中重新读取本包的 SKILL.md；运行本包 scripts 目录内的代码。

生成结果位于本 Skill 的 output/ 下，每场会议单独保存。没有另行配置 LLM API key 的要求。
首次使用需要 Python 3.10+、Chrome 或 Edge；已有依赖时不必重复安装。
缺少依赖时让 WorkBuddy 按 SKILL.md 安装 scripts[render]，不需要语音识别模型。

## 文件结构

```text
minutes-from-transcript/
├─ SKILL.md             Agent 的主要工作说明
├─ README.md            本说明
├─ scripts/             纪要引擎、PDF/PNG 模板及安装入口
├─ render/              模板索引、选择规则及视觉规范
├─ references/          外部 FunASR 转写文件格式说明
└─ examples/            虚构文字及 JSON 示例
```

柔彩分章按议题循环绿、蓝、暖沙、玫瑰、紫、青六种配色；PDF 按议题另起页，续页保持同色。
时间统一使用分钟，导航时间靠右；页码居中显示“第 几 页 / 共 几 页”。

此精简包不含录音、真实会议记录、本机虚拟环境、缓存、历史输出和大型图册。
[查看模板索引](render/gallery.html) · [模板说明](render/TEMPLATES.md) · [输入格式](references/audio-workflow.md)
