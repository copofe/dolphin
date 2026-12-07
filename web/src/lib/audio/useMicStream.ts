import { useCallback, useEffect, useRef, useState } from "react";

export function useMicStream() {
  const capture = useRef<AbortController | null>(null);
  const [recording, setRecording] = useState(false);
  const stop = useCallback(() => {
    capture.current?.abort();
    capture.current = null;
    setRecording(false);
  }, []);
  useEffect(() => () => capture.current?.abort(), []);

  async function start(
    sampleRate: number,
    append: (data: ArrayBuffer) => void,
  ) {
    stop();
    const controller = new AbortController();
    capture.current = controller;
    let stream: MediaStream | undefined;
    let audio: AudioContext | undefined;
    let node: AudioWorkletNode | undefined;
    const cleanup = () => {
      stream?.getTracks().forEach((track) => track.stop());
      if (node) node.port.onmessage = null;
      if (audio) void audio.close();
    };
    controller.signal.addEventListener("abort", cleanup, { once: true });
    try {
      stream = await navigator.mediaDevices.getUserMedia({
        audio: { channelCount: 1 },
      });
      if (controller.signal.aborted) {
        cleanup();
        return;
      }
      audio = new AudioContext({ sampleRate });
      await audio.audioWorklet.addModule("/admin/microphone.js");
      if (controller.signal.aborted) return;
      node = new AudioWorkletNode(audio, "gateway-pcm");
      audio.createMediaStreamSource(stream).connect(node);
      node.port.onmessage = (event: MessageEvent<ArrayBuffer>) =>
        append(event.data);
      await audio.resume();
      if (!controller.signal.aborted) setRecording(true);
    } catch (error) {
      if (controller.signal.aborted) return;
      stop();
      throw error;
    }
  }

  return { recording, start, stop };
}
