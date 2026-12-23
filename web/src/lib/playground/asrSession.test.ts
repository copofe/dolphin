import { describe, expect, it, vi } from "vitest";
import { parseASRResponse, startASRRealtimeSession } from "./asrSession";

describe("parseASRResponse", () => {
  it("parses millisecond segments and speaker metadata", () => {
    const raw = JSON.stringify({
      text: "你好世界",
      language: "zh",
      duration_ms: 2500,
      segments: [
        { start_ms: 0, end_ms: 1200, text: "你好", speaker: 1 },
        { start_ms: 1200, end_ms: 2500, text: "世界", speaker: 2 },
      ],
    });
    const parsed = parseASRResponse(raw);
    expect(parsed.text).toBe("你好世界");
    expect(parsed.language).toBe("zh");
    expect(parsed.durationSec).toBe(2.5);
    expect(parsed.segments).toEqual([
      { startSec: 0, endSec: 1.2, text: "你好", speaker: "1" },
      { startSec: 1.2, endSec: 2.5, text: "世界", speaker: "2" },
    ]);
  });

  it("groups word timestamps by speaker and >1.5s pauses", () => {
    const raw = JSON.stringify({
      words: [
        { start: 0, end: 0.4, word: "Hi " },
        { start: 0.5, end: 0.9, word: "there" },
        { start: 3.0, end: 3.5, word: "Again" },
      ],
    });
    const parsed = parseASRResponse(raw);
    expect(parsed.segments).toEqual([
      { startSec: 0, endSec: 0.9, text: "Hi there", speaker: undefined },
      { startSec: 3.0, endSec: 3.5, text: "Again", speaker: undefined },
    ]);
    expect(parsed.text).toBe("Hi there Again");
  });

  it("falls back cleanly to raw text on invalid JSON", () => {
    expect(parseASRResponse("  plain text  ")).toEqual({
      text: "plain text",
      segments: [],
    });
  });
});

describe("startASRRealtimeSession", () => {
  it("handles start -> ready -> partial/final -> finish -> done lifecycle", async () => {
    const sent: unknown[] = [];
    let micCb: ((buf: ArrayBuffer) => void) | undefined;
    const stopMic = vi.fn();

    const fakeWS = {
      readyState: 1, // WebSocket.OPEN
      send: vi.fn((data: unknown) => sent.push(data)),
      close: vi.fn(),
      onopen: null as (() => void) | null,
      onmessage: null as ((e: { data: string }) => void) | null,
      onerror: null as (() => void) | null,
      onclose: null as (() => void) | null,
    };

    const onReady = vi.fn();
    const onPartial = vi.fn();
    const onFinal = vi.fn();
    const onClose = vi.fn();

    const session = startASRRealtimeSession(
      {
        modelId: "aliyun/paraformer-realtime-v2",
        sampleRate: 16000,
        language: "zh",
        startMic: async (_rate, cb) => {
          micCb = cb;
        },
        stopMic,
        createWebSocket: () => fakeWS as unknown as WebSocket,
      },
      { onReady, onPartial, onFinal, onClose },
    );

    fakeWS.onopen?.();
    expect(JSON.parse(String(sent[0]))).toMatchObject({
      type: "start",
      model: "aliyun/paraformer-realtime-v2",
      language: "zh",
    });

    await fakeWS.onmessage?.({ data: JSON.stringify({ type: "ready", audio: { sample_rate: 16000 } }) });
    expect(onReady).toHaveBeenCalledOnce();

    const pcm = new ArrayBuffer(32);
    micCb?.(pcm);
    expect(sent[1]).toBe(pcm);

    await fakeWS.onmessage?.({ data: JSON.stringify({ type: "partial", text: "你好" }) });
    expect(onPartial).toHaveBeenCalledWith("你好");

    await fakeWS.onmessage?.({ data: JSON.stringify({ type: "final", text: "你好世界" }) });
    expect(onFinal).toHaveBeenCalledWith("你好世界");

    session.finish();
    expect(stopMic).toHaveBeenCalled();
    expect(JSON.parse(String(sent[2]))).toEqual({ type: "finish" });

    await fakeWS.onmessage?.({ data: JSON.stringify({ type: "done" }) });
    expect(onClose).toHaveBeenCalledOnce();
  });
});
