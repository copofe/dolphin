import { For, Show, createEffect, createMemo, createSignal } from "solid-js";
import {
  ApiError,
  api,
  type PlaygroundModel,
  type PlaygroundVoice,
  type RouteRecord,
  type RouteTarget,
} from "../../lib/api";
import { useQuery } from "../../lib/query";
import { invalidateRoutesAndModels, queryKeys } from "../../lib/queryKeys";
import { LoadError, Loading } from "../../components/RequestState";
import {
  AlertTriangleIcon,
  ArrowDownIcon,
  ArrowUpIcon,
  Button,
  ChevronRightIcon,
  ConfirmAction,
  Drawer,
  FormField,
  GitBranchIcon,
  Input,
  NumberInput,
  PlusIcon,
  RotateCcwIcon,
  SearchIcon,
  Select,
  Switch,
  Tag,
  TrashIcon,
  ZapIcon,
  cn,
  toast,
} from "../../ui";

const STRATEGY_LABEL: Record<RouteRecord["strategy"], string> = {
  failover: "主备顺延",
  weight: "权重灰度",
  lowest_ttfa: "最低首包延迟",
};

function rawModelIdOf(m: PlaygroundModel): string {
  if (m.model_id) return m.model_id;
  if (m.id.startsWith(`${m.provider}/`)) return m.id.slice(m.provider.length + 1);
  return m.id;
}

// @elyx design/screens/routes.elyx#RoutesListLight
export default function RoutesPage() {
  const routesQuery = useQuery({
    queryKey: queryKeys.routes,
    queryFn: () => api.listRoutes(),
  });
  const modelsQuery = useQuery({
    queryKey: queryKeys.models,
    queryFn: () => api.playgroundModels(),
  });
  const concurrencyQuery = useQuery({
    queryKey: queryKeys.concurrency,
    queryFn: () => api.concurrency(),
  });

  const routes = () => routesQuery.data()?.data ?? [];
  const allModels = () => modelsQuery.data()?.data ?? [];
  const allAccounts = () => concurrencyQuery.data()?.accounts ?? [];

  // Filter & search
  const [filter, setFilter] = createSignal<"all" | "asr" | "tts" | "pinned">("all");
  const [search, setSearch] = createSignal("");

  const counts = createMemo(() => {
    const list = routes();
    return {
      all: list.length,
      asr: list.filter((r) => r.type === "asr").length,
      tts: list.filter((r) => r.type === "tts").length,
      pinned: list.filter((r) => Boolean(r.pinned_target)).length,
    };
  });

  const visibleRoutes = createMemo(() => {
    const f = filter();
    const q = search().trim().toLowerCase();
    return routes().filter((r) => {
      if (f === "asr" && r.type !== "asr") return false;
      if (f === "tts" && r.type !== "tts") return false;
      if (f === "pinned" && !r.pinned_target) return false;
      if (q) {
        const matchId = r.id.toLowerCase().includes(q);
        const matchDesc = (r.description || "").toLowerCase().includes(q);
        const matchTarget = r.targets.some((t) =>
          `${t.provider_id}/${t.model_id}`.toLowerCase().includes(q),
        );
        if (!matchId && !matchDesc && !matchTarget) return false;
      }
      return true;
    });
  });

  const modelByPair = createMemo(() => {
    const map = new Map<string, PlaygroundModel>();
    for (const m of allModels()) {
      if (m.is_route) continue;
      map.set(`${m.provider}::${rawModelIdOf(m)}`, m);
    }
    return map;
  });

  // Voice cache per public model ID for TTS voice dropdowns
  const [voiceCache, setVoiceCache] = createSignal<Record<string, PlaygroundVoice[]>>({});
  const inflightVoices = new Set<string>();

  async function ensureVoices(publicModelID: string) {
    if (!publicModelID || voiceCache()[publicModelID] || inflightVoices.has(publicModelID)) return;
    inflightVoices.add(publicModelID);
    try {
      const res = await api.playgroundVoices(publicModelID);
      setVoiceCache((prev) => ({ ...prev, [publicModelID]: res.data ?? [] }));
    } catch {
      setVoiceCache((prev) => ({ ...prev, [publicModelID]: [] }));
    } finally {
      inflightVoices.delete(publicModelID);
    }
  }

  // Drawer editor state (100% manual save)
  const [showEditor, setShowEditor] = createSignal(false);
  const [editing, setEditing] = createSignal(false);
  const [saving, setSaving] = createSignal(false);
  const [routeId, setRouteId] = createSignal("asr/prod");
  const [routeType, setRouteType] = createSignal<"asr" | "tts">("asr");
  const [routeDesc, setRouteDesc] = createSignal("");
  const [routeStrategy, setRouteStrategy] = createSignal<"failover" | "weight" | "lowest_ttfa">(
    "failover",
  );
  const [routePinnedTarget, setRoutePinnedTarget] = createSignal("");
  const [routeOnUnsupported, setRouteOnUnsupported] = createSignal<"ignore" | "error">("ignore");
  const [routeEnabled, setRouteEnabled] = createSignal(true);
  const [routeTargets, setRouteTargets] = createSignal<RouteTarget[]>([
    { provider_id: "", model_id: "", account_id: "", voice_id: "", weight: 1 },
  ]);

  const [unpinningId, setUnpinningId] = createSignal<string | null>(null);

  const candidateModels = createMemo(() =>
    allModels().filter((m) => !m.is_route && m.type === routeType()),
  );

  // Load voices whenever TTS targets reference a model
  createEffect(
    () => {
      if (!showEditor() || routeType() !== "tts") return [] as string[];
      const ids: string[] = [];
      for (const t of routeTargets()) {
        const m = modelByPair().get(`${t.provider_id}::${t.model_id}`);
        if (m) ids.push(m.id);
      }
      return ids;
    },
    (ids) => {
      for (const id of ids) {
        void ensureVoices(id);
      }
    },
  );

  const ttsConsistencyWarnings = createMemo(() => {
    if (routeType() !== "tts") return [];
    const filled = routeTargets().filter((t) => t.provider_id && t.model_id);
    if (filled.length < 2) return [];
    const driverSet = new Set<string>();
    const providerSet = new Set<string>();
    for (const t of filled) {
      providerSet.add(t.provider_id);
      const m = modelByPair().get(`${t.provider_id}::${t.model_id}`);
      if (m) driverSet.add(m.driver);
    }
    const crossVendor = driverSet.size > 1 || (providerSet.size > 1 && !driverSet.has("openai"));
    if (!crossVendor) return [];
    const warnings: string[] = [];
    if (filled.some((t) => !t.voice_id?.trim())) {
      warnings.push("跨供应商 TTS 目标存在透传音色，建议分别绑定映射音色");
    }
    if (routeStrategy() === "weight" || routeStrategy() === "lowest_ttfa") {
      warnings.push(`跨供应商 TTS 使用「${STRATEGY_LABEL[routeStrategy()]}」可能导致相邻请求音色不一致`);
    }
    return warnings;
  });

  function refreshAll() {
    invalidateRoutesAndModels();
  }

  function openCreate() {
    setEditing(false);
    setRouteId("asr/prod");
    setRouteType("asr");
    setRouteDesc("");
    setRouteStrategy("failover");
    setRoutePinnedTarget("");
    setRouteOnUnsupported("ignore");
    setRouteEnabled(true);
    setRouteTargets([{ provider_id: "", model_id: "", account_id: "", voice_id: "", weight: 1 }]);
    setShowEditor(true);
  }

  function openEdit(r: RouteRecord) {
    setEditing(true);
    setRouteId(r.id);
    setRouteType(r.type);
    setRouteDesc(r.description || "");
    setRouteStrategy(r.strategy || "failover");
    setRoutePinnedTarget(r.pinned_target || "");
    setRouteOnUnsupported(r.on_unsupported_param || "ignore");
    setRouteEnabled(r.enabled);
    setRouteTargets(
      r.targets.length > 0
        ? r.targets.map((t) => ({
            provider_id: t.provider_id,
            model_id: t.model_id,
            account_id: t.account_id || "",
            voice_id: t.voice_id || "",
            weight: t.weight && t.weight > 0 ? t.weight : 1,
          }))
        : [{ provider_id: "", model_id: "", account_id: "", voice_id: "", weight: 1 }],
    );
    setShowEditor(true);
  }

  function moveTarget(idx: number, delta: number) {
    setRouteTargets((prev) => {
      const next = [...prev];
      const to = idx + delta;
      if (to < 0 || to >= next.length) return prev;
      [next[idx], next[to]] = [next[to], next[idx]];
      return next;
    });
  }

  async function saveRoute() {
    const cleanTargets = routeTargets()
      .filter((t) => t.provider_id && t.model_id)
      .map((t) => ({
        provider_id: t.provider_id,
        model_id: t.model_id,
        account_id: t.account_id?.trim() || undefined,
        voice_id: routeType() === "tts" ? t.voice_id?.trim() || undefined : undefined,
        weight: t.weight && t.weight > 0 ? t.weight : 1,
      }));
    if (!routeId().trim() || cleanTargets.length === 0) {
      toast.error("请填写路由 ID 并至少选择一个目标模型");
      return;
    }
    const validRefs = new Set(cleanTargets.map((t) => `${t.provider_id}/${t.model_id}`));
    const pinned = validRefs.has(routePinnedTarget()) ? routePinnedTarget() : "";

    setSaving(true);
    try {
      await api.upsertRoute({
        id: routeId().trim(),
        type: routeType(),
        description: routeDesc().trim(),
        strategy: routeStrategy(),
        pinned_target: pinned,
        on_unsupported_param: routeOnUnsupported(),
        targets: cleanTargets,
        enabled: routeEnabled(),
      });
      setShowEditor(false);
      await refreshAll();
      toast.success(`已保存路由 ${routeId().trim()}`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "保存失败");
    } finally {
      setSaving(false);
    }
  }

  async function unpinRoute(r: RouteRecord) {
    setUnpinningId(r.id);
    try {
      await api.pinRoute(r.id, "");
      await refreshAll();
      toast.success(`已解除 ${r.id} 流量锁定`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "解锁失败");
    } finally {
      setUnpinningId(null);
    }
  }

  function accountsForProvider(providerID: string) {
    return allAccounts().filter((a) => a.provider_id === providerID && a.enabled);
  }

  function voicesForPair(providerID: string, modelID: string): PlaygroundVoice[] {
    const m = modelByPair().get(`${providerID}::${modelID}`);
    if (!m) return [];
    return voiceCache()[m.id] ?? [];
  }

  return (
    <Show
      when={!routesQuery.isPending()}
      fallback={
        <div class="p-8">
          <Loading />
        </div>
      }
    >
      <Show
        when={!routesQuery.isError()}
        fallback={
          <div class="p-8">
            <LoadError message="无法加载模型路由" retry={() => void routesQuery.refetch()} />
          </div>
        }
      >
        <div class="flex h-full min-h-[calc(100dvh-56px)] flex-col gap-[18px] px-5 py-6 sm:px-8 md:min-h-0">
          {/* Top Single-Row Filter & Action Bar */}
          <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
            <div role="group" aria-label="路由筛选" class="flex flex-wrap items-center gap-1.5">
              <For
                each={[
                  ["all", "全部", counts().all, false],
                  ["asr", "ASR", counts().asr, false],
                  ["tts", "TTS", counts().tts, false],
                  ["pinned", "手动锁定", counts().pinned, true],
                ] as const}
              >
                {([value, label, count, warn]) => {
                  const active = () => filter() === value;
                  return (
                    <button
                      type="button"
                      aria-pressed={active() ? "true" : "false"}
                      onClick={() => setFilter(value)}
                      class={cn(
                        "inline-flex h-[26px] items-center gap-1 rounded-full text-xs transition-colors",
                        active()
                          ? "border border-[var(--dial-accent)] bg-[var(--dial-accent-bg)] px-2.5 font-semibold text-[var(--dial-accent)]"
                          : "px-1.5 text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
                      )}
                    >
                      <span>{label}</span>
                      <span
                        class={cn(
                          "font-mono text-[11px] tabular-nums",
                          active()
                            ? "text-[var(--dial-accent)]"
                            : warn && count > 0
                              ? "text-[var(--dial-warning)]"
                              : "text-[var(--dial-text-tertiary)]",
                        )}
                      >
                        {count}
                      </span>
                    </button>
                  );
                }}
              </For>
            </div>

            <div class="flex w-full items-center gap-2.5 sm:w-auto">
              <Show when={routes().length > 0}>
                <div class="relative flex h-[30px] min-w-0 flex-1 items-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2.5 transition-colors focus-within:bg-[var(--dial-surface-hover)] sm:w-[248px] sm:flex-none">
                  <SearchIcon
                    size={13}
                    class="mr-1.5 shrink-0 text-[var(--dial-text-tertiary)]"
                  />
                  <input
                    type="search"
                    aria-label="搜索模型路由"
                    value={search()}
                    onInput={(e) => setSearch(e.currentTarget.value)}
                    placeholder="搜索路由 ID 或目标模型"
                    class="w-full bg-transparent text-xs text-[var(--dial-text-root)] placeholder:text-[var(--dial-text-tertiary)] outline-none"
                  />
                  <Show when={search().length > 0}>
                    <button
                      type="button"
                      aria-label="清空路由搜索"
                      onClick={() => setSearch("")}
                      class="ml-1 text-[11px] text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]"
                    >
                      ×
                    </button>
                  </Show>
                </div>
              </Show>

              <Button
                variant="accent"
                size="sm"
                class="h-[30px] shrink-0 px-3 text-xs"
                onClick={openCreate}
              >
                <PlusIcon size={13} />
                新建路由
              </Button>
            </div>
          </div>

          {/* Table / Empty States */}
          <Show
            when={routes().length > 0}
            fallback={
              <div class="flex flex-1 items-center justify-center py-16">
                <p class="text-xs text-[var(--dial-text-tertiary)]">暂无模型路由</p>
              </div>
            }
          >
            <Show
              when={visibleRoutes().length > 0}
              fallback={
                <div class="flex flex-1 items-center justify-center py-16">
                  <div class="flex items-center gap-2 text-xs text-[var(--dial-text-tertiary)]">
                    <span>无匹配路由</span>
                    <button
                      type="button"
                      onClick={() => {
                        setFilter("all");
                        setSearch("");
                      }}
                      class="font-medium text-[var(--dial-text-secondary)] underline-offset-4 hover:text-[var(--dial-text-root)] hover:underline"
                    >
                      清空筛选
                    </button>
                  </div>
                </div>
              }
            >
              <div
                tabindex={0}
                role="region"
                aria-label="模型路由列表"
                class="voice-table-wrapper studio-scroller min-h-0 flex-1 pr-0.5 outline-none"
              >
                <table class="voice-table">
                  <thead class="studio-stage">
                    <tr class="text-left text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                      <th class="w-[216px] border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 pl-3.5 font-medium">
                        路由
                      </th>
                      <th class="w-[64px] border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 font-medium">
                        类型
                      </th>
                      <th class="w-[144px] border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 font-medium">
                        调度策略
                      </th>
                      <th class="border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 font-medium">
                        目标模型池
                      </th>
                      <th class="w-[96px] border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 font-medium">
                        状态
                      </th>
                      <th class="w-[152px] border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 text-right font-medium">
                        操作
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    <For each={visibleRoutes()}>
                      {(r) => {
                        const totalWeight = () =>
                          r.targets.reduce(
                            (acc, t) => acc + (t.weight && t.weight > 0 ? t.weight : 1),
                            0,
                          );
                        const isPinnedRoute = () => Boolean(r.pinned_target);
                        const isMuted = () => !r.enabled;

                        return (
                          <tr
                            onClick={() => openEdit(r)}
                            class={cn(
                              "group cursor-pointer border-b border-[var(--dial-border-subtle)] transition-colors hover:bg-[var(--dial-surface-subtle)]",
                              isMuted() && "opacity-70",
                            )}
                          >
                            {/* 路由 */}
                            <th scope="row" class="py-3 pr-3.5 pl-3.5 text-left align-middle font-normal">
                              <div class="flex min-w-[168px] items-center gap-2.5">
                                <span
                                  class={cn(
                                    "grid size-8 shrink-0 place-items-center rounded-[8px]",
                                    isPinnedRoute()
                                      ? "bg-[var(--dial-warning-bg)] text-[var(--dial-warning)]"
                                      : "bg-[var(--dial-surface)] text-[var(--dial-text-label)]",
                                  )}
                                >
                                  <GitBranchIcon size={15} />
                                </span>
                                <div class="min-w-0">
                                  <div class="truncate font-mono text-[13px] font-semibold text-[var(--dial-text-root)]">
                                    {r.id}
                                  </div>
                                  <Show when={r.description}>
                                    <div class="truncate text-[11px] text-[var(--dial-text-tertiary)]">
                                      {r.description}
                                    </div>
                                  </Show>
                                </div>
                              </div>
                            </th>

                            {/* 类型 */}
                            <td data-label="类型" class="py-3 pr-3.5 align-middle">
                              <Tag
                                size="sm"
                                palette={
                                  isMuted() ? "neutral" : r.type === "tts" ? "success" : "info"
                                }
                                class="font-mono"
                              >
                                {r.type.toUpperCase()}
                              </Tag>
                            </td>

                            {/* 调度策略 */}
                            <td data-label="调度策略" class="py-3 pr-3.5 align-middle">
                              <div class="text-xs font-medium text-[var(--dial-text-root)]">
                                {STRATEGY_LABEL[r.strategy] || r.strategy}
                              </div>
                              <div
                                class={cn(
                                  "mt-0.5 text-[11px]",
                                  r.on_unsupported_param === "error"
                                    ? "text-[var(--dial-warning)]"
                                    : "text-[var(--dial-text-tertiary)]",
                                )}
                              >
                                不支持参数：{r.on_unsupported_param === "error" ? "报错" : "忽略"}
                              </div>
                            </td>

                            {/* 目标模型池 */}
                            <td data-label="目标模型池" class="py-3 pr-3.5 align-middle">
                              <div class="flex max-w-[480px] flex-col gap-1">
                                <For each={r.targets}>
                                  {(t, idx) => {
                                    const ref = `${t.provider_id}/${t.model_id}`;
                                    const isPinned = () => r.pinned_target === ref;
                                    const w = () => (t.weight && t.weight > 0 ? t.weight : 1);
                                    const pct = () =>
                                      Math.round((100 * w()) / Math.max(1, totalWeight()));

                                    return (
                                      <div
                                        class={cn(
                                          "flex h-[26px] items-center justify-between gap-2 rounded-[6px] border px-2 text-[11px]",
                                          isPinned()
                                            ? "border-[var(--dial-warning-border)] bg-[var(--dial-warning-bg)]"
                                            : "border-[var(--dial-border-subtle)] bg-[var(--dial-surface-subtle)]",
                                        )}
                                      >
                                        <div class="flex min-w-0 items-center gap-1.5">
                                          <span
                                            class={cn(
                                              "shrink-0 font-mono text-[10px]",
                                              isPinned()
                                                ? "font-semibold text-[var(--dial-warning)]"
                                                : "text-[var(--dial-text-tertiary)]",
                                            )}
                                          >
                                            #{idx() + 1}
                                          </span>
                                          <span class="truncate font-mono text-[var(--dial-text-root)]">
                                            {ref}
                                          </span>
                                          <Show when={t.account_id}>
                                            <span class="hidden shrink-0 rounded-[4px] bg-[var(--dial-surface)] px-1 font-mono text-[10px] text-[var(--dial-text-secondary)] xl:inline">
                                              {t.account_id}
                                            </span>
                                          </Show>
                                          <Show when={r.type === "tts"}>
                                            <Show
                                              when={t.voice_id}
                                              fallback={
                                                <span class="shrink-0 text-[10px] text-[var(--dial-text-tertiary)]">
                                                  透传音色
                                                </span>
                                              }
                                            >
                                              <span class="shrink-0 rounded-[4px] bg-[var(--dial-surface)] px-1 font-mono text-[10px] text-[var(--dial-text-secondary)]">
                                                {t.voice_id}
                                              </span>
                                            </Show>
                                          </Show>
                                        </div>

                                        <div class="shrink-0">
                                          <Show
                                            when={isPinned()}
                                            fallback={
                                              <Show
                                                when={isPinnedRoute()}
                                                fallback={
                                                  <Show
                                                    when={r.strategy === "weight"}
                                                    fallback={
                                                      <span class="text-[10px] text-[var(--dial-text-tertiary)]">
                                                        {t.account_id ? "指定账号" : "账号池"}
                                                      </span>
                                                    }
                                                  >
                                                    <span class="font-mono text-[11px] tabular-nums text-[var(--dial-text-secondary)]">
                                                      {pct()}%
                                                    </span>
                                                  </Show>
                                                }
                                              >
                                                <span class="text-[10px] text-[var(--dial-text-tertiary)]">
                                                  暂停
                                                </span>
                                              </Show>
                                            }
                                          >
                                            <span class="inline-flex items-center gap-0.5 font-medium text-[var(--dial-warning)]">
                                              <ZapIcon size={10} />
                                              已锁定
                                            </span>
                                          </Show>
                                        </div>
                                      </div>
                                    );
                                  }}
                                </For>
                              </div>
                            </td>

                            {/* 状态 */}
                            <td data-label="状态" class="py-3 pr-3.5 align-middle">
                              <Tag
                                size="sm"
                                dot
                                palette={
                                  !r.enabled
                                    ? "neutral"
                                    : isPinnedRoute()
                                      ? "warning"
                                      : "success"
                                }
                              >
                                {!r.enabled ? "已停用" : isPinnedRoute() ? "已锁定" : "运行中"}
                              </Tag>
                            </td>

                            {/* 操作 */}
                            <td class="py-3 pr-3.5 text-right align-middle">
                              <div
                                class="inline-flex items-center justify-end gap-1.5"
                                onClick={(e) => e.stopPropagation()}
                              >
                                <Show when={isPinnedRoute()}>
                                  <Button
                                    size="sm"
                                    variant="quiet"
                                    loading={unpinningId() === r.id}
                                    class="h-7 bg-[var(--dial-warning-bg)] px-2 text-[11px] font-semibold text-[var(--dial-warning)] hover:brightness-95"
                                    onClick={() => void unpinRoute(r)}
                                  >
                                    <RotateCcwIcon size={11} />
                                    解锁
                                  </Button>
                                </Show>

                                <Button
                                  size="sm"
                                  variant="surface"
                                  class="h-7 px-2.5 text-xs"
                                  onClick={() => openEdit(r)}
                                >
                                  配置
                                  <ChevronRightIcon size={12} />
                                </Button>

                                <ConfirmAction
                                  title={`删除模型路由「${r.id}」？`}
                                  danger
                                  triggerVariant="ghost"
                                  triggerSize="icon-sm"
                                  aria-label={`删除路由 ${r.id}`}
                                  onConfirm={async () => {
                                    await api.deleteRoute(r.id);
                                    await refreshAll();
                                    toast.success(`已删除模型路由 ${r.id}`);
                                  }}
                                >
                                  <TrashIcon size={13} class="text-[var(--dial-error)]" />
                                </ConfirmAction>
                              </div>
                            </td>
                          </tr>
                        );
                      }}
                    </For>
                  </tbody>
                </table>
              </div>
            </Show>
          </Show>

          {/* 560px Studio Route Editor Drawer (Pure Manual Save) */}
          <Drawer
            open={showEditor()}
            onOpenChange={(open) => {
              if (!open && !saving()) setShowEditor(false);
            }}
            title={editing() ? routeId() : "新建模型路由"}
            badge={
              <Show when={editing()}>
                <Tag
                  size="sm"
                  palette={routeType() === "tts" ? "success" : "info"}
                  class="font-mono"
                >
                  {routeType().toUpperCase()}
                </Tag>
              </Show>
            }
            class="w-[min(560px,94vw)]"
            bodyClass="space-y-4 px-6 py-5"
            footer={
              <div class="flex w-full items-center justify-between gap-2">
                <div>
                  <Show when={editing()}>
                    <ConfirmAction
                      title={`删除模型路由「${routeId()}」？`}
                      danger
                      triggerVariant="ghost"
                      triggerSize="sm"
                      onConfirm={async () => {
                        const id = routeId();
                        await api.deleteRoute(id);
                        setShowEditor(false);
                        await refreshAll();
                        toast.success(`已删除模型路由 ${id}`);
                      }}
                    >
                      <TrashIcon size={13} class="text-[var(--dial-error)]" />
                      <span class="text-[var(--dial-error)]">删除路由</span>
                    </ConfirmAction>
                  </Show>
                </div>
                <div class="flex items-center gap-2">
                  <Button
                    variant="quiet"
                    size="sm"
                    disabled={saving()}
                    onClick={() => setShowEditor(false)}
                  >
                    取消
                  </Button>
                  <Button
                    variant="accent"
                    size="sm"
                    loading={saving()}
                    onClick={() => void saveRoute()}
                  >
                    保存路由
                  </Button>
                </div>
              </div>
            }
          >
            {/* Enable toggle (staged) */}
            <div class="flex h-10 items-center justify-between rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3.5">
              <span class="text-[13px] font-medium text-[var(--dial-text-root)]">启用路由</span>
              <Switch
                checked={routeEnabled()}
                aria-label="启用路由"
                onCheckedChange={setRouteEnabled}
              />
            </div>

            <Show when={!editing()}>
              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <FormField label="路由 ID" required>
                  <Input
                    mono
                    value={routeId()}
                    placeholder="asr/prod 或 tts/narrator"
                    onInput={(e) => setRouteId(e.currentTarget.value)}
                  />
                </FormField>
                <FormField label="类型">
                  <Select
                    value={routeType()}
                    onChange={(e) => {
                      const t = e.currentTarget.value as "asr" | "tts";
                      setRouteType(t);
                      setRouteId(t === "asr" ? "asr/prod" : "tts/default");
                      setRoutePinnedTarget("");
                      setRouteTargets([
                        { provider_id: "", model_id: "", account_id: "", voice_id: "", weight: 1 },
                      ]);
                    }}
                  >
                    <option value="asr">ASR 语音识别</option>
                    <option value="tts">TTS 语音合成</option>
                  </Select>
                </FormField>
              </div>
            </Show>

            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <FormField label="调度策略">
                <Select
                  value={routeStrategy()}
                  onChange={(e) =>
                    setRouteStrategy(
                      e.currentTarget.value as "failover" | "weight" | "lowest_ttfa",
                    )
                  }
                >
                  <option value="failover">主备顺延 (failover)</option>
                  <option value="weight">权重灰度 (weight)</option>
                  <option value="lowest_ttfa">最低首包延迟 (lowest_ttfa)</option>
                </Select>
              </FormField>
              <FormField label="不支持参数">
                <Select
                  value={routeOnUnsupported()}
                  onChange={(e) =>
                    setRouteOnUnsupported(e.currentTarget.value as "ignore" | "error")
                  }
                >
                  <option value="ignore">忽略并记入响应头</option>
                  <option value="error">严格报错 422</option>
                </Select>
              </FormField>
            </div>

            <FormField label="备注">
              <Input
                value={routeDesc()}
                placeholder="可选"
                onInput={(e) => setRouteDesc(e.currentTarget.value)}
              />
            </FormField>

            <Show when={ttsConsistencyWarnings().length > 0}>
              <div class="flex items-start gap-2 rounded-[var(--dial-radius)] border border-[var(--dial-warning-border)] bg-[var(--dial-warning-bg)] px-3 py-2 text-xs text-[var(--dial-warning)]">
                <AlertTriangleIcon size={14} class="mt-0.5 shrink-0" />
                <div class="space-y-0.5">
                  <For each={ttsConsistencyWarnings()}>{(w) => <p>{w}</p>}</For>
                </div>
              </div>
            </Show>

            {/* Target model pool */}
            <div class="space-y-2.5 border-t border-[var(--dial-border-subtle)] pt-4">
              <div class="flex items-center justify-between">
                <span class="text-xs font-semibold text-[var(--dial-text-root)]">
                  目标模型池 ({routeTargets().length})
                </span>
                <Button
                  size="sm"
                  variant="surface"
                  class="h-[26px] px-2.5 text-[11px]"
                  onClick={() =>
                    setRouteTargets((prev) => [
                      ...prev,
                      { provider_id: "", model_id: "", account_id: "", voice_id: "", weight: 1 },
                    ])
                  }
                >
                  <PlusIcon size={12} />
                  添加目标
                </Button>
              </div>

              <For each={routeTargets()}>
                {(t, idx) => {
                  const ref = () =>
                    t.provider_id && t.model_id ? `${t.provider_id}/${t.model_id}` : "";
                  const isPinned = () => Boolean(ref()) && routePinnedTarget() === ref();
                  const accounts = () => accountsForProvider(t.provider_id);
                  const voices = () => voicesForPair(t.provider_id, t.model_id);
                  const selectedVoiceInList = () =>
                    !t.voice_id || voices().some((v) => v.id === t.voice_id);

                  return (
                    <div
                      class={cn(
                        "space-y-2 rounded-[var(--dial-radius-card-sm)] border p-3 transition-colors",
                        isPinned()
                          ? "border-[var(--dial-warning-border)] bg-[var(--dial-warning-bg)]/40"
                          : "border-[var(--dial-border-subtle)] bg-[var(--dial-bg-elevated)]",
                      )}
                    >
                      <div class="flex flex-wrap items-center gap-1.5">
                        <Select
                          class="min-w-[200px] flex-1 font-mono text-xs"
                          value={
                            t.provider_id && t.model_id ? `${t.provider_id}::${t.model_id}` : ""
                          }
                          onChange={(e) => {
                            const val = e.currentTarget.value;
                            const sep = val.indexOf("::");
                            const pid = sep >= 0 ? val.slice(0, sep) : "";
                            const mid = sep >= 0 ? val.slice(sep + 2) : "";
                            setRouteTargets((prev) =>
                              prev.map((item, i) =>
                                i === idx()
                                  ? {
                                      ...item,
                                      provider_id: pid,
                                      model_id: mid,
                                      account_id: "",
                                      voice_id: "",
                                    }
                                  : item,
                              ),
                            );
                          }}
                        >
                          <option value="">选择已启用模型...</option>
                          <For each={candidateModels()}>
                            {(m) => {
                              const raw = rawModelIdOf(m);
                              return (
                                <option value={`${m.provider}::${raw}`}>
                                  {`${m.id} (${m.display_name})`}
                                </option>
                              );
                            }}
                          </For>
                        </Select>

                        <Show when={routeStrategy() === "weight"}>
                          <div class="w-[74px]">
                            <NumberInput
                              min={1}
                              max={1000}
                              value={String(t.weight || 1)}
                              aria-label="权重"
                              placeholder="权重"
                              onChange={(val) => {
                                const n = Number.parseInt(val, 10);
                                setRouteTargets((prev) =>
                                  prev.map((item, i) =>
                                    i === idx()
                                      ? { ...item, weight: Number.isFinite(n) && n > 0 ? n : 1 }
                                      : item,
                                  ),
                                );
                              }}
                            />
                          </div>
                        </Show>

                        <div class="flex items-center gap-0.5">
                          <Button
                            size="icon-sm"
                            variant={isPinned() ? "quiet" : "ghost"}
                            disabled={!ref()}
                            aria-pressed={isPinned() ? "true" : "false"}
                            title={isPinned() ? "取消锁定此目标" : "锁定全部流量至此目标"}
                            class={
                              isPinned()
                                ? "bg-[var(--dial-warning-bg)] text-[var(--dial-warning)]"
                                : undefined
                            }
                            onClick={() => {
                              const targetRef = ref();
                              if (!targetRef) return;
                              setRoutePinnedTarget((cur) => (cur === targetRef ? "" : targetRef));
                            }}
                          >
                            <ZapIcon size={13} />
                          </Button>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            disabled={idx() === 0}
                            title="上移优先级"
                            onClick={() => moveTarget(idx(), -1)}
                          >
                            <ArrowUpIcon size={13} />
                          </Button>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            disabled={idx() === routeTargets().length - 1}
                            title="下移优先级"
                            onClick={() => moveTarget(idx(), 1)}
                          >
                            <ArrowDownIcon size={13} />
                          </Button>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            disabled={routeTargets().length <= 1}
                            title="移除目标"
                            onClick={() =>
                              setRouteTargets((prev) => prev.filter((_, i) => i !== idx()))
                            }
                          >
                            <TrashIcon size={13} class="text-[var(--dial-error)]" />
                          </Button>
                        </div>
                      </div>

                      <Show
                        when={
                          accounts().length > 1 ||
                          (routeType() === "tts" && t.provider_id && t.model_id)
                        }
                      >
                        <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
                          <Show when={accounts().length > 1}>
                            <Select
                              size="sm"
                              value={t.account_id || ""}
                              onChange={(e) =>
                                setRouteTargets((prev) =>
                                  prev.map((item, i) =>
                                    i === idx()
                                      ? { ...item, account_id: e.currentTarget.value }
                                      : item,
                                  ),
                                )
                              }
                            >
                              <option value="">账号：自动调度</option>
                              <For each={accounts()}>
                                {(ac) => (
                                  <option value={ac.id}>
                                    账号：{ac.name} ({ac.id})
                                  </option>
                                )}
                              </For>
                            </Select>
                          </Show>

                          <Show when={routeType() === "tts" && t.provider_id && t.model_id}>
                            <div
                              class={cn(
                                "flex gap-1.5",
                                accounts().length <= 1 && "sm:col-span-2",
                              )}
                            >
                              <Show when={voices().length > 0}>
                                <Select
                                  size="sm"
                                  class="min-w-0 flex-1"
                                  value={
                                    selectedVoiceInList() ? t.voice_id || "" : "__custom__"
                                  }
                                  onChange={(e) => {
                                    const val = e.currentTarget.value;
                                    if (val === "__custom__") return;
                                    setRouteTargets((prev) =>
                                      prev.map((item, i) =>
                                        i === idx() ? { ...item, voice_id: val } : item,
                                      ),
                                    );
                                  }}
                                >
                                  <option value="">音色：透传（不覆盖）</option>
                                  <For each={voices()}>
                                    {(v) => (
                                      <option value={v.id}>
                                        {v.display_name || v.id} ({v.id})
                                      </option>
                                    )}
                                  </For>
                                  <Show when={!selectedVoiceInList()}>
                                    <option value="__custom__">自定义：{t.voice_id}</option>
                                  </Show>
                                </Select>
                              </Show>
                              <Input
                                mono
                                class={voices().length > 0 ? "w-36 text-xs" : "flex-1 text-xs"}
                                value={t.voice_id || ""}
                                placeholder="映射音色 ID"
                                onInput={(e) =>
                                  setRouteTargets((prev) =>
                                    prev.map((item, i) =>
                                      i === idx()
                                        ? { ...item, voice_id: e.currentTarget.value }
                                        : item,
                                    ),
                                  )
                                }
                              />
                            </div>
                          </Show>
                        </div>
                      </Show>
                    </div>
                  );
                }}
              </For>
            </div>
          </Drawer>
        </div>
      </Show>
    </Show>
  );
}
