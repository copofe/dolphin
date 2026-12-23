import { createSignal } from "solid-js";
import type { AgentOrbPreset } from "../../ui";

const ORB_PRESETS: AgentOrbPreset[] = ["bloom", "nova", "flare", "silk", "jade", "void"];

export function voiceOrbPreset(seed: string): AgentOrbPreset {
  let hash = 0;
  for (let i = 0; i < seed.length; i++) {
    hash = (hash * 31 + seed.charCodeAt(i)) >>> 0;
  }
  return ORB_PRESETS[hash % ORB_PRESETS.length];
}

const MAX_PREVIEW_BLOBS = 30;
const [activeModelId, setActiveModelId] = createSignal("");
const [activeVoiceId, setActiveVoiceId] = createSignal("");
const [sessionPreviewBlobs, setSessionPreviewBlobs] = createSignal<Record<string, Blob>>({});

export const workbenchState = {
  activeModelId,
  activeVoiceId,
  sessionPreviewBlobs,
  setActiveSelection(modelId: string, voiceId: string) {
    setActiveModelId(modelId);
    setActiveVoiceId(voiceId);
  },
  rememberPreviewBlob(modelId: string, voiceId: string, blob: Blob) {
    if (!modelId || !voiceId) return;
    const key = `${modelId}::${voiceId}`;
    setSessionPreviewBlobs((prev) => {
      const next: Record<string, Blob> = {};
      for (const [k, v] of Object.entries(prev)) {
        if (k !== key) next[k] = v;
      }
      next[key] = blob;
      const keys = Object.keys(next);
      while (keys.length > MAX_PREVIEW_BLOBS) {
        const oldest = keys.shift();
        if (oldest) delete next[oldest];
      }
      return next;
    });
  },
};
