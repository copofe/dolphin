import { Show, createEffect, createMemo, createSignal, onCleanup } from "solid-js";
import type { JSX } from "@solidjs/web";
import { DownloadIcon, LoaderIcon, PauseIcon, PlayIcon, cn } from "../../ui";
import { inferAudioExtension, inspectAudioBlob } from "../../lib/audio/audioMeta";
import type { LivePlaybackSource } from "../../lib/audio/streamPlayer";

const SPEEDS = [1, 1.25, 1.5, 0.75] as const;

export interface InlineAudioPlayerHandle {
  seekTo: (seconds: number, autoplay?: boolean) => void;
  pause: () => void;
}

export interface InlineAudioPlayerProps {
  blob?: Blob;
  src?: string;
  format?: string;
  downloadName?: string;
  meta?: string;
  active?: boolean;
  autoPlay?: boolean;
  livePlayer?: LivePlaybackSource | null;
  liveStreaming?: boolean;
  onStopLive?: () => void;
  action?: JSX.Element;
  onTimeUpdate?: (seconds: number) => void;
  onPlayingChange?: (playing: boolean) => void;
  playerRef?: (handle: InlineAudioPlayerHandle) => void;
  class?: string;
}

function formatShortTime(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "0:00";
  const total = Math.floor(seconds);
  const mins = Math.floor(total / 60);
  const secs = total % 60;
  return `${mins}:${String(secs).padStart(2, "0")}`;
}

// @elyx design/screens/playground-player.elyx#inlineAudioPlayer
export function InlineAudioPlayer(props: InlineAudioPlayerProps) {
  let audioEl: HTMLAudioElement | undefined;
  let rangeEl: HTMLInputElement | undefined;
  let autoPlayedUrl = "";

  const [mediaUrl, setMediaUrl] = createSignal("");
  const [playing, setPlaying] = createSignal(false);
  const [currentTime, setCurrentTime] = createSignal(0);
  const [duration, setDuration] = createSignal(0);
  const [speedIdx, setSpeedIdx] = createSignal(0);

  // Internal live-player state (subscribed + polled inside this module)
  const [livePlaying, setLivePlaying] = createSignal(false);
  const [liveTime, setLiveTime] = createSignal(0);
  const [liveDuration, setLiveDuration] = createSignal(0);

  const speed = () => SPEEDS[speedIdx()] ?? 1;
  const isLiveControlled = () => Boolean(props.liveStreaming || (props.livePlayer && livePlaying()));
  const effectivePlaying = () => (isLiveControlled() ? livePlaying() : playing());
  const effectiveCurrentTime = () => (isLiveControlled() ? liveTime() : currentTime());
  const effectiveDuration = () => {
    const localDur = duration();
    return isLiveControlled() ? Math.max(localDur, liveDuration()) : localDur;
  };
  const isEngaged = () =>
    Boolean(props.active || isLiveControlled() || playing() || effectiveCurrentTime() > 0);

  // Subscribe to attached LivePlaybackSource and poll its position while playing
  createEffect(
    () => props.livePlayer,
    (player) => {
      if (!player) {
        setLivePlaying(false);
        setLiveTime(0);
        setLiveDuration(0);
        return;
      }

      const syncPos = () => {
        const pos = player.getPlaybackPosition();
        setLiveTime(pos.currentTime);
        setLiveDuration(pos.duration);
      };

      let timer: number | undefined;
      const stopTicker = () => {
        if (timer !== undefined) {
          window.clearInterval(timer);
          timer = undefined;
        }
      };
      const startTicker = () => {
        stopTicker();
        syncPos();
        timer = window.setInterval(syncPos, 100);
      };

      const applyPlaying = (next: boolean) => {
        setLivePlaying(next);
        if (next) {
          startTicker();
        } else {
          stopTicker();
          setLiveTime(0);
          setLiveDuration(0);
        }
      };

      applyPlaying(player.isPlaying);
      const unsub = player.subscribe(applyPlaying);
      return () => {
        unsub();
        stopTicker();
      };
    },
  );

  // Sync playback speed to both live player and static <audio>
  createEffect(
    () => [props.livePlayer, speed()] as const,
    ([player, rate]) => {
      if (player) player.setPlaybackRate(rate);
      if (audioEl) audioEl.playbackRate = rate;
    },
  );

  // Manage Blob URL lifecycle and inspect WAV estimated duration
  createEffect(
    () => [props.blob, props.src] as const,
    ([blob, src]) => {
      setPlaying(false);
      setCurrentTime(0);
      setDuration(0);

      if (blob) {
        const url = URL.createObjectURL(blob);
        setMediaUrl(url);
        let cancelled = false;
        void inspectAudioBlob(blob).then((info) => {
          if (!cancelled && info.estimatedDuration && info.estimatedDuration > 0) {
            setDuration((prev) => (prev > 0 ? prev : info.estimatedDuration!));
          }
        });
        return () => {
          cancelled = true;
          URL.revokeObjectURL(url);
        };
      }
      setMediaUrl(src || "");
    },
  );

  // Auto-play once when requested (for HTTP sync or non-live stream fallback)
  createEffect(
    () => [props.autoPlay, mediaUrl(), isLiveControlled()] as const,
    ([shouldAutoPlay, url, live]) => {
      if (!shouldAutoPlay || !url || live || autoPlayedUrl === url || !audioEl) return;
      autoPlayedUrl = url;
      audioEl.playbackRate = speed();
      void audioEl.play().catch(() => {});
    },
  );

  // Sync CSS custom properties for range track fill (cross-browser fallback for attr()/progress())
  createEffect(
    () => [effectiveCurrentTime(), effectiveDuration()] as const,
    ([cur, dur]) => {
      if (!rangeEl) return;
      const maxVal = dur > 0 ? dur : 1;
      const clamped = Math.min(maxVal, Math.max(0, cur));
      rangeEl.style.setProperty("--attr-min", "0");
      rangeEl.style.setProperty("--attr-max", String(maxVal));
      rangeEl.style.setProperty("--control-value", String(clamped));
    },
  );

  function stopLive() {
    props.livePlayer?.stop();
    props.onStopLive?.();
  }

  const handle: InlineAudioPlayerHandle = {
    seekTo(seconds, autoplay = true) {
      if (!audioEl) return;
      if (isLiveControlled()) stopLive();
      const next = Math.max(0, seconds);
      audioEl.currentTime = next;
      setCurrentTime(next);
      props.onTimeUpdate?.(next);
      if (autoplay) {
        void audioEl.play().catch(() => {});
      }
    },
    pause() {
      if (isLiveControlled()) stopLive();
      audioEl?.pause();
    },
  };

  createEffect(
    () => props.playerRef,
    (cb) => {
      cb?.(handle);
    },
  );

  onCleanup(() => {
    audioEl?.pause();
  });

  function togglePlay() {
    if (isLiveControlled()) {
      stopLive();
      return;
    }
    if (!audioEl || !mediaUrl()) return;
    if (audioEl.paused) {
      audioEl.playbackRate = speed();
      void audioEl.play().catch(() => {});
    } else {
      audioEl.pause();
    }
  }

  function cycleSpeed() {
    const nextIdx = (speedIdx() + 1) % SPEEDS.length;
    const nextRate = SPEEDS[nextIdx];
    setSpeedIdx(nextIdx);
    if (audioEl) audioEl.playbackRate = nextRate;
    props.livePlayer?.setPlaybackRate(nextRate);
  }

  function handleSeekInput(value: string) {
    const next = Number(value);
    if (!Number.isFinite(next) || !mediaUrl()) return;
    const wasLivePlaying = livePlaying();
    if (isLiveControlled()) {
      stopLive();
    }
    setCurrentTime(next);
    if (audioEl) {
      audioEl.currentTime = next;
      if (audioEl.paused && wasLivePlaying) {
        audioEl.playbackRate = speed();
        void audioEl.play().catch(() => {});
      }
    }
    props.onTimeUpdate?.(next);
  }

  function handleDownload() {
    if (typeof document === "undefined" || !mediaUrl()) return;
    const ext = inferAudioExtension(props.blob?.type, props.format);
    const filename = props.downloadName || `dolphin-audio.${ext}`;
    const anchor = document.createElement("a");
    anchor.href = mediaUrl();
    anchor.download = filename;
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
  }

  const maxRange = createMemo(() => (effectiveDuration() > 0 ? effectiveDuration() : 1));
  const showSpinner = () => Boolean(props.liveStreaming && !livePlaying());

  return (
    <div
      class={cn(
        "studio-card flex w-full flex-col gap-[7px] rounded-[var(--dial-radius)] border px-3.5 py-[9px] transition-colors",
        props.active || effectivePlaying() || props.liveStreaming
          ? "border-[var(--dial-accent)]"
          : "border-[var(--dial-border-subtle)]",
        props.class,
      )}
    >
      <audio
        ref={audioEl}
        src={mediaUrl()}
        preload="metadata"
        class="hidden"
        onLoadedMetadata={(e) => {
          const d = e.currentTarget.duration;
          if (Number.isFinite(d) && d > 0) setDuration(d);
          e.currentTarget.playbackRate = speed();
        }}
        onDurationChange={(e) => {
          const d = e.currentTarget.duration;
          if (Number.isFinite(d) && d > 0) setDuration(d);
        }}
        onTimeUpdate={(e) => {
          const t = e.currentTarget.currentTime;
          setCurrentTime(t);
          props.onTimeUpdate?.(t);
        }}
        onPlay={() => {
          setPlaying(true);
          props.onPlayingChange?.(true);
        }}
        onPause={() => {
          setPlaying(false);
          props.onPlayingChange?.(false);
        }}
        onEnded={() => {
          setPlaying(false);
          props.onPlayingChange?.(false);
        }}
      />

      {/* Row 1: Play/Pause + Linear Scrubber + Timecode + Speed + Download */}
      <div class="flex items-center gap-3.5">
        <div class="flex min-w-0 flex-1 items-center gap-3">
          <button
            type="button"
            disabled={!mediaUrl() && !isLiveControlled()}
            aria-label={effectivePlaying() || props.liveStreaming ? "暂停音频" : "播放音频"}
            onClick={togglePlay}
            class={cn(
              "dial-press-icon inline-flex size-7 shrink-0 items-center justify-center rounded-full transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-40",
              isEngaged()
                ? "bg-[var(--dial-accent)] text-[var(--dial-accent-fg)] hover:bg-[var(--dial-accent-hover)]"
                : "bg-[var(--dial-surface)] text-[var(--dial-text-root)] hover:bg-[var(--dial-surface-hover)]",
            )}
          >
            <Show
              when={!showSpinner()}
              fallback={<LoaderIcon size={12} class="animate-spin" />}
            >
              <Show
                when={effectivePlaying()}
                fallback={<PlayIcon size={11} class="translate-x-[0.5px] fill-current" />}
              >
                <PauseIcon size={11} class="fill-current" />
              </Show>
            </Show>
          </button>

          <input
            ref={rangeEl}
            type="range"
            min="0"
            max={String(maxRange())}
            step="0.05"
            value={String(Math.min(maxRange(), effectiveCurrentTime()))}
            disabled={!mediaUrl()}
            data-idle={isEngaged() ? undefined : "true"}
            aria-label="播放进度"
            aria-valuetext={`${formatShortTime(effectiveCurrentTime())} / ${formatShortTime(effectiveDuration())}`}
            onInput={(e) => handleSeekInput(e.currentTarget.value)}
            class="studio-range min-w-0 flex-1"
          />
        </div>

        <div class="flex shrink-0 items-center gap-2">
          <span class="font-mono text-[11px] tabular-nums text-[var(--dial-text-secondary)] select-none">
            {formatShortTime(effectiveCurrentTime())} / {formatShortTime(effectiveDuration())}
          </span>

          <button
            type="button"
            onClick={cycleSpeed}
            title="切换播放倍速"
            aria-label={`播放倍速 ${speed().toFixed(2).replace(/\.?0+$/, "")}x`}
            class="inline-flex h-5 items-center justify-center rounded-[5px] bg-[var(--dial-surface)] px-1.5 font-mono text-[10px] tabular-nums text-[var(--dial-text-secondary)] transition-colors hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)]"
          >
            {Number.isInteger(speed()) ? `${speed()}.0×` : `${speed()}×`}
          </button>

          <button
            type="button"
            disabled={!mediaUrl()}
            onClick={handleDownload}
            title="下载音频"
            aria-label="下载音频"
            class="inline-flex size-[22px] items-center justify-center rounded-[5px] text-[var(--dial-text-secondary)] transition-colors hover:bg-[var(--dial-surface)] hover:text-[var(--dial-text-root)] disabled:pointer-events-none disabled:opacity-40"
          >
            <DownloadIcon size={12} />
          </button>
        </div>
      </div>

      {/* Row 2: Compact Metadata + Optional Right Action */}
      <Show when={props.meta || props.action}>
        <div class="flex flex-wrap items-center justify-between gap-2 pl-10 pr-0.5 text-[11px]">
          <span class="min-w-0 truncate text-[var(--dial-text-tertiary)]">
            {props.meta}
          </span>
          <Show when={props.action}>
            <div class="flex shrink-0 items-center gap-3">{props.action}</div>
          </Show>
        </div>
      </Show>
    </div>
  );
}
