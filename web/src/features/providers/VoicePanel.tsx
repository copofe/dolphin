import { For, Show, createEffect, createMemo, createSignal, onCleanup } from "solid-js";
import {
  AudioLinesIcon,
  Button,
  CheckIcon,
  ChevronDownIcon,
  ConfirmAction,
  Input,
  LoaderIcon,
  PauseIcon,
  PencilIcon,
  PlayIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  Select,
  SparklesIcon,
  Textarea,
  TrashIcon,
  XIcon,
  cn,
  toast,
} from "../../ui";
import {
  api,
  ApiError,
  type Account,
  type CustomVoice,
  type ModelView,
  type VoiceView,
} from "../../lib/api";
import { useAudioPreview } from "../../lib/audio/useAudioPreview";
import {
  isAssetCloneModel,
  isAssetDesignModel,
  isAssetVoiceModel,
} from "../../lib/voiceCapabilities";

export interface VoicePanelProps {
  providerId: string;
  providerEnabled: boolean;
  configured: boolean;
  canSyncVoices: boolean;
  model: ModelView;
  accounts?: Account[];
  onUpdated: () => Promise<void>;
  onClose?: () => void;
  onOpenCustomize?: () => void;
  onTryPlayground?: () => void;
}

const ROW_HEIGHT = 54;
const ROW_GAP = 6;
const ROW_STRIDE = ROW_HEIGHT + ROW_GAP;
const OVERSCAN = 6;
const DEFAULT_VIEWPORT_HEIGHT = 480;
const PICKER_LIMIT = 60;

interface IndexedVoice {
  voice: VoiceView;
  haystack: string;
  metaText: string;
}

function sameIdSet(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  const setB = new Set(b);
  for (const id of a) {
    if (!setB.has(id)) return false;
  }
  return true;
}

function formatLangGender(v: VoiceView): string {
  const parts: string[] = [];
  if (v.languages?.length) {
    const low = v.languages.map((l) => l.toLowerCase());
    const hasZh = low.some((l) => l.startsWith("zh"));
    const hasEn = low.some((l) => l.startsWith("en"));
    if (hasZh && hasEn) parts.push("中/英");
    else if (hasZh) parts.push("中文");
    else if (hasEn) parts.push("英文");
    else parts.push(v.languages.slice(0, 2).join("/"));
  }
  if (v.gender) {
    const g = v.gender.toLowerCase();
    if (g.includes("female") || g === "f" || g.includes("女")) parts.push("女");
    else if (g.includes("male") || g === "m" || g.includes("男")) parts.push("男");
    else if (g.includes("neutral") || g.includes("中性")) parts.push("中性");
    else parts.push(v.gender);
  }
  return parts.join(" · ");
}

// @elyx design/screens/providers.elyx#ProviderDetailVoicesOpenLight
export function VoicePanel(props: VoicePanelProps) {
  const [search, setSearch] = createSignal("");
  const [saving, setSaving] = createSignal(false);
  const [syncing, setSyncing] = createSignal(false);

  // Local draft state for whitelist selection & manual save
  const [policyDraft, setPolicyDraft] = createSignal<"all" | "selected">(props.model.voice_policy);
  const [enabledDraft, setEnabledDraft] = createSignal<string[]>([
    ...(props.model.enabled_voices || []),
  ]);
  const [defaultVoiceDraft, setDefaultVoiceDraft] = createSignal(props.model.default_voice || "");

  // Searchable default voice popover (avoids mounting 1,000+ <option> DOM nodes)
  const [defaultPickerOpen, setDefaultPickerOpen] = createSignal(false);
  const [defaultPickerSearch, setDefaultPickerSearch] = createSignal("");
  let defaultPickerWrapEl: HTMLDivElement | undefined;

  // Virtualized list scroll window
  const [scrollTop, setScrollTop] = createSignal(0);
  const [viewportHeight, setViewportHeight] = createSignal(DEFAULT_VIEWPORT_HEIGHT);
  let listScrollerEl: HTMLDivElement | undefined;
  let resizeObserver: ResizeObserver | undefined;
  let scrollRaf = 0;

  // Inline custom/batch voice registration forms
  const [showAdd, setShowAdd] = createSignal(false);
  const [editingVoiceId, setEditingVoiceId] = createSignal<string | null>(null);
  const [showBatch, setShowBatch] = createSignal(false);
  const [batchText, setBatchText] = createSignal("");
  const [newVoiceId, setNewVoiceId] = createSignal("");
  const [newVoiceName, setNewVoiceName] = createSignal("");
  const [newVoiceCategory, setNewVoiceCategory] = createSignal<"cloned" | "designed">("cloned");
  const [newVoiceLang, setNewVoiceLang] = createSignal("zh,en");
  const [newVoiceGender, setNewVoiceGender] = createSignal("");
  const [newVoicePreviewUrl, setNewVoicePreviewUrl] = createSignal("");
  const [newVoiceAccountId, setNewVoiceAccountId] = createSignal("");
  const [batchCategory, setBatchCategory] = createSignal<"cloned" | "designed">("cloned");

  // Sync draft state whenever active model or server-saved values update
  createEffect(
    () =>
      [
        props.model.model_id,
        props.model.voice_policy,
        props.model.default_voice || "",
        (props.model.enabled_voices || []).join("\0"),
      ] as const,
    ([, policy, defVoice]) => {
      setPolicyDraft(policy);
      setEnabledDraft([...(props.model.enabled_voices || [])]);
      setDefaultVoiceDraft(defVoice);
    },
  );

  // Reset search, scroll, and popovers when switching models
  createEffect(
    () => props.model.model_id,
    () => {
      setSearch("");
      setDefaultPickerOpen(false);
      setDefaultPickerSearch("");
      setShowAdd(false);
      setShowBatch(false);
      setEditingVoiceId(null);
      setScrollTop(0);
      if (listScrollerEl) listScrollerEl.scrollTop = 0;
    },
  );

  // Reset scroll to top when search query changes
  createEffect(
    () => search(),
    () => {
      setScrollTop(0);
      if (listScrollerEl) listScrollerEl.scrollTop = 0;
    },
  );

  // Close default voice popover on outside pointerdown or Escape
  createEffect(
    () => defaultPickerOpen(),
    (isOpen) => {
      if (!isOpen || typeof document === "undefined") return;
      const onPointerDown = (e: PointerEvent) => {
        if (!defaultPickerWrapEl?.contains(e.target as Node)) {
          setDefaultPickerOpen(false);
        }
      };
      const onKeyDown = (e: KeyboardEvent) => {
        if (e.key === "Escape") {
          e.stopPropagation();
          setDefaultPickerOpen(false);
        }
      };
      document.addEventListener("pointerdown", onPointerDown);
      document.addEventListener("keydown", onKeyDown);
      return () => {
        document.removeEventListener("pointerdown", onPointerDown);
        document.removeEventListener("keydown", onKeyDown);
      };
    },
  );

  onCleanup(() => {
    if (scrollRaf) window.cancelAnimationFrame(scrollRaf);
    resizeObserver?.disconnect();
    resizeObserver = undefined;
  });

  function bindScroller(el: HTMLDivElement) {
    listScrollerEl = el;
    resizeObserver?.disconnect();
    const measure = () => {
      const h = el.clientHeight;
      if (h > 0) setViewportHeight(h);
    };
    measure();
    if (typeof ResizeObserver !== "undefined") {
      resizeObserver = new ResizeObserver(measure);
      resizeObserver.observe(el);
    }
  }

  function handleListScroll(e: Event) {
    const target = e.currentTarget as HTMLDivElement;
    if (scrollRaf) return;
    scrollRaf = window.requestAnimationFrame(() => {
      scrollRaf = 0;
      setScrollTop(target.scrollTop);
    });
  }

  const supportsClone = () => isAssetCloneModel(props.model.voice_capabilities);
  const supportsDesign = () => isAssetDesignModel(props.model.voice_capabilities);
  const supportsCustomize = () => isAssetVoiceModel(props.model.voice_capabilities);
  const hasMultiAccounts = () => (props.accounts?.length ?? 0) > 1;
  const defaultCustomizeCategory = (): "cloned" | "designed" =>
    !supportsClone() && supportsDesign() ? "designed" : "cloned";

  const preview = useAudioPreview({
    onError: () => toast.error("无法播放该试听音频"),
  });

  const voices = () => props.model.voices || [];

  // Pre-compute search index & display meta once per model voice list
  const indexedVoices = createMemo<IndexedVoice[]>(() =>
    voices().map((v) => {
      const lg = formatLangGender(v);
      return {
        voice: v,
        metaText: lg ? `${v.id} · ${lg}` : v.id,
        haystack: [
          v.id,
          v.name,
          ...(v.tags || []),
          ...(v.languages || []),
        ]
          .join(" ")
          .toLowerCase(),
      };
    }),
  );

  const voiceById = createMemo(() => {
    const map = new Map<string, VoiceView>();
    for (const v of voices()) map.set(v.id, v);
    return map;
  });

  const customIds = createMemo(() => new Set((props.model.custom_voices || []).map((v) => v.id)));
  const savedEnabledSet = createMemo(() => new Set(props.model.enabled_voices || []));
  const draftEnabledSet = createMemo(() => new Set(enabledDraft()));

  const filtered = createMemo<IndexedVoice[]>(() => {
    const q = search().trim().toLowerCase();
    const list = indexedVoices();
    if (!q) return list;
    return list.filter((item) => item.haystack.includes(q));
  });

  // Virtualized slice: mounts only ~16-22 DOM rows even for 1,000+ voices
  const virtualWindow = createMemo(() => {
    const list = filtered();
    const total = list.length;
    if (total === 0) {
      return { items: [] as IndexedVoice[], topPad: 0, bottomPad: 0 };
    }
    const startIdx = Math.max(0, Math.floor(scrollTop() / ROW_STRIDE) - OVERSCAN);
    const visibleCount = Math.ceil(viewportHeight() / ROW_STRIDE) + OVERSCAN * 2;
    const endIdx = Math.min(total, startIdx + visibleCount);
    return {
      items: list.slice(startIdx, endIdx),
      topPad: startIdx * ROW_STRIDE,
      bottomPad: Math.max(0, (total - endIdx) * ROW_STRIDE),
    };
  });

  // Filtered choices for default voice popover (capped for instant open)
  const pickerVoices = createMemo(() => {
    const q = defaultPickerSearch().trim().toLowerCase();
    const list = indexedVoices();
    const matches = q ? list.filter((item) => item.haystack.includes(q)) : list;
    return {
      items: matches.slice(0, PICKER_LIMIT),
      total: matches.length,
    };
  });

  const selectedDefaultVoice = createMemo(() => {
    const id = defaultVoiceDraft().trim();
    if (!id) return null;
    return voiceById().get(id) ?? null;
  });

  const allVisibleSelected = createMemo(() => {
    const list = filtered();
    if (list.length === 0) return false;
    const set = draftEnabledSet();
    if (set.size < list.length) return false;
    for (let i = 0; i < list.length; i++) {
      if (!set.has(list[i].voice.id)) return false;
    }
    return true;
  });

  const isDirty = createMemo(() => {
    if (policyDraft() !== props.model.voice_policy) return true;
    if (defaultVoiceDraft().trim() !== (props.model.default_voice || "")) return true;
    if (policyDraft() === "selected") {
      return !sameIdSet(enabledDraft(), props.model.enabled_voices || []);
    }
    return false;
  });

  const badgeCountText = createMemo(() => {
    const total = voices().length;
    if (policyDraft() === "selected") {
      return total > 0 ? `${enabledDraft().length} / ${total}` : `${enabledDraft().length}`;
    }
    return `${total} 音色`;
  });

  async function patchModel(patch: {
    voice_policy?: "selected" | "all";
    default_voice?: string;
    enabled_voices?: string[];
    custom_voices?: CustomVoice[];
  }): Promise<boolean> {
    if (!props.configured) {
      toast.error("请先配置可用账号");
      return false;
    }
    setSaving(true);
    try {
      await api.upsertModel(props.providerId, {
        model_id: props.model.model_id,
        operation: props.model.operation,
        display_name: props.model.display_name,
        enabled: props.model.enabled,
        voice_policy: patch.voice_policy ?? props.model.voice_policy,
        default_voice: patch.default_voice ?? props.model.default_voice,
        enabled_voices: patch.enabled_voices ?? props.model.enabled_voices ?? [],
        custom_voices: patch.custom_voices ?? props.model.custom_voices ?? [],
      });
      await props.onUpdated();
      return true;
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "更新音色配置失败");
      return false;
    } finally {
      setSaving(false);
    }
  }

  function handlePolicyChange(next: "all" | "selected") {
    if (next === policyDraft()) return;
    setPolicyDraft(next);
    if (next === "selected" && enabledDraft().length === 0) {
      const def = defaultVoiceDraft().trim();
      if (def) setEnabledDraft([def]);
    }
  }

  function toggleVoiceDraft(voiceId: string, checked: boolean) {
    const next = new Set(enabledDraft());
    if (checked) next.add(voiceId);
    else next.delete(voiceId);
    const list = Array.from(next);
    setEnabledDraft(list);
    if (!defaultVoiceDraft() && checked) {
      setDefaultVoiceDraft(voiceId);
    } else if (defaultVoiceDraft() === voiceId && !checked) {
      setDefaultVoiceDraft(list[0] || "");
    }
  }

  function toggleSelectAllVisible() {
    const list = filtered();
    if (list.length === 0) return;
    const next = new Set(enabledDraft());
    if (allVisibleSelected()) {
      for (let i = 0; i < list.length; i++) next.delete(list[i].voice.id);
    } else {
      for (let i = 0; i < list.length; i++) next.add(list[i].voice.id);
    }
    const arr = Array.from(next);
    setEnabledDraft(arr);
    if (!arr.includes(defaultVoiceDraft())) {
      setDefaultVoiceDraft(arr[0] || "");
    }
  }

  function resetDraft() {
    setPolicyDraft(props.model.voice_policy);
    setEnabledDraft([...(props.model.enabled_voices || [])]);
    setDefaultVoiceDraft(props.model.default_voice || "");
  }

  async function saveVoiceConfig() {
    const policy = policyDraft();
    const list = enabledDraft();
    const def = defaultVoiceDraft().trim();
    const resolvedDefault =
      policy === "selected"
        ? def && (list.length === 0 || list.includes(def))
          ? def
          : list[0] || ""
        : def;
    const ok = await patchModel({
      voice_policy: policy,
      enabled_voices: policy === "selected" ? list : props.model.enabled_voices || [],
      default_voice: resolvedDefault,
    });
    if (ok) {
      toast.success(
        policy === "selected" ? `已保存音色白名单（${list.length} 个）` : "已保存音色配置",
      );
    }
  }

  function handleDefaultVoiceChange(nextDefault: string) {
    setDefaultVoiceDraft(nextDefault);
    setDefaultPickerOpen(false);
    if (policyDraft() === "selected" && nextDefault && !draftEnabledSet().has(nextDefault)) {
      setEnabledDraft([...enabledDraft(), nextDefault]);
    }
  }

  function openAddCustomVoice() {
    setEditingVoiceId(null);
    setNewVoiceId("");
    setNewVoiceName("");
    setNewVoiceCategory(defaultCustomizeCategory());
    setNewVoiceLang("zh,en");
    setNewVoiceGender("");
    setNewVoicePreviewUrl("");
    setNewVoiceAccountId("");
    setShowBatch(false);
    setShowAdd(true);
  }

  function openEditCustomVoice(voiceId: string) {
    const existing = (props.model.custom_voices || []).find((c) => c.id === voiceId);
    if (!existing) return;
    setEditingVoiceId(existing.id);
    setNewVoiceId(existing.id);
    setNewVoiceName(existing.name || "");
    setNewVoiceCategory(
      existing.category === "designed"
        ? "designed"
        : existing.category === "cloned"
          ? "cloned"
          : defaultCustomizeCategory(),
    );
    setNewVoiceLang((existing.languages || ["zh"]).join(","));
    setNewVoiceGender(existing.gender || "");
    setNewVoicePreviewUrl(existing.preview_url || "");
    setNewVoiceAccountId(existing.account_id || "");
    setShowBatch(false);
    setShowAdd(true);
  }

  function closeCustomVoiceForm() {
    setShowAdd(false);
    setEditingVoiceId(null);
  }

  async function saveCustomVoice() {
    const id = newVoiceId().trim();
    if (!id) {
      toast.error("请输入音色 ID");
      return;
    }
    const name = newVoiceName().trim() || id;
    const langs = newVoiceLang()
      .split(/[,，\s]+/)
      .map((s) => s.trim())
      .filter(Boolean);
    const previewUrl = newVoicePreviewUrl().trim();
    if (previewUrl && !/^https?:\/\//i.test(previewUrl)) {
      toast.error("试听链接需以 http:// 或 https:// 开头");
      return;
    }
    const editingId = editingVoiceId();
    const category = supportsCustomize() ? newVoiceCategory() : "system";
    const tags =
      category === "cloned" ? ["复刻音色"] : category === "designed" ? ["设计音色"] : undefined;
    const record: CustomVoice = {
      id,
      name,
      ...(newVoiceAccountId() ? { account_id: newVoiceAccountId() } : {}),
      ...(newVoiceGender() ? { gender: newVoiceGender() } : {}),
      languages: langs.length ? langs : ["zh"],
      category,
      ...(tags ? { tags } : {}),
      ...(previewUrl ? { preview_url: previewUrl } : {}),
    };

    const currentList = props.model.custom_voices || [];
    let nextCustom: CustomVoice[];
    if (editingId) {
      let replaced = false;
      nextCustom = currentList
        .filter((c) => c.id === editingId || c.id !== id)
        .map((c) => {
          if (c.id === editingId) {
            replaced = true;
            return record;
          }
          return c;
        });
      if (!replaced) nextCustom = [...nextCustom, record];
    } else {
      nextCustom = [...currentList.filter((c) => c.id !== id), record];
    }

    const baseEnabled = (props.model.enabled_voices || []).map((vid) =>
      editingId && vid === editingId ? id : vid,
    );
    const nextEnabled = Array.from(new Set([...baseEnabled, id]));
    const nextDefault =
      editingId && props.model.default_voice === editingId
        ? id
        : props.model.default_voice || id;

    if (
      await patchModel({
        custom_voices: nextCustom,
        enabled_voices: nextEnabled,
        default_voice: nextDefault,
      })
    ) {
      closeCustomVoiceForm();
      toast.success(editingId ? `已更新音色 ${name}` : `已登记音色 ${name}`);
    }
  }

  async function removeCustomVoice(voiceId: string) {
    const nextCustom = (props.model.custom_voices || []).filter((c) => c.id !== voiceId);
    const nextEnabled = (props.model.enabled_voices || []).filter((id) => id !== voiceId);
    if (
      await patchModel({
        custom_voices: nextCustom,
        enabled_voices: nextEnabled,
        default_voice:
          props.model.default_voice === voiceId ? nextEnabled[0] || "" : props.model.default_voice,
      })
    ) {
      toast.success(`已移除音色 ${voiceId}`);
    }
  }

  async function removeManagedVoice(voiceId: string) {
    setSaving(true);
    try {
      await api.playgroundDeleteVoice(props.model.public_id, voiceId);
      await props.onUpdated();
      toast.success(`已删除托管音色 ${voiceId}`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "删除托管音色失败");
    } finally {
      setSaving(false);
    }
  }

  async function refreshManagedVoiceStatus(voiceId: string) {
    setSaving(true);
    try {
      const updated = await api.playgroundVoiceStatus(props.model.public_id, voiceId, true);
      await props.onUpdated();
      toast.info(`${voiceId}：${updated.status}`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "查询状态失败");
    } finally {
      setSaving(false);
    }
  }

  async function batchAddCustomVoices() {
    const lines = batchText()
      .split(/\r?\n/)
      .map((l) => l.trim())
      .filter(Boolean);
    if (lines.length === 0) {
      toast.error("每行输入一个 voice_id（可选逗号分隔名称）");
      return;
    }
    const byId = new Map<string, CustomVoice>(
      (props.model.custom_voices || []).map((c) => [c.id, c]),
    );
    const addedIds: string[] = [];
    const category = supportsCustomize() ? batchCategory() : "system";
    const tags =
      category === "cloned" ? ["复刻音色"] : category === "designed" ? ["设计音色"] : undefined;
    for (const line of lines) {
      const [rawId, ...rest] = line.split(/[,，\t]+/);
      const id = rawId.trim();
      if (!id) continue;
      const name = rest.join(" ").trim() || id;
      byId.set(id, {
        id,
        name,
        languages: ["zh", "en"],
        category,
        ...(tags ? { tags } : {}),
      });
      addedIds.push(id);
    }
    if (addedIds.length === 0) return;
    const nextEnabled = Array.from(new Set([...(props.model.enabled_voices || []), ...addedIds]));
    if (
      await patchModel({
        custom_voices: Array.from(byId.values()),
        enabled_voices: nextEnabled,
        default_voice: props.model.default_voice || addedIds[0],
      })
    ) {
      setBatchText("");
      setShowBatch(false);
      toast.success(`已登记 ${addedIds.length} 个音色`);
    }
  }

  async function syncFromUpstream() {
    setSyncing(true);
    try {
      const res = await api.syncVoices(props.providerId, props.model.model_id);
      await props.onUpdated();
      if (res.supported === false) {
        toast.info(res.message || "上游不支持音色探测");
      } else if (res.discovered === 0) {
        toast.info("未发现新增上游音色");
      } else {
        toast.success(`已同步 ${res.discovered} 个上游音色`);
      }
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "同步音色失败");
    } finally {
      setSyncing(false);
    }
  }

  async function audition(voice: VoiceView) {
    const url = (voice.preview_url || "").trim();
    if (!url) return;
    await preview.toggle(`${props.model.public_id}::${voice.id}`, url);
  }

  return (
    <div class="flex h-full min-h-0 flex-col">
      {/* Pinned Top Controls (never scroll away when browsing 1,000+ voices) */}
      <div class="shrink-0 space-y-3 px-4 pt-4 pb-3">
        {/* Model Header + Optional Inline Collapse Button */}
        <div class="flex items-start justify-between gap-2">
          <div class="min-w-0 flex-1 space-y-0.5">
            <div class="flex items-center gap-2">
              <h2 class="truncate text-[13px] font-semibold text-[var(--dial-text-root)]">
                {props.model.display_name}
              </h2>
              <span
                class={cn(
                  "inline-flex h-[18px] shrink-0 items-center rounded-[4px] px-1.5 font-mono text-[10px] font-medium tabular-nums",
                  policyDraft() === "selected"
                    ? "bg-[var(--dial-accent-bg)] text-[var(--dial-accent)]"
                    : "bg-[var(--dial-success-bg)] text-[var(--dial-success)]",
                )}
              >
                {badgeCountText()}
              </span>
            </div>
            <div class="truncate font-mono text-[10px] text-[var(--dial-text-tertiary)]">
              {props.model.public_id}
            </div>
          </div>

          <Show when={props.onClose}>
            <button
              type="button"
              aria-label="收起音色列表"
              title="收起音色列表"
              onClick={() => props.onClose?.()}
              class="dial-press-icon inline-flex size-6 shrink-0 items-center justify-center rounded-[6px] bg-[var(--dial-surface)] text-[var(--dial-text-secondary)] transition-colors hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)]"
            >
              <XIcon size={12} />
            </button>
          </Show>
        </div>

        {/* Voice Policy Segmented Switch */}
        <div
          role="group"
          aria-label="音色策略"
          class="grid grid-cols-2 gap-0.5 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] p-[3px]"
        >
          <button
            type="button"
            disabled={!props.configured || saving()}
            aria-pressed={policyDraft() === "all" ? "true" : "false"}
            onClick={() => handlePolicyChange("all")}
            class={cn(
              "h-7 rounded-[6px] text-xs transition-colors disabled:opacity-45",
              policyDraft() === "all"
                ? "studio-card border border-[var(--dial-border-subtle)] font-semibold text-[var(--dial-text-root)]"
                : "font-medium text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
            )}
          >
            全部音色
          </button>
          <button
            type="button"
            disabled={!props.configured || saving()}
            aria-pressed={policyDraft() === "selected" ? "true" : "false"}
            onClick={() => handlePolicyChange("selected")}
            class={cn(
              "h-7 rounded-[6px] text-xs transition-colors disabled:opacity-45",
              policyDraft() === "selected"
                ? "studio-card border border-[var(--dial-border-subtle)] font-semibold text-[var(--dial-text-root)]"
                : "font-medium text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
            )}
          >
            白名单
          </button>
        </div>

        {/* Default Voice Studio Picker */}
        <div ref={defaultPickerWrapEl} class="relative space-y-1.5">
          <div class="text-xs font-medium text-[var(--dial-text-secondary)]">默认音色</div>
          <Show
            when={voices().length > 0}
            fallback={
              <Input
                aria-label="默认音色"
                mono
                class="h-9 text-xs"
                disabled={!props.configured || saving()}
                value={defaultVoiceDraft()}
                placeholder="voice_id"
                onInput={(e) => setDefaultVoiceDraft(e.currentTarget.value)}
              />
            }
          >
            <button
              type="button"
              aria-label="默认音色"
              aria-expanded={defaultPickerOpen() ? "true" : "false"}
              disabled={!props.configured || saving()}
              onClick={() => {
                setDefaultPickerOpen((v) => !v);
                setDefaultPickerSearch("");
              }}
              class="studio-card flex h-9 w-full items-center justify-between gap-2 rounded-[var(--dial-radius)] border border-[var(--dial-border-subtle)] px-2.5 text-left transition-colors hover:border-[var(--dial-border-hover)] disabled:opacity-45"
            >
              <div class="flex min-w-0 flex-1 items-baseline gap-1.5">
                <Show
                  when={defaultVoiceDraft().trim()}
                  fallback={<span class="text-xs text-[var(--dial-text-tertiary)]">未指定</span>}
                >
                  <span class="truncate text-xs font-medium text-[var(--dial-text-root)]">
                    {selectedDefaultVoice()?.name || defaultVoiceDraft()}
                  </span>
                  <Show when={selectedDefaultVoice()}>
                    <span class="truncate font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                      {defaultVoiceDraft()}
                    </span>
                  </Show>
                </Show>
              </div>
              <ChevronDownIcon size={12} class="shrink-0 text-[var(--dial-text-tertiary)]" />
            </button>

            <Show when={defaultPickerOpen()}>
              <div class="absolute top-full right-0 left-0 z-30 mt-1 flex max-h-64 flex-col rounded-[var(--dial-radius)] border border-[var(--dial-border)] bg-[var(--dial-bg-dropdown)] p-1.5 shadow-[var(--dial-shadow-md)]">
                <Show when={voices().length > 8}>
                  <div class="mb-1.5">
                    <Input
                      class="h-7 text-xs"
                      placeholder="筛选默认音色"
                      value={defaultPickerSearch()}
                      onInput={(e) => setDefaultPickerSearch(e.currentTarget.value)}
                    />
                  </div>
                </Show>
                <div class="studio-scroller min-h-0 flex-1 overflow-y-auto">
                  <button
                    type="button"
                    onClick={() => handleDefaultVoiceChange("")}
                    class={cn(
                      "flex w-full items-center justify-between rounded-[6px] px-2 py-1.5 text-left text-xs transition-colors",
                      !defaultVoiceDraft()
                        ? "bg-[var(--dial-accent-bg)] font-medium text-[var(--dial-accent)]"
                        : "text-[var(--dial-text-tertiary)] hover:bg-[var(--dial-surface)]",
                    )}
                  >
                    <span>未指定</span>
                    <Show when={!defaultVoiceDraft()}>
                      <CheckIcon size={12} />
                    </Show>
                  </button>
                  <For each={pickerVoices().items}>
                    {(item) => {
                      const active = () => defaultVoiceDraft() === item.voice.id;
                      return (
                        <button
                          type="button"
                          onClick={() => handleDefaultVoiceChange(item.voice.id)}
                          class={cn(
                            "flex w-full items-center justify-between gap-2 rounded-[6px] px-2 py-1.5 text-left transition-colors",
                            active()
                              ? "bg-[var(--dial-accent-bg)]"
                              : "hover:bg-[var(--dial-surface)]",
                          )}
                        >
                          <div class="min-w-0 flex-1">
                            <div class="truncate text-xs font-medium text-[var(--dial-text-root)]">
                              {item.voice.name}
                            </div>
                            <div class="truncate font-mono text-[10px] text-[var(--dial-text-tertiary)]">
                              {item.voice.id}
                            </div>
                          </div>
                          <Show when={active()}>
                            <CheckIcon size={12} class="shrink-0 text-[var(--dial-accent)]" />
                          </Show>
                        </button>
                      );
                    }}
                  </For>
                  <Show when={pickerVoices().total > PICKER_LIMIT}>
                    <div class="px-2 py-1.5 text-center font-mono text-[10px] text-[var(--dial-text-tertiary)]">
                      {PICKER_LIMIT} / {pickerVoices().total}
                    </div>
                  </Show>
                </div>
              </div>
            </Show>
          </Show>
        </div>

        {/* Voice Search & Tools Row */}
        <div class="flex items-center gap-1.5">
          <div class="relative flex h-7 min-w-0 flex-1 items-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2.5 focus-within:bg-[var(--dial-surface-hover)]">
            <SearchIcon size={12} class="mr-1.5 shrink-0 text-[var(--dial-text-tertiary)]" />
            <input
              type="search"
              aria-label="搜索音色"
              value={search()}
              onInput={(e) => setSearch(e.currentTarget.value)}
              placeholder="搜索音色"
              class="w-full min-w-0 bg-transparent text-[11px] text-[var(--dial-text-root)] placeholder:text-[var(--dial-text-tertiary)] outline-none"
            />
          </div>

          <Show when={policyDraft() === "selected" && filtered().length > 0 && props.configured}>
            <button
              type="button"
              onClick={toggleSelectAllVisible}
              class={cn(
                "inline-flex h-7 shrink-0 items-center rounded-[var(--dial-radius)] px-2.5 text-[11px] font-medium transition-colors",
                allVisibleSelected()
                  ? "bg-[var(--dial-accent-bg)] text-[var(--dial-accent)] hover:opacity-85"
                  : "bg-[var(--dial-surface)] text-[var(--dial-text-secondary)] hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)]",
              )}
            >
              {allVisibleSelected() ? "取消全选" : "全选"}
            </button>
          </Show>

          <Show when={props.configured}>
            <button
              type="button"
              onClick={() => {
                if (showAdd() && !editingVoiceId()) closeCustomVoiceForm();
                else openAddCustomVoice();
              }}
              class={cn(
                "inline-flex h-7 shrink-0 items-center gap-0.5 rounded-[var(--dial-radius)] px-2 text-[11px] font-medium transition-colors",
                showAdd()
                  ? "bg-[var(--dial-accent-bg)] text-[var(--dial-accent)]"
                  : "bg-[var(--dial-surface)] text-[var(--dial-text-root)] hover:bg-[var(--dial-surface-hover)]",
              )}
            >
              <PlusIcon size={11} />
              登记
            </button>
          </Show>

          <Show
            when={
              policyDraft() === "all" &&
              props.onOpenCustomize &&
              props.configured &&
              supportsCustomize()
            }
          >
            <button
              type="button"
              onClick={() => props.onOpenCustomize?.()}
              class="inline-flex h-7 shrink-0 items-center gap-1 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2 text-[11px] font-medium text-[var(--dial-text-root)] transition-colors hover:bg-[var(--dial-surface-hover)]"
            >
              <SparklesIcon size={11} class="text-[var(--dial-accent)]" />
              新建音色
            </button>
          </Show>

          <Show when={props.canSyncVoices && props.configured}>
            <button
              type="button"
              aria-label="同步上游音色"
              title="同步上游音色"
              disabled={syncing()}
              onClick={() => void syncFromUpstream()}
              class="inline-flex size-7 shrink-0 items-center justify-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] text-[var(--dial-text-secondary)] transition-colors hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)] disabled:opacity-45"
            >
              <RefreshCwIcon size={12} class={cn(syncing() && "animate-spin")} />
            </button>
          </Show>
        </div>

        {/* Inline Register Custom Voice Form */}
        <Show when={showAdd()}>
          <div class="studio-card space-y-2.5 rounded-[var(--dial-radius)] border border-[var(--dial-border-subtle)] p-3">
            <div class="flex items-center justify-between">
              <span class="text-xs font-semibold text-[var(--dial-text-root)]">
                {editingVoiceId() ? "编辑音色" : "登记音色"}
              </span>
              <Show when={!editingVoiceId()}>
                <button
                  type="button"
                  onClick={() => {
                    setBatchCategory(defaultCustomizeCategory());
                    setShowAdd(false);
                    setShowBatch(true);
                  }}
                  class="text-[11px] font-medium text-[var(--dial-accent)] hover:underline"
                >
                  批量粘贴
                </button>
              </Show>
            </div>
            <Input
              mono
              class="h-8 text-xs"
              value={newVoiceId()}
              placeholder="voice_id *"
              onInput={(e) => setNewVoiceId(e.currentTarget.value)}
            />
            <Input
              class="h-8 text-xs"
              value={newVoiceName()}
              placeholder="显示名称"
              onInput={(e) => setNewVoiceName(e.currentTarget.value)}
            />
            <div class="grid grid-cols-2 gap-2">
              <Input
                class="h-8 text-xs"
                value={newVoiceLang()}
                placeholder="语言 (zh,en)"
                onInput={(e) => setNewVoiceLang(e.currentTarget.value)}
              />
              <Select
                size="sm"
                aria-label="性别"
                value={newVoiceGender()}
                onChange={(e) => setNewVoiceGender(e.currentTarget.value)}
              >
                <option value="">性别</option>
                <option value="female">女</option>
                <option value="male">男</option>
                <option value="neutral">中性</option>
              </Select>
            </div>
            <Show when={supportsCustomize()}>
              <Select
                size="sm"
                aria-label="音色类型"
                value={newVoiceCategory()}
                onChange={(e) =>
                  setNewVoiceCategory(e.currentTarget.value as "cloned" | "designed")
                }
              >
                <option value="cloned">复刻音色</option>
                <option value="designed">设计音色</option>
              </Select>
            </Show>
            <Show when={hasMultiAccounts()}>
              <Select
                size="sm"
                aria-label="归属账号"
                value={newVoiceAccountId()}
                onChange={(e) => setNewVoiceAccountId(e.currentTarget.value)}
              >
                <option value="">全部账号通用</option>
                <For each={props.accounts!}>
                  {(a) => <option value={a.id}>{a.name || a.id}</option>}
                </For>
              </Select>
            </Show>
            <Input
              mono
              class="h-8 text-xs"
              value={newVoicePreviewUrl()}
              placeholder="试听 URL (可选)"
              onInput={(e) => setNewVoicePreviewUrl(e.currentTarget.value)}
            />
            <div class="flex items-center justify-end gap-1.5 pt-1">
              <Button size="sm" variant="ghost" onClick={closeCustomVoiceForm}>
                取消
              </Button>
              <Button
                size="sm"
                variant="accent"
                loading={saving()}
                onClick={() => void saveCustomVoice()}
              >
                保存
              </Button>
            </div>
          </div>
        </Show>

        {/* Inline Batch Register Form */}
        <Show when={showBatch()}>
          <div class="studio-card space-y-2.5 rounded-[var(--dial-radius)] border border-[var(--dial-border-subtle)] p-3">
            <div class="flex items-center justify-between">
              <span class="text-xs font-semibold text-[var(--dial-text-root)]">批量登记</span>
              <Show when={supportsCustomize()}>
                <Select
                  size="sm"
                  aria-label="批量音色类型"
                  value={batchCategory()}
                  onChange={(e) =>
                    setBatchCategory(e.currentTarget.value as "cloned" | "designed")
                  }
                >
                  <option value="cloned">复刻</option>
                  <option value="designed">设计</option>
                </Select>
              </Show>
            </div>
            <Textarea
              rows={4}
              class="font-mono text-xs"
              value={batchText()}
              placeholder={"voice_id, 显示名\nvoice_id_2"}
              onInput={(e) => setBatchText(e.currentTarget.value)}
            />
            <div class="flex items-center justify-end gap-1.5">
              <Button size="sm" variant="ghost" onClick={() => setShowBatch(false)}>
                取消
              </Button>
              <Button
                size="sm"
                variant="accent"
                loading={saving()}
                onClick={() => void batchAddCustomVoices()}
              >
                批量保存
              </Button>
            </div>
          </div>
        </Show>
      </div>

      {/* Virtualized Scrollable Voice List (only ~18 rows mounted regardless of catalog size) */}
      <div
        ref={bindScroller}
        onScroll={handleListScroll}
        class="studio-scroller min-h-0 flex-1 overflow-y-auto px-4 pb-3"
      >
        <Show
          when={filtered().length > 0}
          fallback={
            <div class="py-10 text-center text-xs text-[var(--dial-text-tertiary)]">
              {voices().length === 0 ? "暂无已登记音色" : "无匹配音色"}
            </div>
          }
        >
          <div
            class="flex flex-col gap-[6px]"
            style={{
              "padding-top": `${virtualWindow().topPad}px`,
              "padding-bottom": `${virtualWindow().bottomPad}px`,
            }}
          >
            <For each={virtualWindow().items}>
              {(item) => {
                const v = item.voice;
                const isWhitelist = () => policyDraft() === "selected";
                const isChecked = () => draftEnabledSet().has(v.id);
                const isModified = () =>
                  isWhitelist() && isChecked() !== savedEnabledSet().has(v.id);
                const isDefault = () => defaultVoiceDraft() === v.id;
                const isCustom = () => customIds().has(v.id);
                const previewKey = `${props.model.public_id}::${v.id}`;
                const isPlaying = () => preview.playingKey() === previewKey;
                const isLoadingPlay = () => preview.loadingKey() === previewKey;
                const canPlay = () => Boolean(v.preview_url?.trim());

                return (
                  <div
                    onClick={() => {
                      if (isWhitelist() && props.configured && !saving()) {
                        toggleVoiceDraft(v.id, !isChecked());
                      }
                    }}
                    class={cn(
                      "group flex h-[54px] shrink-0 items-center justify-between gap-2 rounded-[var(--dial-radius)] px-2.5 transition-colors",
                      isWhitelist() && props.configured && "cursor-pointer select-none",
                      isPlaying()
                        ? "bg-[var(--dial-accent-bg)]"
                        : isModified()
                          ? "studio-card border border-[var(--dial-accent)]"
                          : "studio-card border border-[var(--dial-border-subtle)] hover:border-[var(--dial-border-hover)]",
                    )}
                  >
                    <div class="flex min-w-0 flex-1 items-center gap-2.5">
                      {/* Zero-overhead native checkbox (no per-row UI-SDK state machine) */}
                      <Show when={isWhitelist()}>
                        <label
                          class="relative inline-flex shrink-0 cursor-pointer items-center justify-center"
                          onClick={(e) => e.stopPropagation()}
                        >
                          <input
                            type="checkbox"
                            aria-label={`启用音色 ${v.name}`}
                            checked={isChecked()}
                            disabled={!props.configured || saving()}
                            onChange={(e) => toggleVoiceDraft(v.id, e.currentTarget.checked)}
                            class="peer sr-only"
                          />
                          <span
                            aria-hidden="true"
                            class={cn(
                              "inline-flex size-4 items-center justify-center rounded-[4px] border transition-colors peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-ring",
                              isChecked()
                                ? "border-transparent bg-[var(--dial-inverse)] text-[var(--dial-inverse-fg)]"
                                : "border-[var(--dial-border-hover)] bg-[var(--dial-quiet)] text-transparent",
                            )}
                          >
                            <CheckIcon size={11} strokeWidth={2.7} />
                          </span>
                        </label>
                      </Show>

                      <div class="min-w-0 flex-1">
                        <div class="flex items-center gap-1.5">
                          <span
                            class={cn(
                              "truncate text-xs",
                              !isWhitelist() || isChecked()
                                ? isDefault() || isPlaying()
                                  ? "font-semibold text-[var(--dial-text-root)]"
                                  : "font-medium text-[var(--dial-text-root)]"
                                : "text-[var(--dial-text-secondary)]",
                            )}
                          >
                            {v.name}
                          </span>
                          <Show when={isDefault()}>
                            <span
                              class={cn(
                                "inline-flex h-4 shrink-0 items-center rounded-[4px] px-1 text-[10px] font-medium text-[var(--dial-accent)]",
                                isPlaying() ? "studio-card" : "bg-[var(--dial-accent-bg)]",
                              )}
                            >
                              默认
                            </span>
                          </Show>
                          <Show when={v.category === "cloned" || v.category === "designed"}>
                            <span class="inline-flex h-4 shrink-0 items-center rounded-[4px] bg-[var(--dial-accent-bg)] px-1 text-[10px] font-medium text-[var(--dial-accent)]">
                              {v.category === "designed" ? "设计" : "复刻"}
                            </span>
                          </Show>
                          <Show when={v.managed && v.status === "training"}>
                            <button
                              type="button"
                              onClick={(e) => {
                                e.stopPropagation();
                                void refreshManagedVoiceStatus(v.id);
                              }}
                              class="inline-flex h-4 shrink-0 items-center rounded-[4px] bg-[var(--dial-warning-bg)] px-1 text-[10px] font-medium text-[var(--dial-warning)] hover:opacity-80"
                            >
                              训练中
                            </button>
                          </Show>
                        </div>
                        <div class="truncate font-mono text-[10px] text-[var(--dial-text-tertiary)]">
                          {item.metaText}
                        </div>
                      </div>
                    </div>

                    {/* Row right controls */}
                    <div
                      class="flex shrink-0 items-center gap-1"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <Show when={isCustom() && props.configured}>
                        <button
                          type="button"
                          aria-label={`编辑音色 ${v.name}`}
                          onClick={() => openEditCustomVoice(v.id)}
                          class="inline-flex size-6 items-center justify-center rounded-md text-[var(--dial-text-tertiary)] opacity-0 transition-opacity group-hover:opacity-100 hover:bg-[var(--dial-surface)] hover:text-[var(--dial-text-root)] focus-visible:opacity-100"
                        >
                          <PencilIcon size={11} />
                        </button>
                        <span class="opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100">
                          <ConfirmAction
                            danger
                            triggerVariant="ghost"
                            triggerSize="icon-sm"
                            title={`移除音色「${v.name}」？`}
                            confirmLabel="移除"
                            aria-label={`移除音色 ${v.name}`}
                            onConfirm={() => removeCustomVoice(v.id)}
                          >
                            <TrashIcon size={11} class="text-[var(--dial-error)]" />
                          </ConfirmAction>
                        </span>
                      </Show>

                      <Show when={v.managed && !isCustom() && props.configured}>
                        <span class="opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100">
                          <ConfirmAction
                            danger
                            triggerVariant="ghost"
                            triggerSize="icon-sm"
                            title={`删除托管音色「${v.name}」？`}
                            confirmLabel="删除"
                            aria-label={`删除托管音色 ${v.name}`}
                            onConfirm={() => removeManagedVoice(v.id)}
                          >
                            <TrashIcon size={11} class="text-[var(--dial-error)]" />
                          </ConfirmAction>
                        </span>
                      </Show>

                      <Show when={canPlay()}>
                        <button
                          type="button"
                          aria-label={`${isPlaying() ? "停止试听" : "试听"} ${v.name}`}
                          onClick={() => void audition(v)}
                          class={cn(
                            "dial-press-icon inline-flex size-[26px] items-center justify-center rounded-full transition-colors",
                            isPlaying()
                              ? "bg-[var(--dial-accent)] text-[var(--dial-accent-fg)]"
                              : "bg-[var(--dial-surface)] text-[var(--dial-text-secondary)] hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)]",
                          )}
                        >
                          <Show
                            when={!isLoadingPlay()}
                            fallback={<LoaderIcon size={11} class="animate-spin" />}
                          >
                            <Show
                              when={isPlaying()}
                              fallback={<PlayIcon size={10} class="translate-x-[0.5px] fill-current" />}
                            >
                              <PauseIcon size={10} class="fill-current" />
                            </Show>
                          </Show>
                        </button>
                      </Show>
                    </div>
                  </div>
                );
              }}
            </For>
          </div>
        </Show>
      </div>

      {/* Pinned Footer: 100% Manual Save (policy + default voice + whitelist) */}
      <div class="flex h-[60px] shrink-0 items-center justify-between gap-2 border-t border-[var(--dial-border-subtle)] px-4">
        <div>
          <Show when={props.onTryPlayground && props.model.enabled && props.providerEnabled}>
            <button
              type="button"
              onClick={() => props.onTryPlayground?.()}
              class="inline-flex h-8 items-center gap-1 rounded-[var(--dial-radius)] px-1.5 text-xs font-medium text-[var(--dial-text-secondary)] transition-colors hover:bg-[var(--dial-surface)] hover:text-[var(--dial-text-root)]"
            >
              <AudioLinesIcon size={12} />
              去试听
            </button>
          </Show>
        </div>

        <div class="flex items-center gap-1.5">
          <Button
            variant="quiet"
            size="sm"
            class="h-8 px-2.5 text-xs"
            disabled={!isDirty() || saving()}
            onClick={resetDraft}
          >
            重置
          </Button>
          <Button
            variant="accent"
            size="sm"
            class="h-8 px-3 text-xs"
            loading={saving()}
            disabled={!props.configured || !isDirty()}
            onClick={() => void saveVoiceConfig()}
          >
            {policyDraft() === "selected" ? `保存 (${enabledDraft().length})` : "保存"}
          </Button>
        </div>
      </div>
    </div>
  );
}
