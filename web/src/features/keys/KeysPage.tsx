import { For, Show, createMemo, createSignal } from "solid-js";
import {
  Button,
  CheckIcon,
  ChevronRightIcon,
  ConfirmAction,
  CopyIcon,
  Dialog,
  Drawer,
  EyeIcon,
  EyeOffIcon,
  FormField,
  Input,
  KeyRoundIcon,
  PlusIcon,
  SearchIcon,
  Switch,
  Tag,
  TrashIcon,
  cn,
  toast,
} from "../../ui";
import { api, errorMessage, type APIKeyRecord, type APIKeyScope } from "../../lib/api";
import { useQuery } from "../../lib/query";
import { invalidateAccess, queryKeys } from "../../lib/queryKeys";
import { LoadError, Loading } from "../../components/RequestState";
import { AllowedModelsPicker, normalizeStoredAllowedModels } from "./AllowedModelsPicker";

const DEFAULT_KEY_SCOPES: APIKeyScope[] = ["tts", "asr"];

const SCOPE_OPTIONS: ReadonlyArray<{
  value: APIKeyScope;
  label: string;
  short: string;
  tone: "neutral" | "info" | "warning" | "accent";
}> = [
  { value: "tts", label: "语音合成", short: "TTS", tone: "neutral" },
  { value: "asr", label: "语音识别", short: "ASR", tone: "neutral" },
  { value: "voice:clone", label: "音色复刻", short: "复刻", tone: "warning" },
  { value: "voice:design", label: "音色设计", short: "设计", tone: "info" },
];

function toggleScope(list: APIKeyScope[], scope: APIKeyScope): APIKeyScope[] {
  return list.includes(scope) ? list.filter((s) => s !== scope) : [...list, scope];
}

function hasVoiceMutationScope(list: APIKeyScope[]): boolean {
  return list.includes("voice:clone") || list.includes("voice:design");
}

function formatCompactCount(n: number): string {
  if (n >= 1000 && n % 1000 === 0) return `${n / 1000}k`;
  return String(n);
}

// @elyx design/screens/keys.elyx#KeysListLight
export default function KeysPage() {
  const keysQuery = useQuery({
    queryKey: queryKeys.apiKeys,
    queryFn: () => api.listAPIKeys(),
  });
  const modelsQuery = useQuery({
    queryKey: queryKeys.models,
    queryFn: () => api.playgroundModels(),
  });
  const providersQuery = useQuery({
    queryKey: queryKeys.providers,
    queryFn: () => api.listProviders(),
  });

  const keys = createMemo(() => keysQuery.data()?.data ?? []);
  const allPlaygroundModels = createMemo(() => modelsQuery.data()?.data ?? []);
  const providers = createMemo(() => providersQuery.data()?.data ?? []);
  const refreshAccess = () => invalidateAccess();

  // Filters
  const [statusFilter, setStatusFilter] = createSignal<"all" | "active" | "revoked">("all");
  const [search, setSearch] = createSignal("");

  const counts = createMemo(() => {
    const list = keys();
    return {
      all: list.length,
      active: list.filter((k) => k.status === "active").length,
      revoked: list.filter((k) => k.status === "revoked").length,
    };
  });

  const visibleKeys = createMemo(() => {
    const sf = statusFilter();
    const q = search().trim().toLowerCase();
    return keys().filter((k) => {
      if (sf === "active" && k.status !== "active") return false;
      if (sf === "revoked" && k.status !== "revoked") return false;
      if (q && !k.name.toLowerCase().includes(q) && !k.key_prefix.toLowerCase().includes(q)) {
        return false;
      }
      return true;
    });
  });

  // Unified 560px Config Drawer (Create + Edit, 100% manual save)
  const [drawerOpen, setDrawerOpen] = createSignal(false);
  const [editingKey, setEditingKey] = createSignal<APIKeyRecord | null>(null);
  const [draftName, setDraftName] = createSignal("");
  const [draftActive, setDraftActive] = createSignal(true);
  const [draftScopes, setDraftScopes] = createSignal<APIKeyScope[]>([...DEFAULT_KEY_SCOPES]);
  const [draftMaxVoices, setDraftMaxVoices] = createSignal("");
  const [draftAllowedModels, setDraftAllowedModels] = createSignal<string[]>(["*"]);
  const [draftModelsError, setDraftModelsError] = createSignal("");
  const [draftMaxConcurrent, setDraftMaxConcurrent] = createSignal("");
  const [draftRpmLimit, setDraftRpmLimit] = createSignal("");
  const [draftDailyChars, setDraftDailyChars] = createSignal("");
  const [draftDailyAudioSec, setDraftDailyAudioSec] = createSignal("");
  const [saving, setSaving] = createSignal(false);

  // Issued secret modal
  const [issuedSecret, setIssuedSecret] = createSignal("");
  const [copiedModalPart, setCopiedModalPart] = createSignal<"key" | "curl" | null>(null);

  // Inline reveal / copy state
  const [revealedSecrets, setRevealedSecrets] = createSignal<Record<string, string>>({});
  const [visibleKeyIds, setVisibleKeyIds] = createSignal<Record<string, boolean>>({});
  const [loadingSecretId, setLoadingSecretId] = createSignal<string | null>(null);
  const [copiedKeyId, setCopiedKeyId] = createSignal<string | null>(null);

  async function fetchSecret(id: string): Promise<string> {
    const cached = revealedSecrets()[id];
    if (cached) return cached;
    setLoadingSecretId(id);
    try {
      const res = await api.revealAPIKey(id);
      setRevealedSecrets((prev) => ({ ...prev, [id]: res.api_key }));
      return res.api_key;
    } finally {
      setLoadingSecretId((cur) => (cur === id ? null : cur));
    }
  }

  async function toggleRevealKey(k: APIKeyRecord) {
    if (visibleKeyIds()[k.id]) {
      setVisibleKeyIds((prev) => ({ ...prev, [k.id]: false }));
      return;
    }
    try {
      await fetchSecret(k.id);
      setVisibleKeyIds((prev) => ({ ...prev, [k.id]: true }));
    } catch (err) {
      toast.error(errorMessage(err, "获取完整密钥失败"));
    }
  }

  async function copyKeySecret(k: APIKeyRecord) {
    try {
      const secret = await fetchSecret(k.id);
      await navigator.clipboard.writeText(secret);
      setCopiedKeyId(k.id);
      window.setTimeout(() => {
        setCopiedKeyId((cur) => (cur === k.id ? null : cur));
      }, 1800);
      toast.success(`已复制密钥「${k.name}」`);
    } catch (err) {
      toast.error(errorMessage(err, "复制密钥失败"));
    }
  }

  function openCreate() {
    setEditingKey(null);
    setDraftName("");
    setDraftActive(true);
    setDraftScopes([...DEFAULT_KEY_SCOPES]);
    setDraftMaxVoices("");
    setDraftAllowedModels(["*"]);
    setDraftModelsError("");
    setDraftMaxConcurrent("");
    setDraftRpmLimit("");
    setDraftDailyChars("");
    setDraftDailyAudioSec("");
    setDrawerOpen(true);
  }

  function openEdit(k: APIKeyRecord) {
    setEditingKey(k);
    setDraftName(k.name);
    setDraftActive(k.status === "active");
    setDraftScopes(k.scopes?.length ? [...k.scopes] : [...DEFAULT_KEY_SCOPES]);
    setDraftMaxVoices(k.max_voices > 0 ? String(k.max_voices) : "");
    setDraftAllowedModels(normalizeStoredAllowedModels(k.allowed_models));
    setDraftModelsError("");
    setDraftMaxConcurrent(k.max_concurrent > 0 ? String(k.max_concurrent) : "");
    setDraftRpmLimit(k.rpm_limit > 0 ? String(k.rpm_limit) : "");
    setDraftDailyChars(k.daily_char_limit > 0 ? String(k.daily_char_limit) : "");
    setDraftDailyAudioSec(
      k.daily_audio_ms_limit > 0 ? String(Math.round(k.daily_audio_ms_limit / 1000)) : "",
    );
    setDrawerOpen(true);
  }

  async function saveKey() {
    const target = editingKey();
    if (!target && !draftName().trim()) {
      toast.error("请输入密钥名称");
      return;
    }
    if (draftScopes().length === 0) {
      toast.error("请至少选择一项能力权限");
      return;
    }
    if (draftAllowedModels().length === 0) {
      setDraftModelsError("请至少选择一项允许的模型，或勾选 * 全部模型");
      return;
    }
    const maxVoicesNum = Number(draftMaxVoices() || 0);
    const maxConcNum = Number(draftMaxConcurrent() || 0);
    const rpmNum = Number(draftRpmLimit() || 0);
    const charsNum = Number(draftDailyChars() || 0);
    const secNum = Number(draftDailyAudioSec() || 0);
    if (
      !Number.isSafeInteger(maxVoicesNum) ||
      maxVoicesNum < 0 ||
      !Number.isSafeInteger(maxConcNum) ||
      maxConcNum < 0 ||
      !Number.isSafeInteger(rpmNum) ||
      rpmNum < 0 ||
      !Number.isSafeInteger(charsNum) ||
      charsNum < 0 ||
      !Number.isFinite(secNum) ||
      secNum < 0
    ) {
      toast.error("限流与配额必须为非负数");
      return;
    }

    setSaving(true);
    try {
      const payload = {
        scopes: draftScopes(),
        max_voices: hasVoiceMutationScope(draftScopes()) ? maxVoicesNum || 0 : 0,
        allowed_models: draftAllowedModels(),
        max_concurrent: maxConcNum || 0,
        rpm_limit: rpmNum || 0,
        daily_char_limit: charsNum || 0,
        daily_audio_ms_limit: Math.round((secNum || 0) * 1000),
      };

      if (target) {
        await api.updateAPIKey(target.id, {
          ...payload,
          status: draftActive() ? "active" : "revoked",
        });
        setDrawerOpen(false);
        await refreshAccess();
        toast.success(`已保存密钥「${target.name}」配置`);
      } else {
        const res = await api.createAPIKey({
          name: draftName().trim(),
          ...payload,
        });
        setRevealedSecrets((prev) => ({ ...prev, [res.key.id]: res.api_key }));
        setDrawerOpen(false);
        setIssuedSecret(res.api_key);
        await refreshAccess();
        toast.success("API Key 已签发");
      }
    } catch (err) {
      toast.error(errorMessage(err, target ? "保存密钥配置失败" : "创建 API Key 失败"));
    } finally {
      setSaving(false);
    }
  }

  async function deleteKey(k: APIKeyRecord) {
    await api.deleteAPIKey(k.id);
    setRevealedSecrets((prev) => {
      const next = { ...prev };
      delete next[k.id];
      return next;
    });
    setVisibleKeyIds((prev) => {
      const next = { ...prev };
      delete next[k.id];
      return next;
    });
    if (editingKey()?.id === k.id) {
      setDrawerOpen(false);
      setEditingKey(null);
    }
    await refreshAccess();
    toast.success(`已删除密钥 ${k.name}`);
  }

  async function copyModalText(kind: "key" | "curl", text: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedModalPart(kind);
      window.setTimeout(() => {
        setCopiedModalPart((cur) => (cur === kind ? null : cur));
      }, 1600);
      toast.success(kind === "key" ? "已复制 API Key" : "已复制 curl 命令");
    } catch {
      toast.error("复制失败");
    }
  }

  const curlSnippet = () => {
    const origin =
      typeof window !== "undefined" && window.location?.origin
        ? window.location.origin
        : "http://127.0.0.1:8080";
    return `curl -sS ${origin}/v1/models \\\n  -H "Authorization: Bearer ${issuedSecret()}"`;
  };

  return (
    <Show
      when={!keysQuery.isPending()}
      fallback={
        <div class="p-8">
          <Loading />
        </div>
      }
    >
      <Show
        when={!keysQuery.isError()}
        fallback={
          <div class="p-8">
            <LoadError message="无法加载 API 密钥" retry={() => void keysQuery.refetch()} />
          </div>
        }
      >
        <div class="flex h-full min-h-[calc(100dvh-56px)] flex-col gap-[18px] px-5 py-6 sm:px-8 md:min-h-0">
          {/* Top Single-Row Filter & Action Bar */}
          <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
            <div role="group" aria-label="密钥状态" class="flex flex-wrap items-center gap-1.5">
              <For
                each={[
                  ["all", "全部", counts().all, false],
                  ["active", "有效", counts().active, false],
                  ["revoked", "已吊销", counts().revoked, true],
                ] as const}
              >
                {([value, label, count, danger]) => {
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
                            : danger && count > 0
                              ? "text-[var(--dial-error)]"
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
              <Show when={keys().length > 0}>
                <div class="relative flex h-[30px] min-w-0 flex-1 items-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2.5 transition-colors focus-within:bg-[var(--dial-surface-hover)] sm:w-[248px] sm:flex-none">
                  <SearchIcon
                    size={13}
                    class="mr-1.5 shrink-0 text-[var(--dial-text-tertiary)]"
                  />
                  <input
                    type="search"
                    aria-label="搜索 API 密钥"
                    value={search()}
                    onInput={(e) => setSearch(e.currentTarget.value)}
                    placeholder="搜索名称或密钥前缀"
                    class="w-full bg-transparent text-xs text-[var(--dial-text-root)] placeholder:text-[var(--dial-text-tertiary)] outline-none"
                  />
                  <Show when={search().length > 0}>
                    <button
                      type="button"
                      aria-label="清空密钥搜索"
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
                新建密钥
              </Button>
            </div>
          </div>

          {/* Table / Empty States */}
          <Show
            when={keys().length > 0}
            fallback={
              <div class="flex flex-1 items-center justify-center py-16">
                <p class="text-xs text-[var(--dial-text-tertiary)]">暂无 API 密钥</p>
              </div>
            }
          >
            <Show
              when={visibleKeys().length > 0}
              fallback={
                <div class="flex flex-1 items-center justify-center py-16">
                  <div class="flex items-center gap-2 text-xs text-[var(--dial-text-tertiary)]">
                    <span>无匹配密钥</span>
                    <button
                      type="button"
                      onClick={() => {
                        setStatusFilter("all");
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
                aria-label="应用密钥列表"
                class="voice-table-wrapper studio-scroller min-h-0 flex-1 pr-0.5 outline-none"
              >
                <table class="voice-table">
                  <thead class="studio-stage">
                    <tr class="text-left text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                      <th class="w-[200px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 pl-3.5 font-medium">
                        名称
                      </th>
                      <th class="w-[230px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                        密钥
                      </th>
                      <th class="w-[180px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                        允许模型
                      </th>
                      <th class="border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                        限流与配额
                      </th>
                      <th class="w-[84px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                        状态
                      </th>
                      <th class="w-[128px] border-b border-[var(--dial-border-subtle)] py-2 pr-3 font-medium">
                        最近使用
                      </th>
                      <th class="w-[108px] border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 text-right font-medium">
                        操作
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    <For each={visibleKeys()}>
                      {(k) => {
                        const isRevoked = () => k.status !== "active";
                        const scopeItems = () =>
                          SCOPE_OPTIONS.filter((o) =>
                            (k.scopes?.length ? k.scopes : DEFAULT_KEY_SCOPES).includes(o.value),
                          );
                        const quotaSub = () => {
                          const parts: string[] = [];
                          if (k.daily_char_limit > 0) {
                            parts.push(`${formatCompactCount(k.daily_char_limit)} 字/天`);
                          }
                          if (k.max_voices > 0) {
                            parts.push(`音色 ${k.max_voices}`);
                          }
                          if (k.daily_audio_ms_limit > 0) {
                            parts.push(`${Math.round(k.daily_audio_ms_limit / 1000)}s ASR/天`);
                          }
                          return parts.join(" · ");
                        };

                        return (
                          <tr
                            onClick={() => openEdit(k)}
                            class={cn(
                              "group h-[66px] cursor-pointer border-b border-[var(--dial-border-subtle)] transition-colors hover:bg-[var(--dial-surface-subtle)]",
                              isRevoked() && "opacity-70",
                            )}
                          >
                            {/* 名称 + Scopes */}
                            <th scope="row" class="py-2.5 pr-3 pl-3.5 text-left align-middle font-normal">
                              <div class="flex min-w-[164px] items-center gap-2.5">
                                <span class="grid size-8 shrink-0 place-items-center rounded-[8px] bg-[var(--dial-surface)] text-[var(--dial-text-label)]">
                                  <KeyRoundIcon size={15} />
                                </span>
                                <div class="min-w-0">
                                  <div class="truncate text-[13px] font-semibold text-[var(--dial-text-root)]">
                                    {k.name}
                                  </div>
                                  <div class="mt-0.5 flex flex-wrap items-center gap-1">
                                    <For each={scopeItems()}>
                                      {(opt) => (
                                        <span
                                          class={cn(
                                            "inline-flex h-4 items-center rounded-[4px] px-1 text-[9px] font-medium",
                                            opt.tone === "warning"
                                              ? "bg-[var(--dial-warning-bg)] text-[var(--dial-warning)]"
                                              : opt.tone === "info"
                                                ? "bg-[var(--dial-accent-bg)] text-[var(--dial-accent)]"
                                                : "bg-[var(--dial-surface)] font-mono text-[var(--dial-text-secondary)]",
                                          )}
                                        >
                                          {opt.short}
                                        </span>
                                      )}
                                    </For>
                                  </div>
                                </div>
                              </div>
                            </th>

                            {/* 密钥 */}
                            <td
                              data-label="密钥"
                              class="py-2.5 pr-3 align-middle"
                              onClick={(e) => e.stopPropagation()}
                            >
                              <div class="flex items-center gap-1">
                                <code
                                  class="max-w-[172px] truncate rounded-[5px] bg-[var(--dial-surface)] px-2 py-1 font-mono text-[11px] text-[var(--dial-text-secondary)] select-all"
                                  title={
                                    visibleKeyIds()[k.id] && revealedSecrets()[k.id]
                                      ? revealedSecrets()[k.id]
                                      : k.has_secret
                                        ? undefined
                                        : "旧版本签发的密钥未保存可还原内容"
                                  }
                                >
                                  {visibleKeyIds()[k.id] && revealedSecrets()[k.id]
                                    ? revealedSecrets()[k.id]
                                    : k.key_prefix}
                                </code>
                                <Show when={k.has_secret}>
                                  <Button
                                    type="button"
                                    variant="ghost"
                                    size="icon-sm"
                                    class="size-6"
                                    disabled={loadingSecretId() === k.id}
                                    aria-label={
                                      visibleKeyIds()[k.id]
                                        ? `隐藏密钥 ${k.name}`
                                        : `查看密钥 ${k.name}`
                                    }
                                    title={visibleKeyIds()[k.id] ? "隐藏密钥" : "查看完整密钥"}
                                    onClick={() => void toggleRevealKey(k)}
                                  >
                                    <Show
                                      when={visibleKeyIds()[k.id]}
                                      fallback={<EyeIcon size={13} />}
                                    >
                                      <EyeOffIcon size={13} />
                                    </Show>
                                  </Button>
                                  <Button
                                    type="button"
                                    variant="ghost"
                                    size="icon-sm"
                                    class="size-6"
                                    disabled={loadingSecretId() === k.id}
                                    aria-label={`复制密钥 ${k.name}`}
                                    title="复制完整密钥"
                                    onClick={() => void copyKeySecret(k)}
                                  >
                                    <Show
                                      when={copiedKeyId() === k.id}
                                      fallback={<CopyIcon size={13} />}
                                    >
                                      <CheckIcon size={13} class="text-[var(--dial-success)]" />
                                    </Show>
                                  </Button>
                                </Show>
                              </div>
                            </td>

                            {/* 允许模型 */}
                            <td data-label="允许模型" class="py-2.5 pr-3 align-middle">
                              <Show
                                when={
                                  k.allowed_models &&
                                  k.allowed_models.length > 0 &&
                                  !k.allowed_models.includes("*")
                                }
                                fallback={
                                  <Tag size="sm" palette="accent" class="font-mono">
                                    * 全部
                                  </Tag>
                                }
                              >
                                <div
                                  class="inline-flex flex-wrap items-center gap-1"
                                  title={k.allowed_models.join(", ")}
                                >
                                  <For each={k.allowed_models.slice(0, 2)}>
                                    {(rule) => (
                                      <Tag
                                        size="sm"
                                        palette={rule.endsWith("/*") ? "info" : "neutral"}
                                        class="font-mono"
                                      >
                                        {rule}
                                      </Tag>
                                    )}
                                  </For>
                                  <Show when={k.allowed_models.length > 2}>
                                    <Tag size="sm" palette="neutral" class="font-mono">
                                      +{k.allowed_models.length - 2}
                                    </Tag>
                                  </Show>
                                </div>
                              </Show>
                            </td>

                            {/* 限流与配额 */}
                            <td data-label="限流与配额" class="py-2.5 pr-3 align-middle font-mono text-[11px]">
                              <div class="text-[var(--dial-text-primary)]">
                                并发 {k.max_concurrent || "不限"} ·{" "}
                                {k.rpm_limit > 0 ? `${k.rpm_limit} RPM` : "不限 RPM"}
                              </div>
                              <Show when={quotaSub()}>
                                {(sub) => (
                                  <div class="mt-0.5 text-[var(--dial-text-tertiary)]">{sub()}</div>
                                )}
                              </Show>
                            </td>

                            {/* 状态 */}
                            <td data-label="状态" class="py-2.5 pr-3 align-middle">
                              <Tag dot size="sm" palette={k.status === "active" ? "success" : "danger"}>
                                {k.status === "active" ? "有效" : "已吊销"}
                              </Tag>
                            </td>

                            {/* 最近使用 */}
                            <td
                              data-label="最近使用"
                              class="py-2.5 pr-3 align-middle font-mono text-[11px] text-[var(--dial-text-tertiary)]"
                            >
                              {k.last_used_at
                                ? new Date(k.last_used_at).toLocaleString()
                                : "尚未使用"}
                            </td>

                            {/* 操作 */}
                            <td class="py-2.5 pr-3.5 text-right align-middle">
                              <div
                                class="inline-flex items-center justify-end gap-1"
                                onClick={(e) => e.stopPropagation()}
                              >
                                <Button
                                  variant="surface"
                                  size="sm"
                                  class="h-7 px-2.5 text-xs"
                                  aria-label={`配置密钥 ${k.name}`}
                                  onClick={() => openEdit(k)}
                                >
                                  配置
                                  <ChevronRightIcon size={12} />
                                </Button>
                                <ConfirmAction
                                  title={`删除密钥「${k.name}」？`}
                                  description="删除后该密钥将立即失效。"
                                  confirmLabel="删除密钥"
                                  danger
                                  triggerVariant="ghost"
                                  triggerSize="icon-sm"
                                  aria-label={`删除密钥 ${k.name}`}
                                  onConfirm={() => deleteKey(k)}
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

          {/* 560px Unified Key Config Drawer (Create + Edit, Pure Manual Save) */}
          <Drawer
            open={drawerOpen()}
            onOpenChange={(open) => {
              if (!open && !saving()) setDrawerOpen(false);
            }}
            title={editingKey() ? editingKey()!.name : "新建 API 密钥"}
            badge={
              <Show when={editingKey()}>
                <Tag
                  size="sm"
                  dot
                  palette={draftActive() ? "success" : "danger"}
                >
                  {draftActive() ? "有效" : "已吊销"}
                </Tag>
              </Show>
            }
            class="w-[min(560px,94vw)]"
            bodyClass="space-y-4 px-6 py-5"
            footer={
              <div class="flex w-full items-center justify-between gap-2">
                <div>
                  <Show when={editingKey()}>
                    {(k) => (
                      <ConfirmAction
                        title={`删除密钥「${k().name}」？`}
                        description="删除后该密钥将立即失效。"
                        confirmLabel="删除密钥"
                        danger
                        triggerVariant="ghost"
                        triggerSize="sm"
                        onConfirm={() => deleteKey(k())}
                      >
                        <TrashIcon size={13} class="text-[var(--dial-error)]" />
                        <span class="text-[var(--dial-error)]">删除密钥</span>
                      </ConfirmAction>
                    )}
                  </Show>
                </div>
                <div class="flex items-center gap-2">
                  <Button
                    type="button"
                    variant="quiet"
                    size="sm"
                    disabled={saving()}
                    onClick={() => setDrawerOpen(false)}
                  >
                    取消
                  </Button>
                  <Button
                    type="button"
                    variant="accent"
                    size="sm"
                    loading={saving()}
                    onClick={() => void saveKey()}
                  >
                    {editingKey() ? "保存配置" : "签发密钥"}
                  </Button>
                </div>
              </div>
            }
          >
            <Show
              when={editingKey()}
              fallback={
                <FormField label="密钥名称" required>
                  <Input
                    value={draftName()}
                    placeholder="例如：生产客服后端"
                    onInput={(e) => setDraftName(e.currentTarget.value)}
                  />
                </FormField>
              }
            >
              <div class="flex h-10 items-center justify-between rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3.5">
                <span class="text-xs font-medium text-[var(--dial-text-root)]">
                  启用密钥（关闭即吊销）
                </span>
                <Switch
                  checked={draftActive()}
                  aria-label="启用密钥"
                  onCheckedChange={setDraftActive}
                />
              </div>
            </Show>

            {/* Scopes + Max voices */}
            <div class="space-y-2">
              <div class="flex items-center justify-between gap-2">
                <span class="text-xs font-medium text-[var(--dial-text-secondary)]">能力权限</span>
                <Show when={hasVoiceMutationScope(draftScopes())}>
                  <label class="inline-flex items-center gap-1.5 text-[11px] text-[var(--dial-text-tertiary)]">
                    <span>音色上限</span>
                    <input
                      type="number"
                      min="0"
                      aria-label="音色上限"
                      value={draftMaxVoices()}
                      placeholder="不限"
                      onInput={(e) => setDraftMaxVoices(e.currentTarget.value)}
                      class="h-6 w-16 rounded-[5px] bg-[var(--dial-surface)] px-2 font-mono text-[11px] text-[var(--dial-text-root)] outline-none focus:ring-1 focus:ring-ring"
                    />
                  </label>
                </Show>
              </div>
              <div class="flex flex-wrap gap-2">
                <For each={SCOPE_OPTIONS}>
                  {(opt) => {
                    const selected = () => draftScopes().includes(opt.value);
                    return (
                      <button
                        type="button"
                        aria-pressed={selected() ? "true" : "false"}
                        onClick={() => setDraftScopes((prev) => toggleScope(prev, opt.value))}
                        class={cn(
                          "inline-flex h-[30px] items-center gap-1.5 rounded-[var(--dial-radius)] border px-2.5 text-xs transition-colors",
                          selected()
                            ? opt.tone === "warning"
                              ? "border-[var(--dial-warning)] bg-[var(--dial-warning-bg)] font-semibold text-[var(--dial-warning)]"
                              : "border-[var(--dial-accent)] bg-[var(--dial-accent-bg)] font-semibold text-[var(--dial-accent)]"
                            : "border-transparent bg-[var(--dial-surface)] font-medium text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
                        )}
                      >
                        <Show when={selected()}>
                          <CheckIcon size={11} />
                        </Show>
                        {opt.label}
                      </button>
                    );
                  }}
                </For>
              </div>
            </div>

            {/* Allowed Models Picker */}
            <AllowedModelsPicker
              value={draftAllowedModels()}
              onChange={(next) => {
                setDraftAllowedModels(next);
                if (draftModelsError() && next.length > 0) setDraftModelsError("");
              }}
              models={allPlaygroundModels()}
              providers={providers()}
              error={draftModelsError()}
            />

            {/* Rate limits & Quotas (2x2) */}
            <div class="space-y-2.5 border-t border-[var(--dial-border-subtle)] pt-3.5">
              <div class="text-xs font-medium text-[var(--dial-text-secondary)]">
                限流与配额（0 表示不限）
              </div>
              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <FormField label="最大并发">
                  <Input
                    type="number"
                    mono
                    min="0"
                    value={draftMaxConcurrent()}
                    placeholder="0"
                    onInput={(e) => setDraftMaxConcurrent(e.currentTarget.value)}
                  />
                </FormField>
                <FormField label="RPM 上限">
                  <Input
                    type="number"
                    mono
                    min="0"
                    value={draftRpmLimit()}
                    placeholder="0"
                    onInput={(e) => setDraftRpmLimit(e.currentTarget.value)}
                  />
                </FormField>
                <FormField label="每日 TTS 字符">
                  <Input
                    type="number"
                    mono
                    min="0"
                    value={draftDailyChars()}
                    placeholder="0"
                    onInput={(e) => setDraftDailyChars(e.currentTarget.value)}
                  />
                </FormField>
                <FormField label="每日 ASR 时长（秒）">
                  <Input
                    type="number"
                    mono
                    min="0"
                    value={draftDailyAudioSec()}
                    placeholder="0"
                    onInput={(e) => setDraftDailyAudioSec(e.currentTarget.value)}
                  />
                </FormField>
              </div>
            </div>
          </Drawer>

          {/* 520px Issued Secret Modal */}
          <Dialog
            open={Boolean(issuedSecret())}
            onClose={() => setIssuedSecret("")}
            title="密钥已签发"
            class="w-[min(520px,calc(100vw-24px))]"
            footer={
              <Button variant="accent" size="sm" onClick={() => setIssuedSecret("")}>
                完成
              </Button>
            }
          >
            <div class="space-y-3.5">
              <div class="space-y-1.5">
                <div class="text-[11px] font-medium text-[var(--dial-text-secondary)]">API Key</div>
                <div class="flex items-center justify-between gap-2 rounded-[var(--dial-radius)] border border-[var(--dial-border-subtle)] bg-[var(--dial-surface)] px-3 py-2">
                  <code class="min-w-0 truncate font-mono text-xs font-medium text-[var(--dial-text-root)] select-all">
                    {issuedSecret()}
                  </code>
                  <Button
                    type="button"
                    variant="surface"
                    size="sm"
                    class="h-6 shrink-0 px-2 text-[11px]"
                    onClick={() => void copyModalText("key", issuedSecret())}
                  >
                    <Show when={copiedModalPart() === "key"} fallback={<CopyIcon size={11} />}>
                      <CheckIcon size={11} class="text-[var(--dial-success)]" />
                    </Show>
                    {copiedModalPart() === "key" ? "已复制" : "复制"}
                  </Button>
                </div>
              </div>

              <div class="space-y-1.5">
                <div class="flex items-center justify-between">
                  <span class="text-[11px] font-medium text-[var(--dial-text-secondary)]">
                    调用示例
                  </span>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    class="h-6 px-2 text-[11px]"
                    onClick={() => void copyModalText("curl", curlSnippet())}
                  >
                    <Show when={copiedModalPart() === "curl"} fallback={<CopyIcon size={11} />}>
                      <CheckIcon size={11} class="text-[var(--dial-success)]" />
                    </Show>
                    {copiedModalPart() === "curl" ? "已复制" : "复制"}
                  </Button>
                </div>
                <pre class="overflow-x-auto rounded-[var(--dial-radius)] border border-[var(--dial-border-subtle)] bg-[var(--dial-surface)] px-3 py-2.5 font-mono text-[11px] leading-relaxed text-[var(--dial-text-primary)]">
                  {curlSnippet()}
                </pre>
              </div>
            </div>
          </Dialog>
        </div>
      </Show>
    </Show>
  );
}
