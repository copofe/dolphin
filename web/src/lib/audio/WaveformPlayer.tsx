import { useEffect, useMemo, useRef, useState } from "react";
import {
  AudioLines,
  Download,
  Pause,
  Play,
  Volume2,
  VolumeX,
} from "lucide-react";
import WaveSurfer from "wavesurfer.js";
import {
  AlertBanner,
  Badge,
  Button,
  SimpleTooltip,
  cn,
  useTheme,
  type ResolvedTheme,
} from "../../ui";
import {
  formatByteSize,
  formatChannels,
  formatSampleRate,
  formatTimecode,
  inferAudioExtension,
  inspectAudioBlob,
  type AudioBlobMeta,
} from "./audioMeta";

const PLAYBACK_SPEEDS = [0.75, 1, 1.25, 1.5] as const;

const SKELETON_BARS = [
  28, 52, 74, 42, 86, 62, 34, 92, 68, 48, 80, 56, 38, 96, 72, 44, 84, 60, 32,
  78, 54, 90, 66, 40, 82, 58, 36, 76, 46, 88, 64, 30, 70, 50, 84, 44, 62, 34,
];

function resolveWaveformPalette(resolvedTheme: ResolvedTheme) {
  const isDark = resolvedTheme === "dark";
  let waveColor = isDark
    ? "oklch(0.38 0.012 248)"
    : "oklch(0.82 0.008 240)";
  let progressColor = isDark
    ? "oklch(0.66 0.14 166)"
    : "oklch(0.51 0.13 168)";
  let cursorColor = isDark
    ? "oklch(0.78 0.13 166)"
    : "oklch(0.40 0.115 168)";

  if (typeof window !== "undefined" && typeof document !== "undefined") {
    const styles = window.getComputedStyle(document.documentElement);
    const borderStrong = styles.getPropertyValue("--vg-border-strong").trim();
    const accent = styles.getPropertyValue("--vg-accent").trim();
    const accentText = styles.getPropertyValue("--vg-accent-text").trim();
    if (borderStrong) waveColor = borderStrong;
    if (accent) progressColor = accent;
    if (accentText) cursorColor = accentText;
  }

  return { waveColor, progressColor, cursorColor };
}

function errorText(error: unknown): string {
  if (error instanceof Error) return error.message;
  if (typeof error === "string") return error;
  return "无法解码或渲染当前音频流";
}

export interface WaveformPlayerProps {
  blob: Blob;
  nativeControls?: boolean;
  title?: string;
  format?: string;
  sampleRate?: number;
  channels?: number;
  downloadName?: string;
  compact?: boolean;
  className?: string;
}

export function WaveformPlayer({
  blob,
  nativeControls = false,
  title,
  format,
  sampleRate,
  channels,
  downloadName,
  compact,
  className,
}: WaveformPlayerProps) {
  const { resolvedTheme } = useTheme();
  const isCompact = compact ?? nativeControls;

  const containerRef = useRef<HTMLDivElement>(null);
  const audioRef = useRef<HTMLAudioElement>(null);
  const waveRef = useRef<WaveSurfer | null>(null);
  const speedRef = useRef<number>(1);
  const mutedRef = useRef<boolean>(false);

  const [blobUrl, setBlobUrl] = useState<string>("");
  const [loading, setLoading] = useState(true);
  const [playing, setPlaying] = useState(false);
  const [currentTime, setCurrentTime] = useState(0);
  const [duration, setDuration] = useState(0);
  const [speed, setSpeed] = useState<number>(1);
  const [muted, setMuted] = useState(false);
  const [error, setError] = useState<unknown>();
  const [meta, setMeta] = useState<AudioBlobMeta | null>(null);

  speedRef.current = speed;
  mutedRef.current = muted;

  // Inspect blob headers (WAV sample rate / channels / codec / size)
  useEffect(() => {
    let cancelled = false;
    setMeta(null);
    void inspectAudioBlob(blob).then((info) => {
      if (cancelled) return;
      setMeta(info);
      if (info.estimatedDuration) {
        setDuration((prev) => (prev > 0 ? prev : info.estimatedDuration ?? 0));
      }
    });
    return () => {
      cancelled = true;
    };
  }, [blob]);

  // Mount WaveSurfer v7 instance per blob
  useEffect(() => {
    if (!containerRef.current || typeof window === "undefined") return;
    let cancelled = false;
    const url = URL.createObjectURL(blob);
    setBlobUrl(url);
    setLoading(true);
    setPlaying(false);
    setCurrentTime(0);
    setDuration(0);
    setError(undefined);

    const palette = resolveWaveformPalette(resolvedTheme);

    let wave: WaveSurfer;
    try {
      wave = WaveSurfer.create({
        container: containerRef.current,
        media: nativeControls ? (audioRef.current ?? undefined) : undefined,
        height: isCompact ? 44 : 60,
        waveColor: palette.waveColor,
        progressColor: palette.progressColor,
        cursorColor: palette.cursorColor,
        cursorWidth: 1.5,
        barWidth: 2.5,
        barGap: 2,
        barRadius: 999,
        barMinHeight: 2,
        normalize: true,
        dragToSeek: true,
        url,
      });
    } catch (err) {
      setLoading(false);
      setError(err);
      return () => {
        URL.revokeObjectURL(url);
      };
    }

    const unsubs = [
      wave.on("decode", (dur) => {
        if (cancelled) return;
        if (Number.isFinite(dur) && dur > 0) setDuration(dur);
      }),
      wave.on("ready", (dur) => {
        if (cancelled) return;
        setLoading(false);
        if (Number.isFinite(dur) && dur > 0) setDuration(dur);
        wave.setPlaybackRate(speedRef.current, true);
        wave.setMuted(mutedRef.current);
      }),
      wave.on("play", () => {
        if (!cancelled) setPlaying(true);
      }),
      wave.on("pause", () => {
        if (!cancelled) setPlaying(false);
      }),
      wave.on("finish", () => {
        if (!cancelled) {
          setPlaying(false);
          setCurrentTime(wave.getDuration());
        }
      }),
      wave.on("timeupdate", (time) => {
        if (!cancelled) setCurrentTime(time);
      }),
      wave.on("error", (err) => {
        if (cancelled) return;
        if (err instanceof Error && err.name === "AbortError") return;
        setLoading(false);
        setPlaying(false);
        setError(err);
      }),
    ];

    waveRef.current = wave;

    return () => {
      cancelled = true;
      waveRef.current = null;
      for (const unsub of unsubs) unsub();
      wave.destroy();
      URL.revokeObjectURL(url);
    };
  }, [blob, nativeControls, isCompact]);

  // Live-sync waveform palette when user toggles Light / Dark theme
  useEffect(() => {
    const wave = waveRef.current;
    if (!wave) return;
    wave.setOptions(resolveWaveformPalette(resolvedTheme));
  }, [resolvedTheme]);

  const resolvedFormat = useMemo(() => {
    if (format) return format.toUpperCase();
    if (!meta) return blob.type ? blob.type.split("/")[1]?.toUpperCase() : "AUDIO";
    return meta.codecLabel && meta.codecLabel !== meta.formatLabel
      ? `${meta.formatLabel} · ${meta.codecLabel}`
      : meta.formatLabel;
  }, [format, meta, blob.type]);

  const resolvedRate = sampleRate ?? meta?.sampleRate;
  const resolvedChannels = channels ?? meta?.channels;

  function handlePlayPause() {
    if (waveRef.current) {
      void waveRef.current.playPause();
    } else if (audioRef.current) {
      if (audioRef.current.paused) void audioRef.current.play();
      else audioRef.current.pause();
    }
  }

  function handleSpeedChange(next: number) {
    setSpeed(next);
    waveRef.current?.setPlaybackRate(next, true);
    if (audioRef.current) audioRef.current.playbackRate = next;
  }

  function handleMuteToggle() {
    const next = !muted;
    setMuted(next);
    waveRef.current?.setMuted(next);
    if (audioRef.current) audioRef.current.muted = next;
  }

  function handleDownload() {
    if (typeof document === "undefined") return;
    const ext = meta?.extension ?? inferAudioExtension(blob.type, format);
    const filename = downloadName ?? `voice-output.${ext}`;
    const href = blobUrl || URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = href;
    anchor.download = filename;
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
    if (!blobUrl) URL.revokeObjectURL(href);
  }

  const waveHeightClass = isCompact ? "h-[44px]" : "h-[60px]";

  return (
    <div
      className={cn(
        "overflow-hidden rounded-xl border border-border bg-surface shadow-xs",
        className,
      )}
    >
      {/* Header & acoustic metadata pills */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border-subtle bg-surface-subtle/60 px-3.5 py-2">
        <div className="flex min-w-0 items-center gap-2">
          <AudioLines
            className={cn(
              "h-3.5 w-3.5 shrink-0 transition-colors",
              playing ? "animate-pulse text-accent-text" : "text-fg-subtle",
            )}
            aria-hidden="true"
          />
          <span className="truncate text-xs font-medium text-fg">
            {title ?? (nativeControls ? "音色试听" : "合成音频")}
          </span>
          {playing && (
            <Badge tone="accent" size="sm" dot pulse>
              播放中
            </Badge>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {resolvedFormat && (
            <Badge tone="neutral" size="sm" className="font-mono">
              {resolvedFormat}
            </Badge>
          )}
          {resolvedRate ? (
            <Badge tone="neutral" size="sm" className="font-mono tabular-nums">
              {formatSampleRate(resolvedRate)}
            </Badge>
          ) : null}
          {resolvedChannels ? (
            <Badge tone="neutral" size="sm" className="font-mono">
              {formatChannels(resolvedChannels)}
            </Badge>
          ) : null}
          {blob.size > 0 && (
            <Badge tone="neutral" size="sm" className="font-mono tabular-nums">
              {formatByteSize(blob.size)}
            </Badge>
          )}
        </div>
      </div>

      {/* Waveform stage with zero-CLS skeleton & graceful error fallback */}
      <div className="relative bg-surface px-3.5 py-3">
        {error ? (
          <div className="space-y-2.5">
            <AlertBanner
              tone="danger"
              title="音频波形加载失败"
              description={errorText(error)}
            />
            {blobUrl && (
              <audio
                src={blobUrl}
                controls
                className="w-full"
              />
            )}
          </div>
        ) : (
          <div className={cn("relative w-full", waveHeightClass)}>
            {loading && (
              <div
                aria-hidden="true"
                className="absolute inset-0 flex items-center justify-between gap-1 px-0.5"
              >
                {SKELETON_BARS.map((pct, idx) => (
                  <span
                    key={idx}
                    className="w-1 flex-1 animate-pulse rounded-full bg-surface-active/80"
                    style={{ height: `${pct}%` }}
                  />
                ))}
              </div>
            )}
            <div
              ref={containerRef}
              className={cn(
                "h-full w-full transition-opacity duration-200",
                loading ? "opacity-0" : "opacity-100",
              )}
            />
          </div>
        )}
        {nativeControls && (
          <audio ref={audioRef} className="hidden" aria-hidden="true" />
        )}
      </div>

      {/* Precision transport controls */}
      <div className="flex flex-wrap items-center justify-between gap-2.5 border-t border-border-subtle bg-surface-subtle/50 px-3.5 py-2">
        <div className="flex items-center gap-3">
          <button
            type="button"
            disabled={Boolean(error)}
            aria-label={playing ? "暂停音频" : "播放或暂停音频"}
            onClick={handlePlayPause}
            className={cn(
              "inline-flex shrink-0 items-center justify-center rounded-full bg-accent text-accent-fg shadow-xs transition-colors hover:bg-accent-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-45",
              isCompact ? "h-8 w-8" : "h-9 w-9",
            )}
          >
            {playing ? (
              <Pause className="h-4 w-4 fill-current" aria-hidden="true" />
            ) : (
              <Play
                className="h-4 w-4 translate-x-[1px] fill-current"
                aria-hidden="true"
              />
            )}
          </button>

          <div className="flex items-baseline gap-1 font-mono text-xs tabular-nums select-none">
            <span className="font-semibold text-fg">
              {formatTimecode(currentTime)}
            </span>
            <span className="text-fg-subtle">/</span>
            <span className="text-fg-muted">{formatTimecode(duration)}</span>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <div
            role="group"
            aria-label="播放倍速"
            className="inline-flex items-center rounded-lg border border-border bg-surface p-0.5"
          >
            {PLAYBACK_SPEEDS.map((rate) => {
              const active = speed === rate;
              return (
                <button
                  key={rate}
                  type="button"
                  aria-pressed={active}
                  onClick={() => handleSpeedChange(rate)}
                  className={cn(
                    "inline-flex h-6 min-w-7 items-center justify-center rounded-md px-1.5 font-mono text-[11px] font-medium tabular-nums transition-colors",
                    active
                      ? "bg-accent-soft text-accent-text"
                      : "text-fg-muted hover:text-fg",
                  )}
                >
                  {rate}×
                </button>
              );
            })}
          </div>

          <SimpleTooltip content={muted ? "取消静音" : "静音"}>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              aria-label="静音"
              aria-pressed={muted}
              onClick={handleMuteToggle}
            >
              {muted ? (
                <VolumeX aria-hidden="true" />
              ) : (
                <Volume2 aria-hidden="true" />
              )}
            </Button>
          </SimpleTooltip>

          <SimpleTooltip content="下载音频">
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              aria-label="下载音频"
              onClick={handleDownload}
            >
              <Download aria-hidden="true" />
            </Button>
          </SimpleTooltip>
        </div>
      </div>
    </div>
  );
}
