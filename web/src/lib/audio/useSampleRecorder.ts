import { createSignal, onCleanup, type Accessor } from "solid-js";
import { useMicStream } from "./useMicStream";
import { wrapPlayable } from "./wrapPlayable";

export interface SampleRecorderOptions {
  sampleRate?: number;
  fileNamePrefix?: string;
}

export interface SampleRecorderController {
  recording: Accessor<boolean>;
  seconds: Accessor<number>;
  start: () => Promise<void>;
  stop: () => File | null;
  toggle: () => Promise<File | null>;
  cancel: () => void;
}

/**
 * Headless microphone recorder that captures mono PCM frames via useMicStream
 * and encodes a playable WAV File on stop().
 */
export function useSampleRecorder(opts?: SampleRecorderOptions): SampleRecorderController {
  const sampleRate = opts?.sampleRate ?? 24000;
  const prefix = opts?.fileNamePrefix ?? "mic-sample";
  const mic = useMicStream();
  const [seconds, setSeconds] = createSignal(0);

  let chunks: ArrayBuffer[] = [];
  let timer: number | undefined;

  function clearTimer() {
    if (timer !== undefined) {
      window.clearInterval(timer);
      timer = undefined;
    }
  }

  function cancel() {
    clearTimer();
    mic.stop();
    chunks = [];
    setSeconds(0);
  }

  onCleanup(cancel);

  async function start() {
    chunks = [];
    setSeconds(0);
    try {
      await mic.start(sampleRate, (buf) => {
        chunks.push(buf.slice(0));
      });
      const startedAt = Date.now();
      timer = window.setInterval(() => {
        setSeconds(Math.max(1, Math.round((Date.now() - startedAt) / 1000)));
      }, 250);
    } catch (err) {
      clearTimer();
      chunks = [];
      setSeconds(0);
      throw err;
    }
  }

  function stop(): File | null {
    mic.stop();
    clearTimer();
    const captured = chunks;
    const elapsed = seconds();
    chunks = [];
    setSeconds(0);
    if (captured.length === 0) return null;
    const wavBlob = wrapPlayable(captured, "pcm", sampleRate, 1);
    const label = elapsed > 0 ? `${elapsed}s` : String(Date.now());
    return new File([wavBlob], `${prefix}-${label}.wav`, { type: "audio/wav" });
  }

  async function toggle(): Promise<File | null> {
    if (mic.recording()) {
      return stop();
    }
    await start();
    return null;
  }

  return {
    recording: mic.recording,
    seconds,
    start,
    stop,
    toggle,
    cancel,
  };
}
