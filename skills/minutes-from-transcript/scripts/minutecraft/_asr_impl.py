"""FunASR 转写引擎：paraformer（识别）+ fsmn-vad（端点）+ ct-punc（标点）+ cam++（声纹）。

模型在首次转写时才加载（加载耗时数十秒、常驻内存约 2GB），进程内单例。
cam++ 聚类输出说话人序号，重叠语音场景可能错并——已知开源水平，前端支持改名兜底。
"""
from __future__ import annotations

import logging
import re
import threading
import wave
from pathlib import Path

logger = logging.getLogger(__name__)

# 相邻同说话人分段间隔小于该值（秒）时合并为一条发言轮次，贴近阅读习惯
_MERGE_GAP_SECONDS = 1.0

# 纯标点/空白段（声纹聚类偶发碎片）过滤：不含任何文字、数字或字母
_HAS_TEXT = re.compile(r"[\w\u4e00-\u9fff]")


def aligned_sentences(data: dict, speaker_enabled: bool = True) -> list[dict] | None:
    """按词级时间戳重建句段，规避上游分句正文与时间错位。

    Paraformer 中文按字、英文按词输出时间戳。只有数量严格一致才使用映射；
    无法一一对应时由调用者保留全文，避免伪造逐句时间。
    """
    text = str(data.get("text") or "").strip()
    timestamps = data.get("timestamp") or []
    if not text or not timestamps:
        return None
    units = list(re.finditer(r"[\u3400-\u9fff]|[A-Za-z0-9]+(?:['’-][A-Za-z0-9]+)*|[^\W\d_]", text))
    if len(units) != len(timestamps):
        units = list(re.finditer(r"[\u3400-\u9fff]|[A-Za-z]+(?:['’-][A-Za-z]+)*|\d|[^\W\d_]", text))
    if len(units) != len(timestamps):
        return None
    if any(not isinstance(stamp, (list, tuple)) or len(stamp) < 2 or stamp[1] < stamp[0] for stamp in timestamps):
        return None
    segments = []
    first, cursor = 0, 0
    for index, unit in enumerate(units):
        stop = units[index + 1].start() if index + 1 < len(units) else len(text)
        separator = text[unit.end():stop]
        if (re.search(r"[。！？!?；;]", separator) or index == len(units) - 1
                or timestamps[index][1] - timestamps[first][0] >= 60000):
            start, end = float(timestamps[first][0]), float(timestamps[index][1])
            weights: dict[str, float] = {}
            if speaker_enabled:
                for sentence in data.get("sentence_info") or []:
                    overlap = min(end, float(sentence.get("end") or 0)) - max(start, float(sentence.get("start") or 0))
                    if overlap > 0:
                        speaker = str(sentence.get("spk", 0))
                        weights[speaker] = weights.get(speaker, 0) + overlap
            segments.append({"start": start / 1000, "end": end / 1000,
                             "text": text[cursor:stop].strip(),
                             "speaker": max(weights, key=weights.get) if weights else "0"})
            first, cursor = index + 1, stop
    return segments


class TranscriptionUnavailable(Exception):
    """funasr 未安装或模型加载失败。"""


def funasr_importable() -> bool:
    """轻量探测 funasr 是否可安装态可用（不真正 import，避免拉起 torch）。"""
    import importlib.util

    return importlib.util.find_spec("funasr") is not None


class MeetingTranscriber:
    """懒加载的转写引擎；spk_enabled=False 时只出转写不出发言人。"""

    def __init__(self, speaker_enabled: bool = True, *, model: str = "paraformer-zh",
                 device: str = "cpu", batch_size_s: int = 60) -> None:
        self._speaker_enabled = speaker_enabled
        self._lock = threading.Lock()
        self._model = None
        self.model_name = model
        self.device = device
        self.batch_size_s = batch_size_s

    def _ensure_model(self):
        if self._model is not None:
            return self._model
        with self._lock:
            if self._model is not None:
                return self._model
            try:
                from funasr import AutoModel
            except ImportError as exc:  # pragma: no cover - 环境缺依赖
                raise TranscriptionUnavailable("FunASR 不可用；安装 python -m pip install 'minutecraft[asr]'，或用 --asr-python 指定独立环境") from exc
            kwargs: dict = {
                "model": self.model_name,
                "device": self.device,
                "ncpu": 4,
                "vad_model": "fsmn-vad",
                "vad_kwargs": {"max_single_segment_time": 30000},
                "punc_model": "ct-punc",
                "disable_update": True,
                "disable_pbar": True,
            }
            if self._speaker_enabled:
                kwargs["spk_model"] = "cam++"
                # cam++ 每段声纹窗口仅 1.5 秒；批量计算，避免长录音逐窗口调用。
                kwargs["spk_kwargs"] = {"batch_size": 16, "disable_pbar": True}
            logger.info("加载 FunASR 模型（首次转写触发）: %s", sorted(kwargs))
            self._model = AutoModel(**kwargs)
            return self._model

    def transcribe(self, wav_path: str | Path, hotword: str = "") -> list[dict]:
        """转写单个 WAV，返回发言轮次列表 [{start, end, text, speaker}]（start/end 秒）。

        hotword 是空格分隔的个性化热词串（seaco 模型级上下文增强）；本机 FunASR 实测
        只接受字符串，传 list 会在 os.path.isfile 处 TypeError。
        """
        model = self._ensure_model()
        kwargs: dict = {"input": str(wav_path), "batch_size_s": self.batch_size_s,
                        "sentence_timestamp": True, "disable_pbar": True}
        if hotword.strip():
            kwargs["hotword"] = hotword.strip()
        result = model.generate(**kwargs)
        if not result:
            return []
        data = result[0]
        if data.get("text") and not _HAS_TEXT.search(str(data["text"])):
            return []
        aligned = aligned_sentences(data, self._speaker_enabled)
        if aligned is not None:
            return merge_turns(aligned)
        if data.get("text") and data.get("timestamp"):
            logger.warning("FunASR 正文与词级时间戳数量不一致，保留完整原文，不使用不可靠的逐句时间")
            return [{"start": 0.0, "end": audio_duration(wav_path), "text": str(data["text"]).strip(), "speaker": "0"}]
        raw: list[dict] = []
        for sentence in data.get("sentence_info") or []:
            text = (sentence.get("text") or sentence.get("sentence") or "").strip()
            if not text or not _HAS_TEXT.search(text):
                # 空文本或纯标点碎片（聚类/VAD 偶发产物）直接丢弃
                continue
            raw.append(
                {
                    "start": (sentence.get("start") or 0) / 1000.0,
                    "end": (sentence.get("end") or 0) / 1000.0,
                    "text": text,
                    "speaker": str(sentence.get("spk", 0)) if self._speaker_enabled else "0",
                }
            )
        if not raw and (data.get("text") or "").strip():
            # 无说话人模型等场景退化为整段输出
            raw.append({"start": 0.0, "end": audio_duration(wav_path), "text": data["text"].strip(), "speaker": "0"})
        return merge_turns(raw)

    @property
    def speaker_enabled(self) -> bool:
        return self._speaker_enabled


def audio_duration(wav_path: str | Path) -> float:
    """读取 WAV 时长（秒）；解析失败返回 0。"""
    try:
        with wave.open(str(wav_path), "rb") as handle:
            return round(handle.getnframes() / handle.getframerate(), 2)
    except Exception:  # noqa: BLE001 - 时长仅展示用，失败不阻断
        return 0.0


def merge_turns(segments: list[dict], max_gap: float = _MERGE_GAP_SECONDS, max_duration: float = 60) -> list[dict]:
    """同说话人短句合并，最多一分钟，避免独白丢失可用于章节定位的时间锚点。"""
    merged: list[dict] = []
    for segment in segments:
        previous = merged[-1] if merged else None
        if (
            previous
            and previous["speaker"] == segment["speaker"]
            and segment["start"] - previous["end"] <= max_gap
            and segment["end"] - previous["start"] <= max_duration
        ):
            previous["text"] += segment["text"]
            previous["end"] = segment["end"]
        else:
            merged.append(dict(segment))
    return merged


def render_transcript(segments: list[dict], speaker_names: dict[str, str]) -> str:
    """渲染为带说话人名的纯文本（喂给 LLM 总结 / 归档入库共用）。"""
    lines: list[str] = []
    for segment in segments:
        who = speaker_names.get(segment["speaker"], f"说话人 {int(segment['speaker']) + 1}")
        minutes, seconds = divmod(int(segment["start"]), 60)
        lines.append(f"{who} [{minutes:02d}:{seconds:02d}] {segment['text']}")
    return "\n".join(lines)
