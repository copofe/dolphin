import { For, Show, createSignal, createUniqueId } from "solid-js";
import { api } from "../../lib/api";
import { useQuery } from "../../lib/query";
import { queryKeys } from "../../lib/queryKeys";
import { LoadError, Loading } from "../../components/RequestState";
import { Button, RotateCcwIcon, Tag, cn } from "../../ui";
import { ProviderIcon } from "../providers/ProviderIcon";

const RANGES = [
  { hours: 24, label: "24 小时" },
  { hours: 168, label: "7 天" },
  { hours: 720, label: "30 天" },
] as const;

type UsageTab = "models" | "recent";

function formatCompactChars(chars: number): string {
  if (chars >= 10000) return `${(chars / 1000).toFixed(chars >= 100000 ? 0 : 1)}k 字`;
  return `${chars.toLocaleString()} 字`;
}

// @elyx design/screens/usage.elyx#UsageOverviewLight
export function UsagePanel() {
  const [usageHours, setUsageHours] = createSignal<number>(24);
  const [activeTab, setActiveTab] = createSignal<UsageTab>("models");

  const modelsTabId = createUniqueId();
  const recentTabId = createUniqueId();
  let modelsTabEl: HTMLButtonElement | undefined;
  let recentTabEl: HTMLButtonElement | undefined;

  const query = useQuery({
    queryKey: () => queryKeys.usage(usageHours()),
    queryFn: () => api.usageOverview(usageHours()),
  });

  const live = useQuery({
    queryKey: queryKeys.concurrency,
    queryFn: () => api.concurrency(),
    refetchInterval: () => 3000,
  });

  function selectTab(next: UsageTab, focus = false) {
    setActiveTab(next);
    if (focus) {
      if (next === "models") modelsTabEl?.focus();
      else recentTabEl?.focus();
    }
  }

  function onTabKeyDown(e: KeyboardEvent) {
    if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
      e.preventDefault();
      selectTab(activeTab() === "models" ? "recent" : "models", true);
    } else if (e.key === "Home") {
      e.preventDefault();
      selectTab("models", true);
    } else if (e.key === "End") {
      e.preventDefault();
      selectTab("recent", true);
    }
  }

  return (
    <div class="flex h-full min-h-[calc(100dvh-56px)] flex-col lg:flex-row md:min-h-0">
      {/* Left Main Stage (Historical Metrics & Tables) */}
      <div class="flex min-h-0 min-w-0 flex-1 flex-col gap-[18px] px-5 py-6 sm:px-8">
        {/* Top Toolbar */}
        <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
          <div role="group" aria-label="统计时间范围" class="flex items-center gap-2">
            <For each={RANGES}>
              {(item) => {
                const active = () => usageHours() === item.hours;
                return (
                  <button
                    type="button"
                    aria-pressed={active() ? "true" : "false"}
                    onClick={() => setUsageHours(item.hours)}
                    class={cn(
                      "inline-flex h-[26px] items-center rounded-full text-xs transition-colors",
                      active()
                        ? "border border-[var(--dial-accent)] bg-[var(--dial-accent-bg)] px-3 font-semibold text-[var(--dial-accent)]"
                        : "px-1.5 text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
                    )}
                  >
                    {item.label}
                  </button>
                );
              }}
            </For>
          </div>

          <Button
            size="sm"
            variant="surface"
            class="h-7 px-2.5 text-xs"
            loading={query.isFetching()}
            onClick={() => {
              void query.refetch();
              void live.refetch();
            }}
          >
            <RotateCcwIcon size={12} />
            刷新
          </Button>
        </div>

        <Show when={query.isPending()}>
          <Loading />
        </Show>

        <Show when={query.isError()}>
          <LoadError message="无法加载用量统计" retry={() => void query.refetch()} />
        </Show>

        <Show when={query.data()}>
          {(usage) => {
            const errRate = () =>
              usage().requests > 0
                ? `${((100 * usage().errors) / usage().requests).toFixed(2)}%`
                : "0%";
            const recentList = () => usage().recent ?? [];

            return (
              <>
                {/* 4-Column KPI Strip */}
                <div class="grid shrink-0 grid-cols-2 gap-3 xl:grid-cols-4">
                  <div class="studio-card flex flex-col justify-between gap-1.5 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] px-4 py-3.5">
                    <span class="text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                      总请求
                    </span>
                    <span class="font-mono text-xl font-semibold tabular-nums text-[var(--dial-text-root)]">
                      {usage().requests.toLocaleString()}
                    </span>
                  </div>

                  <div class="studio-card flex flex-col justify-between gap-1.5 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] px-4 py-3.5">
                    <span class="text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                      错误请求
                    </span>
                    <div class="flex items-baseline gap-1.5">
                      <span
                        class={cn(
                          "font-mono text-xl font-semibold tabular-nums",
                          usage().errors > 0
                            ? "text-[var(--dial-error)]"
                            : "text-[var(--dial-success)]",
                        )}
                      >
                        {usage().errors.toLocaleString()}
                      </span>
                      <span class="font-mono text-[11px] tabular-nums text-[var(--dial-text-tertiary)]">
                        {errRate()}
                      </span>
                    </div>
                  </div>

                  <div class="studio-card flex flex-col justify-between gap-1.5 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] px-4 py-3.5">
                    <span class="text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                      平均首包延迟
                    </span>
                    <span class="font-mono text-xl font-semibold tabular-nums text-[var(--dial-accent)]">
                      {Math.round(usage().avg_ttfa_ms)} ms
                    </span>
                  </div>

                  <div class="studio-card flex flex-col justify-between gap-1.5 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] px-4 py-3.5">
                    <span class="text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                      合成字符 / 识别时长
                    </span>
                    <span class="truncate font-mono text-sm font-semibold tabular-nums text-[var(--dial-text-root)]">
                      {formatCompactChars(usage().total_chars)} ·{" "}
                      {(usage().total_audio_ms / 1000).toFixed(1)}s
                    </span>
                  </div>
                </div>

                {/* Accessible Underline Tab Bar */}
                <div
                  role="tablist"
                  aria-label="用量明细视图"
                  onKeyDown={onTabKeyDown}
                  class="flex shrink-0 items-center gap-5 border-b border-[var(--dial-border-subtle)]"
                >
                  <button
                    ref={modelsTabEl}
                    id={modelsTabId}
                    type="button"
                    role="tab"
                    tabindex={activeTab() === "models" ? 0 : -1}
                    aria-selected={activeTab() === "models" ? "true" : "false"}
                    onClick={() => selectTab("models")}
                    class={cn(
                      "inline-flex items-center gap-1.5 border-b-2 px-0.5 pb-2.5 text-[13px] transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring",
                      activeTab() === "models"
                        ? "border-[var(--dial-accent)] font-semibold text-[var(--dial-text-root)]"
                        : "border-transparent font-medium text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
                    )}
                  >
                    <span>按模型统计</span>
                    <span
                      class={cn(
                        "font-mono text-[11px] tabular-nums",
                        activeTab() === "models"
                          ? "text-[var(--dial-accent)]"
                          : "text-[var(--dial-text-tertiary)]",
                      )}
                    >
                      {usage().by_model.length}
                    </span>
                  </button>

                  <button
                    ref={recentTabEl}
                    id={recentTabId}
                    type="button"
                    role="tab"
                    tabindex={activeTab() === "recent" ? 0 : -1}
                    aria-selected={activeTab() === "recent" ? "true" : "false"}
                    onClick={() => selectTab("recent")}
                    class={cn(
                      "inline-flex items-center gap-1.5 border-b-2 px-0.5 pb-2.5 text-[13px] transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring",
                      activeTab() === "recent"
                        ? "border-[var(--dial-accent)] font-semibold text-[var(--dial-text-root)]"
                        : "border-transparent font-medium text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
                    )}
                  >
                    <span>最近请求</span>
                    <span
                      class={cn(
                        "font-mono text-[11px] tabular-nums",
                        activeTab() === "recent"
                          ? "text-[var(--dial-accent)]"
                          : "text-[var(--dial-text-tertiary)]",
                      )}
                    >
                      {recentList().length}
                    </span>
                  </button>
                </div>

                {/* Tab Panel 1: By Model */}
                <Show when={activeTab() === "models"}>
                  <div
                    role="tabpanel"
                    aria-labelledby={modelsTabId}
                    class="min-h-0 flex-1 overflow-hidden"
                  >
                    <Show
                      when={usage().by_model.length > 0}
                      fallback={
                        <div class="flex h-full items-center justify-center py-16">
                          <p class="text-xs text-[var(--dial-text-tertiary)]">暂无调用记录</p>
                        </div>
                      }
                    >
                      <div
                        tabindex={0}
                        role="region"
                        aria-label="按模型用量统计"
                        class="voice-table-wrapper studio-scroller h-full pr-0.5 outline-none"
                      >
                        <table class="voice-table">
                          <thead class="studio-stage">
                            <tr class="text-left text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                              <th class="border-b border-[var(--dial-border-subtle)] py-2 pr-3 pl-3 font-medium">
                                模型
                              </th>
                              <th class="w-[64px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                                类型
                              </th>
                              <th class="w-[172px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                                请求数
                              </th>
                              <th class="w-[68px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                                错误
                              </th>
                              <th class="w-[92px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                                平均 TTFA
                              </th>
                              <th class="w-[116px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 text-right font-medium">
                                用量
                              </th>
                            </tr>
                          </thead>
                          <tbody>
                            <For each={usage().by_model}>
                              {(row) => {
                                const pct = () =>
                                  usage().requests > 0
                                    ? Math.max(4, Math.round((100 * row.requests) / usage().requests))
                                    : 0;
                                return (
                                  <tr class="h-12 border-b border-[var(--dial-border-subtle)] transition-colors hover:bg-[var(--dial-surface-subtle)]">
                                    <th
                                      scope="row"
                                      class="py-2 pr-3 pl-3 text-left font-mono text-xs font-normal text-[var(--dial-text-root)]"
                                    >
                                      {row.model_public_id}
                                    </th>
                                    <td data-label="类型" class="py-2 pr-3">
                                      <Tag
                                        palette={row.operation === "tts" ? "success" : "info"}
                                        size="sm"
                                        class="font-mono"
                                      >
                                        {row.operation.toUpperCase()}
                                      </Tag>
                                    </td>
                                    <td data-label="请求数" class="py-2 pr-3 font-mono text-xs tabular-nums">
                                      <div class="flex items-center gap-2.5">
                                        <span class="min-w-[44px] text-[var(--dial-text-root)]">
                                          {row.requests.toLocaleString()}
                                        </span>
                                        <Show when={usage().requests > 0}>
                                          <span
                                            aria-hidden="true"
                                            class="hidden h-[5px] w-20 overflow-hidden rounded-full bg-[var(--dial-surface)] sm:block"
                                          >
                                            <span
                                              class="block h-full rounded-full bg-[var(--dial-accent)]"
                                              style={{ width: `${pct()}%` }}
                                            />
                                          </span>
                                        </Show>
                                      </div>
                                    </td>
                                    <td
                                      data-label="错误"
                                      class={cn(
                                        "py-2 pr-3 font-mono text-xs tabular-nums",
                                        row.errors > 0
                                          ? "font-semibold text-[var(--dial-error)]"
                                          : "text-[var(--dial-text-tertiary)]",
                                      )}
                                    >
                                      {row.errors}
                                    </td>
                                    <td
                                      data-label="平均 TTFA"
                                      class="py-2 pr-3 font-mono text-xs tabular-nums text-[var(--dial-text-root)]"
                                    >
                                      {Math.round(row.avg_ttfa_ms)} ms
                                    </td>
                                    <td
                                      data-label="用量"
                                      class="py-2 pr-3 text-right font-mono text-xs tabular-nums text-[var(--dial-text-secondary)]"
                                    >
                                      {row.operation === "tts"
                                        ? `${row.total_chars.toLocaleString()} 字`
                                        : `${(row.total_audio_ms / 1000).toFixed(1)} 秒`}
                                    </td>
                                  </tr>
                                );
                              }}
                            </For>
                          </tbody>
                        </table>
                      </div>
                    </Show>
                  </div>
                </Show>

                {/* Tab Panel 2: Recent Requests */}
                <Show when={activeTab() === "recent"}>
                  <div
                    role="tabpanel"
                    aria-labelledby={recentTabId}
                    class="min-h-0 flex-1 overflow-hidden"
                  >
                    <Show
                      when={recentList().length > 0}
                      fallback={
                        <div class="flex h-full items-center justify-center py-16">
                          <p class="text-xs text-[var(--dial-text-tertiary)]">暂无最近请求</p>
                        </div>
                      }
                    >
                      <div
                        tabindex={0}
                        role="region"
                        aria-label="最近请求明细"
                        class="voice-table-wrapper studio-scroller h-full pr-0.5 outline-none"
                      >
                        <table class="voice-table">
                          <thead class="studio-stage">
                            <tr class="text-left text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                              <th class="w-[84px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 pl-3 font-medium">
                                时间
                              </th>
                              <th class="border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                                实际模型 / 路由
                              </th>
                              <th class="w-[118px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                                模式
                              </th>
                              <th class="w-[68px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                                状态
                              </th>
                              <th class="w-[144px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 text-right font-medium">
                                TTFA / 总耗时
                              </th>
                            </tr>
                          </thead>
                          <tbody>
                            <For each={recentList()}>
                              {(ev) => (
                                <tr class="h-[46px] border-b border-[var(--dial-border-subtle)] transition-colors hover:bg-[var(--dial-surface-subtle)]">
                                  <th
                                    scope="row"
                                    class="py-2 pr-3 pl-3 text-left font-mono text-[11px] font-normal text-[var(--dial-text-tertiary)]"
                                  >
                                    {new Date(ev.created_at).toLocaleTimeString()}
                                  </th>
                                  <td data-label="实际模型 / 路由" class="py-2 pr-3 font-mono text-xs">
                                    <div class="flex flex-wrap items-center gap-1.5">
                                      <span class="text-[var(--dial-text-root)]">
                                        {ev.model_public_id || "-"}
                                      </span>
                                      <Show when={ev.route_id}>
                                        <Tag size="sm" palette="info" class="font-mono">
                                          {ev.route_id}
                                        </Tag>
                                      </Show>
                                      <Show when={(ev.route_attempts ?? 1) > 1}>
                                        <Tag size="sm" palette="warning">
                                          {ev.route_attempts}次尝试
                                        </Tag>
                                      </Show>
                                    </div>
                                  </td>
                                  <td
                                    data-label="模式"
                                    class="py-2 pr-3 font-mono text-[11px] text-[var(--dial-text-secondary)]"
                                  >
                                    {ev.operation}/{ev.mode}
                                  </td>
                                  <td data-label="状态" class="py-2 pr-3 font-mono">
                                    <Tag
                                      size="sm"
                                      palette={ev.status_code >= 400 ? "danger" : "success"}
                                      class="font-mono"
                                    >
                                      {ev.status_code}
                                    </Tag>
                                  </td>
                                  <td
                                    data-label="TTFA / 总耗时"
                                    class={cn(
                                      "py-2 pr-3 text-right font-mono text-[11px] tabular-nums",
                                      ev.status_code >= 400
                                        ? "text-[var(--dial-error)]"
                                        : "text-[var(--dial-text-secondary)]",
                                    )}
                                  >
                                    {ev.ttfa_ms}ms / {ev.duration_ms}ms
                                  </td>
                                </tr>
                              )}
                            </For>
                          </tbody>
                        </table>
                      </div>
                    </Show>
                  </div>
                </Show>
              </>
            );
          }}
        </Show>
      </div>

      {/* Right Fixed 348px Live Concurrency Inspector */}
      <aside
        aria-label="实时并发"
        class="studio-inspector flex w-full shrink-0 flex-col border-t border-[var(--dial-border-subtle)] lg:w-[348px] lg:border-t-0 lg:border-l"
      >
        <div class="flex h-[54px] shrink-0 items-center justify-between border-b border-[var(--dial-border-subtle)] px-5">
          <h2 class="text-[13px] font-semibold text-[var(--dial-text-root)]">实时并发</h2>
          <span class="inline-flex h-5 items-center gap-1.5 rounded-full bg-[var(--dial-success-bg)] px-2 font-mono text-[10px] font-semibold text-[var(--dial-success)]">
            <span class="size-1.5 rounded-full bg-[var(--dial-success)]" />
            3s
          </span>
        </div>

        <Show when={live.isError()}>
          <div class="p-5">
            <LoadError message="无法加载实时并发" retry={() => void live.refetch()} />
          </div>
        </Show>

        <Show when={live.data()}>
          {(stats) => (
            <>
              <div class="grid shrink-0 grid-cols-3 gap-2.5 border-b border-[var(--dial-border-subtle)] px-5 py-4">
                <div class="rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3 py-2.5">
                  <div class="text-[11px] text-[var(--dial-text-tertiary)]">当前</div>
                  <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-[var(--dial-text-root)]">
                    {stats().current}
                  </div>
                </div>
                <div class="rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3 py-2.5">
                  <div class="text-[11px] text-[var(--dial-text-tertiary)]">峰值</div>
                  <div class="mt-1 font-mono text-lg font-semibold tabular-nums text-[var(--dial-accent)]">
                    {stats().peak}
                  </div>
                </div>
                <div class="rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3 py-2.5">
                  <div class="text-[11px] text-[var(--dial-text-tertiary)]">拒绝</div>
                  <div
                    class={cn(
                      "mt-1 font-mono text-lg font-semibold tabular-nums",
                      stats().rejected > 0
                        ? "text-[var(--dial-error)]"
                        : "text-[var(--dial-text-secondary)]",
                    )}
                  >
                    {stats().rejected}
                  </div>
                </div>
              </div>

              <div class="studio-scroller min-h-0 flex-1 space-y-2.5 overflow-y-auto px-5 py-4">
                <div class="text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                  账号通道占用 ({stats().accounts.length})
                </div>

                <Show
                  when={stats().accounts.length > 0}
                  fallback={
                    <p class="py-4 text-xs text-[var(--dial-text-tertiary)]">暂无配置账号</p>
                  }
                >
                  <For each={stats().accounts}>
                    {(acc) => {
                      const used = () => stats().active[acc.id] || 0;
                      const pct = () =>
                        acc.max_concurrent > 0
                          ? Math.min(100, Math.round((100 * used()) / acc.max_concurrent))
                          : 0;
                      const isHot = () => acc.max_concurrent > 0 && pct() >= 75;

                      return (
                        <div
                          class={cn(
                            "rounded-[var(--dial-radius)] px-3 py-2.5",
                            acc.enabled
                              ? "studio-card border border-[var(--dial-border-subtle)]"
                              : "bg-[var(--dial-surface)] opacity-70",
                          )}
                        >
                          <div class="flex items-center justify-between gap-2">
                            <div class="flex min-w-0 items-center gap-2">
                              <ProviderIcon id={acc.provider_id} size="sm" class="size-5 rounded-[5px]" />
                              <span
                                class={cn(
                                  "truncate text-xs",
                                  acc.enabled
                                    ? "font-medium text-[var(--dial-text-root)]"
                                    : "text-[var(--dial-text-tertiary)]",
                                )}
                              >
                                {acc.provider_id} · {acc.name}
                                {!acc.enabled && "（已停用）"}
                              </span>
                            </div>
                            <span
                              class={cn(
                                "shrink-0 font-mono text-[11px] tabular-nums",
                                !acc.enabled
                                  ? "text-[var(--dial-text-tertiary)]"
                                  : isHot()
                                    ? "font-semibold text-[var(--dial-warning)]"
                                    : "text-[var(--dial-text-primary)]",
                              )}
                            >
                              {acc.max_concurrent > 0
                                ? `${used()} / ${acc.max_concurrent}`
                                : `${used()} / 不限`}
                            </span>
                          </div>

                          <Show when={acc.enabled && acc.max_concurrent > 0}>
                            <div
                              role="progressbar"
                              aria-label={`${acc.provider_id} ${acc.name} 并发占用`}
                              aria-valuenow={used()}
                              aria-valuemin={0}
                              aria-valuemax={acc.max_concurrent}
                              class="mt-2 h-1 w-full overflow-hidden rounded-full bg-[var(--dial-surface)]"
                            >
                              <div
                                class={cn(
                                  "h-full rounded-full transition-all",
                                  isHot() ? "bg-[var(--dial-warning)]" : "bg-[var(--dial-accent)]",
                                )}
                                style={{ width: `${pct()}%` }}
                              />
                            </div>
                          </Show>
                        </div>
                      );
                    }}
                  </For>
                </Show>
              </div>
            </>
          )}
        </Show>
      </aside>
    </div>
  );
}
