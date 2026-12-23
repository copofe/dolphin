import type { VoiceCapabilities } from "./api";

export const DEFAULT_MAX_CLONE_BYTES = 20 * 1024 * 1024;

export function supportsPresetVoices(vc?: VoiceCapabilities): boolean {
  return vc?.preset !== false;
}

export function isAssetCloneModel(vc?: VoiceCapabilities): boolean {
  return vc?.clone === "asset";
}

export function isAssetDesignModel(vc?: VoiceCapabilities): boolean {
  return vc?.design === "asset";
}

export function isAssetVoiceModel(vc?: VoiceCapabilities): boolean {
  return isAssetCloneModel(vc) || isAssetDesignModel(vc);
}

export function isInlineCloneModel(vc?: VoiceCapabilities): boolean {
  return vc?.clone === "inline";
}

export function isInlineDesignModel(vc?: VoiceCapabilities): boolean {
  return vc?.design === "inline";
}

export function isInlineVoiceModel(vc?: VoiceCapabilities): boolean {
  return isInlineCloneModel(vc) || isInlineDesignModel(vc);
}

/**
 * Whether a model exposes a persisted voice catalog (preset voices and/or
 * asset-backed cloned/designed/external voices). Stateless inline-only models
 * (e.g. MiMo inline clone/design where preset=false) return false.
 */
export function modelHasVoiceList(model: {
  operation?: string;
  type?: string;
  voice_capabilities?: VoiceCapabilities;
}): boolean {
  const kind = model.operation ?? model.type;
  if (kind !== "tts") return false;
  return supportsPresetVoices(model.voice_capabilities) || isAssetVoiceModel(model.voice_capabilities);
}

export function voiceCloneMaxBytes(
  vc?: VoiceCapabilities,
  fallback = DEFAULT_MAX_CLONE_BYTES,
): number {
  return vc?.max_clone_bytes && vc.max_clone_bytes > 0 ? vc.max_clone_bytes : fallback;
}

export function voiceCloneAccept(vc?: VoiceCapabilities): string {
  const fmts = vc?.clone_formats;
  if (!fmts || fmts.length === 0) return "audio/*,.wav,.mp3,.m4a,.ogg,.flac";
  return fmts.map((f) => `.${f.replace(/^\./, "")}`).join(",") + ",audio/*";
}

export function voiceCloneFormatHint(
  vc?: VoiceCapabilities,
  fallbackFormats: string[] = ["WAV", "MP3", "M4A", "FLAC"],
): string {
  const fmts = vc?.clone_formats?.length ? vc.clone_formats : fallbackFormats;
  const list = fmts.map((s) => s.replace(/^\./, "").toUpperCase());
  const maxMb = Math.round(voiceCloneMaxBytes(vc) / (1024 * 1024));
  return `支持 ${list.join(" / ")} · 上限 ${maxMb} MB`;
}
