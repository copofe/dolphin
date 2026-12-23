import { useNavigate } from "@solidjs/router";
import { For, Show, createEffect, createMemo, createSignal } from "solid-js";
import {
  AlertTriangleIcon,
  Button,
  ChevronLeftIcon,
  ChevronRightIcon,
  ConfirmAction,
  DialSwitch,
  ExternalLinkIcon,
  FormField,
  Input,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  Select,
  Skeleton,
  Switch,
  Tag,
  TrashIcon,
  cn,
  toast,
} from "../../ui";
import { LoadError } from "../../components/RequestState";
import { ConfigSchemaForm } from "../../components/SchemaForm";
import { modelHasVoiceList } from "../../lib/voiceCapabilities";
import { api, ApiError, type Account, type ModelView, type ProviderDetail } from "../../lib/api";
import { AccountDrawer, AccountsSidebarPanel, useAccountsRuntime } from "./AccountsPanel";
import { ModelConfigDrawer } from "./ModelConfigDrawer";
import { ProbeModelsDialog } from "./ProbeModelsDialog";
import { ProviderIcon } from "./ProviderIcon";
import { VoicePanel } from "./VoicePanel";

export interface EditorProps {
  selectedId: string;
  initialTab?: "accounts" | "models" | "connection";
  onBack?: () => void;
  refreshList: () => Promise<unknown>;
}

const RIGHT_TABS = ["accounts", "connection"] as const;
type RightInspectorTab = (typeof RIGHT_TABS)[number];

function sameShallowRecord(
  a: Record<string, unknown>,
  b: Record<string, unknown>,
): boolean {
  const keysA = Object.keys(a);
  const keysB = Object.keys(b);
  if (keysA.length !== keysB.length) return false;
  for (const k of keysA) {
    if (a[k] !== b[k]) return false;
  }
  return true;
}

// @elyx design/screens/providers.elyx#ProviderDetailLight
export function ProviderEditor(props: EditorProps) {
  const navigate = useNavigate();
  const [detail, setDetail] = createSignal<ProviderDetail | null>(null);
  const [loadingDetail, setLoadingDetail] = createSignal(false);
  const [failed, setFailed] = createSignal(false);

  // Right inspector fixed tabs: accounts | connection
  const [rightTab, setRightTab] = createSignal<RightInspectorTab>(
    props.initialTab === "connection" ? "connection" : "accounts",
  );

  // Staged connection draft (100% manual save)
  const [region, setRegion] = createSignal("");
  const [baseUrl, setBaseUrl] = createSignal("");
  const [settings, setSettings] = createSignal<Record<string, unknown>>({});
  const [name, setName] = createSignal("");
  const [enabled, setEnabled] = createSignal(true);
  const [savingConn, setSavingConn] = createSignal(false);

  // Center stage: Models filter + staged enable toggles (100% manual save)
  const [opTab, setOpTab] = createSignal<"all" | "tts" | "asr">("all");
  const [stateFilter, setStateFilter] = createSignal<"all" | "enabled" | "disabled">("all");
  const [modelSearch, setModelSearch] = createSignal("");
  const [draftModelEnabled, setDraftModelEnabled] = createSignal<Record<string, boolean>>({});
  const [savingModels, setSavingModels] = createSignal(false);
  const [reloadingCatalog, setReloadingCatalog] = createSignal(false);

  // Expandable inline voice column + slide-over drawers & dialogs
  const [expandedVoiceModelId, setExpandedVoiceModelId] = createSignal<string | null>(null);
  const [accountDrawerOpen, setAccountDrawerOpen] = createSignal(false);
  const [editingAccountId, setEditingAccountId] = createSignal<string | null>(null);
  const [creatingAccount, setCreatingAccount] = createSignal(false);
  const [testingAccountId, setTestingAccountId] = createSignal("");
  const [modelDrawerOpen, setModelDrawerOpen] = createSignal(false);
  const [editingModel, setEditingModel] = createSignal<ModelView | null>(null);
  const [probeOpen, setProbeOpen] = createSignal(false);

  const runtime = useAccountsRuntime(() => detail()?.accounts ?? []);

  let reqSeq = 0;
  let loadedProviderId = "";

  function syncConnectionDraftFromDetail(d: ProviderDetail) {
    setName(d.provider.name);
    setEnabled(d.provider.enabled);
    setRegion(d.provider.region || d.manifest.regions?.[0]?.id || "");
    setBaseUrl(d.provider.base_url || "");
    setSettings({ ...(d.provider.settings || {}) });
  }

  async function loadDetail(id: string) {
    const seq = ++reqSeq;
    setFailed(false);
    const switching = loadedProviderId !== id;
    if (switching) setLoadingDetail(true);
    try {
      const d = await api.getProvider(id);
      if (seq !== reqSeq) return;
      loadedProviderId = d.provider.id;
      setDetail(d);
      syncConnectionDraftFromDetail(d);

      if (switching) {
        setModelSearch("");
        setStateFilter("all");
        setOpTab("all");
        setDraftModelEnabled({});
        setExpandedVoiceModelId(null);
        setAccountDrawerOpen(false);
        setEditingAccountId(null);
        setCreatingAccount(false);
        setRightTab(props.initialTab === "connection" ? "connection" : "accounts");
      } else {
        // Prune draft entries that already match server state or removed models
        setDraftModelEnabled((prev) => {
          const next: Record<string, boolean> = {};
          for (const m of d.models) {
            if (m.model_id in prev && prev[m.model_id] !== m.enabled) {
              next[m.model_id] = prev[m.model_id];
            }
          }
          return next;
        });
      }
    } catch {
      if (seq === reqSeq) setFailed(true);
    } finally {
      if (seq === reqSeq) setLoadingDetail(false);
    }
  }

  createEffect(
    () => props.selectedId,
    (id) => {
      if (id) void loadDetail(id);
    },
  );

  async function refreshCurrent() {
    await Promise.all([props.refreshList(), loadDetail(props.selectedId)]);
  }

  const endpointMode = () => {
    const d = detail();
    if (!d) return "optional";
    return d.manifest.endpoint_mode || (d.manifest.category === "compat" ? "required" : "optional");
  };

  const isConnDirty = createMemo(() => {
    const d = detail();
    if (!d) return false;
    const savedRegion = d.provider.region || d.manifest.regions?.[0]?.id || "";
    const savedBaseUrl = endpointMode() === "fixed" ? "" : d.provider.base_url || "";
    const draftBaseUrl = endpointMode() === "fixed" ? "" : baseUrl().trim();
    if (enabled() !== d.provider.enabled) return true;
    if (name().trim() !== (d.provider.name || "")) return true;
    if (region() !== savedRegion) return true;
    if (draftBaseUrl !== savedBaseUrl) return true;
    return !sameShallowRecord(settings(), d.provider.settings || {});
  });

  function resetConnectionDraft() {
    const d = detail();
    if (d) syncConnectionDraftFromDetail(d);
  }

  async function saveConnection() {
    const d = detail();
    if (!d) return;
    setSavingConn(true);
    try {
      await api.upsertProvider(d.provider.id, {
        driver_id: d.provider.driver_id,
        name: name().trim(),
        enabled: enabled(),
        region: region(),
        base_url: endpointMode() === "fixed" ? "" : baseUrl().trim(),
        settings: settings(),
      });
      await refreshCurrent();
      toast.success("已保存连接配置");
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "保存连接配置失败");
    } finally {
      setSavingConn(false);
    }
  }

  function effectiveModelEnabled(m: ModelView): boolean {
    const drafts = draftModelEnabled();
    return m.model_id in drafts ? drafts[m.model_id] : m.enabled;
  }

  function isModelPending(m: ModelView): boolean {
    const drafts = draftModelEnabled();
    return m.model_id in drafts && drafts[m.model_id] !== m.enabled;
  }

  const pendingModelChanges = createMemo(() => {
    const d = detail();
    const drafts = draftModelEnabled();
    if (!d) return [] as Array<{ model: ModelView; nextEnabled: boolean }>;
    const list: Array<{ model: ModelView; nextEnabled: boolean }> = [];
    for (const m of d.models) {
      if (m.model_id in drafts && drafts[m.model_id] !== m.enabled) {
        list.push({ model: m, nextEnabled: drafts[m.model_id] });
      }
    }
    return list;
  });

  function stageModelToggle(m: ModelView, nextEnabled: boolean) {
    const d = detail();
    if (!d) return;
    if (nextEnabled && m.region_supported === false) {
      toast.error("当前区域不支持该模型");
      return;
    }
    if (nextEnabled && !d.configured) {
      toast.error("请先配置可用账号");
      return;
    }
    if (nextEnabled && m.auth_ready === false) {
      toast.error(m.auth_message || "缺少鉴权凭据");
      return;
    }
    setDraftModelEnabled((prev) => {
      const next = { ...prev };
      if (nextEnabled === m.enabled) {
        delete next[m.model_id];
      } else {
        next[m.model_id] = nextEnabled;
      }
      return next;
    });
  }

  function resetModelDrafts() {
    setDraftModelEnabled({});
  }

  async function saveModelChanges() {
    const d = detail();
    const changes = pendingModelChanges();
    if (!d || changes.length === 0) return;

    setSavingModels(true);
    let succeeded = 0;
    const warnings: string[] = [];
    try {
      for (const { model: m, nextEnabled } of changes) {
        const defaultVoice = m.default_voice || m.enabled_voices?.[0] || m.voices?.[0]?.id || "";
        const shouldOpenAllVoices =
          m.operation === "tts" &&
          nextEnabled &&
          m.voice_policy === "selected" &&
          (!m.enabled_voices || m.enabled_voices.length === 0);
        const nextPolicy = shouldOpenAllVoices ? "all" : m.voice_policy;

        const res = await api.upsertModel(d.provider.id, {
          model_id: m.model_id,
          operation: m.operation,
          display_name: m.display_name,
          enabled: nextEnabled,
          voice_policy: nextPolicy,
          default_voice: defaultVoice,
          enabled_voices: m.enabled_voices || [],
          custom_voices: m.custom_voices || [],
        });
        if (res.sync_warning) warnings.push(res.sync_warning);
        succeeded++;
      }
      setDraftModelEnabled({});
      await refreshCurrent();
      for (const w of warnings) toast.info(w);
      toast.success(`已保存 ${succeeded} 项模型变更`);
    } catch (err) {
      if (succeeded > 0) await refreshCurrent();
      toast.error(err instanceof ApiError ? err.message : "保存模型变更失败");
    } finally {
      setSavingModels(false);
    }
  }

  async function handleReloadCatalog() {
    setReloadingCatalog(true);
    try {
      await api.reloadCatalog();
      await refreshCurrent();
      toast.success("已重载目录");
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "重载目录失败");
    } finally {
      setReloadingCatalog(false);
    }
  }

  async function handleTestAccount(account: Account) {
    const d = detail();
    if (!d) return;
    setTestingAccountId(account.id);
    try {
      const result = await api.testAccount(d.provider.id, account.id);
      await refreshCurrent();
      if (result.probed) {
        toast.success(`${account.name} 连接测试通过（${result.latency_ms} ms）`);
      } else {
        toast.info(result.message);
      }
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "测试失败");
    } finally {
      setTestingAccountId("");
    }
  }

  const isCatalogDriver = createMemo(
    () => (detail()?.manifest.static_models?.length ?? 0) > 0,
  );
  const enabledModelsCount = createMemo(
    () => (detail()?.models || []).filter((m) => m.enabled).length,
  );

  const visibleModels = createMemo(() => {
    const d = detail();
    if (!d) return [];
    const op = opTab();
    const st = stateFilter();
    const q = modelSearch().trim().toLowerCase();
    const filtered = d.models.filter((m) => {
      if (op !== "all" && m.operation !== op) return false;
      if (st === "enabled" && !m.enabled) return false;
      if (st === "disabled" && m.enabled) return false;
      if (
        q &&
        ![m.display_name, m.model_id, m.public_id].some((v) => v.toLowerCase().includes(q))
      ) {
        return false;
      }
      return true;
    });
    return [...filtered].sort((a, b) => {
      if (a.enabled !== b.enabled) return a.enabled ? -1 : 1;
      if (Boolean(a.recommended) !== Boolean(b.recommended)) return a.recommended ? -1 : 1;
      return 0;
    });
  });

  const expandedVoiceModel = createMemo(() => {
    const d = detail();
    const id = expandedVoiceModelId();
    if (!d || !id) return null;
    const found = d.models.find((m) => m.model_id === id) || null;
    return found && modelHasVoiceList(found) ? found : null;
  });

  const editingAccount = createMemo(() => {
    const d = detail();
    const id = editingAccountId();
    if (!d || !id) return null;
    return d.accounts.find((a) => a.id === id) || null;
  });

  function formatVoiceSummary(m: ModelView): string {
    if (!modelHasVoiceList(m)) return "";
    const parts: string[] = [];
    if (m.default_voice) {
      const voiceName = m.voices?.find((v) => v.id === m.default_voice)?.name;
      parts.push(voiceName || m.default_voice);
    }
    const total = m.voices?.length ?? 0;
    if (m.voice_policy === "all") {
      if (total > 0) parts.push(`全部 ${total} 音色`);
    } else {
      const cnt = (m.enabled_voices || []).length;
      parts.push(total > 0 ? `白名单 ${cnt}/${total}` : `白名单 ${cnt}`);
    }
    return parts.join(" · ");
  }

  function openAddModelDrawer() {
    setEditingModel(null);
    setModelDrawerOpen(true);
  }

  function openEditModelDrawer(m: ModelView) {
    setEditingModel(m);
    setModelDrawerOpen(true);
  }

  function handleRightTabKeyDown(e: KeyboardEvent) {
    const idx = RIGHT_TABS.indexOf(rightTab());
    if (idx < 0) return;
    if (e.key === "ArrowRight") {
      e.preventDefault();
      setRightTab(RIGHT_TABS[(idx + 1) % RIGHT_TABS.length]);
    } else if (e.key === "ArrowLeft") {
      e.preventDefault();
      setRightTab(RIGHT_TABS[(idx - 1 + RIGHT_TABS.length) % RIGHT_TABS.length]);
    }
  }

  return (
    <Show
      when={!failed()}
      fallback={
        <div class="p-8">
          <LoadError message="无法加载供应商配置" retry={() => void loadDetail(props.selectedId)} />
        </div>
      }
    >
      <Show
        when={!loadingDetail() && detail()}
        fallback={
          <div class="space-y-3 p-8">
            <Skeleton class="h-7 w-48" />
            <Skeleton class="h-10 w-full" />
            <Skeleton class="h-48 w-full" />
          </div>
        }
      >
        {(d) => (
          <div class="flex h-full min-h-[calc(100dvh-56px)] flex-col md:min-h-0 lg:flex-row">
            {/* Center Stage: Models (default full width; splits 50/50 with inline Voices column when clicked) */}
            <div class="studio-stage flex min-h-0 min-w-0 flex-1 flex-col">
              {/* Fixed Identity & Model Actions Header */}
              <div class="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-[var(--dial-border-subtle)] px-5 py-3.5 sm:px-6">
                <div class="flex min-w-0 items-center gap-2.5">
                  <a
                    href="/admin/providers"
                    aria-label="返回供应商列表"
                    onClick={(e) => {
                      if (props.onBack) {
                        e.preventDefault();
                        props.onBack();
                      }
                    }}
                    class="inline-flex size-7 shrink-0 items-center justify-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] text-[var(--dial-text-secondary)] transition-colors hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)]"
                  >
                    <ChevronLeftIcon size={14} />
                  </a>
                  <ProviderIcon id={d().provider.driver_id} size="sm" />
                  <h1 class="truncate text-sm font-semibold text-[var(--dial-text-root)]">
                    {d().provider.name || d().manifest.name}
                  </h1>
                  <code class="hidden font-mono text-[11px] text-[var(--dial-text-tertiary)] sm:inline">
                    {d().provider.id}
                  </code>
                  <Tag
                    size="sm"
                    palette={
                      !d().provider.enabled
                        ? "neutral"
                        : d().configured && enabledModelsCount() > 0
                          ? "success"
                          : "warning"
                    }
                    dot
                  >
                    {!d().provider.enabled
                      ? "已停用"
                      : !d().configured
                        ? "待添加账号"
                        : enabledModelsCount() > 0
                          ? "运行中"
                          : "待开启模型"}
                  </Tag>
                </div>

                {/* Fixed Top-Right Model Actions (never mutate on right-inspector tab switch) */}
                <div class="flex flex-wrap items-center gap-2">
                  <Show when={d().manifest.capabilities.dynamic_models && d().configured}>
                    <Button
                      size="sm"
                      variant={isCatalogDriver() ? "quiet" : "accent"}
                      class="h-[30px] text-xs"
                      onClick={() => setProbeOpen(true)}
                    >
                      <RefreshCwIcon size={12} />
                      探测上游模型
                    </Button>
                  </Show>
                  <Show when={isCatalogDriver()}>
                    <Button
                      size="sm"
                      variant="quiet"
                      class="h-[30px] text-xs"
                      loading={reloadingCatalog()}
                      onClick={() => void handleReloadCatalog()}
                    >
                      <RefreshCwIcon size={12} />
                      重载目录
                    </Button>
                  </Show>
                  <Button
                    size="sm"
                    variant="quiet"
                    class="h-[30px] text-xs"
                    disabled={!d().configured}
                    onClick={openAddModelDrawer}
                  >
                    <PlusIcon size={12} />
                    {isCatalogDriver() ? "自定义模型" : "手动添加模型"}
                  </Button>
                </div>
              </div>

              {/* Split Body: Left Models (2/3) + Right Inline Voices (1/3, expands on clicking 音色) */}
              <div class="flex min-h-0 flex-1 flex-col xl:flex-row">
                {/* Models Column */}
                <div
                  class={cn(
                    "flex min-h-0 min-w-0 flex-1 flex-col",
                    expandedVoiceModel() &&
                      "border-b border-[var(--dial-border-subtle)] xl:flex-[2] xl:border-r xl:border-b-0",
                  )}
                >
                  <div class="flex min-h-0 flex-1 flex-col gap-3 px-5 pt-4 pb-3 sm:px-6">
                    {/* Filter Strip */}
                    <Show when={d().models.length > 0}>
                      <div class="flex shrink-0 flex-wrap items-center justify-between gap-2">
                        <div class="flex flex-wrap items-center gap-2">
                          <div role="group" aria-label="模型类型" class="flex items-center gap-1.5">
                            <For
                              each={[
                                ["all", `全部 ${enabledModelsCount()}/${d().models.length}`],
                                ["tts", "TTS"],
                                ["asr", "ASR"],
                              ] as const}
                            >
                              {([val, label]) => {
                                const active = () => opTab() === val;
                                return (
                                  <button
                                    type="button"
                                    aria-pressed={active() ? "true" : "false"}
                                    onClick={() => setOpTab(val)}
                                    class={cn(
                                      "inline-flex h-6 items-center rounded-full text-xs transition-colors",
                                      active()
                                        ? "border border-[var(--dial-accent)] bg-[var(--dial-accent-bg)] px-2.5 font-semibold text-[var(--dial-accent)]"
                                        : "px-1 text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
                                    )}
                                  >
                                    {label}
                                  </button>
                                );
                              }}
                            </For>
                          </div>

                          <Show when={isCatalogDriver() && !expandedVoiceModel()}>
                            <span aria-hidden="true" class="h-3 w-px bg-[var(--dial-border)]" />
                            <Select
                              size="sm"
                              aria-label="模型启用状态"
                              value={stateFilter()}
                              onChange={(e) =>
                                setStateFilter(
                                  e.currentTarget.value as "all" | "enabled" | "disabled",
                                )
                              }
                              class="h-[26px] text-xs"
                            >
                              <option value="all">全部状态</option>
                              <option value="enabled">已启用</option>
                              <option value="disabled">未启用</option>
                            </Select>
                          </Show>
                        </div>

                        <Show when={d().models.length > 5}>
                          <div
                            class={cn(
                              "relative flex h-7 w-full items-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2.5 focus-within:bg-[var(--dial-surface-hover)]",
                              expandedVoiceModel() ? "sm:w-[156px]" : "sm:w-[200px]",
                            )}
                          >
                            <SearchIcon
                              size={12}
                              class="mr-1.5 shrink-0 text-[var(--dial-text-tertiary)]"
                            />
                            <input
                              type="search"
                              aria-label="搜索模型"
                              value={modelSearch()}
                              onInput={(e) => setModelSearch(e.currentTarget.value)}
                              placeholder="搜索模型"
                              class="w-full bg-transparent text-xs text-[var(--dial-text-root)] placeholder:text-[var(--dial-text-tertiary)] outline-none"
                            />
                          </div>
                        </Show>
                      </div>
                    </Show>

                    {/* Model List */}
                    <Show
                      when={visibleModels().length > 0}
                      fallback={
                        <div class="flex flex-1 items-center justify-center py-16">
                          <Show
                            when={d().models.length === 0}
                            fallback={
                              <div class="flex items-center gap-2 text-xs text-[var(--dial-text-tertiary)]">
                                <span>无匹配模型</span>
                                <button
                                  type="button"
                                  onClick={() => {
                                    setOpTab("all");
                                    setStateFilter("all");
                                    setModelSearch("");
                                  }}
                                  class="font-medium text-[var(--dial-text-secondary)] underline-offset-4 hover:text-[var(--dial-text-root)] hover:underline"
                                >
                                  清空筛选
                                </button>
                              </div>
                            }
                          >
                            <p class="text-xs text-[var(--dial-text-tertiary)]">暂无模型</p>
                          </Show>
                        </div>
                      }
                    >
                      <div class="studio-scroller min-h-0 flex-1 space-y-1 overflow-y-auto pr-0.5">
                        <For each={visibleModels()}>
                          {(m) => {
                            const isTTS = m.operation === "tts";
                            const hasVoiceList = modelHasVoiceList(m);
                            const isEnabled = () => effectiveModelEnabled(m);
                            const pending = () => isModelPending(m);
                            const isVoiceActive = () =>
                              hasVoiceList && expandedVoiceModelId() === m.model_id;
                            const isRetired = Boolean(m.catalog_missing || m.status === "retired");
                            const isDeprecated = !isRetired && m.status === "deprecated";
                            const canDelete = () =>
                              Boolean(m.is_custom || isRetired || !isCatalogDriver());
                            const editableCapability = () =>
                              Boolean(m.is_custom || !isCatalogDriver());
                            const voiceSummary = () => formatVoiceSummary(m);

                            return (
                              <div
                                class={cn(
                                  "group flex items-center justify-between gap-3 px-3 py-2.5 transition-colors",
                                  isRetired
                                    ? "rounded-[var(--dial-radius)] border border-[var(--dial-error-border)] bg-[var(--dial-error-bg)]"
                                    : pending()
                                      ? "rounded-[var(--dial-radius)] border border-[var(--dial-accent)] bg-[var(--dial-accent-bg)]"
                                      : isVoiceActive()
                                        ? "rounded-[var(--dial-radius)] bg-[var(--dial-accent-bg)]"
                                        : "border-b border-[var(--dial-border-subtle)] hover:bg-[var(--dial-surface-subtle)]",
                                )}
                              >
                                <div class="min-w-0 flex-1 space-y-1">
                                  <div class="flex flex-wrap items-center gap-1.5">
                                    <span
                                      class={cn(
                                        "truncate text-[13px]",
                                        isEnabled()
                                          ? "font-semibold text-[var(--dial-text-root)]"
                                          : "font-medium text-[var(--dial-text-secondary)]",
                                      )}
                                    >
                                      {m.display_name}
                                    </span>
                                    <span
                                      class={cn(
                                        "inline-flex h-[17px] items-center rounded-[4px] px-1.5 font-mono text-[10px]",
                                        !isEnabled()
                                          ? "bg-[var(--dial-surface)] text-[var(--dial-text-tertiary)]"
                                          : isTTS
                                            ? isVoiceActive()
                                              ? "studio-card text-[var(--dial-success)]"
                                              : "bg-[var(--dial-success-bg)] text-[var(--dial-success)]"
                                            : "bg-[var(--dial-accent-bg)] text-[var(--dial-accent)]",
                                      )}
                                    >
                                      {isTTS ? "TTS" : "ASR"}
                                    </span>
                                    <Show when={pending()}>
                                      <span class="studio-card inline-flex h-[17px] items-center rounded-[4px] px-1.5 text-[10px] font-medium text-[var(--dial-accent)]">
                                        待保存
                                      </span>
                                    </Show>
                                    <Show when={m.recommended}>
                                      <span
                                        class={cn(
                                          "inline-flex h-[17px] items-center rounded-[4px] px-1.5 text-[10px] font-medium text-[var(--dial-accent)]",
                                          pending() || isVoiceActive()
                                            ? "studio-card"
                                            : "bg-[var(--dial-accent-bg)]",
                                        )}
                                      >
                                        推荐
                                      </span>
                                    </Show>
                                    <Show when={m.modes.length > 0 && !expandedVoiceModel()}>
                                      <span
                                        class={cn(
                                          "inline-flex h-[17px] items-center rounded-[4px] px-1.5 font-mono text-[10px] text-[var(--dial-text-secondary)]",
                                          pending() ? "studio-card" : "bg-[var(--dial-surface)]",
                                        )}
                                      >
                                        {m.modes.join(" · ")}
                                      </span>
                                    </Show>
                                    <Show when={isRetired}>
                                      <span class="inline-flex h-[17px] items-center rounded-[4px] bg-[var(--dial-error-bg)] px-1.5 text-[10px] font-medium text-[var(--dial-error)]">
                                        {m.catalog_missing ? "已移除" : "已下线"}
                                      </span>
                                    </Show>
                                    <Show when={isDeprecated}>
                                      <span class="inline-flex h-[17px] items-center rounded-[4px] bg-[var(--dial-warning-bg)] px-1.5 text-[10px] font-medium text-[var(--dial-warning)]">
                                        即将停用{m.sunset_at ? ` · ${m.sunset_at}` : ""}
                                      </span>
                                    </Show>
                                    <Show when={m.region_supported === false}>
                                      <span class="inline-flex h-[17px] items-center rounded-[4px] bg-[var(--dial-warning-bg)] px-1.5 text-[10px] font-medium text-[var(--dial-warning)]">
                                        区域不支持
                                      </span>
                                    </Show>
                                    <Show when={d().configured && m.auth_ready === false}>
                                      <button
                                        type="button"
                                        onClick={() => setRightTab("accounts")}
                                        class="inline-flex h-[17px] items-center gap-1 rounded-[4px] bg-[var(--dial-warning-bg)] px-1.5 text-[10px] font-medium text-[var(--dial-warning)] hover:opacity-80"
                                      >
                                        <AlertTriangleIcon size={10} />
                                        缺少凭据
                                      </button>
                                    </Show>
                                  </div>

                                  <div class="flex flex-wrap items-center gap-1.5 text-[11px]">
                                    <code class="truncate font-mono text-[var(--dial-text-tertiary)]">
                                      {expandedVoiceModel() ? m.model_id : m.public_id}
                                    </code>
                                    <Show when={voiceSummary()}>
                                      <span class="text-[var(--dial-text-tertiary)]">·</span>
                                      <span
                                        class={
                                          isVoiceActive()
                                            ? "font-medium text-[var(--dial-accent)]"
                                            : "text-[var(--dial-text-secondary)]"
                                        }
                                      >
                                        {voiceSummary()}
                                      </span>
                                    </Show>
                                    <Show when={m.replaced_by && (isDeprecated || isRetired)}>
                                      <span class="text-[var(--dial-text-tertiary)]">·</span>
                                      <span class="font-mono text-[var(--dial-warning)]">
                                        替代：{m.replaced_by}
                                      </span>
                                    </Show>
                                  </div>
                                </div>

                                {/* Row right controls: edit/delete + 音色 column toggle + Switch */}
                                <div class="flex shrink-0 items-center gap-2">
                                  <Show when={editableCapability()}>
                                    <button
                                      type="button"
                                      aria-label={`编辑模型 ${m.display_name}`}
                                      disabled={!d().configured}
                                      onClick={() => openEditModelDrawer(m)}
                                      class="inline-flex size-7 items-center justify-center rounded-[var(--dial-radius)] text-[var(--dial-text-tertiary)] transition-colors hover:bg-[var(--dial-surface)] hover:text-[var(--dial-text-root)] disabled:opacity-40"
                                    >
                                      <PencilIcon size={13} />
                                    </button>
                                  </Show>

                                  <Show when={canDelete()}>
                                    <ConfirmAction
                                      danger
                                      triggerVariant="ghost"
                                      triggerSize="icon-sm"
                                      title={`删除模型「${m.model_id}」？`}
                                      confirmLabel="删除模型"
                                      aria-label={`删除模型 ${m.model_id}`}
                                      onConfirm={async () => {
                                        await api.deleteModel(d().provider.id, m.model_id);
                                        await refreshCurrent();
                                        toast.success(`已删除模型 ${m.model_id}`);
                                      }}
                                    >
                                      <TrashIcon size={13} class="text-[var(--dial-error)]" />
                                    </ConfirmAction>
                                  </Show>

                                  <Show when={hasVoiceList}>
                                    <button
                                      type="button"
                                      aria-label={`配置音色 ${m.display_name}`}
                                      aria-expanded={isVoiceActive() ? "true" : "false"}
                                      onClick={() =>
                                        setExpandedVoiceModelId((prev) =>
                                          prev === m.model_id ? null : m.model_id,
                                        )
                                      }
                                      class={cn(
                                        "inline-flex h-[26px] items-center gap-0.5 rounded-[var(--dial-radius)] px-2 text-[11px] font-medium transition-colors",
                                        isVoiceActive()
                                          ? "bg-[var(--dial-accent)] text-[var(--dial-accent-fg)]"
                                          : pending()
                                            ? "studio-card text-[var(--dial-text-root)] hover:opacity-85"
                                            : "bg-[var(--dial-surface)] text-[var(--dial-text-secondary)] hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)]",
                                      )}
                                    >
                                      <span>音色</span>
                                      <ChevronRightIcon size={11} />
                                    </button>
                                  </Show>

                                  <Switch
                                    checked={isEnabled()}
                                    disabled={
                                      savingModels() ||
                                      ((m.region_supported === false ||
                                        (d().configured && m.auth_ready === false)) &&
                                        !isEnabled())
                                    }
                                    aria-label={`启用模型 ${m.display_name}`}
                                    onCheckedChange={(checked) => stageModelToggle(m, checked)}
                                  />
                                </div>
                              </div>
                            );
                          }}
                        </For>
                      </div>
                    </Show>
                  </div>

                  {/* Sticky Bottom Save Bar for Staged Model Switch Changes */}
                  <Show when={pendingModelChanges().length > 0}>
                    <div class="flex h-[60px] shrink-0 items-center justify-between gap-3 border-t border-[var(--dial-border-subtle)] px-5 sm:px-6">
                      <span class="text-xs font-medium text-[var(--dial-accent)] tabular-nums">
                        {pendingModelChanges().length} 项模型开关变更未保存
                      </span>
                      <div class="flex items-center gap-2">
                        <Button
                          variant="quiet"
                          size="sm"
                          class="h-8 px-3 text-xs"
                          disabled={savingModels()}
                          onClick={resetModelDrafts}
                        >
                          重置
                        </Button>
                        <Button
                          variant="accent"
                          size="sm"
                          class="h-8 px-3.5 text-xs"
                          loading={savingModels()}
                          onClick={() => void saveModelChanges()}
                        >
                          保存变更
                        </Button>
                      </div>
                    </div>
                  </Show>
                </div>

                {/* Expandable Voices Column (2:1 ratio with Models, NO popup/drawer) */}
                <Show when={expandedVoiceModel()}>
                  {(model) => (
                    <div class="flex min-h-0 min-w-0 flex-1 flex-col xl:flex-1">
                      <VoicePanel
                        providerId={d().provider.id}
                        providerEnabled={d().provider.enabled}
                        configured={d().configured}
                        canSyncVoices={Boolean(d().manifest.capabilities.dynamic_voices)}
                        model={model()}
                        accounts={d().accounts}
                        onClose={() => setExpandedVoiceModelId(null)}
                        onUpdated={refreshCurrent}
                        onOpenCustomize={() =>
                          navigate(
                            `/admin/voices/new?model=${encodeURIComponent(model().public_id)}`,
                          )
                        }
                        onTryPlayground={() =>
                          navigate(
                            `/admin/playground?model=${encodeURIComponent(model().public_id)}`,
                          )
                        }
                      />
                    </div>
                  )}
                </Show>
              </div>
            </div>

            {/* Right Fixed 348px Studio Inspector: ALWAYS 账号 | 连接 */}
            <aside class="studio-inspector flex min-h-0 w-full shrink-0 flex-col border-t border-[var(--dial-border-subtle)] lg:h-full lg:w-[348px] lg:border-t-0 lg:border-l">
              {/* Inspector Fixed Underline Tabs */}
              <div
                role="tablist"
                aria-label="供应商配置"
                onKeyDown={handleRightTabKeyDown}
                class="flex shrink-0 items-center gap-5 border-b border-[var(--dial-border-subtle)] px-5 pt-4"
              >
                <button
                  type="button"
                  role="tab"
                  id="provider-inspector-tab-accounts"
                  aria-selected={rightTab() === "accounts" ? "true" : "false"}
                  tabindex={rightTab() === "accounts" ? 0 : -1}
                  onClick={() => setRightTab("accounts")}
                  class={cn(
                    "relative inline-flex h-8 items-center gap-1.5 text-[13px] transition-colors outline-none focus-visible:text-[var(--dial-text-root)]",
                    rightTab() === "accounts"
                      ? "font-semibold text-[var(--dial-text-root)] after:absolute after:inset-x-0 after:bottom-0 after:border-b-2 after:border-[var(--dial-accent)]"
                      : "font-medium text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
                  )}
                >
                  <span>账号</span>
                  <span
                    class={cn(
                      "font-mono text-[11px] tabular-nums",
                      rightTab() === "accounts"
                        ? "text-[var(--dial-accent)]"
                        : "text-[var(--dial-text-tertiary)]",
                    )}
                  >
                    {d().accounts.length}
                  </span>
                </button>

                <button
                  type="button"
                  role="tab"
                  id="provider-inspector-tab-connection"
                  aria-selected={rightTab() === "connection" ? "true" : "false"}
                  tabindex={rightTab() === "connection" ? 0 : -1}
                  onClick={() => setRightTab("connection")}
                  class={cn(
                    "relative inline-flex h-8 items-center text-[13px] transition-colors outline-none focus-visible:text-[var(--dial-text-root)]",
                    rightTab() === "connection"
                      ? "font-semibold text-[var(--dial-text-root)] after:absolute after:inset-x-0 after:bottom-0 after:border-b-2 after:border-[var(--dial-accent)]"
                      : "font-medium text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]",
                  )}
                >
                  连接
                </button>
              </div>

              {/* Inspector Tab 1: Accounts */}
              <Show when={rightTab() === "accounts"}>
                <div
                  role="tabpanel"
                  aria-labelledby="provider-inspector-tab-accounts"
                  class="flex min-h-0 flex-1 flex-col"
                >
                  <AccountsSidebarPanel
                    detail={d()}
                    testingId={testingAccountId()}
                    cooldownSecondsLeft={runtime.cooldownSecondsLeft}
                    activeCountFor={runtime.activeCountFor}
                    onEdit={(acct) => {
                      setCreatingAccount(false);
                      setEditingAccountId(acct.id);
                      setAccountDrawerOpen(true);
                    }}
                    onCreate={() => {
                      setCreatingAccount(true);
                      setEditingAccountId(null);
                      setAccountDrawerOpen(true);
                    }}
                    onTest={(acct) => void handleTestAccount(acct)}
                    onConnect={() => setRightTab("connection")}
                  />
                </div>
              </Show>

              {/* Inspector Tab 2: Connection (100% Manual Save) */}
              <Show when={rightTab() === "connection"}>
                <div
                  role="tabpanel"
                  aria-labelledby="provider-inspector-tab-connection"
                  class="flex min-h-0 flex-1 flex-col"
                >
                  <div class="studio-scroller min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-4">
                    <DialSwitch
                      label="启用供应商"
                      aria-label="启用供应商"
                      checked={enabled()}
                      onCheckedChange={setEnabled}
                    />

                    <FormField label="供应商名称">
                      <Input
                        aria-label="供应商名称"
                        class="studio-card h-9 border border-[var(--dial-border-subtle)]"
                        value={name()}
                        onInput={(e) => setName(e.currentTarget.value)}
                      />
                    </FormField>

                    <Show when={(d().manifest.regions?.length ?? 0) > 1}>
                      <FormField label="区域">
                        <Select
                          aria-label="区域"
                          class="studio-card h-9 border border-[var(--dial-border-subtle)]"
                          value={region()}
                          onChange={(e) => setRegion(e.currentTarget.value)}
                        >
                          <For each={d().manifest.regions!}>
                            {(r) => <option value={r.id}>{r.label}</option>}
                          </For>
                        </Select>
                      </FormField>
                    </Show>

                    <Show when={endpointMode() !== "fixed"}>
                      <FormField label="Base URL" required={endpointMode() === "required"}>
                        <Input
                          mono
                          aria-label="Base URL"
                          class="studio-card h-9 border border-[var(--dial-border-subtle)]"
                          value={baseUrl()}
                          placeholder={d().manifest.default_endpoint || "默认官方地址"}
                          onInput={(e) => setBaseUrl(e.currentTarget.value)}
                        />
                      </FormField>
                    </Show>

                    <ConfigSchemaForm
                      fields={(d().manifest.config_schema || []).filter(
                        (f) => f.scope === "provider",
                      )}
                      values={settings()}
                      onValueChange={(k, v) => setSettings((prev) => ({ ...prev, [k]: v }))}
                    />

                    <Show when={d().manifest.homepage}>
                      <div class="flex items-center justify-between pt-1">
                        <span class="text-xs text-[var(--dial-text-tertiary)]">官方文档</span>
                        <a
                          href={d().manifest.homepage}
                          target="_blank"
                          rel="noreferrer"
                          class="inline-flex items-center gap-1 text-xs font-medium text-[var(--dial-accent)] hover:underline"
                        >
                          查看文档
                          <ExternalLinkIcon size={11} />
                        </a>
                      </div>
                    </Show>

                    <Show when={d().saved}>
                      <div class="flex items-center justify-between gap-3 border-t border-[var(--dial-border-subtle)] pt-4">
                        <span class="text-xs text-[var(--dial-text-tertiary)]">移除实例</span>
                        <ConfirmAction
                          danger
                          triggerVariant="danger"
                          triggerSize="sm"
                          title={`删除供应商实例「${d().provider.name || d().provider.id}」？`}
                          confirmLabel="确认删除"
                          onConfirm={async () => {
                            await api.deleteProvider(d().provider.id);
                            toast.success(`已删除 ${d().provider.id}`);
                            await props.refreshList();
                          }}
                        >
                          <TrashIcon size={12} />
                          删除实例
                        </ConfirmAction>
                      </div>
                    </Show>
                  </div>

                  {/* Pinned Bottom Connection Save Bar */}
                  <div class="flex shrink-0 items-center gap-2 border-t border-[var(--dial-border-subtle)] px-5 py-3.5">
                    <Button
                      variant="quiet"
                      class="h-9 w-[84px] shrink-0 text-xs"
                      disabled={!isConnDirty() || savingConn()}
                      onClick={resetConnectionDraft}
                    >
                      重置
                    </Button>
                    <Button
                      variant="accent"
                      class="h-9 flex-1 text-[13px]"
                      loading={savingConn()}
                      disabled={!isConnDirty()}
                      onClick={() => void saveConnection()}
                    >
                      保存连接
                    </Button>
                  </div>
                </div>
              </Show>
            </aside>

            {/* Account Add / Edit Slide-Over Drawer (100% Manual Save) */}
            <AccountDrawer
              open={accountDrawerOpen()}
              detail={d()}
              account={editingAccount()}
              creating={creatingAccount()}
              testingId={testingAccountId()}
              cooldownSecondsLeft={runtime.cooldownSecondsLeft}
              onClose={() => setAccountDrawerOpen(false)}
              onTest={(acct) => void handleTestAccount(acct)}
              onSaved={refreshCurrent}
            />

            {/* Custom / Compat Model Capability Drawer */}
            <ModelConfigDrawer
              open={modelDrawerOpen()}
              providerId={d().provider.id}
              manifest={d().manifest}
              editingModel={editingModel()}
              onClose={() => setModelDrawerOpen(false)}
              onSaved={refreshCurrent}
            />

            {/* Upstream Model Probe Dialog */}
            <ProbeModelsDialog
              open={probeOpen()}
              providerId={d().provider.id}
              onClose={() => setProbeOpen(false)}
              onManualAdd={openAddModelDrawer}
              onImported={refreshCurrent}
            />
          </div>
        )}
      </Show>
    </Show>
  );
}
