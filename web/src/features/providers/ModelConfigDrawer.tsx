import { For, Show, createEffect, createMemo, createSignal } from "solid-js";
import {
  Button,
  DialFolder,
  DialSwitch,
  Drawer,
  FormField,
  Input,
  PlusIcon,
  Select,
  Switch,
  TrashIcon,
  cn,
  toast,
} from "../../ui";
import {
  api,
  ApiError,
  type CustomVoice,
  type DriverManifest,
  type ModelSpecOverride,
  type ModelView,
  type ParamSpec,
} from "../../lib/api";
import { supportsPresetVoices } from "../../lib/voiceCapabilities";
import {
  ASR_AUDIO_FORMATS,
  COMMON_SAMPLE_RATES,
  MODEL_PRESETS,
  TTS_AUDIO_FORMATS,
  defaultSpecForOperation,
  type ModelPreset,
} from "./modelPresets";

interface ExtraParamDraft {
  uid: number;
  key: string;
  label: string;
  type: ParamSpec["type"];
  enumText: string;
  minText: string;
  maxText: string;
  defaultText: string;
  description: string;
}

export interface ModelConfigDrawerProps {
  open: boolean;
  providerId: string;
  manifest: DriverManifest;
  editingModel: ModelView | null;
  onClose: () => void;
  onSaved: () => Promise<void>;
}

let draftUidSeq = 1;

function paramSpecsToDrafts(specs?: Record<string, ParamSpec>): ExtraParamDraft[] {
  if (!specs) return [];
  return Object.entries(specs).map(([key, spec]) => ({
    uid: draftUidSeq++,
    key,
    label: spec.label || "",
    type: spec.type || "string",
    enumText: spec.enum?.length ? spec.enum.map(String).join(", ") : "",
    minText: spec.min !== undefined ? String(spec.min) : "",
    maxText: spec.max !== undefined ? String(spec.max) : "",
    defaultText: spec.default !== undefined ? String(spec.default) : "",
    description: spec.description || "",
  }));
}

function parseScalarForType(raw: string, type: ParamSpec["type"]): unknown {
  const s = raw.trim();
  if (!s) return undefined;
  if (type === "boolean") {
    if (s === "true") return true;
    if (s === "false") return false;
    return undefined;
  }
  if (type === "number" || type === "integer") {
    const n = Number(s);
    if (!Number.isFinite(n)) return undefined;
    return type === "integer" ? Math.trunc(n) : n;
  }
  return s;
}

function draftsToParamSpecs(drafts: ExtraParamDraft[]): Record<string, ParamSpec> {
  const out: Record<string, ParamSpec> = {};
  for (const d of drafts) {
    const key = d.key.trim();
    if (!key) continue;
    const spec: ParamSpec = { type: d.type };
    if (d.label.trim()) spec.label = d.label.trim();
    if (d.description.trim()) spec.description = d.description.trim();
    if (d.type === "number" || d.type === "integer") {
      if (d.minText.trim() !== "" && Number.isFinite(Number(d.minText))) {
        spec.min = Number(d.minText);
      }
      if (d.maxText.trim() !== "" && Number.isFinite(Number(d.maxText))) {
        spec.max = Number(d.maxText);
      }
    }
    if (d.enumText.trim() && (d.type === "string" || d.type === "number" || d.type === "integer")) {
      const parsed = d.enumText
        .split(/[,，\n]+/)
        .map((x) => parseScalarForType(x, d.type))
        .filter((x) => x !== undefined) as Array<string | number | boolean>;
      if (parsed.length > 0) spec.enum = parsed;
    }
    const def = parseScalarForType(d.defaultText, d.type);
    if (def !== undefined) spec.default = def;
    if (d.type === "array") spec.items = { type: "string" };
    out[key] = spec;
  }
  return out;
}

// @elyx design/screens/providers.elyx#ProviderCustomModelLight
export function ModelConfigDrawer(props: ModelConfigDrawerProps) {
  const isEditing = () => props.editingModel !== null;

  const [operation, setOperation] = createSignal<"tts" | "asr">("tts");
  const [modelId, setModelId] = createSignal("");
  const [displayName, setDisplayName] = createSignal("");
  const [publicId, setPublicId] = createSignal("");
  const [description, setDescription] = createSignal("");

  const [modes, setModes] = createSignal<string[]>(["sync", "stream"]);
  const [unrestrictedFormats, setUnrestrictedFormats] = createSignal(false);
  const [formats, setFormats] = createSignal<string[]>(["mp3", "wav", "pcm", "opus", "flac", "aac"]);
  const [defaultFormat, setDefaultFormat] = createSignal("mp3");
  const [unrestrictedRates, setUnrestrictedRates] = createSignal(true);
  const [sampleRates, setSampleRates] = createSignal<number[]>([]);
  const [defaultSampleRate, setDefaultSampleRate] = createSignal("24000");

  // TTS standard params
  const [ttsSpeedOn, setTtsSpeedOn] = createSignal(true);
  const [ttsSpeedMin, setTtsSpeedMin] = createSignal("0.25");
  const [ttsSpeedMax, setTtsSpeedMax] = createSignal("4");
  const [ttsSpeedDef, setTtsSpeedDef] = createSignal("1");
  const [ttsInstructionsOn, setTtsInstructionsOn] = createSignal(false);
  const [ttsLanguageOn, setTtsLanguageOn] = createSignal(false);
  const [vcPreset, setVcPreset] = createSignal(true);
  const [vcClone, setVcClone] = createSignal<"" | "asset" | "inline">("");
  const [vcDesign, setVcDesign] = createSignal<"" | "asset" | "inline">("");

  // ASR standard params
  const [asrLangOn, setAsrLangOn] = createSignal(true);
  const [asrPromptOn, setAsrPromptOn] = createSignal(true);
  const [asrTimestampsOn, setAsrTimestampsOn] = createSignal(true);
  const [asrTimestampGranularities, setAsrTimestampGranularities] = createSignal<string[]>([
    "segment",
    "word",
  ]);
  const [asrDiarizeOn, setAsrDiarizeOn] = createSignal(false);

  // Extra params
  const [allowUnknownExtra, setAllowUnknownExtra] = createSignal(true);
  const [extraDrafts, setExtraDrafts] = createSignal<ExtraParamDraft[]>([]);

  // Voice quick setup (on add)
  const [voicePolicy, setVoicePolicy] = createSignal<"all" | "selected">("all");
  const [defaultVoice, setDefaultVoice] = createSignal("");
  const [presetSampleVoices, setPresetSampleVoices] = createSignal<CustomVoice[]>([]);
  const [includePresetVoices, setIncludePresetVoices] = createSignal(true);

  const [saving, setSaving] = createSignal(false);

  const availableModes = createMemo(() => {
    const cap = props.manifest.capabilities;
    if (operation() === "tts") {
      const list = ["sync"];
      if (cap.streaming_tts) list.push("stream");
      if (cap.duplex_tts) list.push("duplex");
      return list;
    }
    const list = ["file"];
    if (cap.realtime_asr) list.push("realtime");
    return list;
  });

  const formatChoices = createMemo(() =>
    operation() === "tts" ? [...TTS_AUDIO_FORMATS] : [...ASR_AUDIO_FORMATS],
  );

  const presetsForOp = createMemo(() =>
    MODEL_PRESETS.filter((p) => p.operation === operation()),
  );

  const compiledExtraSpecs = createMemo(() => draftsToParamSpecs(extraDrafts()));

  function applySpecToForm(op: "tts" | "asr", spec: Partial<ModelSpecOverride>) {
    const allowed =
      op === "tts"
        ? [
            "sync",
            ...(props.manifest.capabilities.streaming_tts ? ["stream"] : []),
            ...(props.manifest.capabilities.duplex_tts ? ["duplex"] : []),
          ]
        : ["file", ...(props.manifest.capabilities.realtime_asr ? ["realtime"] : [])];
    const nextModes = (spec.modes || []).filter((m) => allowed.includes(m));
    setModes(nextModes.length > 0 ? nextModes : [allowed[0]]);
    setDescription(spec.description || "");

    const fmts = spec.audio?.formats;
    if (fmts && fmts.length > 0) {
      setUnrestrictedFormats(false);
      setFormats(fmts);
    } else {
      setUnrestrictedFormats(true);
      setFormats([]);
    }
    setDefaultFormat(spec.audio?.default?.format || (op === "tts" ? "mp3" : "wav"));

    const rates = spec.audio?.sample_rates;
    if (rates && rates.length > 0) {
      setUnrestrictedRates(false);
      setSampleRates(rates);
    } else {
      setUnrestrictedRates(true);
      setSampleRates([]);
    }
    setDefaultSampleRate(
      String(spec.audio?.default?.sample_rate || (op === "tts" ? 24000 : 16000)),
    );

    const params = spec.params || {};
    if (op === "tts") {
      const sp = params.speed;
      setTtsSpeedOn(Boolean(sp));
      setTtsSpeedMin(sp?.min !== undefined ? String(sp.min) : "0.25");
      setTtsSpeedMax(sp?.max !== undefined ? String(sp.max) : "4");
      setTtsSpeedDef(sp?.default !== undefined ? String(sp.default) : "1");
      setTtsInstructionsOn(Boolean(params.instructions));
      setTtsLanguageOn(Boolean(params.language));
      const vc = spec.voice_capabilities;
      setVcPreset(supportsPresetVoices(vc));
      setVcClone(vc?.clone || "");
      setVcDesign(vc?.design || "");
    } else {
      setAsrLangOn(Boolean(params.language));
      setAsrPromptOn(Boolean(params.prompt));
      const ts = params.timestamps;
      setAsrTimestampsOn(Boolean(ts));
      const grans = (ts?.enum || []).map(String).filter((g) => g === "segment" || g === "word");
      setAsrTimestampGranularities(grans.length > 0 ? grans : ["segment", "word"]);
      setAsrDiarizeOn(Boolean(params.diarize));
    }

    setAllowUnknownExtra(spec.allow_unknown_extra ?? true);
    setExtraDrafts(paramSpecsToDrafts(spec.extra_params));
  }

  function applyPreset(preset: ModelPreset) {
    setOperation(preset.operation);
    if (!modelId().trim() && preset.suggestedModelId) {
      setModelId(preset.suggestedModelId);
    }
    if (!displayName().trim() && preset.suggestedName) {
      setDisplayName(preset.suggestedName);
    }
    applySpecToForm(preset.operation, preset.spec);
    if (preset.voicePolicy) setVoicePolicy(preset.voicePolicy);
    setPresetSampleVoices(preset.sampleVoices || []);
    setIncludePresetVoices(Boolean(preset.sampleVoices?.length));
    if (preset.sampleVoices?.length && !defaultVoice().trim()) {
      setDefaultVoice(preset.sampleVoices[0].id);
    }
  }

  createEffect(
    () => [props.open, props.editingModel] as const,
    ([isOpen, model]) => {
      if (!isOpen) return;
      setPresetSampleVoices([]);
      setIncludePresetVoices(false);

      if (model) {
        setOperation(model.operation);
        setModelId(model.model_id);
        setDisplayName(model.display_name || model.model_id);
        setPublicId(model.public_id || "");
        setVoicePolicy(model.voice_policy || "all");
        setDefaultVoice(model.default_voice || "");

        const srcSpec: Partial<ModelSpecOverride> = model.spec
          ? model.spec
          : {
              description: model.description,
              modes: model.modes,
              input_formats: model.input_formats,
              audio: {
                formats: model.audio?.formats || [],
                sample_rates: model.audio?.sample_rates || [],
                default: model.audio?.default,
              },
              params: model.params || {},
              extra_params: model.extra_params || {},
              allow_unknown_extra: model.allow_unknown_extra ?? true,
              voice_capabilities: model.voice_capabilities,
            };
        applySpecToForm(model.operation, srcSpec);
      } else {
        setOperation("tts");
        setModelId("");
        setDisplayName("");
        setPublicId("");
        setVoicePolicy("all");
        setDefaultVoice("");
        applySpecToForm("tts", defaultSpecForOperation("tts"));
      }
    },
  );

  function switchOperation(nextOp: "tts" | "asr") {
    if (isEditing()) return;
    setOperation(nextOp);
    setPresetSampleVoices([]);
    setIncludePresetVoices(false);
    applySpecToForm(nextOp, defaultSpecForOperation(nextOp));
  }

  function buildSpecPayload(): ModelSpecOverride {
    const op = operation();
    const params: Record<string, ParamSpec> = {};
    if (op === "tts") {
      if (ttsSpeedOn()) {
        const minN = Number(ttsSpeedMin());
        const maxN = Number(ttsSpeedMax());
        const defN = Number(ttsSpeedDef());
        params.speed = {
          type: "number",
          label: "语速",
          ...(Number.isFinite(minN) ? { min: minN } : {}),
          ...(Number.isFinite(maxN) ? { max: maxN } : {}),
          ...(Number.isFinite(defN) ? { default: defN } : {}),
        };
      }
      if (ttsInstructionsOn()) {
        params.instructions = { type: "string", label: "风格指令" };
      }
      if (ttsLanguageOn()) {
        params.language = { type: "string", label: "目标语言" };
      }
    } else {
      if (asrLangOn()) params.language = { type: "string", label: "识别语言" };
      if (asrPromptOn()) params.prompt = { type: "string", label: "提示词" };
      if (asrTimestampsOn()) {
        params.timestamps = {
          type: "string",
          label: "时间戳粒度",
          enum: ["none", ...asrTimestampGranularities()],
          default: "none",
        };
      }
      if (asrDiarizeOn()) {
        params.diarize = { type: "boolean", label: "说话人分离", default: false };
      }
    }

    const defRate = Number(defaultSampleRate());
    return {
      description: description().trim() || undefined,
      modes: modes().length > 0 ? modes() : [availableModes()[0]],
      ...(op === "tts"
        ? {
            input_formats: ["text"],
            voice_capabilities: {
              preset: vcPreset(),
              ...(vcClone() ? { clone: vcClone() } : {}),
              ...(vcDesign() ? { design: vcDesign() } : {}),
            },
          }
        : {}),
      audio: {
        formats: unrestrictedFormats() ? [] : formats(),
        sample_rates: unrestrictedRates() ? [] : sampleRates(),
        default: {
          format: defaultFormat().trim() || (op === "tts" ? "mp3" : "wav"),
          sample_rate:
            Number.isFinite(defRate) && defRate > 0
              ? Math.trunc(defRate)
              : op === "tts"
                ? 24000
                : 16000,
          channels: 1,
        },
      },
      params,
      extra_params: compiledExtraSpecs(),
      allow_unknown_extra: allowUnknownExtra(),
    };
  }

  async function handleSave() {
    const mid = modelId().trim();
    if (!mid) {
      toast.error("请填写模型 ID");
      return;
    }
    if (modes().length === 0) {
      toast.error("请至少选择一种调用模式");
      return;
    }
    if (!unrestrictedFormats() && formats().length === 0) {
      toast.error("请选择音频格式或开启不限格式");
      return;
    }

    setSaving(true);
    try {
      const existing = props.editingModel;
      const spec = buildSpecPayload();
      const customVoices = existing
        ? existing.custom_voices || []
        : operation() === "tts" && includePresetVoices()
          ? presetSampleVoices()
          : [];
      const defVoice = defaultVoice().trim();
      const enabledVoices = existing
        ? existing.enabled_voices || []
        : customVoices.length > 0
          ? customVoices.map((v) => v.id)
          : defVoice
            ? [defVoice]
            : [];

      await api.upsertModel(props.providerId, {
        model_id: mid,
        is_custom: existing ? existing.is_custom : true,
        operation: operation(),
        display_name: displayName().trim() || mid,
        ...(publicId().trim() ? { public_id: publicId().trim() } : {}),
        enabled: existing ? existing.enabled : true,
        voice_policy: operation() === "tts" ? voicePolicy() : "selected",
        default_voice: operation() === "tts" ? defVoice : "",
        enabled_voices: enabledVoices,
        custom_voices: customVoices,
        spec,
      });
      await props.onSaved();
      toast.success(existing ? `已更新 ${mid}` : `已添加 ${mid}`);
      props.onClose();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "保存模型失败");
    } finally {
      setSaving(false);
    }
  }

  function updateExtraDraft(uid: number, patch: Partial<ExtraParamDraft>) {
    setExtraDrafts((prev) => prev.map((d) => (d.uid === uid ? { ...d, ...patch } : d)));
  }

  const chipClass = (active: boolean) =>
    cn(
      "inline-flex h-[26px] items-center rounded-[6px] px-2.5 font-mono text-[11px] transition-colors",
      active
        ? "border border-[var(--dial-accent)] bg-[var(--dial-accent-bg)] text-[var(--dial-accent)]"
        : "bg-[var(--dial-surface)] text-[var(--dial-text-secondary)] hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)]",
    );

  return (
    <Drawer
      open={props.open}
      onOpenChange={(o) => !o && !saving() && props.onClose()}
      title={isEditing() ? `编辑模型 · ${props.editingModel!.display_name}` : "添加自定义模型"}
      class="w-[min(560px,95vw)]"
      footer={
        <>
          <Button variant="quiet" size="sm" disabled={saving()} onClick={props.onClose}>
            取消
          </Button>
          <Button
            variant="accent"
            size="sm"
            loading={saving()}
            onClick={() => void handleSave()}
          >
            {isEditing() ? "保存配置" : "添加并启用"}
          </Button>
        </>
      }
    >
      <div class="space-y-4">
        {/* Operation Toggle & Optional Compat Presets */}
        <Show when={!isEditing()}>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div
              role="group"
              aria-label="模型类型"
              class="inline-flex items-center gap-0.5 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] p-0.5"
            >
              <button
                type="button"
                aria-pressed={operation() === "tts" ? "true" : "false"}
                onClick={() => switchOperation("tts")}
                class={cn(
                  "h-6 rounded-[6px] px-2.5 font-mono text-[11px] transition-colors",
                  operation() === "tts"
                    ? "studio-card border border-[var(--dial-border-subtle)] font-semibold text-[var(--dial-text-root)]"
                    : "text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
                )}
              >
                TTS
              </button>
              <button
                type="button"
                aria-pressed={operation() === "asr" ? "true" : "false"}
                onClick={() => switchOperation("asr")}
                class={cn(
                  "h-6 rounded-[6px] px-2.5 font-mono text-[11px] transition-colors",
                  operation() === "asr"
                    ? "studio-card border border-[var(--dial-border-subtle)] font-semibold text-[var(--dial-text-root)]"
                    : "text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
                )}
              >
                ASR
              </button>
            </div>

            <Show when={props.manifest.category === "compat" && presetsForOp().length > 0}>
              <div class="flex flex-wrap items-center gap-1.5">
                <For each={presetsForOp()}>
                  {(preset) => (
                    <Button
                      size="sm"
                      variant="quiet"
                      class="h-6 px-2 text-[11px]"
                      onClick={() => applyPreset(preset)}
                    >
                      {preset.label}
                    </Button>
                  )}
                </For>
              </div>
            </Show>
          </div>
        </Show>

        {/* Basic Identity (2x2 Grid) */}
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <FormField label="模型 ID" required>
            <Input
              mono
              aria-label="供应商原始模型 ID"
              disabled={isEditing()}
              value={modelId()}
              placeholder={operation() === "tts" ? "cosyvoice-v3-custom" : "whisper-1"}
              onInput={(e) => setModelId(e.currentTarget.value)}
            />
          </FormField>
          <FormField label="显示名称">
            <Input
              aria-label="模型显示名称"
              value={displayName()}
              placeholder={modelId() || "显示名称"}
              onInput={(e) => setDisplayName(e.currentTarget.value)}
            />
          </FormField>
          <FormField label="对外 ID">
            <Input
              mono
              value={publicId()}
              placeholder={`${props.providerId}/${modelId().trim() || "model-id"}`}
              onInput={(e) => setPublicId(e.currentTarget.value)}
            />
          </FormField>
          <Show
            when={operation() === "tts"}
            fallback={
              <FormField label="说明">
                <Input
                  value={description()}
                  placeholder="可选"
                  onInput={(e) => setDescription(e.currentTarget.value)}
                />
              </FormField>
            }
          >
            <FormField label="默认音色">
              <Input
                mono
                value={defaultVoice()}
                placeholder="voice_id"
                onInput={(e) => setDefaultVoice(e.currentTarget.value)}
              />
            </FormField>
          </Show>
        </div>

        {/* Modes & Audio */}
        <div class="space-y-3 border-t border-[var(--dial-border-subtle)] pt-4">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="text-xs font-medium text-[var(--dial-text-secondary)]">调用模式</span>
            <div class="flex flex-wrap items-center gap-1.5">
              <For each={availableModes()}>
                {(m) => {
                  const active = () => modes().includes(m);
                  return (
                    <button
                      type="button"
                      aria-pressed={active() ? "true" : "false"}
                      class={chipClass(active())}
                      onClick={() =>
                        setModes((prev) =>
                          prev.includes(m) ? prev.filter((x) => x !== m) : [...prev, m],
                        )
                      }
                    >
                      {m}
                    </button>
                  );
                }}
              </For>
            </div>
          </div>

          <div class="space-y-2">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-medium text-[var(--dial-text-secondary)]">音频格式</span>
              <label class="inline-flex cursor-pointer items-center gap-2 text-[11px] text-[var(--dial-text-tertiary)]">
                <span>不限格式</span>
                <Switch
                  aria-label="不限格式"
                  checked={unrestrictedFormats()}
                  onCheckedChange={(checked) => {
                    setUnrestrictedFormats(checked);
                    if (!checked && formats().length === 0) {
                      setFormats(formatChoices().slice(0, 4));
                    }
                  }}
                />
              </label>
            </div>
            <Show when={!unrestrictedFormats()}>
              <div class="flex flex-wrap items-center gap-1.5">
                <For each={formatChoices()}>
                  {(fmt) => {
                    const active = () => formats().includes(fmt);
                    return (
                      <button
                        type="button"
                        aria-pressed={active() ? "true" : "false"}
                        class={chipClass(active())}
                        onClick={() =>
                          setFormats((prev) =>
                            prev.includes(fmt) ? prev.filter((x) => x !== fmt) : [...prev, fmt],
                          )
                        }
                      >
                        {fmt}
                      </button>
                    );
                  }}
                </For>
              </div>
            </Show>
          </div>

          <div class="grid grid-cols-2 gap-3">
            <FormField label="默认格式">
              <Select
                value={defaultFormat()}
                onChange={(e) => setDefaultFormat(e.currentTarget.value)}
              >
                <For
                  each={
                    unrestrictedFormats()
                      ? formatChoices()
                      : formats().length > 0
                        ? formats()
                        : formatChoices()
                  }
                >
                  {(f) => <option value={f}>{f}</option>}
                </For>
              </Select>
            </FormField>
            <FormField label="默认采样率 (Hz)">
              <Input
                mono
                type="number"
                value={defaultSampleRate()}
                placeholder={operation() === "tts" ? "24000" : "16000"}
                onInput={(e) => setDefaultSampleRate(e.currentTarget.value)}
              />
            </FormField>
          </div>

          <div class="space-y-2">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-medium text-[var(--dial-text-secondary)]">采样率限制</span>
              <label class="inline-flex cursor-pointer items-center gap-2 text-[11px] text-[var(--dial-text-tertiary)]">
                <span>不限采样率</span>
                <Switch
                  aria-label="不限采样率"
                  checked={unrestrictedRates()}
                  onCheckedChange={(checked) => {
                    setUnrestrictedRates(checked);
                    if (!checked && sampleRates().length === 0) {
                      setSampleRates([operation() === "tts" ? 24000 : 16000]);
                    }
                  }}
                />
              </label>
            </div>
            <Show when={!unrestrictedRates()}>
              <div class="flex flex-wrap items-center gap-1.5">
                <For each={[...COMMON_SAMPLE_RATES]}>
                  {(sr) => {
                    const active = () => sampleRates().includes(sr);
                    return (
                      <button
                        type="button"
                        aria-pressed={active() ? "true" : "false"}
                        class={chipClass(active())}
                        onClick={() =>
                          setSampleRates((prev) =>
                            prev.includes(sr) ? prev.filter((x) => x !== sr) : [...prev, sr],
                          )
                        }
                      >
                        {sr}
                      </button>
                    );
                  }}
                </For>
              </div>
            </Show>
          </div>
        </div>

        {/* Standard Params */}
        <div class="space-y-2.5 border-t border-[var(--dial-border-subtle)] pt-4">
          <div class="text-xs font-medium text-[var(--dial-text-secondary)]">标准参数</div>

          <Show
            when={operation() === "tts"}
            fallback={
              <div class="space-y-2">
                <div class="grid grid-cols-2 gap-2">
                  <DialSwitch
                    label="识别语言"
                    checked={asrLangOn()}
                    onCheckedChange={setAsrLangOn}
                  />
                  <DialSwitch
                    label="提示词"
                    checked={asrPromptOn()}
                    onCheckedChange={setAsrPromptOn}
                  />
                </div>
                <DialSwitch
                  label="时间戳粒度"
                  checked={asrTimestampsOn()}
                  onCheckedChange={setAsrTimestampsOn}
                />
                <Show when={asrTimestampsOn()}>
                  <div class="flex items-center gap-1.5 pl-1">
                    <For each={["segment", "word"]}>
                      {(g) => {
                        const active = () => asrTimestampGranularities().includes(g);
                        return (
                          <button
                            type="button"
                            aria-pressed={active() ? "true" : "false"}
                            class={chipClass(active())}
                            onClick={() =>
                              setAsrTimestampGranularities((prev) =>
                                prev.includes(g) ? prev.filter((x) => x !== g) : [...prev, g],
                              )
                            }
                          >
                            {g}
                          </button>
                        );
                      }}
                    </For>
                  </div>
                </Show>
                <DialSwitch
                  label="说话人分离"
                  checked={asrDiarizeOn()}
                  onCheckedChange={setAsrDiarizeOn}
                />
              </div>
            }
          >
            <div class="space-y-2">
              <DialSwitch
                label="语速 · speed"
                checked={ttsSpeedOn()}
                onCheckedChange={setTtsSpeedOn}
              />
              <Show when={ttsSpeedOn()}>
                <div class="grid grid-cols-3 gap-2">
                  <div class="flex h-8 items-center justify-between rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2.5">
                    <span class="text-[11px] text-[var(--dial-text-tertiary)]">最小</span>
                    <input
                      aria-label="最小语速"
                      value={ttsSpeedMin()}
                      onInput={(e) => setTtsSpeedMin(e.currentTarget.value)}
                      class="w-14 bg-transparent text-right font-mono text-xs text-[var(--dial-text-root)] outline-none"
                    />
                  </div>
                  <div class="flex h-8 items-center justify-between rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2.5">
                    <span class="text-[11px] text-[var(--dial-text-tertiary)]">最大</span>
                    <input
                      aria-label="最大语速"
                      value={ttsSpeedMax()}
                      onInput={(e) => setTtsSpeedMax(e.currentTarget.value)}
                      class="w-14 bg-transparent text-right font-mono text-xs text-[var(--dial-text-root)] outline-none"
                    />
                  </div>
                  <div class="flex h-8 items-center justify-between rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2.5">
                    <span class="text-[11px] text-[var(--dial-text-tertiary)]">默认</span>
                    <input
                      aria-label="默认语速"
                      value={ttsSpeedDef()}
                      onInput={(e) => setTtsSpeedDef(e.currentTarget.value)}
                      class="w-14 bg-transparent text-right font-mono text-xs text-[var(--dial-text-root)] outline-none"
                    />
                  </div>
                </div>
              </Show>
              <div class="grid grid-cols-2 gap-2">
                <DialSwitch
                  label="风格指令"
                  checked={ttsInstructionsOn()}
                  onCheckedChange={setTtsInstructionsOn}
                />
                <DialSwitch
                  label="目标语言"
                  checked={ttsLanguageOn()}
                  onCheckedChange={setTtsLanguageOn}
                />
              </div>
            </div>
          </Show>
        </div>

        {/* Voice Capabilities & Policy (TTS) */}
        <Show when={operation() === "tts"}>
          <div class="space-y-2.5 border-t border-[var(--dial-border-subtle)] pt-4">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-medium text-[var(--dial-text-secondary)]">
                音色能力与策略
              </span>
              <Show when={!isEditing() && (vcPreset() || vcClone() === "asset" || vcDesign() === "asset")}>
                <div class="inline-flex items-center gap-0.5 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] p-0.5">
                  <button
                    type="button"
                    aria-pressed={voicePolicy() === "all" ? "true" : "false"}
                    onClick={() => setVoicePolicy("all")}
                    class={cn(
                      "h-[22px] rounded-[5px] px-2 text-[11px] transition-colors",
                      voicePolicy() === "all"
                        ? "studio-card border border-[var(--dial-border-subtle)] font-semibold text-[var(--dial-text-root)]"
                        : "text-[var(--dial-text-secondary)]",
                    )}
                  >
                    全部音色
                  </button>
                  <button
                    type="button"
                    aria-pressed={voicePolicy() === "selected" ? "true" : "false"}
                    onClick={() => setVoicePolicy("selected")}
                    class={cn(
                      "h-[22px] rounded-[5px] px-2 text-[11px] transition-colors",
                      voicePolicy() === "selected"
                        ? "studio-card border border-[var(--dial-border-subtle)] font-semibold text-[var(--dial-text-root)]"
                        : "text-[var(--dial-text-secondary)]",
                    )}
                  >
                    白名单
                  </button>
                </div>
              </Show>
            </div>

            <DialSwitch
              label="支持预设音色"
              checked={vcPreset()}
              onCheckedChange={setVcPreset}
            />

            <div class="grid grid-cols-2 gap-2.5">
              <FormField label="复刻">
                <Select
                  value={vcClone()}
                  onChange={(e) => setVcClone(e.currentTarget.value as "" | "asset" | "inline")}
                >
                  <option value="">不支持</option>
                  <option value="asset">持久音色</option>
                  <option value="inline">临时参考音频</option>
                </Select>
              </FormField>
              <FormField label="设计">
                <Select
                  value={vcDesign()}
                  onChange={(e) => setVcDesign(e.currentTarget.value as "" | "asset" | "inline")}
                >
                  <option value="">不支持</option>
                  <option value="asset">持久音色</option>
                  <option value="inline">临时音色描述</option>
                </Select>
              </FormField>
            </div>

            <Show when={!isEditing() && presetSampleVoices().length > 0}>
              <DialSwitch
                label={`导入预设音色 (${presetSampleVoices().length})`}
                checked={includePresetVoices()}
                onCheckedChange={setIncludePresetVoices}
              />
            </Show>
          </div>
        </Show>

        {/* Extra Params */}
        <div class="space-y-2.5 border-t border-[var(--dial-border-subtle)] pt-4">
          <DialSwitch
            label="透传未知私有参数"
            checked={allowUnknownExtra()}
            onCheckedChange={setAllowUnknownExtra}
          />

          <DialFolder
            title={`私有参数 Schema (${extraDrafts().length})`}
            defaultOpen={extraDrafts().length > 0}
          >
            <div class="space-y-2.5 pt-1">
              <For each={extraDrafts()}>
                {(row) => (
                  <div class="space-y-2 rounded-[var(--dial-radius)] border border-[var(--dial-border-subtle)] bg-[var(--dial-surface-subtle)] p-2.5">
                    <div class="flex items-start gap-2">
                      <div class="grid flex-1 grid-cols-1 gap-2 sm:grid-cols-3">
                        <Input
                          mono
                          value={row.key}
                          placeholder="key"
                          onInput={(e) => updateExtraDraft(row.uid, { key: e.currentTarget.value })}
                        />
                        <Input
                          value={row.label}
                          placeholder="名称"
                          onInput={(e) => updateExtraDraft(row.uid, { label: e.currentTarget.value })}
                        />
                        <Select
                          value={row.type}
                          onChange={(e) =>
                            updateExtraDraft(row.uid, {
                              type: e.currentTarget.value as ParamSpec["type"],
                            })
                          }
                        >
                          <option value="string">string</option>
                          <option value="number">number</option>
                          <option value="integer">integer</option>
                          <option value="boolean">boolean</option>
                          <option value="array">array</option>
                          <option value="json">json</option>
                        </Select>
                      </div>
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        aria-label="删除参数"
                        onClick={() =>
                          setExtraDrafts((prev) => prev.filter((x) => x.uid !== row.uid))
                        }
                      >
                        <TrashIcon size={13} class="text-[var(--dial-error)]" />
                      </Button>
                    </div>
                    <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
                      <Show
                        when={
                          row.type === "string" || row.type === "number" || row.type === "integer"
                        }
                      >
                        <Input
                          mono
                          value={row.enumText}
                          placeholder="枚举 (逗号分隔)"
                          onInput={(e) =>
                            updateExtraDraft(row.uid, { enumText: e.currentTarget.value })
                          }
                        />
                      </Show>
                      <Show when={row.type === "number" || row.type === "integer"}>
                        <Input
                          mono
                          value={row.minText}
                          placeholder="最小"
                          onInput={(e) =>
                            updateExtraDraft(row.uid, { minText: e.currentTarget.value })
                          }
                        />
                        <Input
                          mono
                          value={row.maxText}
                          placeholder="最大"
                          onInput={(e) =>
                            updateExtraDraft(row.uid, { maxText: e.currentTarget.value })
                          }
                        />
                      </Show>
                      <Show when={row.type !== "array" && row.type !== "json"}>
                        <Input
                          mono
                          value={row.defaultText}
                          placeholder="默认"
                          onInput={(e) =>
                            updateExtraDraft(row.uid, { defaultText: e.currentTarget.value })
                          }
                        />
                      </Show>
                    </div>
                  </div>
                )}
              </For>
              <Button
                size="sm"
                variant="quiet"
                onClick={() =>
                  setExtraDrafts((prev) => [
                    ...prev,
                    {
                      uid: draftUidSeq++,
                      key: "",
                      label: "",
                      type: "string",
                      enumText: "",
                      minText: "",
                      maxText: "",
                      defaultText: "",
                      description: "",
                    },
                  ])
                }
              >
                <PlusIcon size={12} />
                添加参数
              </Button>
            </div>
          </DialFolder>
        </div>
      </div>
    </Drawer>
  );
}
