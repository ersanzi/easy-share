# 外部 FunASR 转写文件的接入

当前 Skill 的输入是已有文字。录音识别在外部 FunASR 完成，这里不安装、不加载语音模型。
本文件只解释导入格式，不是录音转写操作流程。

## TXT

直接提供 FunASR 导出的 UTF-8 TXT。普通段落、带说话人的逐行文本和带 [mm:ss] 时间戳的文本均可。
没有时间戳也能整理纪要；缺失的时间、姓名和日期不补写。

## 标准 transcript.json

```json
{"title":"产品周会","turns":[{"start":1.2,"end":4.5,"text":"先核对需求。","speaker":"0"}],"speaker_names":{"0":"张三"}}
```

turns / segments 的时间单位是秒，已有数据保持不变。

## 原始 FunASR JSON

```json
[{"text":"先核对需求。","sentence_info":[{"text":"先核对需求。","start":1200,"end":4500,"spk":0}]}]
```

支持单条对象、单条结果数组，以及 result 包装。timestamp 和 sentence_info 的时间单位是毫秒。
词级时间戳能与正文严格对应时，解析器重建句段，避免上游分句文字与时间错位。
不能可靠对齐时保留完整文字，不伪造逐句时间。多个独立录音结果需分别提供，不能猜测合并后的时间轴。

## 调用

在 scripts 目录执行：

```bash
python -m minutecraft prepare '../funasr.json' -o '../output/本次会议/request.json' --style pastel-topics --json
# 宿主 Agent 整理并保存 answers.json。
python -m minutecraft finish '../output/本次会议/request.json' --answers '../output/本次会议/answers.json' --json
```

这两步不导入 FunASR 或 PyTorch，不需要 GPU，也不下载语音模型。
