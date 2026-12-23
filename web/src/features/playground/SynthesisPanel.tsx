import { For, Show, createEffect, createMemo, createSignal, onCleanup } from "solid-js";
import {
  ArrowUpIcon,
  Avatar,
  CheckIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  CopyIcon,
  DialSlider,
  Input,
  LoaderIcon,
  PlusIcon,
  RotateCcwIcon,
  SegmentedControl,
  Select,
  SquareIcon,
  Tag,
  Textarea,
  cn,
  toast,
} from "../../ui";
import {
  api,
  ApiError,
  type PlaygroundModel,
} from "../../lib/api";
import { useQuery } from "../../lib/query";
import { queryKeys } from "../../lib/queryKeys";
import { generateTTSCode } from "../../lib/codegen";
import {
  ExtraParamsEditor,
  resolveEffectiveExtraSpecs,
  resolveEffectiveParamSpecs,
} from "../../components/SchemaForm";
import { InlineAudioPlayer } from "../../components/audio/InlineAudioPlayer";
import { AudioSampleInput, fileToDataURL } from "../../components/audio/AudioSampleInput";
import type { LiveStreamPlayer } from "../../lib/audio/streamPlayer";
import { formatByteSize, formatSampleRate } from "../../lib/audio/audioMeta";
import {
  type TTSCallMode,
  allowedFormatsForMode,
  allowedRatesForFormat,
  callModeToLogical,
  defaultRateForFormat,
  playableFormatExt,
  wrapExtraForModel,
} from "../../lib/audioOptions";
import { parseSpeechParts, serializeSpeechInput } from "../../lib/ssmlPause";
import {
  startTTSSession,
  type AlignmentItem,
  type TTSSessionHandle,
} from "../../lib/playground/ttsSession";
import {
  isInlineCloneModel,
  isInlineDesignModel,
  supportsPresetVoices,
  voiceCloneMaxBytes,
} from "../../lib/voiceCapabilities";
import { voiceOrbPreset, workbenchState } from "./workbenchState";

interface TTSHistoryItem {
  seq: number;
  blob?: Blob;
  streaming?: boolean;
  autoPlay?: boolean;
  receivedBytes?: number;
  format: string;
  sampleRate?: number;
  channels?: number;
  ttfaMs: number | null;
  provider: string;
  providerName: string;
  driver: string;
  model: string;
  modelDisplayName: string;
  voiceId: string;
  voiceName: string;
  mode: string;
  ignoredParams?: string;
  alignments?: AlignmentItem[];
  snapshot: {
    modelId: string;
    voiceId: string;
    speedDraft: string;
    instructions: string;
    language: string;
    format: string;
    sampleRate?: number;
    extra: Record<string, unknown>;
    text: string;
    inputFormat: "text" | "ssml";
  };
}

const PAUSE_PRESETS = [
  { duration: "200ms", label: "短停顿" },
  { duration: "400ms", label: "常规停顿" },
  { duration: "600ms", label: "句间停顿" },
  { duration: "1s", label: "长停顿" },
  { duration: "1.5s", label: "段落停顿" },
] as const;
const MAX_HISTORY_ITEMS = 20;

export interface SynthesisPanelProps {
  ttsModels: PlaygroundModel[];
  initialModelId?: string;
  initialVoiceId?: string;
}

function transportShortLabel(mode: TTSCallMode): string {
  if (mode === "http_stream") return "HTTP 流式";
  if (mode === "http_sync") return "HTTP 同步";
  if (mode === "ws_stream") return "WS 单向流";
  return "WS 双工";
}

function modelCapabilitiesLine(model: PlaygroundModel): string {
  const parts: string[] = [model.is_route ? "逻辑路由" : model.provider_name];
  if (model.modes?.includes("stream")) parts.push("HTTP 流式");
  else if (model.modes?.includes("sync")) parts.push("HTTP 同步");
  if (model.modes?.includes("duplex")) parts.push("双工");
  if (model.input_formats?.includes("ssml")) parts.push("SSML");
  return parts.join(" · ");
}

// @elyx design/screens/playground-tts.elyx#PlaygroundTTSLight
export function SynthesisPanel(props: SynthesisPanelProps) {
  const initialModel =
    props.initialModelId && props.ttsModels.some((m) => m.id === props.initialModelId)
      ? props.initialModelId
      : workbenchState.activeModelId() &&
          props.ttsModels.some((m) => m.id === workbenchState.activeModelId())
        ? workbenchState.activeModelId()
        : props.ttsModels[0]?.id || "";

  const [ttsModelId, setTtsModelId] = createSignal(initialModel);
  const [voiceId, setVoiceId] = createSignal(
    props.initialVoiceId || workbenchState.activeVoiceId() || "",
  );
  const [inlineSampleFile, setInlineSampleFile] = createSignal<File | null>(null);
  const [ttsText, setTtsText] = createSignal(
    "清晨六点，城市刚刚醒来。远处传来一声汽笛，阳光穿过树叶，落在还带着露水的长椅上。",
  );
  const [ttsInputFormat, setTtsInputFormat] = createSignal<"text" | "ssml">("text");

  // Right inspector tabs & dropdowns
  const [inspectorTab, setInspectorTab] = createSignal<"settings" | "code">("settings");
  const [codeLang, setCodeLang] = createSignal<"python" | "curl" | "ts" | "ws">("python");
  const [copiedCode, setCopiedCode] = createSignal(false);
  const [modelMenuOpen, setModelMenuOpen] = createSignal(false);
  const [voiceMenuOpen, setVoiceMenuOpen] = createSignal(false);
  const [voiceSearch, setVoiceSearch] = createSignal("");
  const [passthroughDraft, setPassthroughDraft] = createSignal("");
  const [pauseMenuOpen, setPauseMenuOpen] = createSignal(false);
  const [advancedOpen, setAdvancedOpen] = createSignal(false);

  // Transport & listening params
  const [ttsCallMode, setTtsCallMode] = createSignal<TTSCallMode>("http_stream");
  const [ttsEncoding, setTtsEncoding] = createSignal<"binary" | "json">("binary");
  const [ttsFormat, setTtsFormat] = createSignal("mp3");
  const [ttsSampleRate, setTtsSampleRate] = createSignal<number | undefined>(24000);
  const [ttsSpeedDraft, setTtsSpeedDraft] = createSignal("");
  const [ttsInstructions, setTtsInstructions] = createSignal("");
  const [ttsLanguage, setTtsLanguage] = createSignal("");
  const [ttsExtra, setTtsExtra] = createSignal<Record<string, unknown>>({});
  const [ttsExtraInvalid, setTtsExtraInvalid] = createSignal(false);

  // Feed & live playback state
  const [synthesizing, setSynthesizing] = createSignal(false);
  const [history, setHistory] = createSignal<TTSHistoryItem[]>([]);
  const [activeTurnSeq, setActiveTurnSeq] = createSignal<number | null>(null);

  let feedScrollEl: HTMLDivElement | undefined;
  let textareaEl: HTMLTextAreaElement | undefined;
  let modelMenuWrapEl: HTMLDivElement | undefined;
  let voiceMenuWrapEl: HTMLDivElement | undefined;
  let pauseMenuWrapEl: HTMLDivElement | undefined;

  let historySeq = 0;
  let pendingVoiceId = props.initialVoiceId || workbenchState.activeVoiceId() || "";
  let skipNextReset = false;

  const currentTTS = createMemo(
    () => props.ttsModels.find((m) => m.id === ttsModelId()) || props.ttsModels[0],
  );
  const voicesQuery = useQuery({
    queryKey: () => queryKeys.modelVoices(currentTTS()?.id || ""),
    queryFn: () => api.playgroundVoices(currentTTS()!.id),
    enabled: () => Boolean(currentTTS()?.id),
  });
  const voices = createMemo(() => voicesQuery.data()?.data || []);
  const voicePolicy = createMemo<"selected" | "all">(() =>
    voicesQuery.isError() ? "all" : voicesQuery.data()?.voice_policy || "selected",
  );
  const currentVoice = createMemo(() => voices().find((v) => v.id === voiceId()));
  const supportsPreset = createMemo(() => supportsPresetVoices(currentTTS()?.voice_capabilities));
  const supportsSSML = createMemo(() => Boolean(currentTTS()?.input_formats?.includes("ssml")));
  const isInlineClone = createMemo(() => isInlineCloneModel(currentTTS()?.voice_capabilities));
  const isInlineDesign = createMemo(() => isInlineDesignModel(currentTTS()?.voice_capabilities));

  // Dismiss inline dropdowns on outside pointerdown or Escape
  if (typeof document !== "undefined") {
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (modelMenuOpen() && !modelMenuWrapEl?.contains(target)) setModelMenuOpen(false);
      if (voiceMenuOpen() && !voiceMenuWrapEl?.contains(target)) setVoiceMenuOpen(false);
      if (pauseMenuOpen() && !pauseMenuWrapEl?.contains(target)) setPauseMenuOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setModelMenuOpen(false);
        setVoiceMenuOpen(false);
        setPauseMenuOpen(false);
      }
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    onCleanup(() => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    });
  }

  // Apply URL deep link ?model=...&voice=...
  createEffect(
    () => [props.initialModelId, props.initialVoiceId, props.ttsModels] as const,
    ([initModel, initVoice, list]) => {
      if (initVoice) pendingVoiceId = initVoice;
      if (initModel && list.some((m) => m.id === initModel)) {
        if (initModel === ttsModelId() && initVoice) {
          setVoiceId(initVoice);
          pendingVoiceId = "";
        } else {
          setTtsModelId(initModel);
        }
      }
    },
  );

  // Sync shared workbench selection so 音色库 knows which voice is currently active
  createEffect(
    () => [currentTTS()?.id, voiceId()] as const,
    ([mid, vid]) => {
      if (mid) workbenchState.setActiveSelection(mid, vid);
    },
  );

  const availableTTSModes = createMemo<Array<{ value: TTSCallMode; label: string }>>(() => {
    const model = currentTTS();
    const ms = model?.modes?.length ? model.modes : ["sync"];
    const opts: Array<{ value: TTSCallMode; label: string }> = [];
    if (ms.includes("stream")) opts.push({ value: "http_stream", label: "HTTP 流式" });
    if (ms.includes("sync")) opts.push({ value: "http_sync", label: "HTTP 完整音频" });
    if (ms.includes("stream")) opts.push({ value: "ws_stream", label: "WS 单向流" });
    if (ms.includes("duplex")) opts.push({ value: "ws_duplex", label: "WS 双向流" });
    return opts;
  });

  const logicalTTSMode = createMemo(() => callModeToLogical(ttsCallMode()));
  const availableTTSFormats = createMemo(() =>
    allowedFormatsForMode(currentTTS()?.audio, logicalTTSMode()),
  );
  const availableTTSRates = createMemo(() =>
    allowedRatesForFormat(currentTTS()?.audio, ttsFormat()),
  );
  const effectiveTTSParams = createMemo(() =>
    resolveEffectiveParamSpecs(currentTTS()?.params, currentVoice()?.param_overrides?.params),
  );
  const effectiveTTSExtra = createMemo(() => {
    const base = resolveEffectiveExtraSpecs(
      currentTTS()?.extra_params,
      currentVoice()?.param_overrides,
    );
    if (isInlineClone() && base.voice_sample) {
      const copy = { ...base };
      delete copy.voice_sample;
      return copy;
    }
    return base;
  });

  // Resolve active voice whenever the current model's voice list hydrates
  createEffect(
    () => [currentTTS()?.id, voicesQuery.data()] as const,
    ([modelId, res]) => {
      if (!modelId || !res || res.model !== modelId) return;
      const target = pendingVoiceId;
      if (target) {
        pendingVoiceId = "";
        setVoiceId(target);
        return;
      }
      const cur = voiceId();
      if (cur && (res.voice_policy === "all" || res.data.some((v) => v.id === cur))) {
        return;
      }
      setVoiceId(res.default_voice || res.data[0]?.id || "");
    },
  );

  let activeSession: TTSSessionHandle | null = null;
  let livePlayerUnsub: (() => void) | null = null;
  const [livePlayer, setLivePlayer] = createSignal<LiveStreamPlayer | null>(null);
  const [liveStreaming, setLiveStreaming] = createSignal(false);
  const [liveTurnSeq, setLiveTurnSeq] = createSignal<number | null>(null);

  function detachLivePlayer() {
    livePlayerUnsub?.();
    livePlayerUnsub = null;
    setLivePlayer(null);
  }

  function stopLiveStream() {
    if (activeSession) {
      const s = activeSession;
      activeSession = null;
      s.abort();
    }
    const player = livePlayer();
    if (player) player.stop();
    detachLivePlayer();
    const seq = liveTurnSeq();
    if (seq !== null) {
      setHistory((prev) =>
        prev
          .map((item) => (item.seq === seq ? { ...item, streaming: false } : item))
          .filter((item) => !(item.seq === seq && !item.blob)),
      );
    }
    setLiveStreaming(false);
    setLiveTurnSeq(null);
  }

  function resetModelParams(model: PlaygroundModel) {
    const modes = model.modes || ["sync"];
    const nextCallMode: TTSCallMode = modes.includes("stream")
      ? "http_stream"
      : modes.includes("sync")
        ? "http_sync"
        : "ws_duplex";
    setTtsCallMode(nextCallMode);
    setTtsEncoding("binary");
    setTtsInputFormat("text");
    const nextFmts = allowedFormatsForMode(model.audio, callModeToLogical(nextCallMode));
    const defaultFmt =
      model.audio?.default?.format && nextFmts.includes(model.audio.default.format)
        ? model.audio.default.format
        : nextFmts[0] || "mp3";
    setTtsFormat(defaultFmt);
    setTtsSampleRate(defaultRateForFormat(model.audio, defaultFmt));
    setTtsExtra({});
    setTtsExtraInvalid(false);
    setInlineSampleFile(null);
    setTtsInstructions("");
    setTtsLanguage("");
    const defSpd = model.params?.speed?.default;
    setTtsSpeedDraft(defSpd !== undefined ? String(defSpd) : "");
  }

  createEffect(
    () => currentTTS()?.id,
    () => {
      const model = currentTTS();
      if (!model) return;
      if (skipNextReset) {
        skipNextReset = false;
        return;
      }
      resetModelParams(model);
      setVoiceId(pendingVoiceId || model.default_voice || "");
    },
  );

  createEffect(
    () => [availableTTSModes(), ttsCallMode()] as const,
    ([modes, cur]) => {
      if (!modes.some((o) => o.value === cur) && modes[0]) {
        setTtsCallMode(modes[0].value);
      }
      if (cur === "ws_duplex" && ttsInputFormat() === "ssml") {
        setTtsInputFormat("text");
      }
    },
  );

  createEffect(
    () => [currentTTS(), availableTTSFormats(), ttsFormat(), ttsSampleRate()] as const,
    ([model, fmts, fmt, rate]) => {
      if (!model) return;
      let nextFmt = fmt;
      if (!fmts.includes(nextFmt)) {
        nextFmt =
          model.audio?.default?.format && fmts.includes(model.audio.default.format)
            ? model.audio.default.format
            : fmts[0] || "mp3";
        setTtsFormat(nextFmt);
      }
      const rates = allowedRatesForFormat(model.audio, nextFmt);
      if (rates.length > 0 && (!rate || !rates.includes(rate))) {
        setTtsSampleRate(defaultRateForFormat(model.audio, nextFmt));
      } else if (rates.length === 0 && rate !== undefined) {
        setTtsSampleRate(undefined);
      }
    },
  );

  onCleanup(stopLiveStream);

  const parsedSpeed = createMemo<number | undefined>(() => {
    if (!effectiveTTSParams().speed) return undefined;
    const trimmed = ttsSpeedDraft().trim();
    if (trimmed === "") return undefined;
    const n = Number(trimmed);
    return Number.isFinite(n) ? n : undefined;
  });

  function buildTTSAudioObj(): Record<string, unknown> {
    const obj: Record<string, unknown> = { format: ttsFormat() };
    const sr = ttsSampleRate();
    if (sr && sr > 0) obj.sample_rate = sr;
    const ch = currentTTS()?.audio?.default?.channels || 1;
    if (ch > 0) obj.channels = ch;
    return obj;
  }

  function insertPauseAtCursor(duration: string) {
    const token = `[${duration}]`;
    const el = textareaEl;
    const cur = ttsText();
    if (el) {
      const start = el.selectionStart ?? cur.length;
      const end = el.selectionEnd ?? cur.length;
      const next = cur.slice(0, start) + token + cur.slice(end);
      setTtsText(next);
      queueMicrotask(() => {
        el.focus();
        const pos = start + token.length;
        el.setSelectionRange(pos, pos);
      });
    } else {
      setTtsText((prev) => `${prev}${token}`);
    }
    setPauseMenuOpen(false);
  }

  function scrollFeedToBottom() {
    queueMicrotask(() => {
      if (feedScrollEl) {
        feedScrollEl.scrollTo({ top: feedScrollEl.scrollHeight, behavior: "smooth" });
      }
    });
  }

  function createPendingTurn(
    model: PlaygroundModel,
    submittedText: string,
    submittedInputFormat: "text" | "ssml",
    initFmt: string,
    initRate: number,
    initCh: number,
    modeLabel: string,
  ): number {
    const vid = voiceId();
    const vName = currentVoice()?.display_name || vid || "默认音色";
    const seq = ++historySeq;
    const item: TTSHistoryItem = {
      seq,
      streaming: true,
      receivedBytes: 0,
      format: playableFormatExt(initFmt),
      sampleRate: initRate,
      channels: initCh,
      ttfaMs: null,
      provider: model.provider,
      providerName: model.provider_name || model.provider,
      driver: model.driver || "",
      model: model.id,
      modelDisplayName: model.display_name || model.id,
      voiceId: vid,
      voiceName: vName,
      mode: modeLabel,
      snapshot: {
        modelId: model.id,
        voiceId: vid,
        speedDraft: ttsSpeedDraft(),
        instructions: ttsInstructions(),
        language: ttsLanguage(),
        format: ttsFormat(),
        sampleRate: ttsSampleRate(),
        extra: { ...ttsExtra() },
        text: submittedText,
        inputFormat: submittedInputFormat,
      },
    };
    setHistory((prev) => [...prev, item].slice(-MAX_HISTORY_ITEMS));
    setActiveTurnSeq(seq);
    scrollFeedToBottom();
    return seq;
  }

  function updateTurn(seq: number, patch: Partial<TTSHistoryItem>) {
    setHistory((prev) => prev.map((item) => (item.seq === seq ? { ...item, ...patch } : item)));
  }

  function removeTurn(seq: number) {
    setHistory((prev) => prev.filter((item) => item.seq !== seq));
  }

  function backfillFromHistory(item: TTSHistoryItem) {
    const sameModel = currentTTS()?.id === item.snapshot.modelId;
    if (!sameModel) {
      skipNextReset = true;
      pendingVoiceId = item.snapshot.voiceId;
      setTtsModelId(item.snapshot.modelId);
    } else {
      setVoiceId(item.snapshot.voiceId);
    }
    setTtsSpeedDraft(item.snapshot.speedDraft);
    setTtsInstructions(item.snapshot.instructions);
    setTtsLanguage(item.snapshot.language);
    setTtsFormat(item.snapshot.format);
    setTtsSampleRate(item.snapshot.sampleRate);
    setTtsExtra({ ...item.snapshot.extra });
    setTtsText(item.snapshot.text);
    setTtsInputFormat(item.snapshot.inputFormat);
    toast.success(`已回填 #${item.seq}（${item.voiceName}）的参数`);
  }

  async function handleInlineSampleChange(file: File | null) {
    setInlineSampleFile(file);
    if (!file) {
      setTtsExtra((prev) => {
        const next = { ...prev };
        delete next.voice_sample;
        return next;
      });
      return;
    }
    try {
      const dataUrl = await fileToDataURL(file);
      setTtsExtra((prev) => ({ ...prev, voice_sample: dataUrl }));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "读取参考音频失败");
    }
  }

  const serializedSpeech = createMemo(() => {
    const allowSSML = ttsCallMode() !== "ws_duplex" && supportsSSML();
    return serializeSpeechInput(ttsText(), ttsInputFormat(), allowSSML);
  });

  async function runTTS() {
    const model = currentTTS();
    if (!model) return;
    if (ttsExtraInvalid()) {
      toast.error("请先修正高级参数中的格式错误");
      return;
    }
    if (isInlineClone() && !ttsExtra().voice_sample) {
      toast.error("请先上传或录制参考音频样本");
      return;
    }
    if (isInlineDesign() && !ttsInstructions().trim()) {
      toast.error("请填写音色设计描述");
      return;
    }
    const submittedText = ttsText();
    const submittedInputFormat = ttsInputFormat();
    const allowEmptyInput = Boolean(ttsExtra().optimize_text_preview);
    if (!allowEmptyInput && !submittedText.trim()) {
      toast.error("请输入要合成的文字");
      return;
    }

    const { input: wireInput, inputFormat: wireInputFormat } = serializedSpeech();
    const initFmt = ttsFormat();
    const initRate = ttsSampleRate() || model.audio?.default?.sample_rate || 24000;
    const initCh = model.audio?.default?.channels || 1;
    const submittedVoiceId = voiceId();
    const submittedCallMode = ttsCallMode();
    const isStreamingMode = submittedCallMode !== "http_sync";

    stopLiveStream();
    // Clear composer input immediately after submitting (restored on error if user hasn't typed)
    setTtsText("");
    setSynthesizing(true);

    const turnSeq = createPendingTurn(
      model,
      submittedText,
      submittedInputFormat,
      initFmt,
      initRate,
      initCh,
      submittedCallMode,
    );
    setLiveTurnSeq(turnSeq);
    if (isStreamingMode) setLiveStreaming(true);

    const restoreTextOnError = () => {
      removeTurn(turnSeq);
      if (liveTurnSeq() === turnSeq) setLiveTurnSeq(null);
      if (!ttsText().trim() && submittedText.trim()) {
        setTtsText(submittedText);
      }
    };

    const session = startTTSSession(
      {
        model,
        callMode: submittedCallMode,
        encoding: ttsEncoding(),
        input: wireInput,
        inputFormat: wireInputFormat,
        voiceId: submittedVoiceId || undefined,
        audio: buildTTSAudioObj(),
        format: initFmt,
        sampleRate: initRate,
        channels: initCh,
        speed: parsedSpeed(),
        instructions: effectiveTTSParams().instructions
          ? ttsInstructions().trim() || undefined
          : undefined,
        language: effectiveTTSParams().language
          ? ttsLanguage().trim() || undefined
          : undefined,
        extra: ttsExtra(),
      },
      {
        onLivePlayer: (player) => {
          detachLivePlayer();
          setLivePlayer(player);
          livePlayerUnsub = player.subscribe((playing) => {
            if (!playing && !liveStreaming() && livePlayer() === player) {
              detachLivePlayer();
              if (liveTurnSeq() === turnSeq) setLiveTurnSeq(null);
            }
          });
        },
        onProgress: (patch) => {
          updateTurn(turnSeq, patch);
        },
      },
    );
    activeSession = session;

    try {
      const res = await session.promise;
      if (!res) return;
      if (submittedVoiceId) {
        workbenchState.rememberPreviewBlob(model.id, submittedVoiceId, res.blob);
      }
      updateTurn(turnSeq, {
        blob: res.blob,
        streaming: false,
        autoPlay: !res.playedLive,
        receivedBytes: res.blob.size,
        format: res.format,
        sampleRate: res.sampleRate,
        channels: res.channels,
        ttfaMs: res.ttfaMs,
        provider: res.provider,
        model: res.model,
        mode: res.mode,
        ignoredParams: res.ignoredParams,
        alignments: res.alignments,
      });
      if (!res.playedLive) {
        detachLivePlayer();
        if (liveTurnSeq() === turnSeq) setLiveTurnSeq(null);
      }
    } catch (err) {
      detachLivePlayer();
      restoreTextOnError();
      toast.error(
        err instanceof ApiError
          ? err.message
          : err instanceof Error
            ? err.message
            : "语音合成失败",
      );
    } finally {
      if (activeSession === session) activeSession = null;
      setLiveStreaming(false);
      setSynthesizing(false);
      if (!livePlayer()?.isPlaying && liveTurnSeq() === turnSeq) {
        detachLivePlayer();
        setLiveTurnSeq(null);
      }
    }
  }

  const code = createMemo(() => {
    const model = currentTTS();
    const defSpd = model?.params?.speed?.default;
    const { input: wireInput, inputFormat: wireInputFormat } = serializedSpeech();
    return generateTTSCode({
      model: model?.id || "",
      voice: voiceId(),
      defaultVoice: model?.default_voice || undefined,
      input: wireInput,
      inputFormat: wireInputFormat,
      mode: logicalTTSMode(),
      modes: model?.modes,
      audioSpec: model?.audio,
      encoding: ttsCallMode() === "http_sync" ? ttsEncoding() : "binary",
      format: ttsFormat(),
      sampleRate: ttsSampleRate(),
      channels: model?.audio?.default?.channels || 1,
      speed: parsedSpeed(),
      defaultSpeed: typeof defSpd === "number" ? defSpd : undefined,
      instructions: effectiveTTSParams().instructions ? ttsInstructions() : undefined,
      language: effectiveTTSParams().language ? ttsLanguage() : undefined,
      extra: wrapExtraForModel(model, ttsExtra()),
    });
  });

  const activeCodeText = createMemo(() => {
    const c = code();
    if (codeLang() === "curl") return c.curl;
    if (codeLang() === "ts") return c.ts;
    if (codeLang() === "ws") return c.ws;
    return c.python;
  });

  const filteredVoices = createMemo(() => {
    const q = voiceSearch().trim().toLowerCase();
    if (!q) return voices();
    return voices().filter((v) =>
      [v.display_name, v.id, ...(v.tags || []), ...(v.languages || [])]
        .join(" ")
        .toLowerCase()
        .includes(q),
    );
  });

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
    <div class="flex h-full min-h-[calc(100dvh-56px)] flex-col md:min-h-0 lg:flex-row">
      {/* CENTER STAGE: Vertical Synthesis History Feed + Bottom Floating Composer */}
      <section class="flex min-h-0 min-w-0 flex-1 flex-col justify-between gap-[18px] px-5 pt-7 pb-6 sm:px-10 lg:px-12">
        {/* Chronological Synthesis Feed */}
        <div
          ref={feedScrollEl}
          class="studio-scroller min-h-0 flex-1 space-y-6 overflow-y-auto pr-1"
        >
          <Show
            when={history().length > 0}
            fallback={
              <div class="flex h-full min-h-[240px] flex-col items-center justify-center text-center">
                <p class="max-w-md text-[15px] leading-relaxed text-[var(--dial-text-secondary)]">
                  在下方输入或粘贴文字即可合成试听，每轮合成将按时间顺序沉淀在这里，便于直接横向对比音色、参数与首包延迟。
                </p>
              </div>
            }
          >
            <For each={history()}>
              {(item, idx) => {
                const isLiveTurn = () => liveTurnSeq() === item.seq;
                const isActive = () =>
                  activeTurnSeq() !== null
                    ? activeTurnSeq() === item.seq
                    : idx() === history().length - 1;
                const metaLine = () => {
                  const bytes = item.blob?.size ?? item.receivedBytes ?? 0;
                  const segs = [`#${item.seq}`, item.modelDisplayName, item.voiceName];
                  if (item.ttfaMs !== null) {
                    segs.push(`${item.ttfaMs} ms`);
                  } else if (item.streaming) {
                    segs.push("合成中…");
                  }
                  segs.push(
                    `${item.format.toUpperCase()}${item.sampleRate ? ` ${formatSampleRate(item.sampleRate)}` : ""}`,
                  );
                  if (bytes > 0) segs.push(formatByteSize(bytes));
                  return segs.join(" · ");
                };
                return (
                  <article class="space-y-2.5">
                    <p
                      class={cn(
                        "text-[16px] leading-[1.65] whitespace-pre-wrap break-words",
                        isActive()
                          ? "font-medium text-[var(--dial-text-root)]"
                          : "font-normal text-[var(--dial-text-secondary)]",
                      )}
                    >
                      <For each={parseSpeechParts(item.snapshot.text)}>
                        {(part) =>
                          part.type === "pause" ? (
                            <span class="mx-1 inline-flex h-[22px] items-center rounded-[5px] bg-[var(--dial-accent-bg)] px-[7px] align-baseline font-mono text-xs font-normal text-[var(--dial-accent)]">
                              {part.label}
                            </span>
                          ) : (
                            part.value
                          )
                        }
                      </For>
                    </p>

                    <InlineAudioPlayer
                      blob={item.blob}
                      format={item.format}
                      active={isActive()}
                      autoPlay={item.autoPlay}
                      livePlayer={isLiveTurn() ? livePlayer() : null}
                      liveStreaming={Boolean(item.streaming || (isLiveTurn() && liveStreaming()))}
                      onStopLive={stopLiveStream}
                      downloadName={`${item.model.replace(/\//g, "-")}-${item.seq}.${item.format}`}
                      meta={metaLine()}
                      onPlayingChange={(playing) => {
                        if (playing) {
                          if (livePlayer()?.isPlaying && !isLiveTurn()) stopLiveStream();
                          setActiveTurnSeq(item.seq);
                        }
                      }}
                      action={
                        <button
                          type="button"
                          onClick={() => backfillFromHistory(item)}
                          class="inline-flex items-center gap-1 font-medium text-[var(--dial-text-secondary)] transition-colors hover:text-[var(--dial-text-root)]"
                        >
                          <RotateCcwIcon size={11} />
                          回填参数
                        </button>
                      }
                    />

                    <Show when={item.ignoredParams}>
                      {(ig) => (
                        <div class="pl-10">
                          <Tag palette="warning" size="sm">
                            忽略不支持参数：{ig()}
                          </Tag>
                        </div>
                      )}
                    </Show>

                    <Show when={item.alignments && item.alignments.length > 0}>
                      <div class="flex flex-wrap gap-1 pl-10 text-[11px]">
                        <For each={item.alignments!}>
                          {(al) => (
                            <span class="rounded-[5px] bg-[var(--dial-surface)] px-1.5 py-0.5 text-[var(--dial-text-primary)]">
                              {al.text}{" "}
                              <span class="font-mono text-[10px] text-[var(--dial-text-tertiary)]">
                                {al.start_ms}-{al.end_ms}ms
                              </span>
                            </span>
                          )}
                        </For>
                      </div>
                    </Show>
                  </article>
                );
              }}
            </For>
          </Show>
        </div>

        {/* Bottom Floating Text Composer */}
        <div class="studio-card shrink-0 rounded-[var(--dial-radius-panel)] border border-[var(--dial-border-subtle)] px-4 pt-4 pb-3 transition-colors focus-within:border-[var(--dial-border-hover)]">
          {/* Inline zero-shot clone / design requirements when model is inline */}
          <Show when={isInlineClone()}>
            <div class="mb-3 border-b border-[var(--dial-border-subtle)] pb-3">
              <AudioSampleInput
                file={inlineSampleFile()}
                onChange={(f) => void handleInlineSampleChange(f)}
                acceptFormats={currentTTS()?.voice_capabilities?.clone_formats || ["wav", "mp3"]}
                maxBytes={voiceCloneMaxBytes(currentTTS()?.voice_capabilities, 10 * 1024 * 1024)}
              />
            </div>
          </Show>

          <Show when={isInlineDesign()}>
            <div class="mb-3 border-b border-[var(--dial-border-subtle)] pb-3">
              <Input
                value={ttsInstructions()}
                placeholder={
                  effectiveTTSParams().instructions?.placeholder ||
                  "音色人设描述（即时设计模型必填），例如：年轻女声，清亮柔和"
                }
                onInput={(e) => setTtsInstructions(e.currentTarget.value)}
              />
            </div>
          </Show>

          <textarea
            ref={textareaEl}
            rows={2}
            aria-label="输入要合成的文字"
            value={ttsText()}
            onInput={(e) => setTtsText(e.currentTarget.value)}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key === "Enter" && !synthesizing()) {
                e.preventDefault();
                void runTTS();
              }
            }}
            placeholder={
              ttsInputFormat() === "ssml"
                ? "<speak>输入 SSML 标记文本…</speak>"
                : "输入或粘贴要合成的文字…"
            }
            class="min-h-[58px] max-h-[180px] w-full resize-none bg-transparent text-[14px] leading-[1.6] text-[var(--dial-text-root)] placeholder:text-[var(--dial-text-tertiary)] outline-none"
          />

          <div class="mt-2.5 flex flex-wrap items-center justify-between gap-2">
            {/* Left controls: 纯文本/SSML + 停顿 + 清空 */}
            <div class="flex flex-wrap items-center gap-2">
              <Show when={supportsSSML() && ttsCallMode() !== "ws_duplex"}>
                <div
                  role="group"
                  aria-label="文本格式"
                  class="inline-flex items-center gap-0.5 rounded-full bg-[var(--dial-surface)] p-0.5"
                >
                  <button
                    type="button"
                    aria-pressed={ttsInputFormat() === "text" ? "true" : "false"}
                    onClick={() => setTtsInputFormat("text")}
                    class={cn(
                      "inline-flex h-[26px] items-center rounded-full px-2.5 text-[11px] transition-colors",
                      ttsInputFormat() === "text"
                        ? "studio-card border border-[var(--dial-border-subtle)] font-semibold text-[var(--dial-text-root)]"
                        : "text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
                    )}
                  >
                    纯文本
                  </button>
                  <button
                    type="button"
                    aria-pressed={ttsInputFormat() === "ssml" ? "true" : "false"}
                    onClick={() => setTtsInputFormat("ssml")}
                    class={cn(
                      "inline-flex h-[26px] items-center rounded-full px-2.5 font-mono text-[11px] transition-colors",
                      ttsInputFormat() === "ssml"
                        ? "studio-card border border-[var(--dial-border-subtle)] font-semibold text-[var(--dial-text-root)]"
                        : "text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
                    )}
                  >
                    SSML
                  </button>
                </div>

                {/* Insert Pause Chip Trigger */}
                <div ref={pauseMenuWrapEl} class="relative">
                  <button
                    type="button"
                    aria-expanded={pauseMenuOpen() ? "true" : "false"}
                    onClick={() => setPauseMenuOpen((v) => !v)}
                    class="inline-flex h-[30px] items-center gap-1 rounded-full bg-[var(--dial-surface)] px-2.5 text-xs text-[var(--dial-text-secondary)] transition-colors hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)]"
                  >
                    <PlusIcon size={11} />
                    停顿
                  </button>
                  <Show when={pauseMenuOpen()}>
                    <div class="absolute bottom-full left-0 z-30 mb-1.5 flex w-[144px] flex-col gap-0.5 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border)] bg-[var(--dial-bg-dropdown)] p-1 shadow-[var(--dial-shadow-md)]">
                      <For each={PAUSE_PRESETS}>
                        {(item) => (
                          <button
                            type="button"
                            onClick={() => insertPauseAtCursor(item.duration)}
                            class="flex w-full items-center justify-between gap-2 rounded-[6px] px-2.5 py-1.5 text-left whitespace-nowrap transition-colors hover:bg-[var(--dial-accent-bg)] hover:text-[var(--dial-accent)]"
                          >
                            <span class="font-mono text-xs font-medium text-[var(--dial-text-root)]">
                              {item.duration}
                            </span>
                            <span class="text-[11px] text-[var(--dial-text-tertiary)]">
                              {item.label}
                            </span>
                          </button>
                        )}
                      </For>
                    </div>
                  </Show>
                </div>
              </Show>

              <Show when={ttsText().length > 0}>
                <button
                  type="button"
                  onClick={() => setTtsText("")}
                  class="px-1 text-xs text-[var(--dial-text-tertiary)] transition-colors hover:text-[var(--dial-text-root)]"
                >
                  清空
                </button>
              </Show>
            </div>

            {/* Right controls: Transport hint + Submit circular button */}
            <div class="flex items-center gap-2.5">
              <span class="text-xs text-[var(--dial-text-tertiary)]">
                {transportShortLabel(ttsCallMode())}
              </span>
              <button
                type="button"
                aria-label={liveStreaming() ? "停止合成" : "开始合成"}
                title={liveStreaming() ? "停止合成" : "合成语音 (⌘+Enter)"}
                disabled={ttsExtraInvalid() || (synthesizing() && !liveStreaming())}
                onClick={() => {
                  if (liveStreaming()) stopLiveStream();
                  else void runTTS();
                }}
                class={cn(
                  "dial-press-icon inline-flex size-[34px] items-center justify-center rounded-full transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-40",
                  liveStreaming()
                    ? "bg-[var(--dial-error)] text-white hover:bg-[var(--dial-error-hover)]"
                    : "bg-[var(--dial-accent)] text-[var(--dial-accent-fg)] hover:bg-[var(--dial-accent-hover)]",
                )}
              >
                <Show
                  when={!synthesizing() || liveStreaming()}
                  fallback={<LoaderIcon size={15} class="animate-spin" />}
                >
                  <Show when={liveStreaming()} fallback={<ArrowUpIcon size={15} />}>
                    <SquareIcon size={12} class="fill-current" />
                  </Show>
                </Show>
              </button>
            </div>
          </div>
        </div>
      </section>

      {/* RIGHT INSPECTOR: Full-height Settings | Code */}
      <aside class="studio-inspector studio-scroller flex w-full shrink-0 flex-col gap-5 overflow-y-auto border-t border-[var(--dial-border-subtle)] px-5 py-[22px] lg:h-full lg:w-[348px] lg:border-t-0 lg:border-l">
        {/* Underline Tabs */}
        <div
          role="tablist"
          aria-label="语音合成检查器"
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
                    const m = currentTTS();
                    if (m) {
                      resetModelParams(m);
                      toast.info("已重置当前模型参数");
                    }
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
                aria-label="选择合成模型"
                onClick={() => setModelMenuOpen((v) => !v)}
                class="studio-card flex w-full items-center justify-between gap-2 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] px-3 py-2.5 text-left transition-colors hover:border-[var(--dial-border-hover)]"
              >
                <div class="min-w-0 flex-1 space-y-0.5">
                  <div class="flex items-center gap-1.5">
                    <span class="truncate text-[13px] font-semibold text-[var(--dial-text-root)]">
                      {currentTTS()?.display_name}
                    </span>
                    <Show when={currentTTS()?.recommended}>
                      <span class="inline-flex h-[18px] shrink-0 items-center rounded-[4px] bg-[var(--dial-accent-bg)] px-1.5 text-[10px] font-medium text-[var(--dial-accent)]">
                        推荐
                      </span>
                    </Show>
                  </div>
                  <div class="truncate text-[11px] text-[var(--dial-text-tertiary)]">
                    {currentTTS() ? modelCapabilitiesLine(currentTTS()!) : ""}
                  </div>
                </div>
                <ChevronDownIcon size={14} class="shrink-0 text-[var(--dial-text-tertiary)]" />
              </button>

              <Show when={modelMenuOpen()}>
                <div class="studio-scroller absolute top-full right-0 left-0 z-30 mt-1.5 max-h-72 overflow-y-auto rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border)] bg-[var(--dial-bg-dropdown)] p-1 shadow-[var(--dial-shadow-md)]">
                  <For each={props.ttsModels}>
                    {(m) => {
                      const selected = () => currentTTS()?.id === m.id;
                      return (
                        <button
                          type="button"
                          onClick={() => {
                            setTtsModelId(m.id);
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
                            <div class="flex items-center gap-1.5">
                              <span class="truncate text-xs font-semibold text-[var(--dial-text-root)]">
                                {m.display_name}
                              </span>
                              <Show when={m.recommended}>
                                <span class="rounded bg-[var(--dial-accent-bg)] px-1 text-[10px] font-medium text-[var(--dial-accent)]">
                                  推荐
                                </span>
                              </Show>
                            </div>
                            <div class="truncate text-[11px] text-[var(--dial-text-tertiary)]">
                              {modelCapabilitiesLine(m)}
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

            {/* Voice Selector Block */}
            <Show when={supportsPreset()}>
              <div ref={voiceMenuWrapEl} class="relative space-y-1.5">
                <div class="flex items-center justify-between">
                  <span class="text-xs font-medium text-[var(--dial-text-secondary)]">音色</span>
                  <a
                    href="/admin/voices"
                    class="text-[11px] font-medium text-[var(--dial-accent)] hover:underline"
                  >
                    音色库 ›
                  </a>
                </div>

                <button
                  type="button"
                  aria-expanded={voiceMenuOpen() ? "true" : "false"}
                  aria-label="选择音色"
                  onClick={() => {
                    setVoiceMenuOpen((v) => !v);
                    setVoiceSearch("");
                    setPassthroughDraft("");
                  }}
                  class="studio-card flex w-full items-center justify-between gap-2 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] px-3 py-2 text-left transition-colors hover:border-[var(--dial-border-hover)]"
                >
                  <div class="flex min-w-0 flex-1 items-center gap-2.5">
                    <Avatar
                      agent={voiceOrbPreset(voiceId() || currentTTS()?.id || "default")}
                      class="size-6"
                    />
                    <div class="min-w-0 flex-1 space-y-0.5">
                      <div class="text-[13px] leading-snug font-medium break-words text-[var(--dial-text-root)]">
                        {currentVoice()?.display_name || voiceId() || "默认音色"}
                      </div>
                      <Show when={voiceId()}>
                        <div
                          title={voiceId()}
                          class="truncate font-mono text-[11px] text-[var(--dial-text-tertiary)]"
                        >
                          {voiceId()}
                        </div>
                      </Show>
                    </div>
                  </div>
                  <ChevronDownIcon size={14} class="shrink-0 text-[var(--dial-text-tertiary)]" />
                </button>

                <Show when={voiceMenuOpen()}>
                  <div class="absolute top-full right-0 left-0 z-30 mt-1.5 flex max-h-80 flex-col rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border)] bg-[var(--dial-bg-dropdown)] p-1.5 shadow-[var(--dial-shadow-md)]">
                    <Show when={voices().length > 6}>
                      <div class="mb-1.5">
                        <Input
                          class="h-7 text-xs"
                          placeholder="筛选当前模型音色…"
                          value={voiceSearch()}
                          onInput={(e) => setVoiceSearch(e.currentTarget.value)}
                        />
                      </div>
                    </Show>

                    <div class="studio-scroller min-h-0 flex-1 overflow-y-auto">
                      <Show
                        when={filteredVoices().length > 0}
                        fallback={
                          <div class="px-2 py-4 text-center text-[11px] text-[var(--dial-text-tertiary)]">
                            {voices().length === 0 ? "当前模型未预置音色列表" : "无匹配音色"}
                          </div>
                        }
                      >
                        <For each={filteredVoices()}>
                          {(v) => {
                            const selected = () => voiceId() === v.id;
                            return (
                              <button
                                type="button"
                                onClick={() => {
                                  setVoiceId(v.id);
                                  setVoiceMenuOpen(false);
                                }}
                                class={cn(
                                  "flex w-full items-center justify-between gap-2 rounded-[6px] px-2 py-1.5 text-left transition-colors",
                                  selected()
                                    ? "bg-[var(--dial-accent-bg)]"
                                    : "hover:bg-[var(--dial-surface)]",
                                )}
                              >
                                <div class="flex min-w-0 flex-1 items-center gap-2">
                                  <Avatar agent={voiceOrbPreset(v.id)} class="size-5" />
                                  <div class="min-w-0 flex-1">
                                    <div class="flex flex-wrap items-center gap-1.5">
                                      <span class="text-xs leading-snug font-medium break-words text-[var(--dial-text-root)]">
                                        {v.display_name}
                                      </span>
                                      <Show when={v.managed}>
                                        <span class="rounded bg-[var(--dial-accent-bg)] px-1 text-[10px] text-[var(--dial-accent)]">
                                          定制
                                        </span>
                                      </Show>
                                    </div>
                                    <div
                                      title={v.id}
                                      class="truncate font-mono text-[10px] text-[var(--dial-text-tertiary)]"
                                    >
                                      {v.id}
                                    </div>
                                  </div>
                                </div>
                                <Show when={selected()}>
                                  <CheckIcon size={12} class="shrink-0 text-[var(--dial-accent)]" />
                                </Show>
                              </button>
                            );
                          }}
                        </For>
                      </Show>
                    </div>

                    {/* Upstream voice_id passthrough only when model policy allows "all" */}
                    <Show when={voicePolicy() === "all" || voices().length === 0}>
                      <div class="mt-1.5 flex items-center gap-1.5 border-t border-[var(--dial-border-subtle)] pt-1.5">
                        <Input
                          mono
                          class="h-7 flex-1 text-[11px]"
                          placeholder="透传上游 voice_id…"
                          value={passthroughDraft()}
                          onInput={(e) => setPassthroughDraft(e.currentTarget.value)}
                          onKeyDown={(e) => {
                            if (e.key === "Enter" && passthroughDraft().trim()) {
                              setVoiceId(passthroughDraft().trim());
                              setVoiceMenuOpen(false);
                            }
                          }}
                        />
                        <button
                          type="button"
                          disabled={!passthroughDraft().trim()}
                          onClick={() => {
                            if (!passthroughDraft().trim()) return;
                            setVoiceId(passthroughDraft().trim());
                            setVoiceMenuOpen(false);
                          }}
                          class="h-7 shrink-0 rounded-[6px] bg-[var(--dial-accent)] px-2.5 text-[11px] font-medium text-[var(--dial-accent-fg)] disabled:opacity-40"
                        >
                          使用
                        </button>
                      </div>
                    </Show>
                  </div>
                </Show>
              </div>
            </Show>

            {/* Speed Slider */}
            <Show when={effectiveTTSParams().speed}>
              {(spdSpec) => (
                <DialSlider
                  label="语速"
                  min={spdSpec().min ?? 0.5}
                  max={spdSpec().max ?? 2.0}
                  step={0.05}
                  value={
                    parsedSpeed() ??
                    (typeof spdSpec().default === "number" ? (spdSpec().default as number) : 1)
                  }
                  unit="×"
                  precision={2}
                  onChange={(v) => setTtsSpeedDraft(String(v))}
                />
              )}
            </Show>

            {/* Style Instructions */}
            <Show when={!isInlineDesign() ? effectiveTTSParams().instructions : undefined}>
              {(instSpec) => (
                <div class="space-y-1.5">
                  <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                    {instSpec().label || "风格指令（可选）"}
                  </label>
                  <Textarea
                    rows={2}
                    class="min-h-[56px] text-xs leading-relaxed"
                    value={ttsInstructions()}
                    placeholder={instSpec().placeholder || "温柔克制，娓娓道来，适合清晨旁白"}
                    onInput={(e) => setTtsInstructions(e.currentTarget.value)}
                  />
                </div>
              )}
            </Show>

            {/* Language */}
            <Show when={effectiveTTSParams().language}>
              {(langSpec) => (
                <div class="space-y-1.5">
                  <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                    {langSpec().label || "语种"}
                  </label>
                  <Show
                    when={langSpec().enum?.length}
                    fallback={
                      <Input
                        value={ttsLanguage()}
                        placeholder={langSpec().placeholder || "留空自动检测"}
                        onInput={(e) => setTtsLanguage(e.currentTarget.value)}
                      />
                    }
                  >
                    <Select
                      value={ttsLanguage()}
                      onChange={(e) => setTtsLanguage(e.currentTarget.value)}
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

            {/* Format + Sample Rate 2-col row */}
            <div class="grid grid-cols-2 gap-2.5">
              <div class="space-y-1.5">
                <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                  格式
                </label>
                <Select
                  aria-label="音频格式"
                  value={ttsFormat()}
                  onChange={(e) => setTtsFormat(e.currentTarget.value)}
                >
                  <For each={availableTTSFormats()}>
                    {(fmt) => <option value={fmt}>{fmt.toUpperCase()}</option>}
                  </For>
                </Select>
              </div>

              <Show when={availableTTSRates().length > 0}>
                <div class="space-y-1.5">
                  <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                    采样率
                  </label>
                  <Select
                    aria-label="采样率"
                    value={ttsSampleRate() ? String(ttsSampleRate()) : ""}
                    onChange={(e) =>
                      setTtsSampleRate(
                        e.currentTarget.value ? Number(e.currentTarget.value) : undefined,
                      )
                    }
                  >
                    <For each={availableTTSRates()}>
                      {(r) => <option value={String(r)}>{formatSampleRate(r)}</option>}
                    </For>
                  </Select>
                </div>
              </Show>
            </div>

            {/* Advanced Parameters */}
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
                <div class="space-y-3 pt-0.5">
                  <Select
                    aria-label="传输协议"
                    value={ttsCallMode()}
                    onChange={(e) => {
                      const next = e.currentTarget.value as TTSCallMode;
                      setTtsCallMode(next);
                      if (next === "ws_duplex" || next === "ws_stream") setCodeLang("ws");
                      else if (codeLang() === "ws") setCodeLang("python");
                    }}
                  >
                    <For each={availableTTSModes()}>
                      {(m) => <option value={m.value}>{m.label}</option>}
                    </For>
                  </Select>

                  <Show when={ttsCallMode() === "http_sync"}>
                    <SegmentedControl
                      size="sm"
                      value={ttsEncoding()}
                      onChange={setTtsEncoding}
                      options={[
                        { value: "binary", label: "Binary 音频流" },
                        { value: "json", label: "JSON Base64" },
                      ]}
                    />
                  </Show>

                  <Show
                    when={
                      Object.keys(effectiveTTSExtra()).length > 0 ||
                      currentTTS()?.allow_unknown_extra
                    }
                  >
                    <ExtraParamsEditor
                      compact
                      specs={effectiveTTSExtra()}
                      value={ttsExtra()}
                      allowCustomJSON={currentTTS()?.allow_unknown_extra ?? true}
                      onChange={setTtsExtra}
                      onValidationChange={setTtsExtraInvalid}
                    />
                  </Show>
                </div>
              </Show>
            </div>
          </div>
        </Show>

        {/* Tab 2: Code */}
        <Show when={inspectorTab() === "code"}>
          <div class="flex min-h-0 flex-1 flex-col gap-3">
            <div class="flex items-center justify-between gap-2">
              <div class="inline-flex items-center gap-0.5 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] p-0.5">
                <For
                  each={[
                    ["python", "Python"],
                    ["curl", "cURL"],
                    ["ts", "TS"],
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
