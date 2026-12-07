import { describe, expect, it } from "vitest";
import { generateASRCode, generateTTSCode } from "./codegen";
import { resolveEffectiveExtraSpecs } from "../components/SchemaForm";

describe("codegen", () => {
  it("generates OpenAI Python/TS/curl/WS snippets with extra params", () => {
    const out = generateTTSCode({
      model: "minimax/speech-2.8-hd",
      voice: "male-qn-qingse",
      input: "你好世界",
      format: "mp3",
      speed: 1.2,
      extra: { emotion: "happy", pitch: 2, empty: "" },
    });

    expect(out.python).toContain('model="minimax/speech-2.8-hd"');
    expect(out.python).toContain('voice="male-qn-qingse"');
    expect(out.python).toContain('"emotion": "happy"');
    expect(out.python).not.toContain('"empty"');
    expect(out.curl).toContain("/audio/speech");
    expect(out.ws).toContain("/audio/speech/stream");
  });

  it("generates ASR snippets for multipart upload", () => {
    const out = generateASRCode({
      model: "openai/whisper-1",
      language: "zh",
      responseFormat: "srt",
    });
    expect(out.python).toContain('model="openai/whisper-1"');
    expect(out.python).toContain('response_format="srt"');
    expect(out.curl).toContain('-F "language=zh"');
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
