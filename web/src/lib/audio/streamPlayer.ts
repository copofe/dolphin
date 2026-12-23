// Progressive real-time audio player for streaming TTS:
// - PCM (16-bit LE) / G.711 (alaw, mulaw) / WAV (streaming RIFF header + PCM body) via Web Audio API
// - MP3 via MediaSource / ManagedMediaSource (MSE)
// Gracefully reports `canPlayLive = false` when the browser/codec does not support live streaming.

export function decodeMuLawSample(uVal: number): number {
  const u = (~uVal) & 0xff;
  const sign = u & 0x80;
  const exponent = (u >> 4) & 0x07;
  const mantissa = u & 0x0f;
  let sample = ((mantissa << 3) + 0x84) << exponent;
  sample -= 0x84;
  return (sign ? -sample : sample) / 32768;
}

export function decodeALawSample(aVal: number): number {
  const a = aVal ^ 0x55;
  let t = (a & 0x0f) << 4;
  const seg = (a & 0x70) >> 4;
  if (seg === 0) t += 8;
  else if (seg === 1) t += 0x108;
  else t = (t + 0x108) << (seg - 1);
  return ((a & 0x80) !== 0 ? t : -t) / 32768;
}

export interface ParsedWavStreamHeader {
  audioFormat: number; // 1 = PCM, 6 = ALAW, 7 = MULAW
  channels: number;
  sampleRate: number;
  bitsPerSample: number;
  dataOffset: number;
}

// Parses a streaming RIFF/WAVE header once enough initial bytes have arrived.
// Returns null if more bytes are needed; returns { dataOffset: 0, ... } if not a RIFF header.
export function parseWavStreamHeader(bytes: Uint8Array): ParsedWavStreamHeader | null {
  if (bytes.byteLength < 12) return null;
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const riff =
    bytes[0] === 0x52 && bytes[1] === 0x49 && bytes[2] === 0x46 && bytes[3] === 0x46;
  const wave =
    bytes[8] === 0x57 && bytes[9] === 0x41 && bytes[10] === 0x56 && bytes[11] === 0x45;
  if (!riff || !wave) {
    return { audioFormat: 1, channels: 1, sampleRate: 24000, bitsPerSample: 16, dataOffset: 0 };
  }

  let offset = 12;
  let audioFormat = 1;
  let channels = 1;
  let sampleRate = 24000;
  let bitsPerSample = 16;

  while (offset + 8 <= bytes.byteLength) {
    const id = String.fromCharCode(
      bytes[offset],
      bytes[offset + 1],
      bytes[offset + 2],
      bytes[offset + 3],
    );
    const chunkSize = view.getUint32(offset + 4, true);
    if (id === "fmt ") {
      if (offset + 8 + Math.min(chunkSize, 16) > bytes.byteLength) return null;
      audioFormat = view.getUint16(offset + 8, true);
      channels = view.getUint16(offset + 10, true) || 1;
      sampleRate = view.getUint32(offset + 12, true) || 24000;
      bitsPerSample = view.getUint16(offset + 22, true) || 16;
    } else if (id === "data") {
      return {
        audioFormat,
        channels,
        sampleRate,
        bitsPerSample,
        dataOffset: offset + 8,
      };
    }
    const next = offset + 8 + chunkSize + (chunkSize % 2);
    if (next > bytes.byteLength) return null;
    offset = next;
  }
  return null;
}

function getMediaSourceCtor(): typeof MediaSource | null {
  if (typeof window === "undefined") return null;
  const w = window as unknown as {
    MediaSource?: typeof MediaSource;
    ManagedMediaSource?: typeof MediaSource;
  };
  return w.MediaSource ?? w.ManagedMediaSource ?? null;
}

export function formatFromContentType(contentType: string, fallback: string): string {
  const ct = (contentType || "").toLowerCase();
  if (ct.includes("audio/mpeg") || ct.includes("audio/mp3")) return "mp3";
  if (ct.includes("audio/wav") || ct.includes("audio/x-wav") || ct.includes("audio/wave")) {
    return "wav";
  }
  if (ct.includes("audio/pcm") || ct.includes("audio/l16")) return "pcm";
  if (ct.includes("audio/ogg") || ct.includes("opus")) return "opus";
  if (ct.includes("audio/flac")) return "flac";
  if (ct.includes("audio/aac")) return "aac";
  return (fallback || "mp3").toLowerCase();
}

export interface LivePlaybackSource {
  readonly isPlaying: boolean;
  getPlaybackPosition(): { currentTime: number; duration: number };
  setPlaybackRate(rate: number): void;
  stop(): void;
  subscribe(listener: (playing: boolean) => void): () => void;
}

export class LiveStreamPlayer implements LivePlaybackSource {
  private format: string;
  private sampleRate: number;
  private channels: number;
  private onStateChange?: (playing: boolean) => void;
  private listeners = new Set<(playing: boolean) => void>();

  // Web Audio path (PCM / WAV / ALAW / MULAW)
  private audioCtx: AudioContext | null = null;
  private startCtxTime: number | null = null;
  private scheduledDuration = 0;
  private nextTime = 0;
  private activeSources = new Set<AudioBufferSourceNode>();
  private pcmRemainder: Uint8Array = new Uint8Array(0);
  private wavHeaderBuf: Uint8Array = new Uint8Array(0);
  private wavHeaderParsed = false;
  private wavCodec: "pcm" | "alaw" | "mulaw" = "pcm";

  // MediaSource path (MP3)
  private mediaSource: MediaSource | null = null;
  private sourceBuffer: SourceBuffer | null = null;
  private audioEl: HTMLAudioElement | null = null;
  private objectUrl: string | null = null;
  private queue: Uint8Array[] = [];

  private mode: "none" | "webaudio" | "mse" = "none";
  private initialized = false;
  private ended = false;
  private closed = false;
  private playing = false;

  constructor(
    format: string,
    sampleRate: number,
    channels = 1,
    onStateChange?: (playing: boolean) => void,
  ) {
    this.format = (format || "mp3").toLowerCase();
    this.sampleRate = sampleRate || 24000;
    this.channels = channels || 1;
    this.onStateChange = onStateChange;
    // Eagerly unlock Web Audio / MediaSource inside user click gesture so autoplay is never blocked.
    this.setupBackend();
  }

  get canPlayLive(): boolean {
    return this.mode !== "none";
  }

  get isPlaying(): boolean {
    return this.playing;
  }

  subscribe(listener: (playing: boolean) => void): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  getPlaybackPosition(): { currentTime: number; duration: number } {
    if (this.mode === "mse" && this.audioEl) {
      const ct = Number.isFinite(this.audioEl.currentTime) ? this.audioEl.currentTime : 0;
      let dur = Number.isFinite(this.audioEl.duration) ? this.audioEl.duration : 0;
      if ((!dur || !Number.isFinite(dur)) && this.audioEl.buffered.length > 0) {
        dur = this.audioEl.buffered.end(this.audioEl.buffered.length - 1);
      }
      return { currentTime: ct, duration: Math.max(ct, dur) };
    }
    if (this.mode === "webaudio" && this.audioCtx && this.startCtxTime !== null) {
      const ct = Math.max(0, this.audioCtx.currentTime - this.startCtxTime);
      const dur = Math.max(ct, this.scheduledDuration);
      return { currentTime: Math.min(ct, dur), duration: dur };
    }
    return { currentTime: 0, duration: 0 };
  }

  setPlaybackRate(rate: number) {
    if (this.audioEl && Number.isFinite(rate) && rate > 0) {
      this.audioEl.playbackRate = rate;
    }
  }

  private setPlaying(next: boolean) {
    if (this.playing === next) return;
    this.playing = next;
    this.onStateChange?.(next);
    for (const listener of [...this.listeners]) {
      listener(next);
    }
  }

  private isWebAudioFormat(fmt: string): boolean {
    return fmt === "pcm" || fmt === "wav" || fmt === "alaw" || fmt === "mulaw";
  }

  // Refine format/sampleRate once HTTP headers or WS `ready` frame arrives (before first audio chunk).
  configure(format: string, sampleRate?: number, channels?: number) {
    if (this.closed) return;
    const nextFmt = (format || this.format).toLowerCase();
    const nextRate = sampleRate || this.sampleRate;
    const nextCh = channels || this.channels;
    const needReinit =
      nextFmt !== this.format ||
      (this.isWebAudioFormat(nextFmt) && nextRate !== this.sampleRate);
    this.format = nextFmt;
    this.sampleRate = nextRate;
    this.channels = nextCh;
    if (needReinit && this.queue.length === 0 && this.activeSources.size === 0) {
      this.teardownBackend();
      this.setupBackend();
    }
  }

  private teardownBackend() {
    for (const src of this.activeSources) {
      try {
        src.stop();
      } catch {}
    }
    this.activeSources.clear();
    if (this.audioEl) {
      this.audioEl.pause();
      this.audioEl.src = "";
      this.audioEl = null;
    }
    if (this.objectUrl) {
      URL.revokeObjectURL(this.objectUrl);
      this.objectUrl = null;
    }
    this.mediaSource = null;
    this.sourceBuffer = null;
    if (this.audioCtx) {
      void this.audioCtx.close().catch(() => {});
      this.audioCtx = null;
    }
    this.mode = "none";
    this.initialized = false;
  }

  private setupBackend() {
    if (this.closed || this.initialized || typeof window === "undefined") return;
    this.initialized = true;

    if (this.isWebAudioFormat(this.format) && typeof AudioContext !== "undefined") {
      try {
        const ctx = new AudioContext({ sampleRate: this.sampleRate });
        if (ctx.state === "suspended") {
          void ctx.resume().catch(() => {});
        }
        this.audioCtx = ctx;
        this.nextTime = ctx.currentTime;
        this.mode = "webaudio";
        if (this.format === "alaw") this.wavCodec = "alaw";
        else if (this.format === "mulaw") this.wavCodec = "mulaw";
        else this.wavCodec = "pcm";
      } catch {
        this.audioCtx = null;
        this.mode = "none";
      }
      return;
    }

    const MS = getMediaSourceCtor();
    if (this.format === "mp3" && MS && MS.isTypeSupported("audio/mpeg")) {
      try {
        const ms = new MS();
        const url = URL.createObjectURL(ms);
        const audio = new Audio();
        audio.src = url;
        audio.onplaying = () => {
          if (!this.closed) this.setPlaying(true);
        };
        audio.onended = () => {
          if (!this.closed) this.setPlaying(false);
        };
        this.mediaSource = ms;
        this.objectUrl = url;
        this.audioEl = audio;
        this.mode = "mse";
        ms.addEventListener("sourceopen", () => {
          if (this.closed || ms.readyState !== "open") return;
          try {
            const sb = ms.addSourceBuffer("audio/mpeg");
            this.sourceBuffer = sb;
            sb.addEventListener("updateend", () => this.drainQueue());
            this.drainQueue();
          } catch {
            this.mode = "none";
          }
        });
        void audio.play().catch(() => {
          // autoplay policy fallback
        });
      } catch {
        this.mediaSource = null;
        this.mode = "none";
      }
    }
  }

  push(chunk: ArrayBuffer) {
    if (this.closed || chunk.byteLength === 0) return;

    if (this.mode === "webaudio" && this.audioCtx) {
      let incoming = new Uint8Array(chunk);

      // For WAV streams, strip the RIFF/WAVE header once and extract exact PCM format/rate/channels.
      if (this.format === "wav" && !this.wavHeaderParsed) {
        const combined = new Uint8Array(this.wavHeaderBuf.byteLength + incoming.byteLength);
        combined.set(this.wavHeaderBuf, 0);
        combined.set(incoming, this.wavHeaderBuf.byteLength);
        const parsed = parseWavStreamHeader(combined);
        if (!parsed) {
          this.wavHeaderBuf = combined;
          return;
        }
        this.wavHeaderParsed = true;
        this.wavHeaderBuf = new Uint8Array(0);
        this.channels = parsed.channels || this.channels;
        this.sampleRate = parsed.sampleRate || this.sampleRate;
        if (parsed.audioFormat === 6) this.wavCodec = "alaw";
        else if (parsed.audioFormat === 7) this.wavCodec = "mulaw";
        else this.wavCodec = "pcm";
        incoming = combined.subarray(parsed.dataOffset);
        if (incoming.byteLength === 0) return;
      }

      this.schedulePCMBytes(incoming);
      return;
    }

    if (this.mode === "mse" && this.mediaSource) {
      this.queue.push(new Uint8Array(chunk.slice(0)));
      this.drainQueue();
    }
  }

  private schedulePCMBytes(incoming: Uint8Array) {
    const ctx = this.audioCtx;
    if (!ctx || incoming.byteLength === 0) return;

    // Combine with any trailing unaligned byte(s) from the previous network chunk.
    let data: Uint8Array;
    if (this.pcmRemainder.byteLength > 0) {
      data = new Uint8Array(this.pcmRemainder.byteLength + incoming.byteLength);
      data.set(this.pcmRemainder, 0);
      data.set(incoming, this.pcmRemainder.byteLength);
    } else {
      data = incoming;
    }

    const bytesPerSample = this.wavCodec === "pcm" ? 2 : 1;
    const frameBytes = bytesPerSample * this.channels;
    const usableBytes = Math.floor(data.byteLength / frameBytes) * frameBytes;
    const remBytes = data.byteLength - usableBytes;
    this.pcmRemainder = remBytes > 0 ? data.slice(usableBytes) : new Uint8Array(0);
    if (usableBytes === 0) return;

    const frames = usableBytes / frameBytes;
    try {
      if (ctx.state === "suspended") {
        void ctx.resume().catch(() => {});
      }
      const buf = ctx.createBuffer(this.channels, frames, this.sampleRate);
      if (this.wavCodec === "pcm") {
        const view = new DataView(data.buffer, data.byteOffset, usableBytes);
        for (let ch = 0; ch < this.channels; ch++) {
          const out = buf.getChannelData(ch);
          for (let i = 0; i < frames; i++) {
            const byteIdx = (i * this.channels + ch) * 2;
            out[i] = view.getInt16(byteIdx, true) / 32768;
          }
        }
      } else {
        const decode = this.wavCodec === "alaw" ? decodeALawSample : decodeMuLawSample;
        for (let ch = 0; ch < this.channels; ch++) {
          const out = buf.getChannelData(ch);
          for (let i = 0; i < frames; i++) {
            out[i] = decode(data[i * this.channels + ch]);
          }
        }
      }

      const src = ctx.createBufferSource();
      src.buffer = buf;
      src.connect(ctx.destination);
      const startAt = Math.max(ctx.currentTime + 0.015, this.nextTime);
      if (this.startCtxTime === null) {
        this.startCtxTime = startAt;
      }
      this.scheduledDuration += buf.duration;
      this.activeSources.add(src);
      this.setPlaying(true);
      src.onended = () => {
        this.activeSources.delete(src);
        if (this.ended && this.activeSources.size === 0 && !this.closed) {
          this.setPlaying(false);
          if (this.audioCtx) {
            const c = this.audioCtx;
            this.audioCtx = null;
            void c.close().catch(() => {});
          }
        }
      };
      src.start(startAt);
      this.nextTime = startAt + buf.duration;
    } catch {
      // ignore Web Audio decode/schedule error
    }
  }

  private drainQueue() {
    const sb = this.sourceBuffer;
    const ms = this.mediaSource;
    if (!sb || !ms || sb.updating || this.closed) return;
    if (this.queue.length > 0) {
      const next = this.queue.shift()!;
      try {
        sb.appendBuffer(next as unknown as BufferSource);
        if (this.audioEl?.paused) {
          void this.audioEl.play().catch(() => {});
        }
      } catch {
        // ignore quota / append error
      }
      return;
    }
    if (this.ended && ms.readyState === "open") {
      try {
        ms.endOfStream();
      } catch {
        // ignore
      }
    }
  }

  finish() {
    this.ended = true;
    this.drainQueue();
    if (this.mode === "webaudio" && this.activeSources.size === 0) {
      this.setPlaying(false);
    }
  }

  stop() {
    this.closed = true;
    this.queue = [];
    this.pcmRemainder = new Uint8Array(0);
    this.wavHeaderBuf = new Uint8Array(0);
    this.teardownBackend();
    this.setPlaying(false);
  }
}
