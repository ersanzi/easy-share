# 运行入口

当前目录包含 minutecraft 纪要引擎。完整 Agent 流程见 [SKILL.md](../SKILL.md)。
需要 Python 3.10+ 和 Chrome/Edge。安装渲染依赖：

```bash
python -m pip install -e '.[render]'
python -m minutecraft prepare '../examples/示例转写.txt' -o '../output/示例/request.json' --style pastel-topics --json
# 宿主 Agent 根据 request.json 整理 answers.json 后：
python -m minutecraft finish '../output/示例/request.json' --answers '../output/示例/answers.json' --json
```

已有结构化纪要可直接排版，不重新总结：

```bash
python -m minutecraft render '../examples/style-sample.json' --style pastel-topics --pdf '../output/示例/minutes.pdf' -o '../output/示例/minutes.png' --json
```

输入为已有 TXT/FunASR JSON，正常纪要流程不安装或运行语音识别。
本精简包保留完整运行源码，省去开发测试和预生成的大型图册。
