import type { AudioSpec, PlaygroundModel } from "./api";

export type TTSCallMode = "http_sync" | "http_stream" | "ws_stream" | "ws_duplex";

export type PartialAudioSpec = {
  formats?: string[];
  sample_rates?: number[];
  channels?: number[];
  default?: { format?: string; sample_rate?: number; channels?: number };
  format_rules?: AudioSpec["format_rules"];
};

export function callModeToLogical(m: TTSCallMode): "sync" | "stream" | "duplex" {
  if (m === "http_sync") return "sync";
  if (m === "ws_duplex") return "duplex";
  return "stream";
}

export function allowedFormatsForMode(
  audio: PartialAudioSpec | undefined,
  logicalMode: string,
): string[] {
  const all = audio?.formats && audio.formats.length > 0 ? audio.formats : ["mp3", "wav", "pcm"];
  const rules = audio?.format_rules;
  if (!rules) return all;
  const filtered = all.filter((f) => {
    const r = rules[f];
    if (!r?.modes || r.modes.length === 0) return true;
    return r.modes.includes(logicalMode);
  });
  return filtered.length > 0 ? filtered : all;
}

export function allowedRatesForFormat(audio: PartialAudioSpec | undefined, fmt: string): number[] {
  const rule = audio?.format_rules?.[fmt];
  if (rule?.sample_rates && rule.sample_rates.length > 0) return rule.sample_rates;
  if (audio?.sample_rates && audio.sample_rates.length > 0) return audio.sample_rates;
  if (audio?.default?.sample_rate) return [audio.default.sample_rate];
  return [];
}

export function defaultRateForFormat(
  audio: PartialAudioSpec | undefined,
  fmt: string,
): number | undefined {
  const rates = allowedRatesForFormat(audio, fmt);
  const rule = audio?.format_rules?.[fmt];
  if (
    rule?.default_sample_rate &&
    (rates.length === 0 || rates.includes(rule.default_sample_rate))
  ) {
    return rule.default_sample_rate;
  }
  if (
    audio?.default?.sample_rate &&
    (rates.length === 0 || rates.includes(audio.default.sample_rate))
  ) {
    return audio.default.sample_rate;
  }
  return rates[0];
}

export function resolveAudioForMode(
  spec: PartialAudioSpec | undefined,
  mode: string,
  preferredFormat?: string,
  preferredRate?: number,
  preferredChannels?: number,
): Record<string, unknown> {
  const hasFormats = Boolean(spec?.formats && spec.formats.length > 0);
  const effectiveFmts = hasFormats ? allowedFormatsForMode(spec, mode) : [];
  let fmt = preferredFormat || spec?.default?.format || effectiveFmts[0] || "mp3";
  if (effectiveFmts.length > 0 && !effectiveFmts.includes(fmt)) {
    fmt =
      spec?.default?.format && effectiveFmts.includes(spec.default.format)
        ? spec.default.format
        : effectiveFmts[0];
  }
  const rule = spec?.format_rules?.[fmt];
  const allowedRates =
    rule?.sample_rates && rule.sample_rates.length > 0 ? rule.sample_rates : spec?.sample_rates || [];
  let rate = preferredRate;
  if (allowedRates.length > 0 && (!rate || !allowedRates.includes(rate))) {
    rate = defaultRateForFormat(spec, fmt);
  }
  const allowedCh =
    rule?.channels && rule.channels.length > 0 ? rule.channels : spec?.channels || [];
  let channels = preferredChannels;
  if (allowedCh.length > 0 && (!channels || !allowedCh.includes(channels))) {
    channels =
      spec?.default?.channels && allowedCh.includes(spec.default.channels)
        ? spec.default.channels
        : allowedCh[0];
  }
  const out: Record<string, unknown> = { format: fmt };
  if (rate) out.sample_rate = rate;
  if (channels) out.channels = channels;
  return out;
}

export function base64ToArrayBuffer(b64: string): ArrayBuffer {
  const bin = atob(b64);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) {
    bytes[i] = bin.charCodeAt(i);
  }
  return bytes.buffer;
}

export function playableFormatExt(rawFmt: string): string {
  return ["pcm", "alaw", "mulaw"].includes(rawFmt) ? "wav" : rawFmt;
}

export function wrapExtraForModel(
  model: PlaygroundModel | undefined,
  extra: Record<string, unknown>,
): Record<string, unknown> | undefined {
  if (Object.keys(extra).length === 0) return undefined;
  if (model?.is_route) {
    const driverKey = model.extra_driver || model.targets?.[0]?.driver;
    if (driverKey) {
      return { [driverKey]: extra };
    }
  }
  return extra;
}
