import { useNavigate, useSearchParams } from "@solidjs/router";
import { For, Show, createEffect, createMemo, createSignal } from "solid-js";
import {
  AudioLinesIcon,
  Button,
  ChevronRightIcon,
  MicIcon,
  PlusIcon,
  SearchIcon,
  Select,
  Tag,
  cn,
} from "../../ui";
import { LoadError, Loading } from "../../components/RequestState";
import { api } from "../../lib/api";
import { queryClient, useQuery } from "../../lib/query";
import { queryKeys } from "../../lib/queryKeys";
import { AddProviderDialog } from "./AddProviderDialog";
import { ProviderEditor } from "./ProviderEditor";
import { ProviderIcon } from "./ProviderIcon";

const baseCategories = [
  ["builtin", "官方云供应商"],
  ["compat", "OpenAI 兼容"],
] as const;

type ProviderCategory = "builtin" | "compat" | "plugin";
type InstanceStatus = "running" | "pending" | "disabled" | "error";

async function fetchWorkspace() {
  const [drivers, summaries] = await Promise.all([
    api.listDrivers(),
    api.listProviders(),
  ]);
  const manifests = new Map(drivers.data.map((driver) => [driver.id, driver]));
  const countByDriver: Record<string, number> = {};

  const instances = summaries.data.map((summary) => {
    const p = summary.provider;
    countByDriver[p.driver_id] = (countByDriver[p.driver_id] || 0) + 1;
    const driver = manifests.get(p.driver_id);

    let status: InstanceStatus = "running";
    let statusLabel = "运行中";
    let statusPalette: "success" | "warning" | "danger" | "neutral" = "success";

    if (!p.enabled) {
      status = "disabled";
      statusLabel = "已停用";
      statusPalette = "neutral";
    } else if (!summary.driver_loaded) {
      status = "error";
      statusLabel = "驱动未加载";
      statusPalette = "danger";
    } else if ((summary.warning_models ?? 0) > 0 || (summary.cooling_accounts ?? 0) > 0) {
      status = "pending";
      statusLabel = "需检查";
      statusPalette = "warning";
    } else if (!summary.configured) {
      status = "pending";
      statusLabel = "待添加账号";
      statusPalette = "warning";
    } else if (summary.enabled_models === 0) {
      status = "pending";
      statusLabel = "待开启模型";
      statusPalette = "neutral";
    }

    const regionLabel =
      driver?.regions?.find((r) => r.id === p.region)?.label || p.region || "";

    return {
      id: p.id,
      driverId: p.driver_id,
      driverName: driver?.name || p.driver_id,
      name: p.name || driver?.name || p.id,
      category: (driver?.category ?? "compat") as ProviderCategory,
      configured: summary.configured,
      enabled: p.enabled,
      driverLoaded: summary.driver_loaded,
      warning: summary.warning_models ?? 0,
      enabledModels: summary.enabled_models,
      enabledTTS: summary.enabled_tts_models ?? 0,
      enabledASR: summary.enabled_asr_models ?? 0,
      totalModels: summary.total_models ?? 0,
      accounts: summary.active_accounts,
      coolingAccounts: summary.cooling_accounts ?? 0,
      optionalAuth: Boolean(driver?.optional_auth),
      endpointHint: p.base_url || regionLabel || driver?.default_endpoint || "",
      status,
      statusLabel,
      statusPalette,
    };
  });

  return {
    instances,
    countByDriver,
    drivers: drivers.data,
  };
}

// @elyx design/screens/providers.elyx#ProvidersListLight
export default function ProvidersPage() {
  const workspace = useQuery({ queryKey: queryKeys.providersWorkspace, queryFn: fetchWorkspace });
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const [search, setSearch] = createSignal("");
  const [statusFilter, setStatusFilter] = createSignal<"all" | "running" | "pending" | "disabled">(
    "all",
  );
  const [category, setCategory] = createSignal("");
  const [showAddDialog, setShowAddDialog] = createSignal(false);
  const [addInitialDriver, setAddInitialDriver] = createSignal<string | undefined>(undefined);
  const [initialDetailTab, setInitialDetailTab] = createSignal<
    "accounts" | "models" | "connection" | undefined
  >(undefined);

  createEffect(
    () => {
      const addParam = params.add;
      const driverId = Array.isArray(addParam) ? addParam[0] : addParam;
      return driverId && workspace.data() ? driverId : undefined;
    },
    (driverId) => {
      if (driverId) {
        setAddInitialDriver(driverId);
        setShowAddDialog(true);
        setParams({ add: undefined }, { replace: true });
      }
    },
  );

  const selectedId = () => {
    const raw = params.id;
    return Array.isArray(raw) ? raw[0] : raw;
  };

  const selected = createMemo(() => {
    const ws = workspace.data();
    const id = selectedId();
    if (!ws || !id) return undefined;
    return ws.instances.find((item) => item.id === id);
  });

  const runningCount = createMemo(
    () => (workspace.data()?.instances ?? []).filter((e) => e.status === "running").length,
  );
  const pendingCount = createMemo(
    () =>
      (workspace.data()?.instances ?? []).filter(
        (e) => e.status === "pending" || e.status === "error",
      ).length,
  );
  const disabledCount = createMemo(
    () => (workspace.data()?.instances ?? []).filter((e) => e.status === "disabled").length,
  );

  const visible = createMemo(() => {
    const list = workspace.data()?.instances ?? [];
    const q = search().trim().toLowerCase();
    const cat = category();
    const sf = statusFilter();
    return list.filter((entry) => {
      if (cat && entry.category !== cat) return false;
      if (sf === "running" && entry.status !== "running") return false;
      if (sf === "pending" && entry.status !== "pending" && entry.status !== "error") return false;
      if (sf === "disabled" && entry.status !== "disabled") return false;
      if (
        q &&
        ![entry.name, entry.id, entry.driverId, entry.driverName, entry.endpointHint].some((v) =>
          v.toLowerCase().includes(q),
        )
      ) {
        return false;
      }
      return true;
    });
  });

  function openAddWithTemplate(driverId?: string) {
    setAddInitialDriver(driverId);
    setShowAddDialog(true);
  }

  function openProvider(id: string, tab?: "accounts" | "models" | "connection") {
    setInitialDetailTab(tab);
    setParams({ id });
  }

  const categoryOptions = createMemo(() => {
    const hasPlugin = (workspace.data()?.instances ?? []).some((e) => e.category === "plugin");
    return hasPlugin ? ([...baseCategories, ["plugin", "扩展驱动"]] as const) : baseCategories;
  });

  return (
    <Show
      when={!workspace.isLoading()}
      fallback={
        <div class="p-8">
          <Loading />
        </div>
      }
    >
      <Show
        when={workspace.data()}
        fallback={
          <div class="p-8">
            <LoadError message="无法加载供应商列表" retry={() => void workspace.refetch()} />
          </div>
        }
      >
        {(ws) => (
          <Show
            when={selected()}
            fallback={
              <div class="flex h-full min-h-[calc(100dvh-56px)] flex-col gap-[18px] px-5 py-6 sm:px-8 md:min-h-0">
                {/* Top Single-Row Filter & Action Bar */}
                <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
                  <div class="flex flex-wrap items-center gap-2.5">
                    <div
                      role="group"
                      aria-label="实例状态"
                      class="flex flex-wrap items-center gap-1.5"
                    >
                      <For
                        each={[
                          ["all", "全部", ws().instances.length, false],
                          ["running", "运行中", runningCount(), false],
                          ["pending", "待完善", pendingCount(), true],
                          ["disabled", "已停用", disabledCount(), false],
                        ] as const}
                      >
                        {([value, label, count, warn]) => {
                          const active = () => statusFilter() === value;
                          return (
                            <button
                              type="button"
                              aria-pressed={active() ? "true" : "false"}
                              onClick={() => setStatusFilter(value)}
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

                    <Show when={ws().instances.length > 0}>
                      <span aria-hidden="true" class="h-3.5 w-px bg-[var(--dial-border)]" />
                      <Select
                        size="sm"
                        aria-label="供应商类型"
                        value={category()}
                        onChange={(e) => setCategory(e.currentTarget.value)}
                        class={
                          category()
                            ? "text-[var(--dial-text-root)]"
                            : "text-[var(--dial-text-secondary)]"
                        }
                      >
                        <option value="">全部类型</option>
                        <For each={categoryOptions()}>
                          {([value, label]) => <option value={value}>{label}</option>}
                        </For>
                      </Select>
                    </Show>
                  </div>

                  <div class="flex w-full items-center gap-2.5 sm:w-auto">
                    <Show when={ws().instances.length > 0}>
                      <div class="relative flex h-[30px] min-w-0 flex-1 items-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2.5 transition-colors focus-within:bg-[var(--dial-surface-hover)] sm:w-[248px] sm:flex-none">
                        <SearchIcon
                          size={13}
                          class="mr-1.5 shrink-0 text-[var(--dial-text-tertiary)]"
                        />
                        <input
                          type="search"
                          aria-label="搜索供应商"
                          value={search()}
                          onInput={(e) => setSearch(e.currentTarget.value)}
                          placeholder="搜索名称、ID 或地址"
                          class="w-full bg-transparent text-xs text-[var(--dial-text-root)] placeholder:text-[var(--dial-text-tertiary)] outline-none"
                        />
                        <Show when={search().length > 0}>
                          <button
                            type="button"
                            aria-label="清空供应商搜索"
                            onClick={(e) => {
                              setSearch("");
                              const input = e.currentTarget.parentElement?.querySelector("input");
                              input?.focus();
                            }}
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
                      onClick={() => openAddWithTemplate()}
                    >
                      <PlusIcon size={13} />
                      添加供应商
                    </Button>
                  </div>
                </div>

                <Show when={workspace.isError()}>
                  <LoadError message="列表更新失败" retry={() => void workspace.refetch()} />
                </Show>

                {/* Body */}
                <Show
                  when={ws().instances.length > 0}
                  fallback={
                    <div class="flex flex-1 items-center justify-center py-16">
                      <p class="text-xs text-[var(--dial-text-tertiary)]">暂无供应商</p>
                    </div>
                  }
                >
                  <Show
                    when={visible().length > 0}
                    fallback={
                      <div class="flex flex-1 items-center justify-center py-16">
                        <div class="flex items-center gap-2 text-xs text-[var(--dial-text-tertiary)]">
                          <span>无匹配供应商</span>
                          <button
                            type="button"
                            onClick={() => {
                              setSearch("");
                              setCategory("");
                              setStatusFilter("all");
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
                      aria-label="已添加的供应商"
                      class="voice-table-wrapper studio-scroller min-h-0 flex-1 pr-0.5 outline-none"
                    >
                      <table class="voice-table">
                        <thead class="studio-stage">
                          <tr class="text-left text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                            <th class="border-b border-[var(--dial-border-subtle)] py-2 pr-4 pl-3.5 font-medium">
                              供应商
                            </th>
                            <th class="border-b border-[var(--dial-border-subtle)] py-2 pr-4 font-medium">
                              接入点
                            </th>
                            <th class="w-[132px] border-b border-[var(--dial-border-subtle)] py-2 pr-4 font-medium">
                              状态
                            </th>
                            <th class="w-[144px] border-b border-[var(--dial-border-subtle)] py-2 pr-4 font-medium">
                              账号
                            </th>
                            <th class="w-[164px] border-b border-[var(--dial-border-subtle)] py-2 pr-4 font-medium">
                              已启用模型
                            </th>
                            <th class="w-[100px] border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 text-right font-medium">
                              操作
                            </th>
                          </tr>
                        </thead>
                        <tbody>
                          <For each={visible()}>
                            {(entry) => {
                              const needsSetup = () => entry.enabled && !entry.configured;
                              const muted = () => !entry.enabled;

                              return (
                                <tr
                                  onClick={() =>
                                    openProvider(
                                      entry.id,
                                      needsSetup() ? "accounts" : undefined,
                                    )
                                  }
                                  class={cn(
                                    "group h-[62px] cursor-pointer border-b border-[var(--dial-border-subtle)] transition-colors hover:bg-[var(--dial-surface-subtle)]",
                                    muted() && "opacity-75",
                                  )}
                                >
                                  {/* 供应商 */}
                                  <th scope="row" class="py-2.5 pr-4 pl-3.5 text-left font-normal">
                                    <div class="flex min-w-[180px] items-center gap-3">
                                      <ProviderIcon id={entry.driverId} size="md" />
                                      <div class="min-w-0">
                                        <div class="flex items-center gap-1.5">
                                          <span class="truncate text-[13px] font-semibold text-[var(--dial-text-root)]">
                                            {entry.name}
                                          </span>
                                          <Show when={entry.category === "compat"}>
                                            <span class="inline-flex h-[17px] shrink-0 items-center rounded-[4px] bg-[var(--dial-surface)] px-1.5 text-[10px] font-medium text-[var(--dial-text-secondary)]">
                                              兼容
                                            </span>
                                          </Show>
                                        </div>
                                        <div class="truncate font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                                          {entry.id}
                                        </div>
                                      </div>
                                    </div>
                                  </th>

                                  {/* 接入点 */}
                                  <td data-label="接入点" class="py-2.5 pr-4">
                                    <div class="min-w-0 max-w-[260px]">
                                      <div class="truncate text-xs text-[var(--dial-text-secondary)]">
                                        {entry.driverName}
                                      </div>
                                      <Show when={entry.endpointHint}>
                                        <div class="truncate font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                                          {entry.endpointHint}
                                        </div>
                                      </Show>
                                    </div>
                                  </td>

                                  {/* 状态 */}
                                  <td data-label="状态" class="py-2.5 pr-4">
                                    <Tag palette={entry.statusPalette} size="sm" dot>
                                      {entry.statusLabel}
                                    </Tag>
                                  </td>

                                  {/* 账号 */}
                                  <td data-label="账号" class="py-2.5 pr-4 text-xs">
                                    <Show
                                      when={entry.coolingAccounts > 0}
                                      fallback={
                                        <span class="text-[var(--dial-text-secondary)]">
                                          {entry.accounts > 0
                                            ? `${entry.accounts} 个启用`
                                            : entry.optionalAuth
                                              ? "免鉴权"
                                              : "0"}
                                        </span>
                                      }
                                    >
                                      <span class="font-medium text-[var(--dial-warning)]">
                                        {entry.accounts} 个 · {entry.coolingAccounts} 冷却中
                                      </span>
                                    </Show>
                                  </td>

                                  {/* 已启用模型 */}
                                  <td data-label="已启用模型" class="py-2.5 pr-4">
                                    <div class="flex flex-wrap items-center gap-1.5">
                                      <Show when={entry.enabledTTS > 0}>
                                        <span
                                          class={cn(
                                            "inline-flex h-[22px] items-center gap-1 rounded-[5px] px-[7px] text-[11px] font-medium",
                                            muted()
                                              ? "bg-[var(--dial-surface)] text-[var(--dial-text-tertiary)]"
                                              : "bg-[var(--dial-success-bg)] text-[var(--dial-success)]",
                                          )}
                                        >
                                          <AudioLinesIcon size={11} />
                                          合成 {entry.enabledTTS}
                                        </span>
                                      </Show>
                                      <Show when={entry.enabledASR > 0}>
                                        <span
                                          class={cn(
                                            "inline-flex h-[22px] items-center gap-1 rounded-[5px] px-[7px] text-[11px] font-medium",
                                            muted()
                                              ? "bg-[var(--dial-surface)] text-[var(--dial-text-tertiary)]"
                                              : "bg-[var(--dial-accent-bg)] text-[var(--dial-accent)]",
                                          )}
                                        >
                                          <MicIcon size={11} />
                                          识别 {entry.enabledASR}
                                        </span>
                                      </Show>
                                      <Show when={entry.enabledTTS === 0 && entry.enabledASR === 0}>
                                        <span class="font-mono text-xs text-[var(--dial-text-tertiary)]">
                                          —
                                        </span>
                                      </Show>
                                    </div>
                                  </td>

                                  {/* 操作 */}
                                  <td class="py-2.5 pr-3.5 text-right">
                                    <a
                                      href={`/admin/providers?id=${encodeURIComponent(entry.id)}`}
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        setInitialDetailTab(needsSetup() ? "accounts" : undefined);
                                      }}
                                      class={cn(
                                        "inline-flex h-7 items-center gap-1 rounded-[var(--dial-radius)] px-2.5 text-xs font-medium transition-colors",
                                        needsSetup()
                                          ? "bg-[var(--dial-accent-bg)] text-[var(--dial-accent)] hover:bg-[var(--dial-accent)] hover:text-[var(--dial-accent-fg)]"
                                          : "bg-[var(--dial-surface)] text-[var(--dial-text-root)] group-hover:bg-[var(--dial-surface-hover)]",
                                      )}
                                    >
                                      {needsSetup() ? "配置" : "管理"}
                                      <ChevronRightIcon size={12} />
                                    </a>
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

                <AddProviderDialog
                  open={showAddDialog()}
                  drivers={ws().drivers}
                  existingIds={ws().instances.map((i) => i.id)}
                  existingByDriver={ws().countByDriver}
                  initialDriverId={addInitialDriver()}
                  onClose={() => setShowAddDialog(false)}
                  onCreated={async (providerId, destination, targetModelId) => {
                    setShowAddDialog(false);
                    queryClient.invalidateQueries({ queryKey: queryKeys.models() });
                    queryClient.invalidateQueries({ queryKey: queryKeys.concurrency() });
                    await workspace.refetch();
                    if (destination === "playground") {
                      const query = targetModelId
                        ? `?model=${encodeURIComponent(targetModelId)}`
                        : "";
                      navigate(`/admin/playground${query}`);
                      return;
                    }
                    setInitialDetailTab(destination);
                    setParams({ id: providerId });
                  }}
                />
              </div>
            }
          >
            {(sel) => (
              <ProviderEditor
                selectedId={sel().id}
                initialTab={initialDetailTab()}
                onBack={() => {
                  setInitialDetailTab(undefined);
                  setParams({ id: undefined });
                }}
                refreshList={async () => {
                  queryClient.invalidateQueries({ queryKey: queryKeys.models() });
                  queryClient.invalidateQueries({ queryKey: queryKeys.concurrency() });
                  const next = await workspace.refetch();
                  if (next && !next.instances.some((entry) => entry.id === sel().id)) {
                    setParams({ id: undefined }, { replace: true });
                  }
                }}
              />
            )}
          </Show>
        )}
      </Show>
    </Show>
  );
}
