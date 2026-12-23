import { describe, expect, it } from "vitest";
import {
  generateASRCode,
  generateTTSCode,
  generateVoiceCloneCode,
  generateVoiceDesignCode,
  toPythonLiteral,
} from "./codegen";
import { ENV_KEY_SENTINEL, maskApiKey } from "./testKeyStorage";
import { resolveEffectiveExtraSpecs } from "../components/SchemaForm";

describe("codegen (Style A unified protocol)", () => {
  it("formats Python literals with True/False/None instead of JS booleans", () => {
    const py = toPythonLiteral({ flag: true, off: false, empty: null, n: 0 });
    expect(py).toContain('"flag": True');
    expect(py).toContain('"off": False');
    expect(py).toContain('"empty": None');
    expect(py).toContain('"n": 0');
    expect(py).not.toContain("true");
    expect(py).not.toContain("false");
    expect(py).not.toContain("null");
  });

  it("generates TTS Python/TS/curl/WS snippets with audio & extra params", () => {
    const out = generateTTSCode({
      model: "minimax/speech-2.8-hd",
      voice: "male-qn-qingse",
      input: "你好世界",
      mode: "stream",
      modes: ["sync", "stream", "duplex"],
      format: "mp3",
      sampleRate: 32000,
      speed: 1.2,
      extra: { emotion: "happy", pitch: 2, empty: "" },
    });

    expect(out.python).toContain('"model": "minimax/speech-2.8-hd"');
    expect(out.python).toContain('"voice": "male-qn-qingse"');
    expect(out.python).toContain('"emotion": "happy"');
    expect(out.python).not.toContain('"empty"');
    expect(out.curl).toContain("/audio/speech");
    expect(out.ws).toContain("/audio/speech/stream");
  });

  it("generates sync JSON TTS code for voicedesign model", () => {
    const out = generateTTSCode({
      model: "mimo/mimo-v2.5-tts-voicedesign",
      input: "你好",
      mode: "sync",
      modes: ["sync"],
      encoding: "json",
      format: "wav",
      instructions: "温柔女声",
    });
    expect(out.python).toContain("base64.b64decode");
    expect(out.ts).toContain('Buffer.from(data.audio, "base64")');
    expect(out.ws).toContain("仅声明支持 sync");
  });

  it("generates ASR snippets for multipart upload and realtime WS", () => {
    const out = generateASRCode({
      model: "openai/gpt-transcribe",
      modes: ["file", "realtime"],
      language: "zh",
      timestamps: "word",
      diarize: true,
    });
    expect(out.python).toContain('"model": "openai/gpt-transcribe"');
    expect(out.python).toContain('"timestamps": "word"');
    expect(out.curl).toContain("-F 'language=zh'");
    expect(out.curl).toContain("-F 'diarize=true'");
    expect(out.ws).toContain("/audio/transcriptions/stream");
  });

  it("generates voice clone and voice design code snippets", () => {
    const cloneFile = generateVoiceCloneCode({
      model: "minimax/speech-2.8-hd",
      inputMode: "file",
      filename: "ref.wav",
      name: "品牌客服",
      previewText: "你好",
    });
    expect(cloneFile.python).toContain("/audio/voices/clone");
    expect(cloneFile.python).toContain("ref.wav");
    expect(cloneFile.curl).toContain('-F "file=@ref.wav"');

    const cloneUrl = generateVoiceCloneCode({
      model: "aliyun/cosyvoice-v3-flash",
      inputMode: "url",
      audioUrl: "https://example.com/a.wav",
    });
    expect(cloneUrl.ts).toContain("https://example.com/a.wav");
    expect(cloneUrl.curl).toContain("Content-Type: application/json");

    const design = generateVoiceDesignCode({
      model: "minimax/speech-2.8-hd",
      prompt: "温柔女声",
      previewText: "欢迎收听",
      voiceId: "my_custom_01",
    });
    expect(design.python).toContain("/audio/voices/design");
    expect(design.python).toContain("my_custom_01");
    expect(design.python).toContain("/audio/speech");
    expect(design.ts).toContain("my_custom_01");
  });

  it("injects real/env API keys and strips default voice/speed while keeping explicit extra", () => {
    const out = generateTTSCode({
      model: "minimax/speech-2.8-hd",
      apiKey: "sk-dolphin-live-1234567890",
      voice: "male-qn-qingse",
      defaultVoice: "male-qn-qingse",
      speed: 1.0,
      defaultSpeed: 1.0,
      extra: { emotion: "happy", pitch: 2 },
    });
    expect(out.python).toContain("Bearer sk-dolphin-live-1234567890");
    expect(out.python).not.toContain('"voice"');
    expect(out.python).not.toContain('"speed"');
    expect(out.python).toContain('"emotion": "happy"');
    expect(out.python).toContain('"pitch": 2');

    const envOut = generateASRCode({
      model: "openai/gpt-transcribe",
      apiKey: ENV_KEY_SENTINEL,
      modes: ["file", "realtime"],
    });
    expect(envOut.python).toContain("os.environ['DOLPHIN_API_KEY']");
    expect(envOut.curl).toContain("${DOLPHIN_API_KEY}");
    expect(envOut.ws).toContain("process.env.DOLPHIN_API_KEY");
    expect(maskApiKey("sk-dolphin-1234567890abcd")).toBe("sk-dolphin-123••••abcd");
  });
});

describe("resolveEffectiveExtraSpecs", () => {
  it("merges voice param_overrides on top of model extra_params", () => {
    const merged = resolveEffectiveExtraSpecs(
      {
        emotion: { type: "string", enum: ["neutral", "happy"] },
        pitch: { type: "integer", min: -12, max: 12 },
      },
      {
        extra_params: {
          emotion: { type: "string", enum: ["neutral", "happy", "whisper"] },
        },
      },
    );
    expect(merged.emotion.enum).toEqual(["neutral", "happy", "whisper"]);
    expect(merged.pitch.max).toBe(12);
  });
});
