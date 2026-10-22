"""本地音频 → 16kHz 单声道 PCM → FunASR → 通用 Transcript。

PyAV 解码不依赖 PATH 中的 ffmpeg。模型与解码器仅在处理录音时导入。
支持独立 ASR Python 子进程，纪要/排版环境不必安装 torch。
"""
from __future__ import annotations

import argparse
import contextlib
import json
import os
import subprocess
import sys
import tempfile
import wave
from pathlib import Path

from .models import Transcript, TranscriptTurn
from .transcript import load_transcript, transcript_to_dict

AUDIO_EXTENSIONS = frozenset({".mp3", ".wav", ".m4a", ".flac", ".ogg", ".opus", ".aac", ".wma"})
SAMPLE_RATE = 16000


class AudioError(RuntimeError):
    """音频解码、依赖或语音识别失败。"""


def is_audio(source: str | Path) -> bool:
    return Path(source).suffix.lower() in AUDIO_EXTENSIONS


def normalize_audio(source: Path, target: Path) -> float:
    """逐帧解码，避免把长录音的所有解码帧同时保存在内存。"""
    try:
        import av
    except ImportError as exc:
        raise AudioError("缺少音频解码器；安装 python -m pip install 'minutecraft[asr]'（含 av），或指定 --asr-python") from exc
    if source.resolve() == target.resolve():
        raise AudioError("转换后的 WAV 不能覆盖原始录音")
    frames = 0
    try:
        with av.open(str(source), mode="r") as container:
            if not container.streams.audio:
                raise AudioError("文件中没有音轨")
            resampler = av.AudioResampler(format="s16", layout="mono", rate=SAMPLE_RATE)
            with wave.open(str(target), "wb") as handle:
                handle.setnchannels(1)
                handle.setsampwidth(2)
                handle.setframerate(SAMPLE_RATE)
                for frame in container.decode(container.streams.audio[0]):
                    frame.pts = None
                    for converted in resampler.resample(frame):
                        handle.writeframesraw(converted.to_ndarray().tobytes())
                        frames += converted.samples
                for converted in resampler.resample(None):
                    handle.writeframesraw(converted.to_ndarray().tobytes())
                    frames += converted.samples
    except AudioError:
        raise
    except Exception as exc:
        raise AudioError(f"录音解码失败：{exc}") from exc
    if not frames:
        raise AudioError("录音为空，没有可识别的音频帧")
    return frames / SAMPLE_RATE


def transcribe_audio(source: str | Path, *, speaker_enabled: bool = True, hotword: str = "",
                     model: str = "paraformer-zh", device: str = "cpu", batch_size_s: int = 60,
                     asr_python: str | None = None) -> Transcript:
    source = Path(source).expanduser().resolve()
    if not source.is_file():
        raise AudioError(f"录音文件不存在：{source}")
    if source.stat().st_size == 0:
        raise AudioError("录音文件为空")
    if batch_size_s < 1:
        raise AudioError("ASR 批处理秒数必须为正整数")
    if asr_python and Path(asr_python).expanduser().resolve() != Path(sys.executable).resolve():
        return _transcribe_worker(source, asr_python, speaker_enabled=speaker_enabled, hotword=hotword,
                                  model=model, device=device, batch_size_s=batch_size_s)
    try:
        # FunASR 的加载/下载/推理日志走 stderr，保留 CLI stdout 的 JSON 契约。
        with contextlib.redirect_stdout(sys.stderr):
            from ._asr_impl import MeetingTranscriber
            with tempfile.TemporaryDirectory(prefix="minutecraft-audio-") as tmp:
                wav = Path(tmp) / "normalized.wav"
                duration = normalize_audio(source, wav)
                print(f"录音已解码：{duration:.1f} 秒；FunASR {model} / {device} 开始识别", file=sys.stderr, flush=True)
                segments = MeetingTranscriber(speaker_enabled=speaker_enabled, model=model, device=device,
                                               batch_size_s=batch_size_s).transcribe(wav, hotword=hotword)
        turns = [TranscriptTurn(start=float(item["start"]), end=float(item["end"]),
                                text=str(item["text"]).strip(), speaker=str(item.get("speaker", "0")))
                 for item in segments if str(item.get("text") or "").strip()]
    except AudioError:
        raise
    except Exception as exc:
        raise AudioError(f"FunASR 转写失败：{exc}") from exc
    if not turns:
        raise AudioError("FunASR 未识别到文字；请检查录音是否包含清晰语音。未生成空纪要")
    speakers = list(dict.fromkeys(turn.speaker for turn in turns))
    names = {speaker: f"说话人 {index}" for index, speaker in enumerate(speakers, 1)} if speaker_enabled else {}
    return Transcript(title=source.stem, duration_seconds=duration, turns=turns, speaker_names=names)


def _transcribe_worker(source: Path, executable: str, *, speaker_enabled: bool, hotword: str,
                       model: str, device: str, batch_size_s: int) -> Transcript:
    interpreter = Path(executable).expanduser().resolve()
    if not interpreter.is_file():
        raise AudioError(f"ASR Python 不存在：{interpreter}")
    with tempfile.TemporaryDirectory(prefix="minutecraft-asr-worker-") as tmp:
        output = Path(tmp) / "transcript.json"
        command = [str(interpreter), "-X", "utf8", "-B", "-m", "minutecraft.audio", str(source),
                   "--out", str(output), "--model", model, "--device", device,
                   "--batch-size", str(batch_size_s), "--hotword", hotword]
        if not speaker_enabled:
            command.append("--no-speakers")
        environment = os.environ.copy()
        environment["PYTHONPATH"] = str(Path(__file__).resolve().parents[1]) + os.pathsep + environment.get("PYTHONPATH", "")
        try:
            completed = subprocess.run(command, env=environment, stdout=subprocess.PIPE, timeout=6 * 3600)
        except (OSError, subprocess.TimeoutExpired) as exc:
            raise AudioError(f"无法完成 ASR 子进程：{exc}") from exc
        if completed.returncode != 0 or not output.exists():
            raise AudioError(f"独立 ASR 转写失败（退出码 {completed.returncode}），请查看上方日志；原录音未改动")
        try:
            return load_transcript(output)
        except (OSError, ValueError) as exc:
            raise AudioError(f"独立 ASR 输出无法解析：{exc}") from exc


def save_transcript(transcript: Transcript, directory: str | Path) -> dict[str, str]:
    target = Path(directory).expanduser().resolve()
    target.mkdir(parents=True, exist_ok=True)
    json_path, text_path = target / "transcript.json", target / "transcript.txt"
    json_path.write_text(json.dumps(transcript_to_dict(transcript), ensure_ascii=False, indent=2), encoding="utf-8")
    text_path.write_text(transcript.render() + "\n", encoding="utf-8")
    return {"transcript_json": str(json_path), "transcript_txt": str(text_path)}


def main() -> int:
    parser = argparse.ArgumentParser(description="内部 FunASR 子进程入口")
    parser.add_argument("input")
    parser.add_argument("--out", required=True)
    parser.add_argument("--model", default="paraformer-zh")
    parser.add_argument("--device", default="cpu")
    parser.add_argument("--batch-size", type=int, default=60)
    parser.add_argument("--hotword", default="")
    parser.add_argument("--no-speakers", action="store_true")
    args = parser.parse_args()
    try:
        transcript = transcribe_audio(args.input, speaker_enabled=not args.no_speakers, model=args.model,
                                      device=args.device, batch_size_s=args.batch_size, hotword=args.hotword)
        Path(args.out).write_text(json.dumps(transcript_to_dict(transcript), ensure_ascii=False, indent=2), encoding="utf-8")
    except AudioError as exc:
        print(str(exc), file=sys.stderr)
        return 3
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
