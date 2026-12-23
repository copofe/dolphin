import { useNavigate, useSearchParams } from "@solidjs/router";
import { For, Show, createEffect, createMemo, createSignal } from "solid-js";
import {
  Alert,
  Button,
  ChevronDownIcon,
  ConfirmAction,
  Input,
  LoaderIcon,
  MicIcon,
  MicOffIcon,
  PauseIcon,
  PlayIcon,
  RotateCcwIcon,
  Select,
  Textarea,
  UploadIcon,
  cn,
  toast,
} from "../../ui";
import {
  api,
  ApiError,
  type PlaygroundVoice,
  type VoiceCapabilityTarget,
  type VoiceOperationResult,
} from "../../lib/api";
import { useQuery } from "../../lib/query";
import { invalidateProvidersAndModels, queryKeys } from "../../lib/queryKeys";
import { InlineAudioPlayer } from "../../components/audio/InlineAudioPlayer";
import { useAudioPreview } from "../../lib/audio/useAudioPreview";
import { useSampleRecorder } from "../../lib/audio/useSampleRecorder";
import { wrapPlayable } from "../../lib/audio/wrapPlayable";
import { formatByteSize } from "../../lib/audio/audioMeta";
import { base64ToArrayBuffer, playableFormatExt } from "../../lib/audioOptions";
import {
  isAssetCloneModel,
  isInlineCloneModel,
  isInlineDesignModel,
  voiceCloneAccept,
  voiceCloneFormatHint,
  voiceCloneMaxBytes,
} from "../../lib/voiceCapabilities";
import { Loading } from "../../components/RequestState";
import { workbenchState } from "./workbenchState";

const DESIGN_PROMPTS = [
  {
    label: "沉稳男主播",
    prompt: "沉稳的中年男性播音员，声音低沉浑厚、富有磁性，语速平稳，吐字清晰。",
  },
  {
    label: "温柔知性女声",
    prompt: "二十八岁左右的知性女性声音，语气温柔克制，略带亲和力，适合有声书旁白。",
  },
  {
    label: "元气少女",
    prompt: "清脆活泼的年轻女声，语调轻快明亮，富有朝气和感染力。",
  },
  {
    label: "英文纪录片旁白",
    prompt: "Warm, articulate British male narrator in his 40s with calm documentary pacing.",
  },
] as const;

const LANGUAGE_OPTIONS = [
  { value: "zh", label: "中文 (zh)" },
  { value: "en", label: "英文 (en)" },
  { value: "ja", label: "日语 (ja)" },
  { value: "ko", label: "韩语 (ko)" },
  { value: "", label: "自动 / 多语种" },
] as const;

// @elyx design/screens/voice-customize.elyx#VoiceCloneLight
export default function VoiceCustomizePage() {
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const preferredModelId = () => {
    const raw = params.model;
    return Array.isArray(raw) ? raw[0] : raw;
  };
  const initialTab = () => {
    const raw = params.tab;
    const val = Array.isArray(raw) ? raw[0] : raw;
    return val === "design" ? "design" : "clone";
  };

  const caps = useQuery({
    queryKey: queryKeys.voiceCapabilities,
    queryFn: () => api.playgroundVoiceCapabilities(),
  });
  const allModels = useQuery({
    queryKey: queryKeys.models,
    queryFn: () => api.playgroundModels("tts"),
  });

  const [tab, setTab] = createSignal<"clone" | "design">(initialTab());

  // Clone state
  const [cloneModelId, setCloneModelId] = createSignal("");
  const [cloneInputMode, setCloneInputMode] = createSignal<"file" | "url">("file");
  const [sampleFile, setSampleFile] = createSignal<File | null>(null);
  const [dragging, setDragging] = createSignal(false);
  const [audioUrl, setAudioUrl] = createSignal("");
  const [voiceName, setVoiceName] = createSignal("");
  const [customVoiceId, setCustomVoiceId] = createSignal("");
  const [promptText, setPromptText] = createSignal("");
  const [language, setLanguage] = createSignal("zh");

  // Design state
  const [designModelId, setDesignModelId] = createSignal("");
  const [designPrompt, setDesignPrompt] = createSignal<string>(DESIGN_PROMPTS[1].prompt);
  const [designPreviewText, setDesignPreviewText] = createSignal(
    "你好，欢迎体验根据文字描述全新设计的专属声音。希望这段试听符合你的期待。",
  );

  // Recording & audition controllers
  const recorder = useSampleRecorder({ sampleRate: 24000, fileNamePrefix: "mic-sample" });
  const preview = useAudioPreview({ onError: (msg) => toast.error(msg) });
  let fileInputRef: HTMLInputElement | undefined;

  // Submit result & right managed panel state
  const [submitting, setSubmitting] = createSignal(false);
  const [result, setResult] = createSignal<VoiceOperationResult | null>(null);
  const [resultBlob, setResultBlob] = createSignal<Blob | null>(null);
  const [refreshingId, setRefreshingId] = createSignal("");

  const cloneTargets = createMemo(() => caps.data()?.clone || []);
  const designTargets = createMemo(() => caps.data()?.design || []);
  const inlineCloneModels = createMemo(() =>
    (allModels.data()?.data || []).filter((m) => isInlineCloneModel(m.voice_capabilities)),
  );
  const inlineDesignModels = createMemo(() =>
    (allModels.data()?.data || []).filter((m) => isInlineDesignModel(m.voice_capabilities)),
  );

  const activeCloneTarget = createMemo<VoiceCapabilityTarget | undefined>(() => {
    const list = cloneTargets();
    return (
      list.find((m) => m.id === cloneModelId()) ||
      list.find((m) => m.id === preferredModelId()) ||
      list.find((m) => m.recommended) ||
      list[0]
    );
  });

  const activeDesignTarget = createMemo<VoiceCapabilityTarget | undefined>(() => {
    const list = designTargets();
    return (
      list.find((m) => m.id === designModelId()) ||
      list.find((m) => m.id === preferredModelId()) ||
      list.find((m) => m.recommended) ||
      list[0]
    );
  });

  const currentTarget = () => (tab() === "clone" ? activeCloneTarget() : activeDesignTarget());
  const currentTargetsList = () => (tab() === "clone" ? cloneTargets() : designTargets());

  const targetVoicesQuery = useQuery({
    queryKey: () => queryKeys.modelVoices(currentTarget()?.id || ""),
    queryFn: () => api.playgroundVoices(currentTarget()!.id),
    enabled: () => Boolean(currentTarget()?.id),
  });

  const managedVoices = createMemo<PlaygroundVoice[]>(() => {
    const target = currentTarget();
    const list = targetVoicesQuery.data()?.data || [];
    if (!target) return [];
    const source = tab() === "clone" ? "cloned" : "designed";
    const legacyFallback =
      source === "cloned" || !isAssetCloneModel(target.voice_capabilities);
    return list.filter(
      (v) =>
        v.category === source ||
        (legacyFallback && v.category === "custom" && !v.managed),
    );
  });
  const loadingList = () => targetVoicesQuery.isFetching();

  createEffect(
    () => [tab(), currentTarget()?.id] as const,
    () => {
      preview.stop();
    },
  );

  const acceptStr = () => voiceCloneAccept(activeCloneTarget()?.voice_capabilities);
  const formatLimitHint = () => voiceCloneFormatHint(activeCloneTarget()?.voice_capabilities);

  function selectSampleFile(f: File | null | undefined) {
    if (!f) return;
    const maxBytes = voiceCloneMaxBytes(activeCloneTarget()?.voice_capabilities);
    if (f.size > maxBytes) {
      const mb = (maxBytes / (1024 * 1024)).toFixed(1);
      toast.error(`参考音频超过上限 (${mb} MB)`);
      return;
    }
    setSampleFile(f);
  }

  async function toggleMicRecord() {
    if (recorder.recording()) {
      const elapsed = recorder.seconds();
      const recFile = recorder.stop();
      if (recFile) {
        setSampleFile(recFile);
        toast.success(`已录制 ${elapsed} 秒参考干声`);
      }
      return;
    }

    try {
      await recorder.start();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "无法访问麦克风，请检查浏览器权限");
    }
  }

  async function handleSubmitClone() {
    const target = activeCloneTarget();
    if (!target) return;
    const idMode = target.voice_capabilities.voice_id_mode || "optional";
    if (idMode === "required" && !customVoiceId().trim()) {
      toast.error("该厂商要求填写预分配的音色 ID（如火山控制台领取的 speaker_id）");
      return;
    }
    if (cloneInputMode() === "file" && !sampleFile()) {
      toast.error("请先上传或录制参考音频样本");
      return;
    }
    if (cloneInputMode() === "url" && !audioUrl().trim()) {
      toast.error("请填写公网可访问的音频 URL");
      return;
    }

    setSubmitting(true);
    setResult(null);
    setResultBlob(null);
    try {
      let res: VoiceOperationResult;
      if (cloneInputMode() === "file") {
        const form = new FormData();
        form.append("model", target.id);
        form.append("file", sampleFile()!);
        if (voiceName().trim()) form.append("name", voiceName().trim());
        if (customVoiceId().trim()) form.append("voice_id", customVoiceId().trim());
        if (promptText().trim()) form.append("prompt_text", promptText().trim());
        if (language().trim()) form.append("language", language().trim());
        res = await api.playgroundCloneVoice(form);
      } else {
        const payload: Record<string, unknown> = {
          model: target.id,
          audio_url: audioUrl().trim(),
        };
        if (voiceName().trim()) payload.name = voiceName().trim();
        if (customVoiceId().trim()) payload.voice_id = customVoiceId().trim();
        if (promptText().trim()) payload.prompt_text = promptText().trim();
        if (language().trim()) payload.language = language().trim();
        res = await api.playgroundCloneVoice(payload);
      }

      setResult(res);
      if (res.preview_audio) {
        const buf = base64ToArrayBuffer(res.preview_audio);
        const blob = wrapPlayable([buf], res.preview_format || "mp3", 24000, 1);
        setResultBlob(blob);
        workbenchState.rememberPreviewBlob(res.model, res.voice_id, blob);
      }
      invalidateProvidersAndModels();
      toast.success(
        res.status === "training"
          ? `已提交音色复刻训练 (${res.voice_id})，可在右侧刷新状态`
          : `音色复刻成功：${res.name || res.voice_id}`,
      );
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "音色复刻失败");
    } finally {
      setSubmitting(false);
    }
  }

  async function handleSubmitDesign() {
    const target = activeDesignTarget();
    if (!target) return;
    if (!designPrompt().trim()) {
      toast.error("请输入期望的音色描述词");
      return;
    }
    if (!designPreviewText().trim()) {
      toast.error("请输入试听台词");
      return;
    }

    setSubmitting(true);
    setResult(null);
    setResultBlob(null);
    try {
      const allowCustomId = target.voice_capabilities.voice_id_mode !== "auto";
      const res = await api.playgroundDesignVoice({
        model: target.id,
        prompt: designPrompt().trim(),
        preview_text: designPreviewText().trim(),
        ...(voiceName().trim() ? { name: voiceName().trim() } : {}),
        ...(allowCustomId && customVoiceId().trim() ? { voice_id: customVoiceId().trim() } : {}),
        ...(language().trim() ? { language: language().trim() } : {}),
      });
      setResult(res);
      if (res.preview_audio) {
        const buf = base64ToArrayBuffer(res.preview_audio);
        const blob = wrapPlayable([buf], res.preview_format || "mp3", 24000, 1);
        setResultBlob(blob);
        workbenchState.rememberPreviewBlob(res.model, res.voice_id, blob);
      }
      invalidateProvidersAndModels();
      toast.success(`专属音色设计完成：${res.name || res.voice_id}`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "音色设计失败");
    } finally {
      setSubmitting(false);
    }
  }

  async function handleRefreshStatus(voiceId: string) {
    const target = currentTarget();
    if (!target) return;
    setRefreshingId(voiceId);
    try {
      const updated = await api.playgroundVoiceStatus(target.id, voiceId, true);
      if (result()?.voice_id === voiceId) setResult(updated);
      toast.info(`音色状态：${updated.status}`);
      await targetVoicesQuery.refetch();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "查询状态失败");
    } finally {
      setRefreshingId("");
    }
  }

  async function handleDeleteVoice(voiceId: string) {
    const target = currentTarget();
    if (!target) return;
    try {
      await api.playgroundDeleteVoice(target.id, voiceId);
      if (result()?.voice_id === voiceId) {
        setResult(null);
        setResultBlob(null);
      }
      invalidateProvidersAndModels();
      toast.success(`已删除定制音色 ${voiceId}`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "删除失败");
    }
  }

  async function toggleManagedPreview(v: PlaygroundVoice) {
    const target = currentTarget();
    if (!target) return;
    const key = `${target.id}::${v.id}`;
    const source = (v.preview_url || "").trim() || workbenchState.sessionPreviewBlobs()[key];
    if (!source) return;
    await preview.toggle(key, source);
  }

  function useVoiceInTTS(modelId: string, vid: string) {
    preview.stop();
    workbenchState.setActiveSelection(modelId, vid);
    navigate(`/admin/playground?model=${encodeURIComponent(modelId)}&voice=${encodeURIComponent(vid)}`);
  }

  return (
    <Show when={!caps.isPending()} fallback={<div class="p-8"><Loading /></div>}>
      <div class="flex h-full min-h-[calc(100dvh-56px)] flex-col md:min-h-0 lg:flex-row">
        {/* CENTER STAGE: Clone / Design Form Flow */}
        <section class="studio-scroller flex min-h-0 min-w-0 flex-1 flex-col justify-between gap-6 overflow-y-auto px-5 pt-7 pb-6 sm:px-10 lg:px-11">
          <div class="space-y-[18px]">
            {/* Top Mode Row: Underline Tabs + Target Model Pill */}
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div role="tablist" aria-label="定制方式" class="flex items-center gap-5">
                <button
                  type="button"
                  role="tab"
                  aria-selected={tab() === "clone" ? "true" : "false"}
                  onClick={() => {
                    setTab("clone");
                    setResult(null);
                    setResultBlob(null);
                  }}
                  class={cn(
                    "inline-flex h-[30px] items-center border-b-2 text-[13px] transition-colors",
                    tab() === "clone"
                      ? "border-[var(--dial-accent)] font-semibold text-[var(--dial-text-root)]"
                      : "border-transparent font-medium text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
                  )}
                >
                  音色复刻
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={tab() === "design" ? "true" : "false"}
                  onClick={() => {
                    setTab("design");
                    setResult(null);
                    setResultBlob(null);
                  }}
                  class={cn(
                    "inline-flex h-[30px] items-center border-b-2 text-[13px] transition-colors",
                    tab() === "design"
                      ? "border-[var(--dial-accent)] font-semibold text-[var(--dial-text-root)]"
                      : "border-transparent font-medium text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
                  )}
                >
                  音色设计
                </button>
              </div>

              <Show when={currentTargetsList().length > 0}>
                <div class="relative inline-flex h-8 items-center gap-1.5 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] pr-7 pl-2.5">
                  <span class="shrink-0 text-[11px] text-[var(--dial-text-tertiary)]">目标模型</span>
                  <select
                    aria-label="选择目标模型"
                    value={currentTarget()?.id || ""}
                    onChange={(e) =>
                      tab() === "clone"
                        ? setCloneModelId(e.currentTarget.value)
                        : setDesignModelId(e.currentTarget.value)
                    }
                    class="max-w-[230px] appearance-none truncate bg-transparent text-xs font-medium text-[var(--dial-text-root)] outline-none"
                  >
                    <For each={currentTargetsList()}>
                      {(t) => (
                        <option value={t.id}>
                          {t.provider_name} · {t.display_name}
                        </option>
                      )}
                    </For>
                  </select>
                  <ChevronDownIcon
                    size={14}
                    class="pointer-events-none absolute right-2 text-[var(--dial-text-tertiary)]"
                  />
                </div>
              </Show>
            </div>

            {/* MODE 1: 快速复刻 */}
            <Show when={tab() === "clone"}>
              <Show
                when={cloneTargets().length > 0}
                fallback={
                  <div class="space-y-3">
                    <Alert
                      tone="info"
                      title="当前没有已启用的资产型音色复刻模型"
                      description="请先在「供应商」页面启用支持持久化音色复刻的模型（如阿里云 CosyVoice、MiniMax、ElevenLabs、火山引擎等）。"
                    />
                    <Show when={inlineCloneModels().length > 0}>
                      <div class="studio-card flex flex-wrap items-center justify-between gap-2 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] px-3.5 py-2.5 text-xs">
                        <span class="text-[var(--dial-text-secondary)]">
                          已启用的即时复刻模型不生成持久 voice_id，请直接在「文字转语音」中上传干声合成：
                        </span>
                        <div class="flex flex-wrap gap-2">
                          <For each={inlineCloneModels()}>
                            {(m) => (
                              <a
                                href={`/admin/playground?model=${encodeURIComponent(m.id)}`}
                                class="font-medium text-[var(--dial-accent)] hover:underline"
                              >
                                前往使用 {m.provider_name} · {m.display_name} ›
                              </a>
                            )}
                          </For>
                        </div>
                      </div>
                    </Show>
                  </div>
                }
              >
                <div class="space-y-[18px]">
                  {/* Source Switch + Limit Hint */}
                  <div class="flex flex-wrap items-center justify-between gap-2">
                    <div class="inline-flex items-center gap-0.5 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] p-0.5">
                      <button
                        type="button"
                        onClick={() => setCloneInputMode("file")}
                        class={cn(
                          "inline-flex h-6 items-center rounded-[6px] px-2.5 text-[11px] transition-colors",
                          cloneInputMode() === "file"
                            ? "studio-card border border-[var(--dial-border-subtle)] font-semibold text-[var(--dial-text-root)]"
                            : "font-medium text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
                        )}
                      >
                        上传或录音
                      </button>
                      <button
                        type="button"
                        onClick={() => setCloneInputMode("url")}
                        class={cn(
                          "inline-flex h-6 items-center rounded-[6px] px-2.5 text-[11px] transition-colors",
                          cloneInputMode() === "url"
                            ? "studio-card border border-[var(--dial-border-subtle)] font-semibold text-[var(--dial-text-root)]"
                            : "font-medium text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
                        )}
                      >
                        音频 URL
                      </button>
                    </div>
                    <span class="font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                      {formatLimitHint()}
                    </span>
                  </div>

                  {/* Capture Cards or URL Input */}
                  <Show
                    when={cloneInputMode() === "file"}
                    fallback={
                      <Input
                        mono
                        value={audioUrl()}
                        placeholder="https://example.com/voice-sample.wav"
                        onInput={(e) => setAudioUrl(e.currentTarget.value)}
                      />
                    }
                  >
                    <input
                      ref={fileInputRef}
                      type="file"
                      accept={acceptStr()}
                      class="hidden"
                      onChange={(e) => {
                        selectSampleFile(e.currentTarget.files?.[0]);
                        e.currentTarget.value = "";
                      }}
                    />

                    <div class="grid grid-cols-1 gap-3.5 md:grid-cols-[minmax(0,1.95fr)_minmax(0,1fr)]">
                      {/* Upload Card */}
                      <button
                        type="button"
                        onClick={() => fileInputRef?.click()}
                        onDragOver={(e) => {
                          e.preventDefault();
                          setDragging(true);
                        }}
                        onDragLeave={() => setDragging(false)}
                        onDrop={(e) => {
                          e.preventDefault();
                          setDragging(false);
                          selectSampleFile(e.dataTransfer?.files?.[0]);
                        }}
                        class={cn(
                          "studio-card flex h-[148px] w-full flex-col items-center justify-center gap-2 rounded-[var(--dial-radius-panel)] border p-4 text-center transition-colors",
                          dragging() || sampleFile()
                            ? "border-[var(--dial-accent)]"
                            : "border-[var(--dial-border-subtle)] hover:border-[var(--dial-border-hover)]",
                        )}
                      >
                        <span class="inline-flex size-9 items-center justify-center rounded-full bg-[var(--dial-accent-bg)] text-[var(--dial-accent)]">
                          <UploadIcon size={16} />
                        </span>
                        <span class="max-w-full truncate font-mono text-[13px] text-[var(--dial-text-root)]">
                          {sampleFile() ? sampleFile()!.name : "点击或拖入参考音频样本"}
                        </span>
                        <span class="text-[11px] text-[var(--dial-text-tertiary)]">
                          {sampleFile()
                            ? `${formatByteSize(sampleFile()!.size)} · 点击或拖入替换音频样本`
                            : "清晰单人干声，背景安静无混响"}
                        </span>
                      </button>

                      {/* Record Card */}
                      <div class="studio-card flex h-[148px] flex-col items-center justify-center gap-2.5 rounded-[var(--dial-radius-panel)] border border-[var(--dial-border-subtle)] p-4 text-center">
                        <button
                          type="button"
                          onClick={() => void toggleMicRecord()}
                          class={cn(
                            "dial-press inline-flex h-9 items-center gap-[7px] rounded-[var(--dial-radius)] px-[18px] text-xs font-semibold transition-colors",
                            recorder.recording()
                              ? "border border-[var(--dial-accent)] bg-[var(--dial-accent-bg)] text-[var(--dial-text-root)]"
                              : "bg-[var(--dial-accent)] text-[var(--dial-accent-fg)] hover:bg-[var(--dial-accent-hover)]",
                          )}
                        >
                          <Show when={recorder.recording()} fallback={<MicIcon size={14} />}>
                            <MicOffIcon size={14} />
                          </Show>
                          {recorder.recording() ? `停止录音 (${recorder.seconds()}s)` : "麦克风录制"}
                        </button>
                        <span class="text-[11px] text-[var(--dial-text-tertiary)]">
                          24 kHz 单声道 WAV · 建议 10–20s
                        </span>
                      </div>
                    </div>

                    {/* Inline Sample Preview Player */}
                    <Show when={sampleFile()}>
                      {(f) => {
                        const ext = () => f().name.split(".").pop()?.toUpperCase() || "WAV";
                        return (
                          <InlineAudioPlayer
                            blob={f()}
                            format={ext().toLowerCase()}
                            downloadName={f().name}
                            meta={`${f().name} · ${ext()} · ${formatByteSize(f().size)} · 参考干声试听`}
                          />
                        );
                      }}
                    </Show>
                  </Show>

                  {/* Metadata 3-col Row */}
                  <div class="grid grid-cols-1 gap-3.5 sm:grid-cols-2 xl:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)_160px]">
                    <div class="space-y-1.5">
                      <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                        音色名称
                      </label>
                      <Input
                        value={voiceName()}
                        placeholder="品牌旁白女声"
                        onInput={(e) => setVoiceName(e.currentTarget.value)}
                      />
                    </div>

                    <Show when={activeCloneTarget()?.voice_capabilities.voice_id_mode !== "auto"}>
                      <div class="space-y-1.5">
                        <div class="flex items-center justify-between gap-2">
                          <label class="text-xs font-medium text-[var(--dial-text-secondary)]">
                            自定义 voice_id
                          </label>
                          <span class="text-[10px] text-[var(--dial-text-tertiary)]">
                            {activeCloneTarget()?.voice_capabilities.voice_id_mode === "required"
                              ? "必填（预分配 ID）"
                              : "可选（火山等厂商必填）"}
                          </span>
                        </div>
                        <Input
                          mono
                          value={customVoiceId()}
                          placeholder="留空自动生成，或填预分配 speaker_id"
                          onInput={(e) => setCustomVoiceId(e.currentTarget.value)}
                        />
                      </div>
                    </Show>

                    <div class="space-y-1.5">
                      <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                        语种
                      </label>
                      <Select value={language()} onChange={(e) => setLanguage(e.currentTarget.value)}>
                        <For each={LANGUAGE_OPTIONS}>
                          {(opt) => <option value={opt.value}>{opt.label}</option>}
                        </For>
                      </Select>
                    </div>
                  </div>

                  {/* Optional Reference Transcript */}
                  <div class="space-y-1.5">
                    <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                      参考文字稿 prompt_text（可选，部分模型用于对齐样本）
                    </label>
                    <Textarea
                      rows={3}
                      class="min-h-[84px] text-sm leading-[1.65]"
                      value={promptText()}
                      placeholder="可选，输入样本录音对应的完整文本，可提升部分模型的音色对齐效果…"
                      onInput={(e) => setPromptText(e.currentTarget.value)}
                    />
                  </div>

                  {/* Newly Created Clone Result Player */}
                  <Show when={result() && (resultBlob() || result()?.preview_url)}>
                    <InlineAudioPlayer
                      active
                      blob={resultBlob() ?? undefined}
                      src={!resultBlob() ? result()?.preview_url : undefined}
                      format={playableFormatExt(result()?.preview_format || "mp3")}
                      meta={`已创建 · ${result()?.name || result()?.voice_id} (${result()?.voice_id})`}
                      action={
                        <button
                          type="button"
                          disabled={result()?.status === "failed"}
                          onClick={() =>
                            result() && useVoiceInTTS(result()!.model, result()!.voice_id)
                          }
                          class="inline-flex items-center gap-1 font-medium text-[var(--dial-accent)] hover:underline disabled:opacity-40"
                        >
                          <PlayIcon size={10} class="fill-current" />
                          用于文字转语音
                        </button>
                      }
                    />
                  </Show>
                </div>
              </Show>
            </Show>

            {/* MODE 2: 设计音色 */}
            <Show when={tab() === "design"}>
              <Show
                when={designTargets().length > 0}
                fallback={
                  <div class="space-y-3">
                    <Alert
                      tone="info"
                      title="当前没有已启用的资产型音色设计模型"
                      description="请先在「供应商」页面启用支持持久化文字捏声的模型（如阿里云 CosyVoice、MiniMax、ElevenLabs 等）。"
                    />
                    <Show when={inlineDesignModels().length > 0}>
                      <div class="studio-card flex flex-wrap items-center justify-between gap-2 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] px-3.5 py-2.5 text-xs">
                        <span class="text-[var(--dial-text-secondary)]">
                          已启用的即时设计模型不生成持久 voice_id，请直接在「文字转语音」中填写音色描述合成：
                        </span>
                        <div class="flex flex-wrap gap-2">
                          <For each={inlineDesignModels()}>
                            {(m) => (
                              <a
                                href={`/admin/playground?model=${encodeURIComponent(m.id)}`}
                                class="font-medium text-[var(--dial-accent)] hover:underline"
                              >
                                前往使用 {m.provider_name} · {m.display_name} ›
                              </a>
                            )}
                          </For>
                        </div>
                      </div>
                    </Show>
                  </div>
                }
              >
                <div class="space-y-[18px]">
                  {/* Presets Row */}
                  <div class="flex flex-wrap items-center gap-2">
                    <span class="text-xs text-[var(--dial-text-tertiary)]">预设</span>
                    <For each={DESIGN_PROMPTS}>
                      {(preset) => {
                        const selected = () => designPrompt() === preset.prompt;
                        return (
                          <button
                            type="button"
                            onClick={() => setDesignPrompt(preset.prompt)}
                            class={cn(
                              "inline-flex h-7 items-center rounded-full border px-[11px] text-xs transition-colors",
                              selected()
                                ? "border-[var(--dial-accent)] bg-[var(--dial-accent-bg)] font-medium text-[var(--dial-accent)]"
                                : "border-transparent bg-[var(--dial-surface)] text-[var(--dial-text-secondary)] hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)]",
                            )}
                          >
                            {preset.label}
                          </button>
                        );
                      }}
                    </For>
                  </div>

                  {/* Voice Prompt */}
                  <div class="space-y-2">
                    <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                      音色描述词（必填）
                    </label>
                    <Textarea
                      rows={4}
                      class="min-h-[108px] text-[15px] leading-[1.7]"
                      value={designPrompt()}
                      placeholder="描述性别、年龄段、声线质感、语速节奏与情绪氛围…"
                      onInput={(e) => setDesignPrompt(e.currentTarget.value)}
                    />
                  </div>

                  {/* Preview Text */}
                  <div class="space-y-2">
                    <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                      试听台词 preview_text（必填）
                    </label>
                    <Textarea
                      rows={3}
                      class="min-h-[80px] text-sm leading-[1.65]"
                      value={designPreviewText()}
                      onInput={(e) => setDesignPreviewText(e.currentTarget.value)}
                    />
                  </div>

                  {/* Name + Language Row */}
                  <div class="grid grid-cols-1 gap-3.5 sm:grid-cols-[minmax(0,1fr)_200px]">
                    <div class="space-y-1.5">
                      <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                        音色名称（可选）
                      </label>
                      <Input
                        value={voiceName()}
                        placeholder="知性纪录片女声"
                        onInput={(e) => setVoiceName(e.currentTarget.value)}
                      />
                    </div>
                    <div class="space-y-1.5">
                      <label class="block text-xs font-medium text-[var(--dial-text-secondary)]">
                        语种
                      </label>
                      <Select value={language()} onChange={(e) => setLanguage(e.currentTarget.value)}>
                        <For each={LANGUAGE_OPTIONS}>
                          {(opt) => <option value={opt.value}>{opt.label}</option>}
                        </For>
                      </Select>
                    </div>
                  </div>

                  {/* Returned Design Result Inline Player */}
                  <Show when={result() && (resultBlob() || result()?.preview_url)}>
                    <InlineAudioPlayer
                      active
                      blob={resultBlob() ?? undefined}
                      src={!resultBlob() ? result()?.preview_url : undefined}
                      format={playableFormatExt(result()?.preview_format || "mp3")}
                      meta={`已创建 · ${result()?.name || result()?.voice_id} (${result()?.voice_id}) · ${(result()?.preview_format || "MP3").toUpperCase()} 24 kHz`}
                      action={
                        <button
                          type="button"
                          disabled={result()?.status === "failed"}
                          onClick={() =>
                            result() && useVoiceInTTS(result()!.model, result()!.voice_id)
                          }
                          class="inline-flex items-center gap-1 font-medium text-[var(--dial-accent)] hover:underline disabled:opacity-40"
                        >
                          <PlayIcon size={10} class="fill-current" />
                          用于文字转语音
                        </button>
                      }
                    />
                  </Show>
                </div>
              </Show>
            </Show>
          </div>

          {/* Bottom Submit Row */}
          <Show when={currentTargetsList().length > 0}>
            <div class="flex flex-wrap items-center justify-between gap-3 pt-3">
              <span class="text-xs text-[var(--dial-text-tertiary)]">
                {tab() === "clone"
                  ? "提交后将调用上游克隆接口；异步模型可在右侧刷新训练状态"
                  : "单次调用将直接创建并保存该音色，同时返回试听样音"}
              </span>
              <Button
                variant="accent"
                loading={submitting()}
                onClick={() =>
                  tab() === "clone" ? void handleSubmitClone() : void handleSubmitDesign()
                }
                class="h-9 px-[22px] text-[13px]"
              >
                {tab() === "clone" ? "开始复刻" : "设计并创建音色"}
              </Button>
            </div>
          </Show>
        </section>

        {/* RIGHT MANAGED PANEL: Created / Designed Custom Voices */}
        <aside class="studio-inspector studio-scroller flex w-full shrink-0 flex-col gap-4 overflow-y-auto border-t border-[var(--dial-border-subtle)] px-5 py-[22px] lg:h-full lg:w-[348px] lg:border-t-0 lg:border-l">
          <div class="flex items-center justify-between border-b border-[var(--dial-border-subtle)] pb-2.5">
            <div class="flex items-center gap-1.5">
              <span class="text-[13px] font-semibold text-[var(--dial-text-root)]">
                {tab() === "clone" ? "已复刻音色" : "已设计音色"}
              </span>
              <span class="font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                {managedVoices().length}
              </span>
            </div>
            <button
              type="button"
              onClick={() => void targetVoicesQuery.refetch()}
              class="inline-flex items-center gap-1 text-[11px] text-[var(--dial-text-tertiary)] transition-colors hover:text-[var(--dial-text-root)]"
            >
              <RotateCcwIcon size={11} class={loadingList() ? "animate-spin" : undefined} />
              刷新
            </button>
          </div>

          <Show
            when={!loadingList() || managedVoices().length > 0}
            fallback={
              <div class="space-y-2.5">
                <For each={[1, 2]}>
                  {() => (
                    <div class="h-24 animate-pulse rounded-[var(--dial-radius-card-sm)] bg-[var(--dial-surface)]" />
                  )}
                </For>
              </div>
            }
          >
            <Show
              when={managedVoices().length > 0}
              fallback={
                <p class="py-8 text-center text-xs leading-relaxed text-[var(--dial-text-tertiary)]">
                  {currentTarget()
                    ? `当前模型尚无${tab() === "clone" ? "复刻" : "设计"}音色，在左侧提交后将显示于此。`
                    : "暂无可用的定制模型。"}
                </p>
              }
            >
              <div class="space-y-2.5">
                <For each={managedVoices()}>
                  {(v) => {
                    const isManaged = () => Boolean(v.managed);
                    const isTraining = () => isManaged() && v.status === "training";
                    const isFailed = () => isManaged() && v.status === "failed";
                    const targetId = () => currentTarget()?.id || "";
                    const providerId = () => currentTarget()?.provider || "";
                    const hasPreview = () =>
                      Boolean(
                        v.preview_url?.trim() ||
                          workbenchState.sessionPreviewBlobs()[`${targetId()}::${v.id}`],
                      );
                    const isPlaying = () => preview.playingKey() === `${targetId()}::${v.id}`;

                    return (
                      <div class="studio-card space-y-2 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] px-3.5 py-3">
                        <div class="flex items-center justify-between gap-2">
                          <span class="truncate text-[13px] font-semibold text-[var(--dial-text-root)]">
                            {v.display_name}
                          </span>
                          <span
                            class={cn(
                              "inline-flex h-[19px] shrink-0 items-center rounded-[4px] px-1.5 text-[10px] font-medium",
                              isTraining()
                                ? "bg-[var(--dial-warning-bg)] text-[var(--dial-warning)]"
                                : isFailed()
                                  ? "bg-[var(--dial-error-bg)] text-[var(--dial-error)]"
                                  : "bg-[var(--dial-accent-bg)] text-[var(--dial-accent)]",
                            )}
                          >
                            {isTraining()
                              ? "训练中"
                              : isFailed()
                                ? "失败"
                                : "已就绪"}
                          </span>
                        </div>

                        <div class="truncate font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                          {v.id}
                        </div>

                        <div class="flex items-center justify-between border-t border-[var(--dial-border-subtle)] pt-2">
                          <Show
                            when={!isTraining()}
                            fallback={
                              <button
                                type="button"
                                disabled={refreshingId() === v.id}
                                onClick={() => void handleRefreshStatus(v.id)}
                                class="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--dial-accent)] hover:underline disabled:opacity-50"
                              >
                                <Show
                                  when={refreshingId() === v.id}
                                  fallback={<RotateCcwIcon size={11} />}
                                >
                                  <LoaderIcon size={11} class="animate-spin" />
                                </Show>
                                刷新训练状态
                              </button>
                            }
                          >
                            <div class="flex items-center gap-2.5">
                              <Show when={hasPreview()}>
                                <button
                                  type="button"
                                  aria-label={`试听 ${v.display_name}`}
                                  onClick={() => void toggleManagedPreview(v)}
                                  class={cn(
                                    "dial-press-icon inline-flex size-[22px] items-center justify-center rounded-full transition-colors",
                                    isPlaying()
                                      ? "bg-[var(--dial-accent)] text-[var(--dial-accent-fg)]"
                                      : "bg-[var(--dial-surface)] text-[var(--dial-text-root)] hover:bg-[var(--dial-accent)] hover:text-[var(--dial-accent-fg)]",
                                  )}
                                >
                                  <Show
                                    when={isPlaying()}
                                    fallback={<PlayIcon size={9} class="translate-x-[0.5px] fill-current" />}
                                  >
                                    <PauseIcon size={9} class="fill-current" />
                                  </Show>
                                </button>
                              </Show>
                              <button
                                type="button"
                                disabled={isFailed()}
                                onClick={() => targetId() && useVoiceInTTS(targetId(), v.id)}
                                class="text-[11px] font-medium text-[var(--dial-accent)] hover:underline disabled:opacity-40"
                              >
                                用于 TTS
                              </button>
                            </div>
                          </Show>

                          <Show
                            when={isManaged()}
                            fallback={
                              <a
                                href={`/admin/providers?id=${encodeURIComponent(providerId())}`}
                                class="text-[11px] text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]"
                              >
                                去供应商管理
                              </a>
                            }
                          >
                            <ConfirmAction
                              danger
                              triggerVariant="ghost"
                              triggerSize="sm"
                              title={`删除定制音色「${v.display_name}」？`}
                              confirmLabel="确认删除"
                              aria-label={`删除定制音色 ${v.display_name}`}
                              onConfirm={() => handleDeleteVoice(v.id)}
                              triggerClass="h-auto px-1 py-0 text-[11px] font-normal text-[var(--dial-text-tertiary)] hover:bg-transparent hover:text-[var(--dial-error)]"
                            >
                              删除
                            </ConfirmAction>
                          </Show>
                        </div>
                      </div>
                    );
                  }}
                </For>
              </div>
            </Show>
          </Show>
        </aside>
      </div>
    </Show>
  );
}
