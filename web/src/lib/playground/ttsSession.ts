import { api, playgroundWSUrl, type PlaygroundModel } from "../api";
import { LiveStreamPlayer, formatFromContentType } from "../audio/streamPlayer";
import { wrapPlayable } from "../audio/wrapPlayable";
import {
  type TTSCallMode,
  base64ToArrayBuffer,
  playableFormatExt,
  wrapExtraForModel,
} from "../audioOptions";

export interface AlignmentItem {
  text: string;
  start_ms: number;
  end_ms: number;
}

export interface TTSSessionRequest {
  model: PlaygroundModel;
  callMode: TTSCallMode;
  encoding: "binary" | "json";
  input: string;
  inputFormat: "text" | "ssml";
  voiceId?: string;
  audio: Record<string, unknown>;
  format: string;
  sampleRate: number;
  channels: number;
  speed?: number;
  instructions?: string;
  language?: string;
  extra?: Record<string, unknown>;
}

export interface TTSSessionProgress {
  ttfaMs?: number | null;
  receivedBytes?: number;
  format?: string;
}

export interface TTSSessionResult {
  blob: Blob;
  format: string;
  sampleRate: number;
  channels: number;
  ttfaMs: number;
  provider: string;
  model: string;
  mode: string;
  ignoredParams?: string;
  alignments?: AlignmentItem[];
  playedLive: boolean;
}

export interface TTSSessionCallbacks {
  onLivePlayer?: (player: LiveStreamPlayer) => void;
  onProgress?: (patch: TTSSessionProgress) => void;
}

export interface TTSSessionHandle {
  /** Resolves to result on completion, or `null` if cancelled via `abort()`. */
  promise: Promise<TTSSessionResult | null>;
  abort: () => void;
}

/**
 * Headless TTS execution engine supporting HTTP sync (binary/json),
 * HTTP streaming, WebSocket unidirectional streaming, and WebSocket duplex.
 */
export function startTTSSession(
  req: TTSSessionRequest,
  callbacks: TTSSessionCallbacks = {},
): TTSSessionHandle {
  let aborted = false;
  let activePlayer: LiveStreamPlayer | null = null;
  let httpController: AbortController | null = null;
  let wsConn: WebSocket | null = null;
  let finishWS: (() => void) | null = null;

  const abort = () => {
    if (aborted) return;
    aborted = true;
    if (httpController) {
      httpController.abort();
      httpController = null;
    }
    if (wsConn) {
      const ws = wsConn;
      wsConn = null;
      if (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING) {
        ws.close();
      }
    }
    if (finishWS) {
      const fn = finishWS;
      finishWS = null;
      fn();
    }
    if (activePlayer) {
      activePlayer.stop();
      activePlayer = null;
    }
  };

  const wrappedExtra = req.extra ? wrapExtraForModel(req.model, req.extra) : undefined;

  const run = async (): Promise<TTSSessionResult | null> => {
    // 1. WebSocket unidirectional / duplex streaming
    if (req.callMode === "ws_stream" || req.callMode === "ws_duplex") {
      const isDuplex = req.callMode === "ws_duplex";
      const player = new LiveStreamPlayer(req.format, req.sampleRate, req.channels);
      activePlayer = player;
      callbacks.onLivePlayer?.(player);

      const chunks: ArrayBuffer[] = [];
      const alignments: AlignmentItem[] = [];
      let readyFmt = req.format;
      let readyRate = req.sampleRate;
      let readyCh = req.channels;
      let readyProvider = req.model.provider;
      let readyModel = req.model.id;
      let ignoredParams = "";
      let ttfa: number | null = null;
      let totalBytes = 0;

      try {
        await new Promise<void>((resolve, reject) => {
          let settled = false;
          const settle = (err?: Error) => {
            if (settled) return;
            settled = true;
            if (wsConn === ws) wsConn = null;
            if (finishWS === abortResolve) finishWS = null;
            if (err) reject(err);
            else resolve();
          };
          const abortResolve = () => settle();
          finishWS = abortResolve;

          const ws = new WebSocket(playgroundWSUrl("/speech/stream"));
          wsConn = ws;
          ws.binaryType = "arraybuffer";
          const startAt = performance.now();

          ws.onopen = () => {
            if (aborted) {
              ws.close();
              return;
            }
            ws.send(
              JSON.stringify({
                type: "start",
                model: req.model.id,
                voice: req.voiceId || undefined,
                mode: isDuplex ? "duplex" : "stream",
                input: isDuplex ? undefined : req.input,
                input_format:
                  !isDuplex && req.model.input_formats?.includes("ssml")
                    ? req.inputFormat
                    : undefined,
                audio: req.audio,
                speed: req.speed,
                instructions: req.instructions || undefined,
                language: req.language || undefined,
                extra: wrappedExtra,
              }),
            );
          };

          ws.onmessage = (e) => {
            if (aborted) return;
            if (e.data instanceof ArrayBuffer) {
              if (ttfa === null) {
                ttfa = Math.round(performance.now() - startAt);
              }
              chunks.push(e.data);
              totalBytes += e.data.byteLength;
              callbacks.onProgress?.({ ttfaMs: ttfa, receivedBytes: totalBytes });
              player.push(e.data);
              return;
            }

            let ev: {
              type?: string;
              audio?: { format?: string; sample_rate?: number; channels?: number };
              provider?: string;
              model?: string;
              ignored_params?: string[];
              text?: string;
              start_ms?: number;
              end_ms?: number;
              ttfa_ms?: number;
              message?: string;
              code?: string;
            };
            try {
              ev = JSON.parse(String(e.data));
            } catch {
              ws.close();
              settle(new Error("收到格式无效的 WebSocket 事件帧"));
              return;
            }

            if (ev.type === "ready") {
              if (ev.audio?.format) readyFmt = ev.audio.format;
              if (ev.audio?.sample_rate) readyRate = ev.audio.sample_rate;
              if (ev.audio?.channels) readyCh = ev.audio.channels;
              if (ev.provider) readyProvider = ev.provider;
              if (ev.model) readyModel = ev.model;
              if (Array.isArray(ev.ignored_params) && ev.ignored_params.length > 0) {
                ignoredParams = ev.ignored_params.join(",");
              }
              player.configure(readyFmt, readyRate, readyCh);
              if (isDuplex) {
                if (req.input) ws.send(JSON.stringify({ type: "text", text: req.input }));
                ws.send(JSON.stringify({ type: "flush" }));
                ws.send(JSON.stringify({ type: "finish" }));
              }
            } else if (ev.type === "alignment") {
              alignments.push({
                text: ev.text || "",
                start_ms: ev.start_ms || 0,
                end_ms: ev.end_ms || 0,
              });
            } else if (ev.type === "done") {
              if (ttfa === null && typeof ev.ttfa_ms === "number") {
                ttfa = ev.ttfa_ms;
              }
              player.finish();
              ws.close();
              settle();
            } else if (ev.type === "error") {
              player.stop();
              ws.close();
              settle(new Error(ev.message || ev.code || "WS 合成失败"));
            }
          };

          ws.onerror = () => {
            player.stop();
            settle(new Error("WebSocket 连接失败"));
          };

          ws.onclose = () => {
            if (!settled) {
              player.stop();
              settle(new Error("WebSocket 流在完成前意外关闭"));
            }
          };
        });

        if (aborted) return null;
        if (chunks.length === 0) throw new Error("未收到音频流数据");
        const blob = wrapPlayable(chunks, readyFmt, readyRate, readyCh);
        return {
          blob,
          format: playableFormatExt(readyFmt),
          sampleRate: readyRate,
          channels: readyCh,
          ttfaMs: ttfa ?? 0,
          provider: readyProvider,
          model: readyModel,
          mode: isDuplex ? "ws-duplex" : "ws-stream",
          ignoredParams: ignoredParams || undefined,
          alignments,
          playedLive: player.canPlayLive,
        };
      } catch (err) {
        if (aborted) return null;
        player.stop();
        throw err;
      }
    }

    // 2. HTTP payload assembly
    const isStream = req.callMode === "http_stream";
    const encoding = isStream ? "binary" : req.encoding;
    const payload: Record<string, unknown> = {
      model: req.model.id,
      input: req.input,
      stream: isStream,
      encoding,
      audio: req.audio,
    };
    if (req.voiceId) payload.voice = req.voiceId;
    if (req.model.input_formats?.includes("ssml")) {
      payload.input_format = req.inputFormat;
    }
    if (req.speed !== undefined) payload.speed = req.speed;
    if (req.instructions) payload.instructions = req.instructions;
    if (req.language) payload.language = req.language;
    if (wrappedExtra) payload.extra = wrappedExtra;

    // 3. HTTP streaming
    if (isStream) {
      const player = new LiveStreamPlayer(req.format, req.sampleRate, req.channels);
      activePlayer = player;
      callbacks.onLivePlayer?.(player);
      const controller = new AbortController();
      httpController = controller;

      const chunks: ArrayBuffer[] = [];
      let fmt = req.format;
      let totalBytes = 0;
      let firstChunkTTFA: number | null = null;
      const startedAt = performance.now();

      try {
        const res = await api.playgroundSpeechStream(payload, {
          signal: controller.signal,
          onHeaders: (meta) => {
            fmt = formatFromContentType(meta.contentType, req.format);
            player.configure(fmt, req.sampleRate, req.channels);
            if (meta.ttfaMs > 0) {
              firstChunkTTFA = meta.ttfaMs;
              callbacks.onProgress?.({
                ttfaMs: meta.ttfaMs,
                format: playableFormatExt(fmt),
              });
            }
          },
          onChunk: (chunk) => {
            if (firstChunkTTFA === null) {
              firstChunkTTFA = Math.round(performance.now() - startedAt);
            }
            chunks.push(chunk);
            totalBytes += chunk.byteLength;
            callbacks.onProgress?.({
              ttfaMs: firstChunkTTFA,
              receivedBytes: totalBytes,
            });
            player.push(chunk);
          },
        });

        if (aborted || controller.signal.aborted) return null;
        player.finish();
        if (chunks.length === 0) throw new Error("未收到音频流数据");
        const playable = wrapPlayable(chunks, fmt, req.sampleRate, req.channels);
        return {
          blob: playable,
          format: playableFormatExt(fmt),
          sampleRate: req.sampleRate,
          channels: req.channels,
          ttfaMs: firstChunkTTFA ?? res.ttfaMs,
          provider: res.provider || req.model.provider,
          model: res.model || req.model.id,
          mode: res.mode || "stream",
          ignoredParams: res.ignoredParams,
          playedLive: player.canPlayLive,
        };
      } catch (err) {
        if (aborted || controller.signal.aborted) return null;
        player.stop();
        throw err;
      } finally {
        if (httpController === controller) httpController = null;
      }
    }

    // 4. HTTP sync (binary or JSON base64)
    const res = await api.playgroundSpeech(payload);
    if (aborted) return null;
    let rawBuf: ArrayBuffer;
    let fmt = req.format;
    let rate = req.sampleRate;
    let ch = req.channels;

    if (encoding === "json") {
      const parsed = JSON.parse(await res.blob.text()) as {
        audio: string;
        audio_format?: { format?: string; sample_rate?: number; channels?: number };
      };
      rawBuf = base64ToArrayBuffer(parsed.audio);
      if (parsed.audio_format?.format) fmt = parsed.audio_format.format;
      if (parsed.audio_format?.sample_rate) rate = parsed.audio_format.sample_rate;
      if (parsed.audio_format?.channels) ch = parsed.audio_format.channels;
    } else {
      rawBuf = await res.blob.arrayBuffer();
    }

    const playable = wrapPlayable([rawBuf], fmt, rate, ch);
    return {
      blob: playable,
      format: playableFormatExt(fmt),
      sampleRate: rate,
      channels: ch,
      ttfaMs: res.ttfaMs,
      provider: res.provider || req.model.provider,
      model: res.model || req.model.id,
      mode: res.mode || "sync",
      ignoredParams: res.ignoredParams,
      playedLive: false,
    };
  };

  return {
    promise: run(),
    abort,
  };
}
