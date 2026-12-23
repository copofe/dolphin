import { For, Show, createEffect, createMemo, createSignal, onCleanup } from "solid-js";
import {
  ArrowUpIcon,
  AudioPulse,
  CheckIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  CopyIcon,
  DialSwitch,
  Input,
  LoaderIcon,
  MicIcon,
  MicOffIcon,
  RotateCcwIcon,
  Select,
  Textarea,
  TrashIcon,
  UploadIcon,
  cn,
  toast,
} from "../../ui";
import { api, ApiError, type PlaygroundModel } from "../../lib/api";
import { generateASRCode } from "../../lib/codegen";
import { ExtraParamsEditor } from "../../components/SchemaForm";
import {
  InlineAudioPlayer,
  type InlineAudioPlayerHandle,
} from "../../components/audio/InlineAudioPlayer";
import { useMicStream } from "../../lib/audio/useMicStream";
import { useSampleRecorder } from "../../lib/audio/useSampleRecorder";
import { formatByteSize, formatTimecode } from "../../lib/audio/audioMeta";
import { wrapExtraForModel } from "../../lib/audioOptions";
import {
  parseASRResponse,
  startASRRealtimeSession,
  type ASRRealtimeHandle,
  type ParsedASRResult,
} from "../../lib/playground/asrSession";

interface ASRHistoryItem {
  seq: number;
  model: string;
  modelDisplayName: string;
  provider: string;
  providerName: string;
  driver: string;
  ttfaMs: number;
  elapsedMs: number;
  fileName: string;
  rawJson: string;
  parsed: ParsedASRResult;
}

const SPEAKER_COLORS = [
  { dot: "bg-[var(--dial-accent)]", text: "text-[var(--dial-accent)]" },
  { dot: "bg-[var(--dial-warning)]", text: "text-[var(--dial-warning)]" },
  { dot: "bg-[var(--dial-mint)]", text: "text-[var(--dial-mint)]" },
  { dot: "bg-[var(--dial-purple)]", text: "text-[var(--dial-purple)]" },
] as const;

function modelModeSummary(model: PlaygroundModel): string {
  const modes: string[] = [];
  if (model.modes.includes("file")) modes.push("文件");
  if (model.modes.includes("realtime")) modes.push("实时");
  return `${model.is_route ? "逻辑路由" : model.provider_name} · ${modes.join(" / ") || "转写"}`;
}

const MAX_ASR_HISTORY = 5;

export interface RecognitionPanelProps {
  asrModels: PlaygroundModel[];
  initialModelId?: string;
}

// @elyx design/screens/playground-asr.elyx#PlaygroundASRLight
export function RecognitionPanel(props: RecognitionPanelProps) {
  const [asrModelId, setAsrModelId] = createSignal(props.initialModelId || "");
  const [inputTab, setInputTab] = createSignal<"file" | "realtime">("file");

  // Reusable test audio sample (preserved across ASR model switches for A/B comparison)
  const [asrFile, setAsrFile] = createSignal<File | null>(null);
  const [dragging, setDragging] = createSignal(false);
  const [playbackTime, setPlaybackTime] = createSignal(0);

  // ASR params
  const [asrLang, setAsrLang] = createSignal("");
  const [asrPrompt, setAsrPrompt] = createSignal("");
  const [asrTimestamps, setAsrTimestamps] = createSignal("none");
  const [asrDiarize, setAsrDiarize] = createSignal(false);
  const [asrExtra, setAsrExtra] = createSignal<Record<string, unknown>>({});
  const [asrExtraInvalid, setAsrExtraInvalid] = createSignal(false);

  // Inspector UI state
  const [inspectorTab, setInspectorTab] = createSignal<"settings" | "history" | "code">("settings");
  const [modelMenuOpen, setModelMenuOpen] = createSignal(false);
  const [advancedOpen, setAdvancedOpen] = createSignal(false);
  const [codeLang, setCodeLang] = createSignal<"python" | "curl" | "ws">("python");
  const [copiedCode, setCopiedCode] = createSignal(false);
  const [copiedTranscript, setCopiedTranscript] = createSignal(false);

  // Transcription results
  const [transcribing, setTranscribing] = createSignal(false);
  const [history, setHistory] = createSignal<ASRHistoryItem[]>([]);
  const [activeResultSeq, setActiveResultSeq] = createSignal<number | null>(null);
  const [resultView, setResultView] = createSignal<"readable" | "json">("readable");

  // Realtime mic ASR state & sample recorder
  const liveMic = useMicStream();
  const sampleRec = useSampleRecorder({ sampleRate: 16000, fileNamePrefix: "现场测试录音" });
  let realtimeSession: ASRRealtimeHandle | null = null;
  let fileInputRef: HTMLInputElement | undefined;
  let modelMenuWrapEl: HTMLDivElement | undefined;
  let sourcePlayerHandle: InlineAudioPlayerHandle | undefined;
  let historySeq = 0;

  const [liveConnecting, setLiveConnecting] = createSignal(false);
  const [livePartial, setLivePartial] = createSignal("");
  const [liveFinals, setLiveFinals] = createSignal<string[]>([]);

  const currentASR = createMemo(
    () => props.asrModels.find((m) => m.id === asrModelId()) || props.asrModels[0],
  );
  const supportsFile = createMemo(() => Boolean(currentASR()?.modes.includes("file")));
  const supportsRealtime = createMemo(() => Boolean(currentASR()?.modes.includes("realtime")));

  const activeResult = createMemo(() => {
    const list = history();
    if (list.length === 0) return null;
    const seq = activeResultSeq();
    return list.find((item) => item.seq === seq) || list[0];
  });

  const uniqueSpeakers = createMemo(() => {
    const segs = activeResult()?.parsed.segments || [];
    const seen: string[] = [];
    for (const s of segs) {
      if (s.speaker && !seen.includes(s.speaker)) seen.push(s.speaker);
    }
    return seen;
  });

  function speakerColor(spk?: string) {
    if (!spk) return SPEAKER_COLORS[0];
    const idx = uniqueSpeakers().indexOf(spk);
    return SPEAKER_COLORS[(idx >= 0 ? idx : 0) % SPEAKER_COLORS.length];
  }

  if (typeof document !== "undefined") {
    const onPointerDown = (e: PointerEvent) => {
      if (modelMenuOpen() && !modelMenuWrapEl?.contains(e.target as Node | null)) {
        setModelMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") setModelMenuOpen(false);
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    onCleanup(() => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    });
  }

  createEffect(
    () => [props.initialModelId, props.asrModels] as const,
    ([initId, list]) => {
      if (initId && list.some((m) => m.id === initId)) {
        setAsrModelId(initId);
      }
    },
  );

  function stopMicSession() {
    if (realtimeSession) {
      const s = realtimeSession;
      realtimeSession = null;
      s.abort();
    } else {
      liveMic.stop();
    }
    setLiveConnecting(false);
  }

  function resetAsrParams() {
    setAsrLang("");
    setAsrPrompt("");
    setAsrTimestamps("none");
    setAsrDiarize(false);
    setAsrExtra({});
    setAsrExtraInvalid(false);
  }

  createEffect(
    () => currentASR()?.id,
    () => {
      const model = currentASR();
      if (!model) return;
      stopMicSession();
      setLivePartial("");
      setLiveFinals([]);
      setAsrExtra({});
      setAsrExtraInvalid(false);

      const hasFile = model.modes.includes("file");
      const hasRealtime = model.modes.includes("realtime");
      if (!hasFile && hasRealtime) {
        setInputTab("realtime");
        setCodeLang("ws");
      } else if (hasFile && !hasRealtime) {
        setInputTab("file");
        setCodeLang("python");
      } else if (hasFile) {
        setCodeLang("python");
      }
    },
  );

  onCleanup(() => {
    stopMicSession();
    sampleRec.cancel();
  });

  async function toggleSampleRecording() {
    if (sampleRec.recording()) {
      const elapsed = sampleRec.seconds();
      const recFile = sampleRec.stop();
      if (recFile) {
        setAsrFile(recFile);
        setPlaybackTime(0);
        toast.success(`已录制 ${elapsed} 秒测试样本`);
      }
      return;
    }

    stopMicSession();
    try {
      await sampleRec.start();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "无法访问麦克风，请检查浏览器权限");
    }
  }

  async function runFileASR() {
    const model = currentASR();
    if (!model) return;
    if (!model.modes.includes("file")) {
      toast.error("该模型仅支持实时听写，请切换到「实时听写」");
      return;
    }
    if (asrExtraInvalid()) {
      toast.error("请先修正高级参数中的格式错误");
      return;
    }
    const file = asrFile();
    if (!file) {
      toast.error("请先录音或导入音频文件");
      return;
    }
    setTranscribing(true);
    const startedAt = performance.now();
    try {
      const form = new FormData();
      form.append("model", model.id);
      form.append("file", file);
      if (model.params?.language && asrLang().trim()) form.append("language", asrLang().trim());
      if (model.params?.prompt && asrPrompt().trim()) form.append("prompt", asrPrompt().trim());
      if (model.params?.timestamps && asrTimestamps() !== "none") {
        form.append("timestamps", asrTimestamps());
      }
      if (model.params?.diarize && asrDiarize()) form.append("diarize", "true");
      const wrappedExtra = wrapExtraForModel(model, asrExtra());
      if (wrappedExtra) form.append("extra", JSON.stringify(wrappedExtra));

      const res = await api.playgroundTranscribe(form);
      const elapsedMs = Math.round(performance.now() - startedAt);
      let pretty = res.raw;
      try {
        pretty = JSON.stringify(JSON.parse(res.raw), null, 2);
      } catch {}
      const item: ASRHistoryItem = {
        seq: ++historySeq,
        model: model.id,
        modelDisplayName: model.display_name,
        provider: res.provider || model.provider,
        providerName: model.provider_name,
        driver: model.driver,
        ttfaMs: res.ttfaMs || elapsedMs,
        elapsedMs,
        fileName: file.name,
        rawJson: pretty,
        parsed: parseASRResponse(res.raw),
      };
      setHistory((prev) => [item, ...prev].slice(0, MAX_ASR_HISTORY));
      setActiveResultSeq(item.seq);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "语音转写失败");
    } finally {
      setTranscribing(false);
    }
  }

  function toggleMicASR() {
    if (liveConnecting()) {
      stopMicSession();
      return;
    }
    if (liveMic.recording() && realtimeSession) {
      realtimeSession.finish();
      return;
    }
    const model = currentASR();
    if (!model) return;
    if (asrExtraInvalid()) {
      toast.error("请先修正高级参数中的格式错误");
      return;
    }
    stopMicSession();
    setLivePartial("");
    setLiveFinals([]);
    setLiveConnecting(true);

    const rate = model.audio?.default?.sample_rate || model.audio?.sample_rates?.[0] || 16000;
    const session = startASRRealtimeSession(
      {
        modelId: model.id,
        sampleRate: rate,
        language: model.params?.language ? asrLang().trim() || undefined : undefined,
        extra: wrapExtraForModel(model, asrExtra()),
        startMic: (sr, onPcm) => liveMic.start(sr, onPcm),
        stopMic: () => liveMic.stop(),
      },
      {
        onReady: () => setLiveConnecting(false),
        onPartial: (text) => setLivePartial(text),
        onFinal: (text) => setLiveFinals((prev) => [...prev, text]),
        onError: (msg) => {
          setLiveConnecting(false);
          toast.error(msg);
        },
        onClose: () => {
          setLiveConnecting(false);
          if (realtimeSession === session) realtimeSession = null;
        },
      },
    );
    realtimeSession = session;
  }

  const code = createMemo(() =>
    generateASRCode({
      model: currentASR()?.id || "",
      modes: currentASR()?.modes,
      language: currentASR()?.params?.language ? asrLang() : undefined,
      prompt: currentASR()?.params?.prompt ? asrPrompt() : undefined,
      timestamps: currentASR()?.params?.timestamps ? asrTimestamps() : undefined,
      diarize: currentASR()?.params?.diarize ? asrDiarize() : undefined,
      sampleRate: currentASR()?.audio?.default?.sample_rate || 16000,
      channels: currentASR()?.audio?.default?.channels || 1,
      extra: wrapExtraForModel(currentASR(), asrExtra()),
    }),
  );

  const activeCodeText = createMemo(() => {
    const c = code();
    if (codeLang() === "curl") return c.curl;
    if (codeLang() === "ws") return c.ws;
    return c.python;
  });

  const copyableTranscriptText = createMemo(() => {
    if (inputTab() === "realtime") {
      return [...liveFinals(), livePartial()].filter(Boolean).join("\n");
    }
    const res = activeResult();
    if (!res) return "";
    return resultView() === "json" ? res.rawJson : res.parsed.text || res.rawJson;
  });

  async function copyTranscript() {
    const txt = copyableTranscriptText();
    if (!txt) return;
    try {
      await navigator.clipboard.writeText(txt);
      setCopiedTranscript(true);
      window.setTimeout(() => setCopiedTranscript(false), 1500);
    } catch {
      toast.error("复制失败");
    }
  }

  async function copyActiveCode() {
    try {
      await navigator.clipboard.writeText(activeCodeText());
      setCopiedCode(true);
      window.setTimeout(() => setCopiedCode(false), 1500);
    } catch {
      toast.error("复制失败");
    }
  }

  return (
    <div
      class="flex h-full min-h-[calc(100dvh-56px)] flex-col md:min-h-0 lg:flex-row"
      onDragOver={(e) => {
        if (supportsFile()) {
          e.preventDefault();
          setDragging(true);
        }
      }}
      onDragLeave={() => setDragging(false)}
      onDrop={(e) => {
        e.preventDefault();
        setDragging(false);
        const f = e.dataTransfer?.files?.[0];
        if (f && supportsFile()) {
          setInputTab("file");
          setAsrFile(f);
          setPlaybackTime(0);
        }
      }}
    >
      <input
        ref={fileInputRef}
        type="file"
        accept="audio/*,.mp3,.wav,.m4a,.ogg,.flac,.webm,.pcm"
        class="hidden"
        onChange={(e) => {
          const f = e.currentTarget.files?.[0];
          if (f) {
            setInputTab("file");
            setAsrFile(f);
            setPlaybackTime(0);
          }
          e.currentTarget.value = "";
        }}
      />

      {/* CENTER STAGE: Synced Open Transcript + Inline Player + Bottom Capture Dock */}
      <section class="flex min-h-0 min-w-0 flex-1 flex-col justify-between gap-[18px] px-5 pt-7 pb-6 sm:px-10 lg:px-12">
        <div class="flex min-h-0 flex-1 flex-col gap-[18px]">
          {/* Meta Strip */}
          <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
            <div class="flex flex-wrap items-center gap-3">
              {/* Mode Underline Tabs */}
              <div class="flex items-center gap-3.5">
                <Show when={supportsFile()}>
                  <button
                    type="button"
                    onClick={() => setInputTab("file")}
                    class={cn(
                      "inline-flex h-[26px] items-center border-b-2 text-[13px] transition-colors",
                      inputTab() === "file"
                        ? "border-[var(--dial-accent)] font-semibold text-[var(--dial-text-root)]"
                        : "border-transparent font-medium text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
                    )}
                  >
                    文件转写
                  </button>
                </Show>
                <Show when={supportsRealtime()}>
                  <button
                    type="button"
                    onClick={() => setInputTab("realtime")}
                    class={cn(
                      "inline-flex h-[26px] items-center border-b-2 text-[13px] transition-colors",
                      inputTab() === "realtime"
                        ? "border-[var(--dial-accent)] font-semibold text-[var(--dial-text-root)]"
                        : "border-transparent font-medium text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
                    )}
                  >
                    实时听写
                  </button>
                </Show>
              </div>

              {/* Speakers & Latency/Language Stats (File mode) */}
              <Show when={inputTab() === "file" && activeResult()}>
                {(res) => (
                  <>
                    <span aria-hidden="true" class="h-3 w-px bg-[var(--dial-border)]" />
                    <For each={uniqueSpeakers()}>
                      {(spk) => (
                        <span class="inline-flex items-center gap-1.5 text-xs text-[var(--dial-text-secondary)]">
                          <span class={cn("size-1.5 rounded-full", speakerColor(spk).dot)} />
                          说话人 {spk}
                        </span>
                      )}
                    </For>
                    <span class="font-mono text-xs text-[var(--dial-text-tertiary)]">
                      · {res().elapsedMs} ms
                      <Show when={res().parsed.language}> · {res().parsed.language}</Show>
                    </span>
                  </>
                )}
              </Show>
            </div>

            {/* Right Actions: Copy + Readable/JSON Toggle */}
            <div class="flex items-center gap-2.5">
              <Show when={copyableTranscriptText()}>
                <button
                  type="button"
                  onClick={() => void copyTranscript()}
                  class="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--dial-text-secondary)] transition-colors hover:text-[var(--dial-text-root)]"
                >
                  <Show when={copiedTranscript()} fallback={<CopyIcon size={12} />}>
                    <CheckIcon size={12} class="text-[var(--dial-accent)]" />
                  </Show>
                  {copiedTranscript() ? "已复制" : "复制全文"}
                </button>
              </Show>

              <Show when={inputTab() === "file" && activeResult()}>
                <div class="inline-flex items-center gap-0.5 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] p-0.5">
                  <button
                    type="button"
                    onClick={() => setResultView("readable")}
                    class={cn(
                      "inline-flex h-[22px] items-center rounded-[5px] px-2 text-[11px] transition-colors",
                      resultView() === "readable"
                        ? "studio-card border border-[var(--dial-border-subtle)] font-semibold text-[var(--dial-text-root)]"
                        : "text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
                    )}
                  >
                    可读稿
                  </button>
                  <button
                    type="button"
                    onClick={() => setResultView("json")}
                    class={cn(
                      "inline-flex h-[22px] items-center rounded-[5px] px-2 font-mono text-[11px] transition-colors",
                      resultView() === "json"
                        ? "studio-card border border-[var(--dial-border-subtle)] font-semibold text-[var(--dial-text-root)]"
                        : "text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
                    )}
                  >
                    JSON
                  </button>
                </div>
              </Show>
            </div>
          </div>

          {/* FILE TRANSCRIPTION BODY */}
          <Show when={supportsFile() && (!supportsRealtime() || inputTab() === "file")}>
            <Show when={asrFile()}>
              {(f) => {
                const ext = () => f().name.split(".").pop()?.toUpperCase() || "AUDIO";
                return (
                  <InlineAudioPlayer
                    active
                    blob={f()}
                    format={ext().toLowerCase()}
                    downloadName={f().name}
                    playerRef={(h) => {
                      sourcePlayerHandle = h;
                    }}
                    onTimeUpdate={(t) => setPlaybackTime(t)}
                    meta={`${f().name} · ${ext()} · ${formatByteSize(f().size)}${
                      (activeResult()?.parsed.segments.length || 0) > 0
                        ? " · 点击下方片段跳转定位"
                        : ""
                    }`}
                  />
                );
              }}
            </Show>

            <div class="studio-scroller min-h-0 flex-1 overflow-y-auto pr-1">
              <Show
                when={activeResult()}
                fallback={
                  <div
                    class={cn(
                      "flex h-full min-h-[240px] flex-col items-center justify-center rounded-[var(--dial-radius-panel)] border border-dashed text-center transition-colors",
                      dragging()
                        ? "border-[var(--dial-accent)] bg-[var(--dial-accent-bg)]"
                        : "border-transparent",
                    )}
                  >
                    <p class="max-w-md text-[15px] leading-relaxed text-[var(--dial-text-secondary)]">
                      {asrFile()
                        ? "样本已就绪，点击右下角按钮开始转写；切换模型后可一键横向 A/B 对比。"
                        : "在下方录制测试样本、导入音频，或直接拖入音频文件即可开始语音转写。"}
                    </p>
                  </div>
                }
              >
                {(res) => (
                  <Show
                    when={resultView() === "readable"}
                    fallback={
                      <pre class="studio-card studio-scroller overflow-auto rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] p-4 font-mono text-xs leading-relaxed text-[var(--dial-text-secondary)]">
                        <code>{res().rawJson}</code>
                      </pre>
                    }
                  >
                    <Show
                      when={res().parsed.segments.length > 0}
                      fallback={
                        <p class="text-[16px] leading-[1.7] whitespace-pre-wrap text-[var(--dial-text-root)]">
                          {res().parsed.text || "（未识别出有效文本）"}
                        </p>
                      }
                    >
                      <div class="space-y-[18px]">
                        <For each={res().parsed.segments}>
                          {(seg) => {
                            const isCurrent = () =>
                              playbackTime() >= seg.startSec &&
                              playbackTime() <= Math.max(seg.endSec, seg.startSec + 0.25) &&
                              playbackTime() > 0;
                            return (
                              <button
                                type="button"
                                onClick={() => sourcePlayerHandle?.seekTo(seg.startSec, true)}
                                class={cn(
                                  "flex w-full flex-col items-start gap-[5px] text-left transition-all",
                                  isCurrent()
                                    ? "border-l-2 border-[var(--dial-accent)] py-0.5 pl-3.5"
                                    : "hover:opacity-90",
                                )}
                              >
                                <div class="flex items-center gap-2">
                                  <span
                                    class={cn(
                                      "font-mono text-[11px]",
                                      isCurrent()
                                        ? "text-[var(--dial-accent)]"
                                        : "text-[var(--dial-text-tertiary)]",
                                    )}
                                  >
                                    {formatTimecode(seg.startSec)} - {formatTimecode(seg.endSec)}
                                  </span>
                                  <Show when={seg.speaker}>
                                    <span
                                      class={cn(
                                        "text-[11px]",
                                        isCurrent() ? "font-semibold" : "font-medium",
                                        speakerColor(seg.speaker).text,
                                      )}
                                    >
                                      说话人 {seg.speaker}
                                    </span>
                                  </Show>
                                  <Show when={isCurrent()}>
                                    <span class="inline-flex h-[18px] items-center rounded-[4px] bg-[var(--dial-accent-bg)] px-1.5 text-[10px] font-medium text-[var(--dial-accent)]">
                                      当前播放
                                    </span>
                                  </Show>
                                </div>
                                <p
                                  class={cn(
                                    "leading-[1.6]",
                                    isCurrent()
                                      ? "text-[17px] font-semibold text-[var(--dial-text-root)]"
                                      : "text-[16px] text-[var(--dial-text-secondary)]",
                                  )}
                                >
                                  {seg.text}
                                </p>
                              </button>
                            );
                          }}
                        </For>
                      </div>
                    </Show>
                  </Show>
                )}
              </Show>
            </div>
          </Show>

          {/* REALTIME STREAMING DICTATION BODY */}
          <Show when={supportsRealtime() && (!supportsFile() || inputTab() === "realtime")}>
            <div class="studio-scroller min-h-0 flex-1 space-y-3 overflow-y-auto pr-1">
              <Show
                when={liveFinals().length > 0 || livePartial() || liveMic.recording()}
                fallback={
                  <div class="flex h-full min-h-[240px] items-center justify-center text-center">
                    <p class="max-w-md text-[15px] leading-relaxed text-[var(--dial-text-secondary)]">
                      点击下方「开始实时听写」直接说话，灰字为流式中间结果，黑字为定稿语句。
                    </p>
                  </div>
                }
              >
                <For each={liveFinals()}>
                  {(line) => (
                    <p class="text-[16px] leading-[1.65] text-[var(--dial-text-root)]">{line}</p>
                  )}
                </For>
                <Show when={livePartial()}>
                  <p class="text-[16px] leading-[1.65] text-[var(--dial-text-tertiary)]">
                    {livePartial()}
                  </p>
                </Show>
              </Show>
            </div>
          </Show>
        </div>

        {/* BOTTOM FLOATING CAPTURE DOCK */}
        <div class="studio-card flex shrink-0 flex-wrap items-center justify-between gap-2.5 rounded-[var(--dial-radius-panel)] border border-[var(--dial-border-subtle)] px-3.5 py-2.5">
          <Show
            when={inputTab() === "file"}
            fallback={
              <>
                <div class="flex items-center gap-2.5 text-xs text-[var(--dial-text-secondary)]">
                  <Show
                    when={liveMic.recording()}
                    fallback={<span>WebSocket PCM 实时流式收音</span>}
                  >
                    <AudioPulse active />
                    <span class="font-medium text-[var(--dial-accent)]">正在实时收音识别…</span>
                  </Show>
                </div>
                <button
                  type="button"
                  onClick={toggleMicASR}
                  class={cn(
                    "dial-press inline-flex h-8 items-center gap-1.5 rounded-full px-4 text-xs font-semibold transition-colors",
                    liveMic.recording() || liveConnecting()
                      ? "bg-[var(--dial-error)] text-white hover:bg-[var(--dial-error-hover)]"
                      : "bg-[var(--dial-accent)] text-[var(--dial-accent-fg)] hover:bg-[var(--dial-accent-hover)]",
                  )}
                >
                  <Show
                    when={liveMic.recording() || liveConnecting()}
                    fallback={<MicIcon size={13} />}
                  >
                    <MicOffIcon size={13} />
                  </Show>
                  {liveConnecting()
                    ? "连接中…"
                    : liveMic.recording()
                      ? "停止实时听写"
                      : "开始实时听写"}
                </button>
              </>
            }
          >
            <div class="flex flex-wrap items-center gap-2">
              <button
                type="button"
                onClick={() => void toggleSampleRecording()}
                class={cn(
                  "inline-flex h-[30px] items-center gap-1.5 rounded-full px-[11px] text-xs font-medium transition-colors",
                  sampleRec.recording()
                    ? "bg-[var(--dial-error)] text-white"
                    : "bg-[var(--dial-surface)] text-[var(--dial-text-root)] hover:bg-[var(--dial-surface-hover)]",
                )}
              >
                <Show
                  when={sampleRec.recording()}
                  fallback={<MicIcon size={12} class="text-[var(--dial-error)]" />}
                >
                  <MicOffIcon size={12} />
                </Show>
                {sampleRec.recording() ? `停止录音 (${sampleRec.seconds()}s)` : "录音"}
              </button>

              <button
                type="button"
                disabled={sampleRec.recording()}
                onClick={() => fileInputRef?.click()}
                class="inline-flex h-[30px] items-center gap-1.5 rounded-full bg-[var(--dial-surface)] px-[11px] text-xs font-medium text-[var(--dial-text-secondary)] transition-colors hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)] disabled:opacity-40"
              >
                <UploadIcon size={12} />
                导入音频
              </button>

              <Show
                when={asrFile() && !sampleRec.recording()}
                fallback={
                  <span class="text-[11px] text-[var(--dial-text-tertiary)]">
                    切换模型保留当前音频，一键 A/B 对比
                  </span>
                }
              >
                <span class="inline-flex items-center gap-1.5 text-[11px] text-[var(--dial-text-tertiary)]">
                  <span>切换模型保留当前音频，一键 A/B 对比</span>
                  <button
                    type="button"
                    aria-label="清除测试音频"
                    onClick={() => setAsrFile(null)}
                    class="rounded p-1 text-[var(--dial-text-tertiary)] hover:bg-[var(--dial-surface)] hover:text-[var(--dial-error)]"
                  >
                    <TrashIcon size={12} />
                  </button>
                </span>
              </Show>
            </div>

            <div class="flex items-center gap-2">
              <span class="text-xs font-medium text-[var(--dial-text-secondary)]">
                {history().some((h) => h.fileName === asrFile()?.name) ? "重新转写" : "开始转写"}
              </span>
              <button
                type="button"
                aria-label="开始语音转写"
                disabled={!asrFile() || transcribing() || asrExtraInvalid()}
                onClick={() => void runFileASR()}
                class="dial-press-icon inline-flex size-8 items-center justify-center rounded-full bg-[var(--dial-accent)] text-[var(--dial-accent-fg)] transition-colors hover:bg-[var(--dial-accent-hover)] disabled:pointer-events-none disabled:opacity-40"
              >
                <Show when={!transcribing()} fallback={<LoaderIcon size={14} class="animate-spin" />}>
                  <ArrowUpIcon size={15} />
                </Show>
              </button>
            </div>
          </Show>
        </div>
      </section>

      {/* RIGHT INSPECTOR: Settings | History N | Code */}
      <aside class="studio-inspector studio-scroller flex w-full shrink-0 flex-col gap-5 overflow-y-auto border-t border-[var(--dial-border-subtle)] px-5 py-[22px] lg:h-full lg:w-[348px] lg:border-t-0 lg:border-l">
        {/* Underline Tabs */}
        <div
          role="tablist"
          aria-label="语音识别检查器"
          class="flex shrink-0 items-center gap-5 border-b border-[var(--dial-border-subtle)]"
        >
          <button
            type="button"
            role="tab"
            aria-selected={inspectorTab() === "settings" ? "true" : "false"}
            onClick={() => setInspectorTab("settings")}
            class={cn(
              "inline-flex h-8 items-center border-b-2 text-[13px] transition-colors",
              inspectorTab() === "settings"
                ? "border-[var(--dial-accent)] font-semibold text-[var(--dial-text-root)]"
                : "border-transparent font-medium text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
            )}
          >
            设置
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={inspectorTab() === "history" ? "true" : "false"}
            onClick={() => setInspectorTab("history")}
            class={cn(
              "inline-flex h-8 items-center gap-1.5 border-b-2 text-[13px] transition-colors",
              inspectorTab() === "history"
                ? "border-[var(--dial-accent)] font-semibold text-[var(--dial-text-root)]"
                : "border-transparent font-medium text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
            )}
          >
            <span>对比记录</span>
            <Show when={history().length > 0}>
              <span class="font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                {history().length}
              </span>
            </Show>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={inspectorTab() === "code" ? "true" : "false"}
            onClick={() => setInspectorTab("code")}
            class={cn(
              "inline-flex h-8 items-center border-b-2 text-[13px] transition-colors",
              inspectorTab() === "code"
                ? "border-[var(--dial-accent)] font-semibold text-[var(--dial-text-root)]"
                : "border-transparent font-medium text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
            )}
          >
            代码
          </button>
        </div>

        {/* Tab 1: Settings */}
        <Show when={inspectorTab() === "settings"}>
          <div class="flex flex-col gap-4">
            {/* Model Block */}
            <div ref={modelMenuWrapEl} class="relative space-y-1.5">
              <div class="flex items-center justify-between">
                <span class="text-xs font-medium text-[var(--dial-text-secondary)]">模型</span>
                <button
                  type="button"
                  onClick={() => {
                    resetAsrParams();
                    toast.info("已重置识别参数");
                  }}
                  class="inline-flex items-center gap-1 text-[11px] text-[var(--dial-text-tertiary)] transition-colors hover:text-[var(--dial-text-root)]"
                >
                  <RotateCcwIcon size={11} />
                  重置
                </button>
              </div>

              <button
                type="button"
                aria-expanded={modelMenuOpen() ? "true" : "false"}
                aria-label="选择识别模型"
                onClick={() => setModelMenuOpen((v) => !v)}
                class="studio-card flex w-full items-center justify-between gap-2 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] px-3 py-2.5 text-left transition-colors hover:border-[var(--dial-border-hover)]"
              >
                <div class="min-w-0 flex-1 space-y-0.5">
                  <div class="flex items-center gap-1.5">
                    <span class="truncate text-[13px] font-semibold text-[var(--dial-text-root)]">
                      {currentASR()?.display_name}
                    </span>
                    <Show when={currentASR()?.params?.diarize}>
                      <span class="inline-flex h-[18px] shrink-0 items-center rounded-[4px] bg-[var(--dial-accent-bg)] px-1.5 text-[10px] font-medium text-[var(--dial-accent)]">
                        说话人分离
                      </span>
                    </Show>
                  </div>
                  <div class="truncate text-[11px] text-[var(--dial-text-tertiary)]">
                    {currentASR() ? modelModeSummary(currentASR()!) : ""}
                  </div>
                </div>
                <ChevronDownIcon size={14} class="shrink-0 text-[var(--dial-text-tertiary)]" />
              </button>

              <Show when={modelMenuOpen()}>
                <div class="studio-scroller absolute top-full right-0 left-0 z-30 mt-1.5 max-h-72 overflow-y-auto rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border)] bg-[var(--dial-bg-dropdown)] p-1 shadow-[var(--dial-shadow-md)]">
                  <For each={props.asrModels}>
                    {(m) => {
                      const selected = () => currentASR()?.id === m.id;
                      return (
                        <button
                          type="button"
                          onClick={() => {
                            setAsrModelId(m.id);
                            setModelMenuOpen(false);
                          }}
                          class={cn(
                            "flex w-full items-center justify-between gap-2 rounded-[var(--dial-radius)] px-2.5 py-2 text-left transition-colors",
                            selected()
                              ? "bg-[var(--dial-accent-bg)]"
                              : "hover:bg-[var(--dial-surface)]",
                          )}
                        >
                          <div class="min-w-0 flex-1">
                            <div class="truncate text-xs font-semibold text-[var(--dial-text-root)]">
                              {m.display_name}
                            </div>
                            <div class="truncate text-[11px] text-[var(--dial-text-tertiary)]">
                              {modelModeSummary(m)}
                            </div>
                          </div>
                          <Show when={selected()}>
                            <CheckIcon size={13} class="shrink-0 text-[var(--dial-accent)]" />
                          </Show>
                        </button>
                      );
                    }}
                  </For>
                </div>
              </Show>
            </div>

            {/* Language */}
            <Show when={currentASR()?.params?.language}>
              {(langSpec) => (
                <div class="space-y-1.5">
                  <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                    语言
                  </label>
                  <Show
                    when={langSpec().enum?.length}
                    fallback={
                      <Input
                        value={asrLang()}
                        placeholder={langSpec().placeholder || "自动（留空或填 zh / en）"}
                        onInput={(e) => setAsrLang(e.currentTarget.value)}
                      />
                    }
                  >
                    <Select
                      value={asrLang()}
                      onChange={(e) => setAsrLang(e.currentTarget.value)}
                    >
                      <option value="">自动</option>
                      <For each={langSpec().enum!}>
                        {(opt) => <option value={String(opt)}>{String(opt)}</option>}
                      </For>
                    </Select>
                  </Show>
                </div>
              )}
            </Show>

            {/* Timestamps */}
            <Show when={currentASR()?.params?.timestamps}>
              {(tsSpec) => (
                <div class="space-y-1.5">
                  <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                    时间戳
                  </label>
                  <Select
                    value={asrTimestamps()}
                    onChange={(e) => setAsrTimestamps(e.currentTarget.value)}
                  >
                    <option value="none">不返回</option>
                    <For
                      each={
                        tsSpec().enum?.length ? tsSpec().enum!.map(String) : ["segment", "word"]
                      }
                    >
                      {(opt) => (
                        <option value={opt}>
                          {opt === "segment" ? "句级" : opt === "word" ? "词级" : opt}
                        </option>
                      )}
                    </For>
                  </Select>
                </div>
              )}
            </Show>

            {/* Diarize Switch */}
            <Show when={currentASR()?.params?.diarize}>
              <DialSwitch
                label="说话人分离"
                checked={asrDiarize()}
                onCheckedChange={setAsrDiarize}
              />
            </Show>

            {/* Hotwords / Prompt */}
            <Show when={currentASR()?.params?.prompt}>
              {(pSpec) => (
                <div class="space-y-1.5">
                  <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                    热词 / Prompt
                  </label>
                  <Textarea
                    rows={3}
                    class="min-h-[76px] font-mono text-xs leading-relaxed"
                    value={asrPrompt()}
                    placeholder={pSpec().placeholder || "输入专有名词或上下文提示提升准确率…"}
                    onInput={(e) => setAsrPrompt(e.currentTarget.value)}
                  />
                </div>
              )}
            </Show>

            {/* Advanced Extra Params */}
            <Show
              when={
                Object.keys(currentASR()?.extra_params || {}).length > 0 ||
                currentASR()?.allow_unknown_extra
              }
            >
              <div class="space-y-2.5 border-t border-[var(--dial-border-subtle)] pt-3">
                <button
                  type="button"
                  aria-expanded={advancedOpen() ? "true" : "false"}
                  onClick={() => setAdvancedOpen((v) => !v)}
                  class="flex w-full items-center justify-between text-left"
                >
                  <span class="inline-flex items-center gap-1 text-xs font-semibold text-[var(--dial-text-secondary)]">
                    <Show when={advancedOpen()} fallback={<ChevronRightIcon size={13} />}>
                      <ChevronDownIcon size={13} />
                    </Show>
                    高级参数
                  </span>
                </button>

                <Show when={advancedOpen()}>
                  <ExtraParamsEditor
                    compact
                    specs={currentASR()?.extra_params}
                    value={asrExtra()}
                    allowCustomJSON={currentASR()?.allow_unknown_extra ?? true}
                    onChange={setAsrExtra}
                    onValidationChange={setAsrExtraInvalid}
                  />
                </Show>
              </div>
            </Show>
          </div>
        </Show>

        {/* Tab 2: Comparison History */}
        <Show when={inspectorTab() === "history"}>
          <div class="flex flex-col gap-3">
            <Show
              when={history().length > 0}
              fallback={
                <p class="py-8 text-center text-xs text-[var(--dial-text-tertiary)]">
                  暂无对比记录。用不同模型转写同一段音频后，可在此快速切换比对识别结果与耗时。
                </p>
              }
            >
              <div class="flex items-center justify-between">
                <span class="text-[11px] text-[var(--dial-text-tertiary)]">
                  保留最近 {MAX_ASR_HISTORY} 轮转写结果
                </span>
                <button
                  type="button"
                  onClick={() => {
                    setHistory([]);
                    setActiveResultSeq(null);
                  }}
                  class="text-[11px] text-[var(--dial-text-tertiary)] hover:text-[var(--dial-error)]"
                >
                  清空记录
                </button>
              </div>

              <div class="space-y-2">
                <For each={history()}>
                  {(item) => {
                    const selected = () => activeResult()?.seq === item.seq;
                    return (
                      <button
                        type="button"
                        onClick={() => setActiveResultSeq(item.seq)}
                        class={cn(
                          "studio-card flex w-full flex-col gap-1.5 rounded-[var(--dial-radius-card-sm)] border p-3 text-left transition-colors",
                          selected()
                            ? "border-[var(--dial-accent)]"
                            : "border-[var(--dial-border-subtle)] hover:border-[var(--dial-border-hover)]",
                        )}
                      >
                        <div class="flex items-center justify-between gap-2 text-xs">
                          <span class="truncate font-semibold text-[var(--dial-text-root)]">
                            #{item.seq} · {item.modelDisplayName}
                          </span>
                          <span class="shrink-0 font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                            {item.elapsedMs} ms
                          </span>
                        </div>
                        <div class="truncate text-[11px] text-[var(--dial-text-tertiary)]">
                          {item.providerName} · {item.fileName}
                        </div>
                        <p class="line-clamp-2 text-xs leading-relaxed text-[var(--dial-text-secondary)]">
                          {item.parsed.text || "（空结果）"}
                        </p>
                      </button>
                    );
                  }}
                </For>
              </div>
            </Show>
          </div>
        </Show>

        {/* Tab 3: Code */}
        <Show when={inspectorTab() === "code"}>
          <div class="flex min-h-0 flex-1 flex-col gap-3">
            <div class="flex items-center justify-between gap-2">
              <div class="inline-flex items-center gap-0.5 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] p-0.5">
                <For
                  each={[
                    ["python", "Python"],
                    ["curl", "cURL"],
                    ["ws", "WS"],
                  ] as const}
                >
                  {([val, label]) => (
                    <button
                      type="button"
                      onClick={() => setCodeLang(val)}
                      class={cn(
                        "inline-flex h-6 items-center rounded-[6px] px-2 font-mono text-[11px] transition-colors",
                        codeLang() === val
                          ? "studio-card border border-[var(--dial-border-subtle)] text-[var(--dial-text-root)]"
                          : "text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
                      )}
                    >
                      {label}
                    </button>
                  )}
                </For>
              </div>

              <button
                type="button"
                onClick={() => void copyActiveCode()}
                class="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--dial-text-secondary)] transition-colors hover:text-[var(--dial-text-root)]"
              >
                <Show when={copiedCode()} fallback={<CopyIcon size={12} />}>
                  <CheckIcon size={12} class="text-[var(--dial-accent)]" />
                </Show>
                {copiedCode() ? "已复制" : "复制"}
              </button>
            </div>

            <pre class="studio-card studio-scroller min-h-0 flex-1 overflow-auto rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] p-3.5 font-mono text-[11px] leading-[1.65] text-[var(--dial-text-secondary)]">
              <code>{activeCodeText()}</code>
            </pre>
          </div>
        </Show>
      </aside>
    </div>
  );
}
