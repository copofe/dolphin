export interface AudioBlobMeta {
  formatLabel: string;
  codecLabel?: string;
  sampleRate?: number;
  channels?: number;
  bitsPerSample?: number;
  sizeBytes: number;
  extension: string;
  estimatedDuration?: number;
}

export function formatTimecode(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "00:00";
  const total = Math.floor(seconds);
  const hours = Math.floor(total / 3600);
  const mins = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  const mm = String(mins).padStart(2, "0");
  const ss = String(secs).padStart(2, "0");
  return hours > 0 ? `${hours}:${mm}:${ss}` : `${mm}:${ss}`;
}

export function formatByteSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return "0 B";
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

export function formatSampleRate(rate: number): string {
  if (!Number.isFinite(rate) || rate <= 0) return "";
  if (rate >= 1000) {
    const khz = rate / 1000;
    return `${Number.isInteger(khz) ? khz : Number(khz.toFixed(1))} kHz`;
  }
  return `${rate} Hz`;
}

export function formatChannels(channels: number): string {
  if (channels === 1) return "Mono";
  if (channels === 2) return "Stereo";
  return `${channels} ch`;
}

export function inferAudioExtension(
  mimeType?: string,
  formatHint?: string,
): string {
  const hint = (formatHint ?? "").toLowerCase();
  if (hint === "mp3" || hint === "mpeg") return "mp3";
  if (hint === "ogg") return "ogg";
  if (hint === "opus") return "opus";
  if (hint === "flac") return "flac";
  if (hint === "webm") return "webm";
  if (hint === "wav" || hint === "pcm" || hint === "mulaw" || hint === "alaw") {
    return "wav";
  }

  const mime = (mimeType ?? "").toLowerCase();
  if (mime.includes("mpeg") || mime.includes("mp3")) return "mp3";
  if (mime.includes("opus")) return "opus";
  if (mime.includes("ogg")) return "ogg";
  if (mime.includes("flac")) return "flac";
  if (mime.includes("webm")) return "webm";
  if (mime.includes("aac") || mime.includes("mp4")) return "m4a";
  return "wav";
}

function labelFromMime(mimeType: string): string {
  const mime = mimeType.toLowerCase();
  if (mime.includes("mpeg") || mime.includes("mp3")) return "MP3";
  if (mime.includes("wav") || mime.includes("wave")) return "WAV";
  if (mime.includes("opus")) return "OPUS";
  if (mime.includes("ogg")) return "OGG";
  if (mime.includes("flac")) return "FLAC";
  if (mime.includes("webm")) return "WEBM";
  if (mime.includes("aac") || mime.includes("mp4")) return "AAC";
  return "AUDIO";
}

function wavCodecLabel(code: number): string | undefined {
  if (code === 1) return "PCM";
  if (code === 3) return "Float";
  if (code === 6) return "A-Law";
  if (code === 7) return "μ-Law";
  return undefined;
}

export async function inspectAudioBlob(blob: Blob): Promise<AudioBlobMeta> {
  const base: AudioBlobMeta = {
    formatLabel: labelFromMime(blob.type),
    sizeBytes: blob.size,
    extension: inferAudioExtension(blob.type),
  };

  if (blob.size < 44 || typeof blob.slice !== "function") {
    return base;
  }

  try {
    const header = await blob.slice(0, 44).arrayBuffer();
    if (header.byteLength < 44) return base;
    const bytes = new Uint8Array(header);
    const tag = (offset: number) =>
      String.fromCharCode(
        bytes[offset],
        bytes[offset + 1],
        bytes[offset + 2],
        bytes[offset + 3],
      );

    if (tag(0) === "RIFF" && tag(8) === "WAVE" && tag(12) === "fmt ") {
      const view = new DataView(header);
      const audioFormat = view.getUint16(20, true);
      const channels = view.getUint16(22, true);
      const sampleRate = view.getUint32(24, true);
      const byteRate = view.getUint32(28, true);
      const bitsPerSample = view.getUint16(34, true);
      const hasData = tag(36) === "data";
      const dataSize = hasData ? view.getUint32(40, true) : 0;
      const estimatedDuration =
        hasData && byteRate > 0 ? dataSize / byteRate : undefined;

      return {
        formatLabel: "WAV",
        codecLabel: wavCodecLabel(audioFormat),
        sampleRate: sampleRate > 0 ? sampleRate : undefined,
        channels: channels > 0 ? channels : undefined,
        bitsPerSample: bitsPerSample > 0 ? bitsPerSample : undefined,
        sizeBytes: blob.size,
        extension: "wav",
        estimatedDuration,
      };
    }
  } catch {
    // Fallback to MIME-based metadata if blob slice/read fails
  }

  return base;
}
