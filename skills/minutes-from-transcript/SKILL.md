---
name: minutes-from-transcript
description: 将 TXT、已有 FunASR 转写文件或字幕整理为会议纪要，由宿主 Agent 提炼内容，导出五种模板的 PDF 和 PNG，并保留 Word、Markdown、JSON。适用于会议摘要、访谈整理和已有纪要换版式。本 Skill 接收已经转写好的文字，不执行录音识别，不安装或加载 FunASR、PyTorch 或语音模型，无需单独配置 LLM API key。
---

# 文字转写 → PDF 与 PNG 会议纪要

默认生成用户确认的多色「柔彩分章」版式；不要自行切换为单色现代商务或自建 HTML。只有用户明确指定其他主题时才切换。

本 Skill 只负责已有文字的整理和排版。读取用户指定的 TXT 或转写 JSON，由宿主 Agent 回答请求，再由工程导出文件。
不要因为文件来自 FunASR 而去检查 GPU、安装 ASR 依赖或下载语音模型。
用户只有 MP3/M4A/WAV 时，请其先在 FunASR 完成转写，再提供 TXT 或 JSON。

## 输入与环境

支持：

- 普通 TXT：可以没有说话人或时间戳；已有时间戳时保留它们。
- FunASR 导出的 TXT、原始 JSON 对象或单条结果数组（text、timestamp、sentence_info）。
- 之前生成的 transcript.json（turns / segments 结构），以及 SRT / VTT 字幕。
- 已有 minutes.json / report.json：直接换模板导出，不重新总结。

普通结构化 turns/segments 的时间单位为秒，原始 FunASR JSON 的时间戳为毫秒，载入器负责转换。
格式不明确时，再读取 [外部转写文件说明](references/audio-workflow.md)。
没有时间、姓名、日期、负责人、期限的内容不补写；不要以文件修改时间推测会议日期。

需要 Python 3.10+；PDF/PNG 导出使用本机 Chrome 或 Edge，长图拼接使用 Pillow。
先复用当前可用 Python 和已安装的工程；仅缺少依赖时进入本 Skill 的 scripts 目录安装：

```bash
python -m pip install -e '.[render]'
python -m minutecraft --version
```

文本任务不读取 .venv-asr，也不安装 .[asr]。minutecraft 不在 PATH 时使用 python -m minutecraft。

## 生成纪要

在当前 Skill 的 scripts 目录运行工程，避免调用其他位置安装的旧副本。样式目录的默认项应为 pastel-topics；若不是，先切回当前 Skill 的脚本路径。

每场会议使用独立输出目录。以下命令在 scripts 目录执行，输入路径换为用户实际文件路径。

### 1. 准备请求包

```bash
python -m minutecraft prepare '../会议转写.txt' -o '../output/本次会议/request.json' --style pastel-topics --json
# 已有 FunASR JSON 时，将输入替换为对应 JSON 文件。
```

--template weekly 等参数选择内容场景；--style 选择外观，两者互相独立。
指定 --style 后，finish 会自动导出 PDF 和长 PNG；不需要额外调用语音识别。

### 2. 宿主 Agent 整理内容

读取 request.json 中 requests.summary、requests.keywords、requests.topics 的 system / user，
用宿主模型分别回答，保存到同目录 answers.json：

```json
{
  "summary": "对 summary 请求的完整 JSON 输出",
  "keywords": "对 keywords 请求的完整 JSON 输出",
  "topics": "对 topics 请求的完整 JSON 输出"
}
```

值可为原始输出字符串或 JSON 对象。summary 必答，topics 是报告详细正文，keywords 是关键词。
完整读取输入，长文件分段阅读后合并议题；不要用旧会议或示例答案替代当前内容。
区分会议事实、明确行动和 AI 分析，待办只提取有原文依据的安排。
topics 保留各议题的分节、子标题和支撑要点；不要为了简短只输出几个空标题。
summary 中保留 mindmap 字段；不需要引用时不强行添加逐字引语。

### 3. 导出

```bash
python -m minutecraft finish '../output/本次会议/request.json' --answers '../output/本次会议/answers.json' --json
```

读取返回的 files，交付 minutes.pdf 和 minutes.png；同目录保留 minutes.json、report.json、
minutes.md、Word，以及有对应结构时的 visual.json。原始转写文件保持原样。
需要手机摘要和完整分图时，在 prepare 增加 --mobile。
只需结构化文档、暂不出图时，使用 finish --no-render。

这条流程不调用额外 LLM 服务，无需申请 API key；内容整理使用宿主 Agent 自身的模型。

## 五种视觉模板

用户指定模板时沿用；未指定时默认 pastel-topics（柔彩分章，多色），不为选风格暂停。

| ID | 适用方式 |
| --- | --- |
| modern-business | 日常纪要，卡片分组，纵向 A4 |
| formal-record | 正式归档，两列记录表，纵向 A4 |
| executive-brief | 管理速览与完整正文，纵向 A4 |
| action-review | 行动项前置、两列讨论表，横向 A4 |
| pastel-topics | 柔彩分章，六色按议题轮换、浅底白卡片，纵向 A4 |

用户要求参考柔和彩色长图、分章换色或每页不同配色时，选择 pastel-topics。
该主题按议题依次使用鼠尾草绿、雾蓝、暖沙、玫瑰、淡紫、青绿，超过六个议题循环；不根据议题内容臆测颜色语义。
PDF 每个议题从新页开始，同一议题的续页沿用该色系；长 PNG 连续分章，手机分图同一议题的续图配色一致。

表格正文统一为「分节标题 / 内容」两列：左列只放分节标题，右列把每个小标题加粗，后接相应正文。
同一分节在一个单元格中连续排列多个小标题和正文，不把大小标题再拆成两个窄列，也不逐行重复同一分节标题。
行动项的「事项 / 负责人 / 期限」仍保留三列；它与正文的标题层级不是同一种结构。
直接使用工程的内置模板，不另写一套重复的三列正文 HTML 或 PDF 绘制脚本。
议题时间统一显示为「第66分钟 - 第78分钟」，起点向下、终点向上取整到分钟；未知时间不显示，原始数据保留精度。
议题导航的时间放在该行最右侧；正文议题开头的时间居中、适当放大。会议时长也只用分钟，不显示时分秒前缀。
PDF 页脚仅居中显示「第 几 页 / 共 几 页」，不在左下角重复「会议纪要」。

已有纪要只换外观时：

```bash
python -m minutecraft render '../output/本次会议/minutes.json' --style pastel-topics --pdf '../output/本次会议/minutes.pdf' -o '../output/本次会议/minutes.png' --json
```

比较样式可打开 [模板索引](render/gallery.html)。只有定制、维护或深入选择模板时，
再读取 [模板说明](render/TEMPLATES.md) 和 [视觉规范](render/STYLE_GUIDE.md)。

## 失败与恢复

- 退出码 2：检查输入格式或文件路径。音频输入需要先提供转写文字，不去安装 ASR。
- 退出码 3：查看具体错误。模型回答无法解析时补答；浏览器问题则指定 --browser。
- 退出码 4：产物已出但有缺项，按 warnings 补齐 topics / keywords / mindmap 后重新 finish。
- 排版失败直接 render 已保存的 report.json，修改内容重新 finish；不要重新识别录音。
- 只有用户明确要求无人值守批处理并已配置 LLM 端点时才用 run；一般交互任务使用 prepare / finish。
