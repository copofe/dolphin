import { For, Show, createMemo, createSignal } from "solid-js";
import type { PlaygroundModel, ProviderSummary } from "../../lib/api";
import { Button, Checkbox, Input, SearchIcon, Tag, cn } from "../../ui";

export function validateModelRule(raw: string): { value: string; error?: string } {
  const rule = raw.trim();
  if (!rule) {
    return { value: "", error: "请输入模型 ID 或通配规则" };
  }
  if (rule.length > 128 || /[\\?#\s]/.test(rule)) {
    return { value: rule, error: "规则不能包含空白或 \\ ? # 字符，且不超过 128 个字符" };
  }
  if (rule === "*") {
    return { value: "*" };
  }
  if (rule.includes("*")) {
    if (!rule.endsWith("/*")) {
      return { value: rule, error: "通配符仅支持 * 或 供应商ID/*（如 aliyun/*）" };
    }
    const prefix = rule.slice(0, -2);
    if (!prefix || prefix.includes("/") || prefix.includes("*")) {
      return { value: rule, error: "通配符仅支持 * 或 供应商ID/*（如 aliyun/*）" };
    }
  }
  return { value: rule };
}

export function isAllAllowed(allowed: string[]): boolean {
  return allowed.includes("*");
}

export function normalizeStoredAllowedModels(allowed?: string[]): string[] {
  if (!allowed || allowed.length === 0 || allowed.includes("*")) {
    return ["*"];
  }
  return [...allowed];
}

export function toggleAllModels(checked: boolean): string[] {
  return checked ? ["*"] : [];
}

export function toggleProviderWildcard(
  current: string[],
  providerId: string,
  providerModelIds: string[],
  checked: boolean,
): string[] {
  const wildcard = `${providerId}/*`;
  const base = current.filter((item) => item !== "*");
  if (!checked) {
    return base.filter((item) => item !== wildcard);
  }
  const modelSet = new Set(providerModelIds);
  const filtered = base.filter(
    (item) =>
      item !== wildcard &&
      !modelSet.has(item) &&
      !item.startsWith(`${providerId}/`),
  );
  return [...filtered, wildcard];
}

export function toggleSingleModel(
  current: string[],
  targetId: string,
  checked: boolean,
): string[] {
  const base = current.filter((item) => item !== "*");
  if (!checked) {
    return base.filter((item) => item !== targetId);
  }
  if (base.includes(targetId)) {
    return base;
  }
  return [...base, targetId];
}

export function addRule(
  current: string[],
  raw: string,
  providerModelsMap?: Map<string, string[]>,
): { next: string[]; error?: string } {
  const { value, error } = validateModelRule(raw);
  if (error) {
    return { next: current, error };
  }
  if (value === "*") {
    return { next: ["*"] };
  }
  if (value.endsWith("/*")) {
    const pid = value.slice(0, -2);
    return {
      next: toggleProviderWildcard(current, pid, providerModelsMap?.get(pid) ?? [], true),
    };
  }
  return { next: toggleSingleModel(current, value, true) };
}

export function removeRule(current: string[], rule: string): string[] {
  return current.filter((item) => item !== rule);
}

interface ProviderGroup {
  providerId: string;
  providerName: string;
  models: PlaygroundModel[];
}

export function AllowedModelsPicker(props: {
  value: string[];
  onChange: (next: string[]) => void;
  models: PlaygroundModel[];
  providers: ProviderSummary[];
  error?: string;
}) {
  const [search, setSearch] = createSignal("");
  const [customInput, setCustomInput] = createSignal("");
  const [customError, setCustomError] = createSignal("");

  const allSelected = createMemo(() => isAllAllowed(props.value));
  const selectedSet = createMemo(() => new Set(props.value));

  const providerModelsMap = createMemo(() => {
    const map = new Map<string, string[]>();
    for (const m of props.models) {
      if (m.is_route) continue;
      const list = map.get(m.provider) ?? [];
      list.push(m.id);
      map.set(m.provider, list);
    }
    return map;
  });

  const providerGroups = createMemo<ProviderGroup[]>(() => {
    const byProvider = new Map<string, ProviderGroup>();
    for (const p of props.providers) {
      if (!p.configured) continue;
      byProvider.set(p.provider.id, {
        providerId: p.provider.id,
        providerName: p.provider.name || p.provider.id,
        models: [],
      });
    }
    for (const m of props.models) {
      if (m.is_route) continue;
      let group = byProvider.get(m.provider);
      if (!group) {
        group = {
          providerId: m.provider,
          providerName: m.provider_name || m.provider,
          models: [],
        };
        byProvider.set(m.provider, group);
      }
      group.models.push(m);
    }
    return [...byProvider.values()].sort((a, b) => a.providerId.localeCompare(b.providerId));
  });

  const routeModels = createMemo(() => props.models.filter((m) => m.is_route));

  const filteredGroups = createMemo(() => {
    const q = search().trim().toLowerCase();
    if (!q) return providerGroups();
    return providerGroups()
      .map((g) => {
        const providerMatch =
          g.providerId.toLowerCase().includes(q) ||
          g.providerName.toLowerCase().includes(q) ||
          `${g.providerId}/*`.toLowerCase().includes(q);
        if (providerMatch) return g;
        const matchedModels = g.models.filter(
          (m) =>
            m.id.toLowerCase().includes(q) ||
            m.display_name.toLowerCase().includes(q) ||
            m.type.toLowerCase().includes(q),
        );
        if (matchedModels.length === 0) return null;
        return { ...g, models: matchedModels };
      })
      .filter((g): g is ProviderGroup => g !== null);
  });

  const filteredRoutes = createMemo(() => {
    const q = search().trim().toLowerCase();
    if (!q) return routeModels();
    return routeModels().filter(
      (r) => r.id.toLowerCase().includes(q) || r.type.toLowerCase().includes(q),
    );
  });

  function handleAddCustom() {
    const res = addRule(props.value, customInput(), providerModelsMap());
    if (res.error) {
      setCustomError(res.error);
      return;
    }
    setCustomError("");
    setCustomInput("");
    props.onChange(res.next);
  }

  return (
    <fieldset class="space-y-2 border-0 border-t border-[var(--dial-border-subtle)] p-0 pt-3.5">
      <div class="flex items-center justify-between gap-2">
        <legend class="text-xs font-medium text-[var(--dial-text-secondary)]">允许模型</legend>
        <Checkbox
          checked={allSelected()}
          onCheckedChange={(checked) => props.onChange(toggleAllModels(checked))}
        >
          <span class="font-mono text-[11px] text-[var(--dial-text-secondary)]">* 全部模型</span>
        </Checkbox>
      </div>

      {/* Selected rules bar */}
      <div
        class="flex min-h-9 flex-wrap items-center gap-1.5 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2.5 py-1.5"
        aria-label="已选模型权限规则"
      >
        <Show
          when={props.value.length > 0}
          fallback={
            <span class="text-[11px] text-[var(--dial-text-tertiary)]">未选择模型权限</span>
          }
        >
          <For each={props.value}>
            {(rule) => (
              <Tag
                size="sm"
                palette={rule === "*" ? "accent" : rule.endsWith("/*") ? "info" : "neutral"}
                class="font-mono"
                removeLabel={`移除规则 ${rule}`}
                onRemove={() => props.onChange(removeRule(props.value, rule))}
              >
                {rule === "*" ? "* 全部模型" : rule}
              </Tag>
            )}
          </For>
        </Show>
      </div>

      {/* Searchable provider/model checklist box */}
      <div
        class={cn(
          "space-y-2 rounded-[var(--dial-radius-card-sm)] border border-[var(--dial-border-subtle)] bg-[var(--dial-bg-elevated)] p-2.5 transition-opacity",
          allSelected() && "opacity-75 hover:opacity-100 focus-within:opacity-100",
        )}
      >
        <div class="relative flex h-[30px] items-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2.5">
          <SearchIcon size={12} class="mr-1.5 shrink-0 text-[var(--dial-text-tertiary)]" />
          <input
            type="search"
            value={search()}
            onInput={(e) => setSearch(e.currentTarget.value)}
            placeholder="筛选供应商或模型 ID"
            aria-label="搜索可选模型"
            autocorrect="off"
            autocapitalize="none"
            spellcheck={false}
            class="w-full bg-transparent text-xs text-[var(--dial-text-root)] placeholder:text-[var(--dial-text-tertiary)] outline-none"
          />
        </div>

        <div class="studio-scroller max-h-48 space-y-1.5 overflow-y-auto pr-0.5">
          <Show
            when={filteredGroups().length > 0 || filteredRoutes().length > 0}
            fallback={
              <p class="py-3 text-center text-[11px] text-[var(--dial-text-tertiary)]">
                {search().trim() ? "无匹配项" : "暂无已启用模型"}
              </p>
            }
          >
            <For each={filteredGroups()}>
              {(group) => {
                const wildcard = `${group.providerId}/*`;
                const providerWildcardSelected = () => selectedSet().has(wildcard);
                const modelIds = () => group.models.map((m) => m.id);
                return (
                  <div class="rounded-[7px] bg-[var(--dial-surface-subtle)] px-2.5 py-2">
                    <div class="flex items-center justify-between gap-2">
                      <Checkbox
                        checked={providerWildcardSelected()}
                        onCheckedChange={(checked) =>
                          props.onChange(
                            toggleProviderWildcard(
                              props.value,
                              group.providerId,
                              modelIds(),
                              checked,
                            ),
                          )
                        }
                      >
                        <span class="flex flex-wrap items-center gap-1.5 text-xs">
                          <code class="font-mono font-medium text-[var(--dial-text-root)]">
                            {wildcard}
                          </code>
                          <span class="text-[var(--dial-text-secondary)]">
                            {group.providerName}
                          </span>
                        </span>
                      </Checkbox>
                      <Show when={group.models.length > 0}>
                        <span class="shrink-0 font-mono text-[10px] text-[var(--dial-text-tertiary)]">
                          {group.models.length} 模型
                        </span>
                      </Show>
                    </div>

                    <Show when={group.models.length > 0 && !providerWildcardSelected()}>
                      <div class="mt-1.5 space-y-1 border-t border-[var(--dial-border-subtle)] pt-1.5 pl-5">
                        <For each={group.models}>
                          {(m) => {
                            const isChecked = () => selectedSet().has(m.id);
                            return (
                              <div class="flex items-center justify-between gap-2 py-0.5">
                                <Checkbox
                                  checked={isChecked()}
                                  onCheckedChange={(checked) =>
                                    props.onChange(toggleSingleModel(props.value, m.id, checked))
                                  }
                                >
                                  <code class="font-mono text-[11px] text-[var(--dial-text-root)]">
                                    {m.id}
                                  </code>
                                </Checkbox>
                                <span
                                  class={cn(
                                    "shrink-0 font-mono text-[10px] font-semibold",
                                    m.type === "tts"
                                      ? "text-[var(--dial-success)]"
                                      : "text-[var(--dial-accent)]",
                                  )}
                                >
                                  {m.type.toUpperCase()}
                                </span>
                              </div>
                            );
                          }}
                        </For>
                      </div>
                    </Show>
                  </div>
                );
              }}
            </For>

            <Show when={filteredRoutes().length > 0}>
              <div class="rounded-[7px] bg-[var(--dial-surface-subtle)] px-2.5 py-2">
                <div class="mb-1 text-[10px] font-semibold uppercase tracking-[0.03em] text-[var(--dial-text-tertiary)]">
                  模型路由
                </div>
                <div class="space-y-1">
                  <For each={filteredRoutes()}>
                    {(rt) => (
                      <div class="flex items-center justify-between gap-2">
                        <Checkbox
                          checked={selectedSet().has(rt.id)}
                          onCheckedChange={(checked) =>
                            props.onChange(toggleSingleModel(props.value, rt.id, checked))
                          }
                        >
                          <code class="font-mono text-[11px] text-[var(--dial-text-root)]">
                            {rt.id}
                          </code>
                        </Checkbox>
                        <span
                          class={cn(
                            "shrink-0 font-mono text-[10px] font-semibold",
                            rt.type === "tts"
                              ? "text-[var(--dial-success)]"
                              : "text-[var(--dial-accent)]",
                          )}
                        >
                          {rt.type.toUpperCase()}
                        </span>
                      </div>
                    )}
                  </For>
                </div>
              </div>
            </Show>
          </Show>
        </div>

        {/* Manual custom rule input */}
        <div class="flex items-center gap-1.5 pt-0.5">
          <Input
            mono
            class="h-[30px] text-xs"
            value={customInput()}
            invalid={Boolean(customError())}
            placeholder="自定义规则，如 minimax/* 或 asr/prod"
            aria-label="手动添加允许的模型规则"
            autocorrect="off"
            autocapitalize="none"
            spellcheck={false}
            onInput={(e) => {
              setCustomInput(e.currentTarget.value);
              if (customError()) setCustomError("");
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.isComposing) {
                e.preventDefault();
                handleAddCustom();
              }
            }}
          />
          <Button
            type="button"
            variant="surface"
            size="sm"
            class="h-[30px] shrink-0 px-3 text-xs"
            onClick={handleAddCustom}
          >
            添加
          </Button>
        </div>
        <Show when={customError()}>
          {(err) => (
            <p role="alert" class="text-xs text-[var(--dial-error)]">
              {err()}
            </p>
          )}
        </Show>
      </div>

      <Show when={props.error}>
        {(err) => (
          <p role="alert" class="text-xs text-[var(--dial-error)]">
            {err()}
          </p>
        )}
      </Show>
    </fieldset>
  );
}
