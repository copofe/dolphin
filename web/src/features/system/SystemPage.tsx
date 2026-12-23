import { For, Show, createMemo, createSignal } from "solid-js";
import {
  Button,
  CheckIcon,
  ChevronRightIcon,
  CopyIcon,
  RotateCcwIcon,
  SearchIcon,
  Tag,
  XIcon,
  cn,
  toast,
} from "../../ui";
import { api, type AuditEntry } from "../../lib/api";
import { useQuery } from "../../lib/query";
import { queryKeys } from "../../lib/queryKeys";
import { LoadError, Loading } from "../../components/RequestState";

type ResourceCategory = "all" | "provider" | "route" | "api_key" | "plugin";

function matchesCategory(entry: AuditEntry, cat: ResourceCategory): boolean {
  if (cat === "all") return true;
  const rt = (entry.resource_type || "").toLowerCase();
  const act = (entry.action || "").toLowerCase();
  if (cat === "provider") {
    return (
      rt.includes("provider") ||
      rt.includes("account") ||
      rt.includes("model") ||
      rt.includes("voice") ||
      act.startsWith("provider.")
    );
  }
  if (cat === "route") return rt.includes("route") || act.startsWith("route.");
  if (cat === "api_key") return rt.includes("key") || act.startsWith("apikey.");
  if (cat === "plugin") return rt.includes("plugin") || act.startsWith("plugin.");
  return true;
}

function actionPalette(action: string): "success" | "warning" | "danger" | "info" | "neutral" {
  const a = action.toLowerCase();
  if (a.includes("delete") || a.includes("remove") || a.includes("revoke")) return "danger";
  if (a.includes("pin") || a.includes("disable")) return "warning";
  if (a.includes("create") || a.includes("add") || a.includes("enable")) return "success";
  if (a.includes("update") || a.includes("upsert") || a.includes("sync")) return "info";
  return "neutral";
}

// @elyx design/screens/system.elyx#SystemLogsLight
export default function SystemPage() {
  const auditQuery = useQuery({
    queryKey: queryKeys.audit,
    queryFn: () => api.auditLogs(50),
  });

  const [category, setCategory] = createSignal<ResourceCategory>("all");
  const [search, setSearch] = createSignal("");
  const [selectedId, setSelectedId] = createSignal<number | null>(null);
  const [copiedDetail, setCopiedDetail] = createSignal(false);

  const audit = createMemo(() => auditQuery.data()?.data ?? []);

  const visible = createMemo(() => {
    const cat = category();
    const q = search().trim().toLowerCase();
    return audit().filter((a) => {
      if (!matchesCategory(a, cat)) return false;
      if (q) {
        const target = `${a.resource_type}:${a.resource_id}`.toLowerCase();
        if (
          !a.actor.toLowerCase().includes(q) &&
          !a.action.toLowerCase().includes(q) &&
          !target.includes(q)
        ) {
          return false;
        }
      }
      return true;
    });
  });

  const selectedEntry = createMemo(() => {
    const id = selectedId();
    if (id === null) return null;
    return audit().find((a) => a.id === id) ?? null;
  });

  const formattedDetail = createMemo(() => {
    const entry = selectedEntry();
    if (!entry) return "{}";
    return JSON.stringify(entry.detail ?? {}, null, 2);
  });

  async function copyDetailJson() {
    try {
      await navigator.clipboard.writeText(formattedDetail());
      setCopiedDetail(true);
      window.setTimeout(() => setCopiedDetail(false), 1600);
      toast.success("已复制变更载荷 JSON");
    } catch {
      toast.error("复制失败");
    }
  }

  return (
    <Show
      when={!auditQuery.isPending()}
      fallback={
        <div class="p-8">
          <Loading />
        </div>
      }
    >
      <Show
        when={!auditQuery.isError()}
        fallback={
          <div class="p-8">
            <LoadError message="无法加载操作日志" retry={() => void auditQuery.refetch()} />
          </div>
        }
      >
        <div class="flex h-full min-h-[calc(100dvh-56px)] flex-col lg:flex-row md:min-h-0">
          {/* Left Log Table (Full width by default; 2/3 when detail expanded) */}
          <div
            class={cn(
              "flex min-h-0 min-w-0 flex-1 flex-col gap-[18px] py-6",
              selectedEntry() ? "px-5 sm:px-6 lg:flex-[2]" : "px-5 sm:px-8",
            )}
          >
            {/* Top Toolbar */}
            <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
              <div role="group" aria-label="日志资源类型" class="flex flex-wrap items-center gap-1.5">
                <For
                  each={[
                    ["all", "全部", audit().length],
                    ["provider", "供应商", null],
                    ["route", "模型路由", null],
                    ["api_key", "API 密钥", null],
                    ["plugin", "插件", null],
                  ] as const}
                >
                  {([value, label, count]) => {
                    const active = () => category() === value;
                    return (
                      <button
                        type="button"
                        aria-pressed={active() ? "true" : "false"}
                        onClick={() => setCategory(value)}
                        class={cn(
                          "inline-flex h-[26px] items-center gap-1 rounded-full text-xs transition-colors",
                          active()
                            ? "border border-[var(--dial-accent)] bg-[var(--dial-accent-bg)] px-2.5 font-semibold text-[var(--dial-accent)]"
                            : "px-1.5 text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
                        )}
                      >
                        <span>{label}</span>
                        <Show when={count !== null}>
                          <span
                            class={cn(
                              "font-mono text-[11px] tabular-nums",
                              active()
                                ? "text-[var(--dial-accent)]"
                                : "text-[var(--dial-text-tertiary)]",
                            )}
                          >
                            {count}
                          </span>
                        </Show>
                      </button>
                    );
                  }}
                </For>
              </div>

              <div class="flex w-full items-center gap-2 sm:w-auto">
                <Show when={audit().length > 0}>
                  <div
                    class={cn(
                      "relative flex h-[30px] min-w-0 flex-1 items-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2.5 transition-colors focus-within:bg-[var(--dial-surface-hover)] sm:flex-none",
                      selectedEntry() ? "sm:w-[196px]" : "sm:w-[248px]",
                    )}
                  >
                    <SearchIcon
                      size={13}
                      class="mr-1.5 shrink-0 text-[var(--dial-text-tertiary)]"
                    />
                    <input
                      type="search"
                      aria-label="搜索操作日志"
                      value={search()}
                      onInput={(e) => setSearch(e.currentTarget.value)}
                      placeholder="搜索操作人、动作或目标"
                      class="w-full bg-transparent text-xs text-[var(--dial-text-root)] placeholder:text-[var(--dial-text-tertiary)] outline-none"
                    />
                    <Show when={search().length > 0}>
                      <button
                        type="button"
                        aria-label="清空日志搜索"
                        onClick={() => setSearch("")}
                        class="ml-1 text-[11px] text-[var(--dial-text-tertiary)] hover:text-[var(--dial-text-root)]"
                      >
                        ×
                      </button>
                    </Show>
                  </div>
                </Show>

                <Button
                  size="sm"
                  variant="surface"
                  class="h-[30px] shrink-0 px-3 text-xs"
                  loading={auditQuery.isFetching()}
                  onClick={() => void auditQuery.refetch()}
                >
                  <RotateCcwIcon size={12} />
                  刷新
                </Button>
              </div>
            </div>

            {/* Table / Empty State */}
            <Show
              when={audit().length > 0}
              fallback={
                <div class="flex flex-1 items-center justify-center py-16">
                  <p class="text-xs text-[var(--dial-text-tertiary)]">暂无操作记录</p>
                </div>
              }
            >
              <Show
                when={visible().length > 0}
                fallback={
                  <div class="flex flex-1 items-center justify-center py-16">
                    <div class="flex items-center gap-2 text-xs text-[var(--dial-text-tertiary)]">
                      <span>无匹配记录</span>
                      <button
                        type="button"
                        onClick={() => {
                          setCategory("all");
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
                  aria-label="操作日志列表"
                  class="voice-table-wrapper studio-scroller min-h-0 flex-1 pr-0.5 outline-none"
                >
                  <table class="voice-table">
                    <thead class="studio-stage">
                      <tr class="text-left text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                        <th class="w-[164px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 pl-3.5 font-medium">
                          时间
                        </th>
                        <th class="w-[96px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                          操作人
                        </th>
                        <th class="w-[200px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                          动作
                        </th>
                        <th class="border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                          目标
                        </th>
                        <th class="w-[52px] border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 text-right font-medium">
                          详情
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      <For each={visible()}>
                        {(a) => {
                          const isSelected = () => selectedId() === a.id;
                          return (
                            <tr
                              onClick={() => setSelectedId((cur) => (cur === a.id ? null : a.id))}
                              class={cn(
                                "group h-12 cursor-pointer border-b border-[var(--dial-border-subtle)] transition-colors",
                                isSelected()
                                  ? "bg-[var(--dial-accent-bg)]"
                                  : "hover:bg-[var(--dial-surface-subtle)]",
                              )}
                            >
                              <th
                                scope="row"
                                class="py-2 pr-3 pl-3.5 text-left font-mono text-[11px] font-normal text-[var(--dial-text-tertiary)]"
                              >
                                {new Date(a.created_at).toLocaleString()}
                              </th>
                              <td
                                data-label="操作人"
                                class="py-2 pr-3 text-xs font-medium text-[var(--dial-text-root)]"
                              >
                                {a.actor}
                              </td>
                              <td data-label="动作" class="py-2 pr-3">
                                <Tag size="sm" palette={actionPalette(a.action)} class="font-mono">
                                  {a.action}
                                </Tag>
                              </td>
                              <td
                                data-label="目标"
                                class="py-2 pr-3 font-mono text-xs text-[var(--dial-text-secondary)]"
                              >
                                <span class="block max-w-[420px] truncate">
                                  {a.resource_type}:{a.resource_id}
                                </span>
                              </td>
                              <td class="py-2 pr-3.5 text-right">
                                <button
                                  type="button"
                                  aria-label={`查看日志 #${a.id} 详情`}
                                  aria-expanded={isSelected() ? "true" : "false"}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    setSelectedId((cur) => (cur === a.id ? null : a.id));
                                  }}
                                  class={cn(
                                    "inline-flex size-6 items-center justify-center rounded-[5px] transition-colors",
                                    isSelected()
                                      ? "text-[var(--dial-accent)]"
                                      : "text-[var(--dial-text-tertiary)] group-hover:text-[var(--dial-text-root)]",
                                  )}
                                >
                                  <ChevronRightIcon size={14} />
                                </button>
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
          </div>

          {/* Right Inline Detail Column (1/3 width, click-to-expand, 2:1 split) */}
          <Show when={selectedEntry()}>
            {(entry) => (
              <aside
                aria-label="日志详情"
                class="studio-inspector flex min-h-0 w-full flex-col border-t border-[var(--dial-border-subtle)] lg:min-w-[320px] lg:flex-1 lg:border-t-0 lg:border-l"
              >
                <div class="flex h-[54px] shrink-0 items-center justify-between border-b border-[var(--dial-border-subtle)] px-5">
                  <div class="flex items-center gap-2">
                    <h2 class="text-[13px] font-semibold text-[var(--dial-text-root)]">日志详情</h2>
                    <span class="font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                      #{entry().id}
                    </span>
                  </div>
                  <button
                    type="button"
                    aria-label="收起日志详情"
                    onClick={() => setSelectedId(null)}
                    class="inline-flex size-[26px] items-center justify-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] text-[var(--dial-text-secondary)] transition-colors hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)]"
                  >
                    <XIcon size={13} />
                  </button>
                </div>

                <div class="studio-scroller min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-4">
                  <div class="studio-card space-y-2.5 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] p-3.5 text-xs">
                    <div class="flex items-center justify-between gap-3">
                      <span class="text-[11px] text-[var(--dial-text-tertiary)]">时间</span>
                      <span class="font-mono text-[11px] text-[var(--dial-text-root)]">
                        {new Date(entry().created_at).toLocaleString()}
                      </span>
                    </div>
                    <div class="flex items-center justify-between gap-3">
                      <span class="text-[11px] text-[var(--dial-text-tertiary)]">操作人</span>
                      <span class="font-medium text-[var(--dial-text-root)]">{entry().actor}</span>
                    </div>
                    <div class="flex items-center justify-between gap-3">
                      <span class="text-[11px] text-[var(--dial-text-tertiary)]">动作</span>
                      <Tag size="sm" palette={actionPalette(entry().action)} class="font-mono">
                        {entry().action}
                      </Tag>
                    </div>
                    <div class="flex items-center justify-between gap-3">
                      <span class="text-[11px] text-[var(--dial-text-tertiary)]">目标</span>
                      <span class="truncate font-mono text-[11px] text-[var(--dial-text-root)]">
                        {entry().resource_type}:{entry().resource_id}
                      </span>
                    </div>
                  </div>

                  <div class="space-y-2">
                    <div class="flex items-center justify-between">
                      <span class="text-[11px] font-medium text-[var(--dial-text-secondary)]">
                        变更载荷 (detail)
                      </span>
                      <Button
                        type="button"
                        size="sm"
                        variant="surface"
                        class="h-6 px-2 text-[11px]"
                        onClick={() => void copyDetailJson()}
                      >
                        <Show when={copiedDetail()} fallback={<CopyIcon size={11} />}>
                          <CheckIcon size={11} class="text-[var(--dial-success)]" />
                        </Show>
                        {copiedDetail() ? "已复制" : "复制"}
                      </Button>
                    </div>
                    <pre class="studio-scroller overflow-x-auto rounded-[var(--dial-radius)] border border-[var(--dial-border-subtle)] bg-[var(--dial-surface)] px-3.5 py-3 font-mono text-[11px] leading-relaxed text-[var(--dial-text-primary)]">
                      {formattedDetail()}
                    </pre>
                  </div>
                </div>
              </aside>
            )}
          </Show>
        </div>
      </Show>
    </Show>
  );
}
