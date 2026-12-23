import { useNavigate } from "@solidjs/router";
import { For, Show, createMemo, createSignal } from "solid-js";
import {
  Button,
  ChevronRightIcon,
  ConfirmAction,
  Dialog,
  Drawer,
  FormField,
  Input,
  PlugIcon,
  PlusIcon,
  RotateCcwIcon,
  Select,
  Switch,
  Tag,
  Textarea,
  TrashIcon,
  cn,
  toast,
} from "../../ui";
import { ConfigSchemaForm } from "../../components/SchemaForm";
import { LoadError, Loading } from "../../components/RequestState";
import { api, errorMessage, type PluginInfo, type PluginRole } from "../../lib/api";
import { useQuery } from "../../lib/query";
import { invalidateProvidersAndModels, queryKeys } from "../../lib/queryKeys";

const ROLE_LABELS: Record<PluginRole, string> = {
  driver: "供应商驱动",
  middleware: "请求中间件",
  hook: "异步钩子",
};

const ROLE_PALETTE: Record<PluginRole, "success" | "info" | "warning"> = {
  driver: "success",
  middleware: "info",
  hook: "warning",
};

const STATUS_META: Record<
  string,
  { label: string; palette: "success" | "warning" | "danger" | "neutral" }
> = {
  running: { label: "运行中", palette: "success" },
  disabled: { label: "已停用", palette: "neutral" },
  starting: { label: "启动中", palette: "warning" },
  restarting: { label: "重启中", palette: "warning" },
  error: { label: "异常", palette: "danger" },
};

// @elyx design/screens/plugins.elyx#PluginsListLight
export default function PluginsPage() {
  const navigate = useNavigate();
  const pluginsQuery = useQuery({
    queryKey: queryKeys.plugins,
    queryFn: () => api.listPlugins().then((r) => r.data),
  });

  const [roleFilter, setRoleFilter] = createSignal<"all" | PluginRole>("all");
  const [reloading, setReloading] = createSignal(false);

  // Mount remote plugin modal
  const [showMount, setShowMount] = createSignal(false);
  const [remId, setRemId] = createSignal("");
  const [remUrl, setRemUrl] = createSignal("");
  const [remToken, setRemToken] = createSignal("");
  const [remTimeout, setRemTimeout] = createSignal("30");
  const [mounting, setMounting] = createSignal(false);

  // 480px Configure plugin drawer (100% manual save including enabled toggle)
  const [editing, setEditing] = createSignal<PluginInfo | null>(null);
  const [draftEnabled, setDraftEnabled] = createSignal(true);
  const [draftOptions, setDraftOptions] = createSignal<Record<string, unknown>>({});
  const [draftOptionsJson, setDraftOptionsJson] = createSignal("{}");
  const [draftTimeoutMs, setDraftTimeoutMs] = createSignal("30000");
  const [draftPriority, setDraftPriority] = createSignal("100");
  const [draftFailPolicy, setDraftFailPolicy] = createSignal<"open" | "closed">("open");
  const [savingConfig, setSavingConfig] = createSignal(false);

  const list = () => pluginsQuery.data() ?? [];

  const counts = createMemo(() => {
    const items = list();
    return {
      all: items.length,
      driver: items.filter((p) => (p.roles?.length ? p.roles : ["driver"]).includes("driver"))
        .length,
      middleware: items.filter((p) => (p.roles ?? []).includes("middleware")).length,
      hook: items.filter((p) => (p.roles ?? []).includes("hook")).length,
    };
  });

  const visible = createMemo(() => {
    const rf = roleFilter();
    if (rf === "all") return list();
    return list().filter((p) => (p.roles?.length ? p.roles : ["driver"]).includes(rf));
  });

  async function refreshAll() {
    await pluginsQuery.refetch();
    invalidateProvidersAndModels();
  }

  async function reloadPlugins() {
    setReloading(true);
    try {
      const res = await api.reloadPlugins();
      await refreshAll();
      toast.success(`已扫描并重载，当前共 ${res.data.length} 个插件`);
    } catch (err) {
      toast.error(errorMessage(err, "重载插件失败"));
    } finally {
      setReloading(false);
    }
  }

  async function mountRemote() {
    if (!remUrl().trim()) {
      toast.error("请填写远程插件地址 (URL)");
      return;
    }
    const timeoutSec = Number(remTimeout());
    setMounting(true);
    try {
      const res = await api.addRemotePlugin({
        id: remId().trim() || undefined,
        url: remUrl().trim(),
        token: remToken().trim() || undefined,
        timeout_sec: Number.isFinite(timeoutSec) && timeoutSec > 0 ? Math.round(timeoutSec) : 30,
      });
      toast.success(`已挂载远程插件${res.id ? `「${res.id}」` : ""}`);
      setRemId("");
      setRemUrl("");
      setRemToken("");
      setRemTimeout("30");
      setShowMount(false);
      await refreshAll();
    } catch (err) {
      toast.error(errorMessage(err, "连接远程插件失败"));
    } finally {
      setMounting(false);
    }
  }

  function openConfig(p: PluginInfo) {
    setEditing(p);
    setDraftEnabled(p.enabled);
    const opts = { ...(p.options ?? {}) };
    setDraftOptions(opts);
    setDraftOptionsJson(JSON.stringify(opts, null, 2));
    setDraftTimeoutMs(String(p.timeout_ms || 30000));
    setDraftPriority(String(p.priority ?? 100));
    setDraftFailPolicy(p.fail_policy === "closed" ? "closed" : "open");
  }

  async function saveConfig() {
    const p = editing();
    if (!p) return;

    const timeoutMs = Number(draftTimeoutMs());
    if (!Number.isFinite(timeoutMs) || timeoutMs < 10 || timeoutMs > 300000) {
      toast.error("超时时间需在 10 至 300000 毫秒之间");
      return;
    }
    const priority = Number(draftPriority());
    if (!Number.isFinite(priority) || priority < 0 || priority > 10000) {
      toast.error("执行优先级需在 0 至 10000 之间");
      return;
    }

    let nextOptions: Record<string, unknown> = draftOptions();
    if (!p.options_schema || p.options_schema.length === 0) {
      const raw = draftOptionsJson().trim();
      if (!raw) {
        nextOptions = {};
      } else {
        try {
          const parsed = JSON.parse(raw);
          if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
            toast.error("插件参数必须为 JSON 对象");
            return;
          }
          nextOptions = parsed as Record<string, unknown>;
        } catch {
          toast.error("插件参数 JSON 格式无效");
          return;
        }
      }
    }

    setSavingConfig(true);
    try {
      await api.updatePlugin(p.id, {
        enabled: draftEnabled(),
        options: nextOptions,
        timeout_ms: Math.round(timeoutMs),
        priority: Math.round(priority),
        fail_policy: draftFailPolicy(),
      });
      await refreshAll();
      setEditing(null);
      toast.success(`已保存插件「${p.name || p.id}」配置`);
    } catch (err) {
      toast.error(errorMessage(err, "保存插件配置失败"));
    } finally {
      setSavingConfig(false);
    }
  }

  return (
    <Show
      when={!pluginsQuery.isLoading()}
      fallback={
        <div class="p-8">
          <Loading />
        </div>
      }
    >
      <Show
        when={pluginsQuery.data()}
        fallback={
          <div class="p-8">
            <LoadError message="无法加载插件列表" retry={() => void pluginsQuery.refetch()} />
          </div>
        }
      >
        <div class="flex h-full min-h-[calc(100dvh-56px)] flex-col gap-[18px] px-5 py-6 sm:px-8 md:min-h-0">
          {/* Top Single-Row Filter & Action Bar */}
          <div class="flex shrink-0 flex-wrap items-center justify-between gap-3">
            <div role="group" aria-label="插件角色筛选" class="flex flex-wrap items-center gap-1.5">
              <For
                each={[
                  ["all", "全部", counts().all],
                  ["driver", "供应商驱动", counts().driver],
                  ["middleware", "请求中间件", counts().middleware],
                  ["hook", "异步钩子", counts().hook],
                ] as const}
              >
                {([value, label, count]) => {
                  const active = () => roleFilter() === value;
                  return (
                    <button
                      type="button"
                      aria-pressed={active() ? "true" : "false"}
                      onClick={() => setRoleFilter(value)}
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
                          active() ? "text-[var(--dial-accent)]" : "text-[var(--dial-text-tertiary)]",
                        )}
                      >
                        {count}
                      </span>
                    </button>
                  );
                }}
              </For>
            </div>

            <div class="flex items-center gap-2">
              <Button
                variant="surface"
                size="sm"
                class="h-[30px] px-3 text-xs"
                loading={reloading()}
                onClick={() => void reloadPlugins()}
              >
                <RotateCcwIcon size={12} />
                扫描并重载
              </Button>
              <Button
                variant="accent"
                size="sm"
                class="h-[30px] px-3 text-xs"
                onClick={() => setShowMount(true)}
              >
                <PlusIcon size={13} />
                挂载远程插件
              </Button>
            </div>
          </div>

          {/* Table / Empty State */}
          <Show
            when={visible().length > 0}
            fallback={
              <div class="flex flex-1 items-center justify-center py-16">
                <Show
                  when={roleFilter() === "all"}
                  fallback={
                    <div class="flex items-center gap-2 text-xs text-[var(--dial-text-tertiary)]">
                      <span>当前分类暂无插件</span>
                      <button
                        type="button"
                        onClick={() => setRoleFilter("all")}
                        class="font-medium text-[var(--dial-text-secondary)] underline-offset-4 hover:text-[var(--dial-text-root)] hover:underline"
                      >
                        查看全部
                      </button>
                    </div>
                  }
                >
                  <p class="text-xs text-[var(--dial-text-tertiary)]">暂无插件</p>
                </Show>
              </div>
            }
          >
            <div
              tabindex={0}
              role="region"
              aria-label="插件列表"
              class="voice-table-wrapper studio-scroller min-h-0 flex-1 pr-0.5 outline-none"
            >
              <table class="voice-table">
                <thead class="studio-stage">
                  <tr class="text-left text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                    <th class="w-[290px] border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 pl-3.5 font-medium">
                      插件
                    </th>
                    <th class="w-[176px] border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 font-medium">
                      角色与来源
                    </th>
                    <th class="border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 font-medium">
                      接入点 / 运行参数
                    </th>
                    <th class="w-[100px] border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 font-medium">
                      状态
                    </th>
                    <th class="w-[200px] border-b border-[var(--dial-border-subtle)] py-2 pr-3.5 text-right font-medium">
                      操作
                    </th>
                  </tr>
                </thead>
                <tbody>
                  <For each={visible()}>
                    {(p) => {
                      const st = () =>
                        STATUS_META[p.status] ?? { label: p.status, palette: "neutral" as const };
                      const roles = () => (p.roles?.length ? p.roles : (["driver"] as PluginRole[]));
                      const isDriver = () => roles().includes("driver");
                      const isMiddleware = () => roles().includes("middleware");
                      const isError = () => p.status === "error" || Boolean(p.error);
                      const optionCount = () => Object.keys(p.options ?? {}).length;
                      const metaParts = () => {
                        const parts = [`超时 ${p.timeout_ms}ms`];
                        if (isMiddleware()) parts.push(`优先级 ${p.priority}`);
                        if (optionCount() > 0) parts.push(`${optionCount()} 项参数`);
                        return parts.join(" · ");
                      };

                      return (
                        <tr
                          onClick={() => openConfig(p)}
                          class={cn(
                            "group h-[66px] cursor-pointer border-b border-[var(--dial-border-subtle)] transition-colors hover:bg-[var(--dial-surface-subtle)]",
                            !p.enabled && "opacity-70",
                          )}
                        >
                          {/* 插件 */}
                          <th scope="row" class="py-2.5 pr-3.5 pl-3.5 text-left align-middle font-normal">
                            <div class="flex min-w-[200px] max-w-[270px] items-center gap-3">
                              <span
                                class={cn(
                                  "grid size-[34px] shrink-0 place-items-center rounded-[9px]",
                                  isError()
                                    ? "bg-[var(--dial-error-bg)] text-[var(--dial-error)]"
                                    : !p.enabled
                                      ? "bg-[var(--dial-surface)] text-[var(--dial-text-tertiary)]"
                                      : isDriver()
                                        ? "bg-[var(--dial-success-bg)] text-[var(--dial-success)]"
                                        : "bg-[var(--dial-surface)] text-[var(--dial-accent)]",
                                )}
                              >
                                <PlugIcon size={15} />
                              </span>
                              <div class="min-w-0">
                                <div class="truncate text-[13px] font-semibold text-[var(--dial-text-root)]">
                                  {p.name || p.id}
                                </div>
                                <Show
                                  when={p.error}
                                  fallback={
                                    <div class="truncate font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                                      {p.id}
                                    </div>
                                  }
                                >
                                  {(err) => (
                                    <div
                                      title={err()}
                                      class="truncate font-mono text-[10px] text-[var(--dial-error)]"
                                    >
                                      {err()}
                                    </div>
                                  )}
                                </Show>
                              </div>
                            </div>
                          </th>

                          {/* 角色与来源 */}
                          <td data-label="角色与来源" class="py-2.5 pr-3.5 align-middle">
                            <div class="flex flex-wrap items-center gap-1.5">
                              <For each={roles()}>
                                {(role) => (
                                  <Tag
                                    size="sm"
                                    palette={!p.enabled ? "neutral" : ROLE_PALETTE[role] || "neutral"}
                                  >
                                    {ROLE_LABELS[role] || role}
                                  </Tag>
                                )}
                              </For>
                              <Tag size="sm" palette="neutral">
                                {p.transport === "remote" ? "远程" : "本地"}
                              </Tag>
                            </div>
                          </td>

                          {/* 接入点 / 运行参数 */}
                          <td data-label="接入点 / 运行参数" class="py-2.5 pr-3.5 align-middle">
                            <div class="min-w-0 max-w-[300px]">
                              <div class="truncate font-mono text-[11px] text-[var(--dial-text-primary)]">
                                {p.endpoint || p.id}
                              </div>
                              <div class="mt-0.5 truncate text-[11px] text-[var(--dial-text-tertiary)]">
                                {metaParts()}
                              </div>
                            </div>
                          </td>

                          {/* 状态 */}
                          <td data-label="状态" class="py-2.5 pr-3.5 align-middle">
                            <Tag size="sm" dot palette={st().palette}>
                              {st().label}
                            </Tag>
                          </td>

                          {/* 操作 */}
                          <td class="py-2.5 pr-3.5 text-right align-middle">
                            <div
                              class="inline-flex items-center justify-end gap-1.5"
                              onClick={(e) => e.stopPropagation()}
                            >
                              <Show when={isDriver() && p.enabled && p.status === "running"}>
                                <Button
                                  size="sm"
                                  variant="quiet"
                                  class="h-7 bg-[var(--dial-accent-bg)] px-2.5 text-[11px] font-semibold text-[var(--dial-accent)] hover:bg-[var(--dial-accent)] hover:text-[var(--dial-accent-fg)]"
                                  onClick={() =>
                                    navigate(`/admin/providers?add=${encodeURIComponent(p.id)}`)
                                  }
                                >
                                  <PlusIcon size={11} />
                                  创建供应商
                                </Button>
                              </Show>

                              <Button
                                size="sm"
                                variant="surface"
                                class="h-7 px-2.5 text-xs"
                                aria-label={`配置插件 ${p.id}`}
                                onClick={() => openConfig(p)}
                              >
                                配置
                                <ChevronRightIcon size={12} />
                              </Button>

                              <Show when={p.transport === "remote" && p.source === "ui"}>
                                <ConfirmAction
                                  danger
                                  triggerVariant="ghost"
                                  triggerSize="icon-sm"
                                  title={`卸载远程插件「${p.id}」？`}
                                  description="卸载后将移除该插件并清除持久化记录。"
                                  confirmLabel="确认卸载"
                                  aria-label={`卸载远程插件 ${p.id}`}
                                  onConfirm={async () => {
                                    await api.removeRemotePlugin(p.id);
                                    await refreshAll();
                                    toast.success(`已卸载插件 ${p.id}`);
                                  }}
                                >
                                  <TrashIcon size={13} class="text-[var(--dial-error)]" />
                                </ConfirmAction>
                              </Show>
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

          {/* 480px Mount Remote Plugin Modal */}
          <Dialog
            open={showMount()}
            dismissible={!mounting()}
            onClose={() => setShowMount(false)}
            title="挂载远程插件"
            class="w-[min(480px,calc(100vw-24px))]"
            footer={
              <>
                <Button
                  variant="quiet"
                  size="sm"
                  disabled={mounting()}
                  onClick={() => setShowMount(false)}
                >
                  取消
                </Button>
                <Button
                  variant="accent"
                  size="sm"
                  loading={mounting()}
                  onClick={() => void mountRemote()}
                >
                  <PlugIcon size={12} />
                  连接并挂载
                </Button>
              </>
            }
          >
            <div class="space-y-3.5">
              <FormField label="插件地址 (URL)" required>
                <Input
                  mono
                  value={remUrl()}
                  placeholder="http://127.0.0.1:9001"
                  onInput={(e) => setRemUrl(e.currentTarget.value)}
                />
              </FormField>
              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <FormField label="覆盖 ID">
                  <Input
                    mono
                    value={remId()}
                    placeholder="留空读取 /manifest"
                    onInput={(e) => setRemId(e.currentTarget.value)}
                  />
                </FormField>
                <FormField label="超时（秒）">
                  <Input
                    mono
                    type="number"
                    min="1"
                    max="300"
                    value={remTimeout()}
                    onInput={(e) => setRemTimeout(e.currentTarget.value)}
                  />
                </FormField>
              </div>
              <FormField label="Bearer Token">
                <Input
                  type="password"
                  mono
                  value={remToken()}
                  placeholder="可选，加密保存"
                  onInput={(e) => setRemToken(e.currentTarget.value)}
                />
              </FormField>
            </div>
          </Dialog>

          {/* 480px Plugin Config Drawer (Pure Manual Save) */}
          <Drawer
            open={Boolean(editing())}
            onOpenChange={(open) => {
              if (!open && !savingConfig()) setEditing(null);
            }}
            title={editing() ? editing()!.name || editing()!.id : "配置插件"}
            subtitle={editing()?.id}
            class="w-[min(480px,92vw)]"
            bodyClass="space-y-5 px-6 py-5"
            footer={
              <div class="flex items-center justify-end gap-2">
                <Button
                  variant="quiet"
                  size="sm"
                  disabled={savingConfig()}
                  onClick={() => setEditing(null)}
                >
                  取消
                </Button>
                <Button
                  variant="accent"
                  size="sm"
                  loading={savingConfig()}
                  onClick={() => void saveConfig()}
                >
                  保存配置
                </Button>
              </div>
            }
          >
            <Show when={editing()}>
              {(p) => {
                const isMiddleware = () => (p().roles ?? []).includes("middleware");
                return (
                  <>
                    {/* Enable switch (staged) */}
                    <div class="flex h-10 items-center justify-between rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3.5">
                      <span class="text-[13px] font-medium text-[var(--dial-text-root)]">
                        启用插件
                      </span>
                      <Switch
                        checked={draftEnabled()}
                        aria-label={`启用插件 ${p().id}`}
                        onCheckedChange={setDraftEnabled}
                      />
                    </div>

                    {/* Plugin Options */}
                    <div class="space-y-3">
                      <div class="text-xs font-semibold text-[var(--dial-text-secondary)]">
                        插件参数
                      </div>
                      <Show
                        when={p().options_schema && p().options_schema!.length > 0}
                        fallback={
                          <FormField label="自定义参数 (JSON)">
                            <Textarea
                              class="font-mono text-xs"
                              rows={6}
                              value={draftOptionsJson()}
                              onInput={(e) => setDraftOptionsJson(e.currentTarget.value)}
                            />
                          </FormField>
                        }
                      >
                        <ConfigSchemaForm
                          fields={p().options_schema!}
                          values={draftOptions()}
                          onValueChange={(key, value) =>
                            setDraftOptions((prev) => ({ ...prev, [key]: value }))
                          }
                        />
                      </Show>
                    </div>

                    {/* Runtime Settings */}
                    <div class="space-y-3 border-t border-[var(--dial-border-subtle)] pt-4">
                      <div class="text-xs font-semibold text-[var(--dial-text-secondary)]">
                        运行设置
                      </div>
                      <div class={cn("grid grid-cols-1 gap-3", isMiddleware() && "sm:grid-cols-2")}>
                        <FormField label="调用超时 (ms)">
                          <Input
                            mono
                            type="number"
                            min="10"
                            max="300000"
                            value={draftTimeoutMs()}
                            onInput={(e) => setDraftTimeoutMs(e.currentTarget.value)}
                          />
                        </FormField>
                        <Show when={isMiddleware()}>
                          <FormField label="执行优先级">
                            <Input
                              mono
                              type="number"
                              min="0"
                              max="10000"
                              value={draftPriority()}
                              onInput={(e) => setDraftPriority(e.currentTarget.value)}
                            />
                          </FormField>
                        </Show>
                      </div>
                      <Show when={isMiddleware()}>
                        <FormField label="异常降级策略">
                          <Select
                            value={draftFailPolicy()}
                            onChange={(e) =>
                              setDraftFailPolicy(
                                e.currentTarget.value === "closed" ? "closed" : "open",
                              )
                            }
                          >
                            <option value="open">安全降级放行 (open)</option>
                            <option value="closed">失败即拒单 (closed)</option>
                          </Select>
                        </FormField>
                      </Show>
                    </div>
                  </>
                );
              }}
            </Show>
          </Drawer>
        </div>
      </Show>
    </Show>
  );
}
