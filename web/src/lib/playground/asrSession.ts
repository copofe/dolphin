import { playgroundWSUrl } from "../api";

export interface ParsedSegment {
  startSec: number;
  endSec: number;
  text: string;
  speaker?: string;
}

export interface ParsedASRResult {
  text: string;
  language?: string;
  durationSec?: number;
  segments: ParsedSegment[];
}

export function parseASRResponse(raw: string): ParsedASRResult {
  try {
    const obj = JSON.parse(raw) as {
      text?: string;
      language?: string;
      duration?: number;
      duration_ms?: number;
      segments?: Array<{
        start?: number;
        end?: number;
        start_ms?: number;
        end_ms?: number;
        text?: string;
        speaker?: string | number;
      }>;
      words?: Array<{
        start?: number;
        end?: number;
        start_ms?: number;
        end_ms?: number;
        word?: string;
        text?: string;
        speaker?: string | number;
      }>;
    };
    const segments: ParsedSegment[] = [];
    if (Array.isArray(obj.segments) && obj.segments.length > 0) {
      for (const s of obj.segments) {
        const startSec =
          typeof s.start_ms === "number"
            ? s.start_ms / 1000
            : typeof s.start === "number"
              ? s.start
              : 0;
        const endSec =
          typeof s.end_ms === "number"
            ? s.end_ms / 1000
            : typeof s.end === "number"
              ? s.end
              : startSec;
        segments.push({
          startSec,
          endSec,
          text: String(s.text || "").trim(),
          speaker: s.speaker !== undefined && s.speaker !== "" ? String(s.speaker) : undefined,
        });
      }
    } else if (Array.isArray(obj.words) && obj.words.length > 0) {
      let cur: ParsedSegment | null = null;
      for (const w of obj.words) {
        const startSec =
          typeof w.start_ms === "number"
            ? w.start_ms / 1000
            : typeof w.start === "number"
              ? w.start
              : 0;
        const endSec =
          typeof w.end_ms === "number"
            ? w.end_ms / 1000
            : typeof w.end === "number"
              ? w.end
              : startSec;
        const spk = w.speaker !== undefined && w.speaker !== "" ? String(w.speaker) : undefined;
        const txt = String(w.text ?? w.word ?? "");
        if (!cur || cur.speaker !== spk || startSec - cur.endSec > 1.5) {
          cur = { startSec, endSec, text: txt, speaker: spk };
          segments.push(cur);
        } else {
          cur.endSec = endSec;
          cur.text += txt;
        }
      }
    }
    const text =
      typeof obj.text === "string"
        ? obj.text.trim()
        : segments.map((s) => s.text).join(" ").trim();
    const durationSec =
      typeof obj.duration_ms === "number"
        ? obj.duration_ms / 1000
        : typeof obj.duration === "number"
          ? obj.duration
          : undefined;
    return { text, language: obj.language, durationSec, segments };
  } catch {
    return { text: raw.trim(), segments: [] };
  }
}

export interface ASRRealtimeSessionOptions {
  modelId: string;
  sampleRate: number;
  language?: string;
  extra?: Record<string, unknown>;
  startMic: (sampleRate: number, onPcm: (buf: ArrayBuffer) => void) => Promise<void>;
  stopMic: () => void;
  createWebSocket?: (url: string) => WebSocket;
}

export interface ASRRealtimeCallbacks {
  onReady?: () => void;
  onPartial?: (text: string) => void;
  onFinal?: (text: string) => void;
  onError?: (message: string) => void;
  onClose?: () => void;
}

export interface ASRRealtimeHandle {
  /** Stop mic capture and tell upstream to flush remaining transcript before closing. */
  finish: () => void;
  /** Immediately tear down mic and WebSocket without waiting for final transcript. */
  abort: () => void;
}

/**
 * Headless WebSocket realtime ASR session orchestrator.
 */
export function startASRRealtimeSession(
  opts: ASRRealtimeSessionOptions,
  callbacks: ASRRealtimeCallbacks = {},
): ASRRealtimeHandle {
  const wsFactory = opts.createWebSocket ?? ((url: string) => new WebSocket(url));
  const url =
    typeof window !== "undefined"
      ? playgroundWSUrl("/transcriptions/stream")
      : "ws://localhost/admin/api/playground/transcriptions/stream";
  const ws = wsFactory(url);

  let closed = false;
  let readyReceived = false;

  const cleanup = () => {
    if (closed) return;
    closed = true;
    opts.stopMic();
    if (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING) {
      ws.close();
    }
    callbacks.onClose?.();
  };

  ws.onopen = () => {
    if (closed) {
      ws.close();
      return;
    }
    ws.send(
      JSON.stringify({
        type: "start",
        model: opts.modelId,
        audio: { format: "pcm", sample_rate: opts.sampleRate, channels: 1 },
        language: opts.language || undefined,
        extra: opts.extra,
      }),
    );
  };

  ws.onmessage = async (e) => {
    if (closed) return;
    try {
      const ev = JSON.parse(String(e.data)) as {
        type?: string;
        text?: string;
        message?: string;
        audio?: { sample_rate?: number };
      };
      if (ev.type === "ready") {
        readyReceived = true;
        const actualRate = ev.audio?.sample_rate || opts.sampleRate;
        try {
          await opts.startMic(actualRate, (pcmBuf) => {
            if (!closed && ws.readyState === WebSocket.OPEN) {
              ws.send(pcmBuf);
            }
          });
          if (closed) {
            opts.stopMic();
            ws.close();
            return;
          }
          callbacks.onReady?.();
        } catch (err) {
          if (closed) return;
          callbacks.onError?.(err instanceof Error ? err.message : "无法访问麦克风");
          cleanup();
        }
      } else if (ev.type === "partial") {
        callbacks.onPartial?.(ev.text || "");
      } else if (ev.type === "final") {
        callbacks.onPartial?.("");
        if (ev.text) callbacks.onFinal?.(ev.text);
      } else if (ev.type === "error") {
        callbacks.onError?.(ev.message || "实时识别异常");
        cleanup();
      } else if (ev.type === "done") {
        cleanup();
      }
    } catch {
      // ignore malformed event frame
    }
  };

  ws.onerror = () => {
    if (closed) return;
    callbacks.onError?.("实时识别 WebSocket 连接失败");
    cleanup();
  };

  ws.onclose = () => {
    if (closed) return;
    if (!readyReceived) {
      callbacks.onError?.("实时识别会话在就绪前已关闭");
    }
    cleanup();
  };

  return {
    finish() {
      if (closed) return;
      opts.stopMic();
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: "finish" }));
      } else {
        cleanup();
      }
    },
    abort() {
      cleanup();
    },
  };
}
