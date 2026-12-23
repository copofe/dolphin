import type { CustomVoice, ModelSpecOverride } from "../../lib/api";

export interface ModelPreset {
  id: string;
  label: string;
  description: string;
  operation: "tts" | "asr";
  suggestedModelId?: string;
  suggestedName?: string;
  spec: ModelSpecOverride;
  voicePolicy?: "all" | "selected";
  sampleVoices?: CustomVoice[];
}

export const TTS_AUDIO_FORMATS = ["mp3", "wav", "pcm", "opus", "flac", "aac"] as const;
export const ASR_AUDIO_FORMATS = ["wav", "mp3", "m4a", "opus", "flac", "ogg", "webm"] as const;
export const COMMON_SAMPLE_RATES = [8000, 16000, 22050, 24000, 44100, 48000] as const;

export const MODEL_PRESETS: ModelPreset[] = [
  {
    id: "generic-tts",
    label: "通用 OpenAI 兼容 TTS（宽松透传）",
    description: "不限制采样率，允许未知私有参数与任意音色 ID，适合任意自建或中转 TTS 服务。",
    operation: "tts",
    voicePolicy: "all",
    spec: {
      modes: ["sync", "stream"],
      input_formats: ["text"],
      audio: {
        formats: ["mp3", "wav", "pcm", "opus", "flac", "aac"],
        sample_rates: [],
        default: { format: "mp3", sample_rate: 24000, channels: 1 },
      },
      params: {
        speed: { type: "number", label: "语速", min: 0.25, max: 4.0, default: 1.0 },
      },
      extra_params: {},
      allow_unknown_extra: true,
    },
  },
  {
    id: "kokoro-tts",
    label: "Kokoro-FastAPI 预设",
    description: "预填 Kokoro 常见音频格式、语速范围与示例音色，填完后可自由调整。",
    operation: "tts",
    suggestedModelId: "kokoro",
    suggestedName: "Kokoro TTS",
    voicePolicy: "all",
    spec: {
      modes: ["sync", "stream"],
      input_formats: ["text"],
      audio: {
        formats: ["wav", "mp3", "pcm", "opus", "flac"],
        sample_rates: [],
        default: { format: "wav", sample_rate: 24000, channels: 1 },
      },
      params: {
        speed: { type: "number", label: "语速", min: 0.25, max: 4.0, default: 1.0 },
      },
      extra_params: {
        lang_code: { type: "string", label: "语言代码", placeholder: "a / z / j" },
      },
      allow_unknown_extra: true,
    },
    sampleVoices: [
      { id: "af_heart", name: "Heart（美式女声）", languages: ["en"], category: "system" },
      { id: "af_bella", name: "Bella（温柔女声）", languages: ["en"], category: "system" },
      { id: "am_adam", name: "Adam（美式男声）", languages: ["en"], category: "system" },
      { id: "zf_xiaobei", name: "小北（中文女声）", languages: ["zh"], category: "system" },
      { id: "zm_yunxi", name: "云希（中文男声）", languages: ["zh"], category: "system" },
    ],
  },
  {
    id: "openai-relay-tts",
    label: "OpenAI TTS 中转预设（含风格指令）",
    description: "开启 speed 与 instructions（风格指令），适合 gpt-4o-mini-tts 或兼容中转。",
    operation: "tts",
    suggestedModelId: "gpt-4o-mini-tts",
    suggestedName: "GPT-4o Mini TTS",
    voicePolicy: "all",
    spec: {
      modes: ["sync", "stream"],
      input_formats: ["text"],
      audio: {
        formats: ["mp3", "opus", "aac", "flac", "wav", "pcm"],
        sample_rates: [],
        default: { format: "mp3", sample_rate: 24000, channels: 1 },
      },
      params: {
        speed: { type: "number", label: "语速", min: 0.25, max: 4.0, default: 1.0 },
        instructions: { type: "string", label: "风格指令", placeholder: "Speak in a calm, warm tone." },
      },
      extra_params: {},
      allow_unknown_extra: true,
    },
  },
  {
    id: "generic-asr",
    label: "通用 OpenAI 兼容 ASR（宽松透传）",
    description: "支持文件转写、识别语言、提示词与时间戳粒度，允许透传未知扩展参数。",
    operation: "asr",
    spec: {
      modes: ["file"],
      audio: {
        formats: ["wav", "mp3", "m4a", "opus", "flac", "ogg", "webm"],
        sample_rates: [],
        default: { format: "wav", sample_rate: 16000, channels: 1 },
      },
      params: {
        language: { type: "string", label: "识别语言", placeholder: "zh / en" },
        prompt: { type: "string", label: "提示词", placeholder: "专有名词或上下文" },
        timestamps: { type: "string", label: "时间戳粒度", enum: ["none", "segment", "word"], default: "none" },
      },
      extra_params: {},
      allow_unknown_extra: true,
    },
  },
  {
    id: "faster-whisper-asr",
    label: "Faster-Whisper / Speaches 预设",
    description: "预填 Whisper 常用识别参数与温度/VAD 扩展参数。",
    operation: "asr",
    suggestedModelId: "Systran/faster-whisper-large-v3",
    suggestedName: "Faster-Whisper Large v3",
    spec: {
      modes: ["file"],
      audio: {
        formats: ["wav", "mp3", "m4a", "opus", "flac", "ogg", "webm"],
        sample_rates: [],
        default: { format: "wav", sample_rate: 16000, channels: 1 },
      },
      params: {
        language: { type: "string", label: "识别语言", placeholder: "zh / en" },
        prompt: { type: "string", label: "提示词", placeholder: "专有名词或上下文" },
        timestamps: { type: "string", label: "时间戳粒度", enum: ["none", "segment", "word"], default: "none" },
      },
      extra_params: {
        temperature: { type: "number", label: "采样温度", min: 0, max: 1, default: 0 },
        vad_filter: { type: "boolean", label: "VAD 静音过滤", default: false },
      },
      allow_unknown_extra: true,
    },
  },
];

export function defaultSpecForOperation(op: "tts" | "asr"): ModelSpecOverride {
  const preset = MODEL_PRESETS.find((p) => p.id === (op === "tts" ? "generic-tts" : "generic-asr"))!;
  return JSON.parse(JSON.stringify(preset.spec)) as ModelSpecOverride;
}
