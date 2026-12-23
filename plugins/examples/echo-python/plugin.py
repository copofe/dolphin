#!/usr/bin/env python3
"""Runnable example Python plugin for Dolphin (zero third-party dependencies)."""

from __future__ import annotations

import math
import os
import struct
import sys

# Add sibling sdk-python directory to sys.path so this example runs out-of-the-box.
sys.path.insert(0, os.path.abspath(os.path.join(os.path.dirname(__file__), "../../sdk-python")))

from dolphin_plugin import PluginError, VoicePlugin

plugin = VoicePlugin(
    id="echo-python",
    name="Echo Python 示例插件",
    description="示例外部 Python 插件（合成真实可播放 WAV 音频，演示自定义私有参数与动态音色）",
    optional_auth=False,
    config_schema=[
        {
            "key": "api_key",
            "label": "Plugin Secret Key",
            "type": "string",
            "scope": "account",
            "secret": True,
            "required": True,
            "placeholder": "任意测试密钥（例如 demo-key）",
        }
    ],
    static_models=[
        {
            "id": "echo-tts-v1",
            "display_name": "Echo Sine TTS v1",
            "operation": "tts",
            "description": "生成标准 16kHz WAV 音频（支持 tone_hz 自定义私有参数）",
            "modes": ["sync", "stream"],
            "audio": {
                "formats": ["wav", "pcm"],
                "sample_rates": [16000],
                "channels": [1],
                "default": {"format": "wav", "sample_rate": 16000, "channels": 1},
            },
            "languages": ["zh", "en"],
            "params": {
                "speed": {"type": "number", "label": "语速", "min": 0.5, "max": 2.0, "default": 1.0}
            },
            "extra_params": {
                "tone_hz": {
                    "type": "integer",
                    "label": "音调频率 (Hz)",
                    "min": 220,
                    "max": 880,
                    "default": 440,
                }
            },
            "allow_unknown_extra": True,
        },
        {
            "id": "echo-asr-v1",
            "display_name": "Echo ASR v1",
            "operation": "asr",
            "description": "返回音频字节数与语言信息的示例语音识别模型",
            "modes": ["file"],
            "audio": {
                "formats": ["wav", "pcm"],
                "sample_rates": [16000],
                "channels": [1],
                "default": {"format": "wav", "sample_rate": 16000, "channels": 1},
            },
            "languages": ["zh", "en"],
            "params": {
                "language": {"type": "string", "label": "识别语种", "enum": ["zh", "en"]}
            },
            "allow_unknown_extra": True,
        },
    ],
)


@plugin.health
def check_health(cfg: dict) -> None:
    if not cfg.get("api_key"):
        raise PluginError(401, "MISSING_KEY", "api_key is required")


@plugin.voices
def list_voices(cfg: dict, model_id: str) -> list[dict]:
    return [
        {"id": "bell", "name": "清脆铃音 (440Hz)", "languages": ["zh", "en"], "gender": "neutral", "tags": ["示例"]},
        {"id": "warm", "name": "温暖低音 (330Hz)", "languages": ["zh", "en"], "gender": "male", "tags": ["示例"]},
    ]


def _make_wav(freq_hz: float, duration_sec: float = 0.25, sample_rate: int = 16000) -> bytes:
    num_samples = max(160, int(sample_rate * duration_sec))
    pcm = bytearray()
    for i in range(num_samples):
        sample = int(12000 * math.sin(2 * math.pi * freq_hz * i / sample_rate))
        pcm += struct.pack("<h", sample)
    data_size = len(pcm)
    header = struct.pack(
        "<4sI4s4sIHHIIHH4sI",
        b"RIFF",
        36 + data_size,
        b"WAVE",
        b"fmt ",
        16,
        1,
        1,
        sample_rate,
        sample_rate * 2,
        2,
        16,
        b"data",
        data_size,
    )
    return header + bytes(pcm)


@plugin.tts
def synthesize(req: dict):
    cfg = req.get("config") or {}
    if not cfg.get("api_key"):
        raise PluginError(401, "UNAUTHORIZED", "missing api_key")
    voice = req.get("voice") or "bell"
    extra = req.get("extra") or {}
    freq = float(extra.get("tone_hz") or (330 if voice == "warm" else 440))
    wav = _make_wav(freq_hz=freq)
    fmt = (req.get("audio") or {}).get("format") or "wav"
    if fmt == "pcm":
        return wav[44:], "audio/pcm", {"X-Audio-Format": "pcm", "X-Audio-Sample-Rate": "16000", "X-Audio-Channels": "1"}
    # Stream in 2 chunks to exercise chunked streaming end-to-end
    mid = len(wav) // 2

    def _stream():
        yield wav[:mid]
        yield wav[mid:]

    return _stream(), "audio/wav", {"X-Audio-Format": "wav", "X-Audio-Sample-Rate": "16000", "X-Audio-Channels": "1"}


@plugin.asr
def transcribe(audio: bytes, filename: str, payload: dict) -> dict:
    cfg = payload.get("config") or {}
    if not cfg.get("api_key"):
        raise PluginError(401, "UNAUTHORIZED", "missing api_key")
    lang = payload.get("language") or "zh"
    return {
        "text": f"echo-python transcribed {len(audio)} bytes from {filename}",
        "language": lang,
        "duration_ms": (payload.get("audio_info") or {}).get("duration_ms", 0),
        "segments": [{"start_ms": 0, "end_ms": 500, "text": f"echo-python transcribed {len(audio)} bytes"}],
    }


if __name__ == "__main__":
    plugin.run()
