import { describe, expect, it } from "vitest";
import {
  allowedFormatsForMode,
  allowedRatesForFormat,
  callModeToLogical,
  defaultRateForFormat,
  playableFormatExt,
} from "./audioOptions";

const audio = {
  formats: ["mp3", "pcm"],
  default: { format: "mp3", sample_rate: 24000, channels: 1 },
  sample_rates: [16000, 24000],
  format_rules: {
    mp3: { modes: ["sync", "stream"] },
    pcm: { modes: ["stream", "duplex"], sample_rates: [8000, 16000], default_sample_rate: 16000 },
  },
};

describe("playground audio settings", () => {
  it("applies transport-independent mode restrictions", () => {
    expect(allowedFormatsForMode(audio, callModeToLogical("http_sync"))).toEqual(["mp3"]);
    expect(allowedFormatsForMode(audio, callModeToLogical("ws_duplex"))).toEqual(["pcm"]);
    expect(callModeToLogical("ws_stream")).toBe(callModeToLogical("http_stream"));
  });

  it("prefers per-format rates over model defaults", () => {
    expect(allowedRatesForFormat(audio, "pcm")).toEqual([8000, 16000]);
    expect(defaultRateForFormat(audio, "pcm")).toBe(16000);
    expect(defaultRateForFormat(audio, "mp3")).toBe(24000);
  });

  it("uses an available sample rate when both defaults are unsupported", () => {
    const format_rules = { pcm: { sample_rates: [8000], default_sample_rate: 44100 } };
    expect(defaultRateForFormat({ ...audio, format_rules }, "pcm")).toBe(8000);
  });

  it("uses WAV extensions only for wrapped streams", () => {
    expect(["pcm", "alaw", "mulaw", "mp3"].map(playableFormatExt)).toEqual([
      "wav",
      "wav",
      "wav",
      "mp3",
    ]);
  });
});
