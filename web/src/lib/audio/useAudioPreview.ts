import { createSignal, onCleanup, type Accessor } from "solid-js";

export interface AudioPreviewOptions {
  onError?: (message: string) => void;
}

export interface AudioPreviewController {
  playingKey: Accessor<string>;
  loadingKey: Accessor<string>;
  toggle: (key: string, source: string | Blob) => Promise<void>;
  stop: () => void;
}

// App-wide singleton audio state guarantees at most one audition plays at a time.
const [globalPlayingKey, setGlobalPlayingKey] = createSignal("");
const [globalLoadingKey, setGlobalLoadingKey] = createSignal("");

let activeAudioEl: HTMLAudioElement | null = null;
let activeObjectUrl: string | null = null;
let activeOwnerToken: symbol | null = null;
let globalPlaySeq = 0;

function stopGlobalPreview() {
  globalPlaySeq += 1;
  activeAudioEl?.pause();
  activeAudioEl = null;
  activeOwnerToken = null;
  if (activeObjectUrl) {
    URL.revokeObjectURL(activeObjectUrl);
    activeObjectUrl = null;
  }
  setGlobalPlayingKey("");
  setGlobalLoadingKey("");
}

/**
 * Shared single-clip audio audition hook.
 * Coordinates playback globally so starting a preview stops any other playing preview,
 * manages Blob object URL lifetimes, and guards against async race conditions.
 */
export function useAudioPreview(opts?: AudioPreviewOptions): AudioPreviewController {
  const ownerToken = Symbol("audio-preview");

  function stop() {
    if (activeOwnerToken === ownerToken || activeAudioEl !== null) {
      stopGlobalPreview();
    }
  }

  onCleanup(() => {
    if (activeOwnerToken === ownerToken) {
      stopGlobalPreview();
    }
  });

  async function toggle(key: string, source: string | Blob) {
    if (globalPlayingKey() === key || globalLoadingKey() === key) {
      stopGlobalPreview();
      return;
    }

    stopGlobalPreview();
    let src = "";
    if (typeof source === "string") {
      src = source.trim();
    } else if (source instanceof Blob) {
      activeObjectUrl = URL.createObjectURL(source);
      src = activeObjectUrl;
    }
    if (!src) return;

    const seq = ++globalPlaySeq;
    activeOwnerToken = ownerToken;
    setGlobalLoadingKey(key);

    try {
      const el = new Audio(src);
      activeAudioEl = el;
      el.onended = () => {
        if (seq === globalPlaySeq) stopGlobalPreview();
      };
      el.onerror = () => {
        if (seq === globalPlaySeq) {
          stopGlobalPreview();
          opts?.onError?.("样音播放失败");
        }
      };
      await el.play();
      if (seq !== globalPlaySeq) {
        el.pause();
        return;
      }
      setGlobalPlayingKey(key);
    } catch {
      if (seq === globalPlaySeq) {
        stopGlobalPreview();
        opts?.onError?.("无法播放样音");
      }
    } finally {
      if (seq === globalPlaySeq) {
        setGlobalLoadingKey("");
      }
    }
  }

  return {
    playingKey: globalPlayingKey,
    loadingKey: globalLoadingKey,
    toggle,
    stop,
  };
}
