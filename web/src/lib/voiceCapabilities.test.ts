import { describe, expect, it } from "vitest";
import {
  isAssetCloneModel,
  isAssetDesignModel,
  isAssetVoiceModel,
  isInlineCloneModel,
  isInlineDesignModel,
  isInlineVoiceModel,
  modelHasVoiceList,
  supportsPresetVoices,
  voiceCloneAccept,
  voiceCloneFormatHint,
  voiceCloneMaxBytes,
} from "./voiceCapabilities";

describe("voiceCapabilities", () => {
  it("treats standard TTS models without voice_capabilities as preset-enabled with voice list", () => {
    expect(supportsPresetVoices(undefined)).toBe(true);
    expect(modelHasVoiceList({ operation: "tts" })).toBe(true);
    expect(modelHasVoiceList({ type: "asr" })).toBe(false);
  });

  it("identifies stateless inline clone/design models (e.g. MiMo) as having no voice list", () => {
    const inlineClone = { preset: false, clone: "inline" as const };
    const inlineDesign = { preset: false, design: "inline" as const };
    expect(supportsPresetVoices(inlineClone)).toBe(false);
    expect(isInlineCloneModel(inlineClone)).toBe(true);
    expect(isInlineDesignModel(inlineDesign)).toBe(true);
    expect(isInlineVoiceModel(inlineClone)).toBe(true);
    expect(isAssetVoiceModel(inlineClone)).toBe(false);
    expect(modelHasVoiceList({ operation: "tts", voice_capabilities: inlineClone })).toBe(false);
    expect(modelHasVoiceList({ operation: "tts", voice_capabilities: inlineDesign })).toBe(false);
  });

  it("identifies asset-backed clone/design models as having a voice list even if preset=false", () => {
    const assetClone = { preset: false, clone: "asset" as const };
    const assetDesign = { preset: false, design: "asset" as const };
    expect(isAssetCloneModel(assetClone)).toBe(true);
    expect(isAssetDesignModel(assetDesign)).toBe(true);
    expect(modelHasVoiceList({ operation: "tts", voice_capabilities: assetClone })).toBe(true);
    expect(modelHasVoiceList({ operation: "tts", voice_capabilities: assetDesign })).toBe(true);
  });

  it("formats clone limits and accept strings cleanly", () => {
    const vc = { clone_formats: ["wav", ".mp3"], max_clone_bytes: 10 * 1024 * 1024 };
    expect(voiceCloneMaxBytes(vc)).toBe(10 * 1024 * 1024);
    expect(voiceCloneAccept(vc)).toBe(".wav,.mp3,audio/*");
    expect(voiceCloneFormatHint(vc)).toBe("支持 WAV / MP3 · 上限 10 MB");
  });
});
