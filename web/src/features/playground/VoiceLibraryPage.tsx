import { useNavigate } from "@solidjs/router";
import { For, Show, createEffect, createMemo, createSignal, onCleanup } from "solid-js";
import {
  Avatar,
  CheckIcon,
  EmptyState,
  LoaderIcon,
  PauseIcon,
  PlayIcon,
  SearchIcon,
  Select,
  SparklesIcon,
  buttonVariants,
  cn,
  toast,
} from "../../ui";
import {
  api,
  type PlaygroundVoiceCatalogItem,
  type PlaygroundVoiceCatalogResponse,
} from "../../lib/api";
import { queryClient } from "../../lib/query";
import { queryKeys } from "../../lib/queryKeys";
import { useAudioPreview } from "../../lib/audio/useAudioPreview";
import { voiceOrbPreset, workbenchState } from "./workbenchState";

const PAGE_SIZE = 40;

type CapabilityFilter = "" | "duplex" | "emotion" | "custom" | "preset";

function formatLanguageBadge(langs?: string[]): string {
  if (!langs || langs.length === 0) return "—";
  const lower = langs.map((l) => l.toLowerCase());
  const hasZh = lower.some((l) => l.startsWith("zh") || l.includes("中文") || l.includes("普通话"));
  const hasEn = lower.some((l) => l.startsWith("en") || l.includes("英"));
  const hasJa = lower.some((l) => l.startsWith("ja") || l.includes("日"));
  if (lower.some((l) => l.includes("multi") || l.includes("多语")) || langs.length >= 3) {
    return "多语种";
  }
  if (hasZh && hasEn) return "中/英";
  if (hasZh) return "中文";
  if (hasEn) return "英文";
  if (hasJa) return "日语";
  return langs[0];
}

function formatGenderLabel(g?: string): string {
  const low = (g || "").toLowerCase().trim();
  if (!low) return "—";
  if (low.includes("female") || low.includes("女") || low === "f") return "女";
  if (low.includes("male") || low.includes("男") || low === "m") return "男";
  if (low.includes("neutral") || low.includes("中性")) return "中性";
  return g || "—";
}

function formatSourceInfo(v: PlaygroundVoiceCatalogItem): { label: string; isCustom: boolean } {
  if (v.category === "cloned") return { label: "复刻", isCustom: true };
  if (v.category === "designed") return { label: "设计", isCustom: true };
  if (v.managed || v.category === "custom") return { label: "定制", isCustom: true };
  return { label: "预置", isCustom: false };
}

function formatCapabilities(v: PlaygroundVoiceCatalogItem): string {
  const caps: string[] = [];
  if (v.managed && v.status === "training") caps.push("训练中");
  else if (v.managed && v.status === "ready") caps.push("已就绪");
  if (v.supports_duplex) caps.push("双工");
  if (v.supports_ssml) caps.push("SSML");
  if (v.supports_emotion) caps.push("情绪");
  if (caps.length === 0 && v.supports_stream) caps.push("流式");
  return caps.length > 0 ? caps.slice(0, 2).join(" · ") : "—";
}

// @elyx design/screens/voice-picker.elyx#VoiceLibraryLight
export default function VoiceLibraryPage() {
  const navigate = useNavigate();

  // Filter state
  const [providerFilter, setProviderFilter] = createSignal("");
  const [modelFilter, setModelFilter] = createSignal("");
  const [langFilter, setLangFilter] = createSignal("");
  const [genderFilter, setGenderFilter] = createSignal("");
  const [capFilter, setCapFilter] = createSignal<CapabilityFilter>("");
  const [searchInput, setSearchInput] = createSignal("");
  const [debouncedQuery, setDebouncedQuery] = createSignal("");

  // Incremental server-backed list state
  const [items, setItems] = createSignal<PlaygroundVoiceCatalogItem[]>([]);
  const [facets, setFacets] = createSignal<PlaygroundVoiceCatalogResponse["facets"]>({
    providers: [],
    models: [],
  });
  const [hasMore, setHasMore] = createSignal(false);
  const [nextOffset, setNextOffset] = createSignal(0);
  const [initialLoading, setInitialLoading] = createSignal(true);
  const [loadingMore, setLoadingMore] = createSignal(false);
  const [loadError, setLoadError] = createSignal("");

  // Shared single-clip audition controller
  const preview = useAudioPreview({ onError: (msg) => toast.error(msg) });

  // Infinite prefetch refs
  let scrollerEl: HTMLDivElement | undefined;
  let sentinelEl: HTMLDivElement | undefined;
  let lastFacetsSig = "";
  let fetchSeq = 0;

  // Debounce search text cleanly
  createEffect(
    () => searchInput(),
    (val) => {
      const timer = window.setTimeout(() => setDebouncedQuery(val.trim()), 180);
      return () => window.clearTimeout(timer);
    },
  );

  // Clear model filter if provider changed and selected model no longer belongs to it
  createEffect(
    () => [providerFilter(), facets()?.models] as const,
    ([prov, models]) => {
      if (!prov || !modelFilter()) return;
      const valid = (models || []).some((m) => m.id === modelFilter() && m.provider === prov);
      if (!valid) setModelFilter("");
    },
  );

  const visibleModelFacets = createMemo(() => {
    const all = facets()?.models || [];
    const prov = providerFilter();
    return prov ? all.filter((m) => m.provider === prov) : all;
  });

  async function fetchBatch(offset: number, replace: boolean) {
    const seq = replace ? ++fetchSeq : fetchSeq;
    if (replace) {
      setInitialLoading(true);
      setLoadError("");
    } else {
      if (loadingMore() || !hasMore()) return;
      setLoadingMore(true);
    }

    try {
      const res = await api.playgroundVoicesCatalog({
        provider: providerFilter() || undefined,
        model: modelFilter() || undefined,
        lang: langFilter() || undefined,
        gender: genderFilter() || undefined,
        capability: capFilter() || undefined,
        q: debouncedQuery() || undefined,
        offset,
        limit: PAGE_SIZE,
      });
      if (seq !== fetchSeq) return;
      if (res.facets) {
        const sig = JSON.stringify(res.facets);
        if (sig !== lastFacetsSig) {
          lastFacetsSig = sig;
          setFacets(res.facets);
        }
      }
      setItems((prev) => (replace ? res.data : [...prev, ...res.data]));
      setHasMore(Boolean(res.has_more));
      setNextOffset(res.next_offset ?? offset + res.data.length);
    } catch (err) {
      if (seq !== fetchSeq) return;
      if (replace) {
        setLoadError(err instanceof Error ? err.message : "无法加载音色库");
      }
    } finally {
      if (seq === fetchSeq) {
        setInitialLoading(false);
        setLoadingMore(false);
      }
    }
  }

  // Reload from offset 0 whenever any filter changes
  createEffect(
    () => [
      providerFilter(),
      modelFilter(),
      langFilter(),
      genderFilter(),
      capFilter(),
      debouncedQuery(),
    ] as const,
    () => {
      preview.stop();
      void fetchBatch(0, true);
    },
  );

  // Refresh automatically when providers/models/voices are mutated elsewhere
  onCleanup(
    queryClient.subscribeInvalidation(queryKeys.voicesCatalog(), () => {
      preview.stop();
      void fetchBatch(0, true);
    }),
  );

  // Silent near-bottom prefetch before reaching the end of the table
  createEffect(
    () => [hasMore(), nextOffset(), items().length] as const,
    ([more, offset]) => {
      if (!more || !sentinelEl || !scrollerEl || typeof IntersectionObserver === "undefined") {
        return;
      }
      const observer = new IntersectionObserver(
        (entries) => {
          if (entries.some((e) => e.isIntersecting) && hasMore() && !loadingMore()) {
            void fetchBatch(offset, false);
          }
        },
        {
          root: scrollerEl,
          rootMargin: "0px 0px 420px 0px",
          threshold: 0,
        },
      );
      observer.observe(sentinelEl);
      return () => observer.disconnect();
    },
  );

  async function togglePreview(v: PlaygroundVoiceCatalogItem) {
    const key = `${v.model}::${v.id}`;
    const source = (v.preview_url || "").trim() || workbenchState.sessionPreviewBlobs()[key];
    if (!source) return;
    await preview.toggle(key, source);
  }

  function useVoice(v: PlaygroundVoiceCatalogItem) {
    preview.stop();
    workbenchState.setActiveSelection(v.model, v.id);
    navigate(
      `/admin/playground?model=${encodeURIComponent(v.model)}&voice=${encodeURIComponent(v.id)}`,
    );
  }

  const hasAnyCatalogModels = () => (facets()?.models?.length || 0) > 0;

  return (
    <div class="flex h-full min-h-[calc(100dvh-56px)] flex-col gap-[18px] px-5 py-6 sm:px-8 md:min-h-0">
      {/* Single Top Filter Row (Left: dropdowns + capability filters, Right: search) */}
      <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
        <div class="flex flex-wrap items-center gap-2.5">
          {/* Provider Dropdown */}
          <Select
            size="sm"
            aria-label="按厂商筛选"
            value={providerFilter()}
            onChange={(e) => setProviderFilter(e.currentTarget.value)}
            class={
              providerFilter()
                ? "text-[var(--dial-text-root)]"
                : "text-[var(--dial-text-secondary)]"
            }
          >
            <option value="">厂商</option>
            <For each={facets()?.providers || []}>
              {(p) => <option value={p.id}>{p.name}</option>}
            </For>
          </Select>

          {/* Model Dropdown */}
          <Select
            size="sm"
            aria-label="按模型筛选"
            value={modelFilter()}
            onChange={(e) => setModelFilter(e.currentTarget.value)}
            class={cn(
              "max-w-[180px] truncate",
              modelFilter()
                ? "text-[var(--dial-text-root)]"
                : "text-[var(--dial-text-secondary)]",
            )}
          >
            <option value="">模型</option>
            <For each={visibleModelFacets()}>
              {(m) => <option value={m.id}>{m.display_name}</option>}
            </For>
          </Select>

          {/* Language Dropdown */}
          <Select
            size="sm"
            aria-label="按语言筛选"
            value={langFilter()}
            onChange={(e) => setLangFilter(e.currentTarget.value)}
            class={
              langFilter()
                ? "text-[var(--dial-text-root)]"
                : "text-[var(--dial-text-secondary)]"
            }
          >
            <option value="">语言</option>
            <option value="zh">中文</option>
            <option value="en">英文</option>
            <option value="ja">日语</option>
            <option value="ko">韩语</option>
          </Select>

          {/* Gender Dropdown */}
          <Select
            size="sm"
            aria-label="按性别筛选"
            value={genderFilter()}
            onChange={(e) => setGenderFilter(e.currentTarget.value)}
            class={
              genderFilter()
                ? "text-[var(--dial-text-root)]"
                : "text-[var(--dial-text-secondary)]"
            }
          >
            <option value="">性别</option>
            <option value="female">女</option>
            <option value="male">男</option>
            <option value="neutral">中性</option>
          </Select>

          <span aria-hidden="true" class="h-3.5 w-px bg-[var(--dial-border)]" />

          {/* Capability / Source Pills */}
          <div role="group" aria-label="能力与来源筛选" class="flex flex-wrap items-center gap-2">
            <For
              each={[
                ["", "全部"],
                ["duplex", "支持双工"],
                ["emotion", "支持情绪"],
                ["custom", "定制音色"],
                ["preset", "预置音色"],
              ] as const}
            >
              {([val, label]) => {
                const active = () => capFilter() === val;
                return (
                  <button
                    type="button"
                    aria-pressed={active() ? "true" : "false"}
                    onClick={() => setCapFilter(val)}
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
        </div>

        {/* Right Search Input */}
        <div class="relative flex h-[30px] w-full items-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2.5 transition-colors focus-within:bg-[var(--dial-surface-hover)] sm:w-[280px]">
          <SearchIcon size={13} class="mr-1.5 shrink-0 text-[var(--dial-text-tertiary)]" />
          <input
            type="search"
            aria-label="搜索音色"
            value={searchInput()}
            onInput={(e) => setSearchInput(e.currentTarget.value)}
            placeholder="搜索音色名、voice_id 或标签…"
            class="w-full bg-transparent text-xs text-[var(--dial-text-root)] placeholder:text-[var(--dial-text-tertiary)] outline-none"
          />
        </div>
      </div>

      {/* Scrollable Semantic Responsive Table */}
      <Show
        when={!loadError()}
        fallback={
          <div class="flex flex-1 items-center justify-center py-12 text-xs text-[var(--dial-error)]">
            {loadError()}
          </div>
        }
      >
        <div
          ref={scrollerEl}
          tabindex={0}
          role="region"
          aria-label="音色库列表"
          class="voice-table-wrapper studio-scroller min-h-0 flex-1 pr-0.5 outline-none"
        >
          <Show
            when={!initialLoading() || items().length > 0}
            fallback={
              <div class="space-y-2 py-2">
                <For each={[1, 2, 3, 4, 5, 6]}>
                  {() => (
                    <div class="h-[60px] w-full animate-pulse rounded-[var(--dial-radius)] bg-[var(--dial-surface)]" />
                  )}
                </For>
              </div>
            }
          >
            <Show
              when={items().length > 0}
              fallback={
                <div class="flex h-full min-h-[280px] items-center justify-center">
                  <EmptyState
                    icon={<SparklesIcon size={22} />}
                    title={hasAnyCatalogModels() ? "没有匹配的音色" : "暂无可用音色"}
                    description={
                      hasAnyCatalogModels()
                        ? "调整筛选条件或搜索关键词后再试。"
                        : "请先到供应商页面启用至少一个语音合成模型。"
                    }
                    actions={
                      !hasAnyCatalogModels() ? (
                        <a href="/admin/providers" class={buttonVariants({ variant: "primary" })}>
                          前往接入供应商
                        </a>
                      ) : undefined
                    }
                  />
                </div>
              }
            >
              <table class="voice-table">
                <thead class="studio-stage">
                  <tr class="border-b border-[var(--dial-border-subtle)] text-left text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                    <th class="border-b border-[var(--dial-border-subtle)] py-2 pr-4 pl-3.5 font-medium">
                      音色 / voice_id
                    </th>
                    <th class="border-b border-[var(--dial-border-subtle)] py-2 pr-4 font-medium">
                      供应商与模型
                    </th>
                    <th class="w-[78px] border-b border-[var(--dial-border-subtle)] py-2 pr-4 font-medium">
                      语言
                    </th>
                    <th class="w-[62px] border-b border-[var(--dial-border-subtle)] py-2 pr-4 font-medium">
                      性别
                    </th>
                    <th class="w-[92px] border-b border-[var(--dial-border-subtle)] py-2 pr-4 font-medium">
                      来源
                    </th>
                    <th class="w-[126px] border-b border-[var(--dial-border-subtle)] py-2 pr-4 font-medium">
                      能力
                    </th>
                    <th class="w-[128px] border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 text-right font-medium">
                      试听 / 操作
                    </th>
                  </tr>
                </thead>
                <tbody>
                  <For each={items()}>
                    {(v) => {
                      const key = `${v.model}::${v.id}`;
                      const isActive = () =>
                        workbenchState.activeModelId() === v.model &&
                        workbenchState.activeVoiceId() === v.id;
                      const cachedBlob = () => workbenchState.sessionPreviewBlobs()[key];
                      const canPlay = () => Boolean(v.preview_url?.trim() || cachedBlob());
                      const isPlaying = () => preview.playingKey() === key;
                      const isLoadingPlay = () => preview.loadingKey() === key;
                      const source = formatSourceInfo(v);
                      const caps = formatCapabilities(v);

                      return (
                        <tr
                          class={cn(
                            "h-[60px] transition-colors",
                            isActive()
                              ? "bg-[var(--dial-accent-bg)]"
                              : "border-b border-[var(--dial-border-subtle)] hover:bg-[var(--dial-surface-subtle)]",
                          )}
                        >
                          {/* 音色 / voice_id */}
                          <th
                            scope="row"
                            class={cn(
                              "py-2.5 pr-4 pl-3.5 text-left font-normal",
                              isActive() && "rounded-l-[var(--dial-radius)]",
                            )}
                          >
                            <div class="flex min-w-[220px] items-center gap-3">
                              <Avatar agent={voiceOrbPreset(v.id)} class="size-8" />
                              <div class="min-w-0">
                                <div class="flex items-center gap-1.5">
                                  <span class="truncate text-[13px] font-semibold text-[var(--dial-text-root)]">
                                    {v.display_name}
                                  </span>
                                  <Show when={v.is_default}>
                                    <span class="inline-flex h-[17px] shrink-0 items-center rounded-[4px] bg-[var(--dial-bg-elevated)] px-1.5 text-[10px] font-medium text-[var(--dial-accent)] dark:bg-[var(--dial-bg-panel)]">
                                      默认音色
                                    </span>
                                  </Show>
                                </div>
                                <div class="truncate font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                                  {v.id}
                                </div>
                              </div>
                            </div>
                          </th>

                          {/* 供应商与模型 */}
                          <td
                            data-label="供应商与模型"
                            class="py-2.5 pr-4 text-xs text-[var(--dial-text-secondary)]"
                          >
                            <span class="block max-w-[220px] truncate">
                              {v.provider_name} · {v.model_display_name}
                            </span>
                          </td>

                          {/* 语言 */}
                          <td data-label="语言" class="py-2.5 pr-4">
                            <span
                              class={cn(
                                "inline-flex h-[22px] items-center rounded-[5px] px-[7px] text-[11px] text-[var(--dial-text-secondary)]",
                                isActive()
                                  ? "studio-card"
                                  : "bg-[var(--dial-surface)]",
                              )}
                            >
                              {formatLanguageBadge(v.languages)}
                            </span>
                          </td>

                          {/* 性别 */}
                          <td
                            data-label="性别"
                            class="py-2.5 pr-4 text-xs text-[var(--dial-text-secondary)]"
                          >
                            {formatGenderLabel(v.gender)}
                          </td>

                          {/* 来源 */}
                          <td
                            data-label="来源"
                            class={cn(
                              "py-2.5 pr-4 text-xs",
                              source.isCustom
                                ? "font-medium text-[var(--dial-accent)]"
                                : "text-[var(--dial-text-secondary)]",
                            )}
                          >
                            {source.label}
                          </td>

                          {/* 能力 */}
                          <td
                            data-label="能力"
                            class={cn(
                              "py-2.5 pr-4 text-xs",
                              isActive() && caps !== "—"
                                ? "font-medium text-[var(--dial-accent)]"
                                : "text-[var(--dial-text-secondary)]",
                            )}
                          >
                            {caps}
                          </td>

                          {/* 试听 / 操作 */}
                          <td
                            class={cn(
                              "py-2.5 pr-3.5 text-right",
                              isActive() && "rounded-r-[var(--dial-radius)]",
                            )}
                          >
                            <div class="inline-flex items-center justify-end gap-2">
                              <Show when={canPlay()}>
                                <button
                                  type="button"
                                  aria-label={`${isPlaying() ? "停止试听" : "试听"} ${v.display_name}`}
                                  onClick={() => void togglePreview(v)}
                                  class={cn(
                                    "dial-press-icon inline-flex size-7 items-center justify-center rounded-full transition-colors",
                                    isPlaying()
                                      ? "bg-[var(--dial-accent)] text-[var(--dial-accent-fg)]"
                                      : "text-[var(--dial-text-secondary)] hover:bg-[var(--dial-surface)] hover:text-[var(--dial-text-root)]",
                                  )}
                                >
                                  <Show
                                    when={!isLoadingPlay()}
                                    fallback={<LoaderIcon size={12} class="animate-spin" />}
                                  >
                                    <Show
                                      when={isPlaying()}
                                      fallback={<PlayIcon size={11} class="translate-x-[0.5px] fill-current" />}
                                    >
                                      <PauseIcon size={11} class="fill-current" />
                                    </Show>
                                  </Show>
                                </button>
                              </Show>

                              <button
                                type="button"
                                onClick={() => useVoice(v)}
                                class={cn(
                                  "inline-flex h-7 items-center gap-1 rounded-[var(--dial-radius)] px-2.5 text-xs font-medium transition-colors",
                                  isActive()
                                    ? "studio-card border border-[var(--dial-accent)] text-[var(--dial-accent)]"
                                    : "bg-[var(--dial-surface)] text-[var(--dial-text-root)] hover:bg-[var(--dial-surface-hover)]",
                                )}
                              >
                                <Show when={isActive()}>
                                  <CheckIcon size={12} />
                                </Show>
                                {isActive() ? "使用中" : "使用"}
                              </button>
                            </div>
                          </td>
                        </tr>
                      );
                    }}
                  </For>
                </tbody>
              </table>

              {/* Silent near-bottom prefetch sentinel (no footer prompt or pagination controls) */}
              <div ref={sentinelEl} aria-hidden="true" class="h-px w-full" />
            </Show>
          </Show>
        </div>
      </Show>
    </div>
  );
}
