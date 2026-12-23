import { describe, expect, it } from "vitest";
import { hasPauseTokens, parseSpeechParts, serializeSpeechInput } from "./ssmlPause";

describe("ssmlPause helpers", () => {
  it("parses pause tokens into text and pause chips", () => {
    expect(hasPauseTokens("你好，世界")).toBe(false);
    expect(hasPauseTokens("清晨六点。[400ms] 微风吹过街角。")).toBe(true);
    expect(parseSpeechParts("前句[400ms]中句[1.5s]后句")).toEqual([
      { type: "text", value: "前句" },
      { type: "pause", label: "[400ms]", duration: "400ms" },
      { type: "text", value: "中句" },
      { type: "pause", label: "[1.5s]", duration: "1.5s" },
      { type: "text", value: "后句" },
    ]);
  });

  it("serializes pause chips to standard SSML when model supports SSML", () => {
    expect(serializeSpeechInput("你好 & 世界[400ms]开始", "text", true)).toEqual({
      input: '<speak>你好 &amp; 世界<break time="400ms"/>开始</speak>',
      inputFormat: "ssml",
    });

    expect(serializeSpeechInput("纯文本无停顿", "text", true)).toEqual({
      input: "纯文本无停顿",
      inputFormat: "text",
    });
  });

  it("expands shorthand in explicit SSML mode and strips chips when SSML is unsupported", () => {
    expect(serializeSpeechInput("<speak>测试[600ms]结束</speak>", "ssml", true)).toEqual({
      input: '<speak>测试<break time="600ms"/>结束</speak>',
      inputFormat: "ssml",
    });

    expect(serializeSpeechInput("清晨六点。[400ms] 微风吹过", "text", false)).toEqual({
      input: "清晨六点。 微风吹过",
      inputFormat: "text",
    });
  });
});
