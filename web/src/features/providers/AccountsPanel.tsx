import { For, Show, createEffect, createMemo, createSignal } from "solid-js";
import {
  Button,
  ConfirmAction,
  DialSwitch,
  Drawer,
  FormField,
  Input,
  LoaderIcon,
  PlusIcon,
  RefreshCwIcon,
  ServerIcon,
  Tag,
  TrashIcon,
  cn,
  toast,
} from "../../ui";
import { unlimited } from "../../components/LimitFields";
import { ConfigSchemaForm } from "../../components/SchemaForm";
import {
  api,
  type Account,
  type AccountInput,
  type AccountRuntimeStatus,
  type ProviderDetail,
} from "../../lib/api";
import { useQuery } from "../../lib/query";
import { queryKeys } from "../../lib/queryKeys";

export function useAccountsRuntime(accounts: () => Account[]) {
  const [nowMs, setNowMs] = createSignal(Date.now());

  const concurrency = useQuery({
    queryKey: queryKeys.concurrency,
    queryFn: api.concurrency,
    enabled: () => accounts().length > 0,
    refetchInterval: () => 3000,
  });

  const hasCooling = createMemo(() => {
    const statusMap = concurrency.data()?.status;
    return accounts().some((a) => {
      const rt = statusMap?.[a.id] ?? a.runtime;
      return Boolean(rt?.cooling && rt.cooldown_until_ms && rt.cooldown_until_ms > nowMs());
    });
  });

  createEffect(
    () => hasCooling(),
    (cooling) => {
      if (!cooling) return;
      const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
      return () => window.clearInterval(timer);
    },
  );

  function runtimeFor(a: Account): AccountRuntimeStatus | undefined {
    return concurrency.data()?.status?.[a.id] ?? a.runtime;
  }

  function cooldownSecondsLeft(a: Account): number {
    const rt = runtimeFor(a);
    if (!rt?.cooling || !rt.cooldown_until_ms) return 0;
    return Math.max(0, Math.ceil((rt.cooldown_until_ms - nowMs()) / 1000));
  }

  function activeCountFor(a: Account): number {
    return concurrency.data()?.active[a.id] ?? a.runtime?.active ?? 0;
  }

  return { runtimeFor, cooldownSecondsLeft, activeCountFor };
}

function secretSummary(a: Account): string {
  const keys = a.configured_secrets || [];
  if (keys.length === 0) return "免密钥";
  return keys.map((k) => `${k}: ••••••`).join(" · ");
}

export interface AccountsSidebarPanelProps {
  detail: ProviderDetail;
  testingId: string;
  cooldownSecondsLeft: (a: Account) => number;
  activeCountFor: (a: Account) => number;
  onEdit: (account: Account) => void;
  onCreate: () => void;
  onTest: (account: Account) => void;
  onConnect: () => void;
}

// @elyx design/screens/providers.elyx#ProviderDetailLight
export function AccountsSidebarPanel(props: AccountsSidebarPanelProps) {
  const isMultiAccount = createMemo(() => props.detail.accounts.length > 1);
  const minPriority = createMemo(() =>
    props.detail.accounts.reduce((min, a) => Math.min(min, a.priority), Infinity),
  );

  const needsUrl = () =>
    (props.detail.manifest.endpoint_mode === "required" ||
      props.detail.manifest.category === "compat") &&
    !props.detail.provider.base_url;

  return (
    <div class="flex h-full min-h-0 flex-col">
      <div class="studio-scroller min-h-0 flex-1 space-y-2.5 overflow-y-auto px-5 py-4">
        <Show
          when={props.detail.accounts.length > 0}
          fallback={
            <div class="flex flex-col items-center justify-center gap-2 py-12 text-center">
              <div class="inline-flex size-9 items-center justify-center rounded-full bg-[var(--dial-surface)] text-[var(--dial-text-tertiary)]">
                <ServerIcon size={16} />
              </div>
              <div class="text-xs font-medium text-[var(--dial-text-secondary)]">暂无账号</div>
            </div>
          }
        >
          <For each={props.detail.accounts}>
            {(a) => {
              const coolingSec = () => props.cooldownSecondsLeft(a);
              const active = () => props.activeCountFor(a);
              const isPrimaryTier = () => a.priority <= minPriority();
              const isTesting = () => props.testingId === a.id;

              return (
                <div class="studio-card space-y-2 rounded-[var(--dial-radius)] border border-[var(--dial-border-subtle)] p-3">
                  {/* Top row: Name + Priority badge + Status tag */}
                  <div class="flex items-center justify-between gap-2">
                    <div class="flex min-w-0 items-center gap-1.5">
                      <span class="truncate text-xs font-semibold text-[var(--dial-text-root)]">
                        {a.name}
                      </span>
                      <Show when={isMultiAccount()}>
                        <span
                          class={cn(
                            "inline-flex h-[18px] shrink-0 items-center rounded-[4px] px-1.5 font-mono text-[10px] font-medium",
                            isPrimaryTier()
                              ? "bg-[var(--dial-accent-bg)] text-[var(--dial-accent)]"
                              : "bg-[var(--dial-surface)] text-[var(--dial-text-secondary)]",
                          )}
                        >
                          P{a.priority}
                        </span>
                      </Show>
                    </div>

                    <Show
                      when={coolingSec() > 0}
                      fallback={
                        <Tag palette={a.enabled ? "success" : "neutral"} size="sm" dot>
                          {a.enabled ? "正常" : "已停用"}
                        </Tag>
                      }
                    >
                      <Tag palette="warning" size="sm" dot pulse>
                        冷却 {coolingSec()}s
                      </Tag>
                    </Show>
                  </div>

                  {/* Masked secret keys */}
                  <div class="truncate font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                    {secretSummary(a)}
                  </div>

                  {/* Concurrency & RPM metrics */}
                  <div class="flex items-center justify-between gap-2 text-[11px] text-[var(--dial-text-secondary)]">
                    <span class="font-mono tabular-nums">
                      并发 {active()} / {a.max_concurrent || "不限"}
                    </span>
                    <span class="font-mono tabular-nums">RPM {a.rpm_limit || "不限"}</span>
                  </div>

                  {/* Card action hairline */}
                  <div class="flex items-center justify-between border-t border-[var(--dial-border-subtle)] pt-2">
                    <button
                      type="button"
                      disabled={Boolean(props.testingId)}
                      onClick={() => props.onTest(a)}
                      class="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--dial-text-secondary)] transition-colors hover:text-[var(--dial-text-root)] disabled:opacity-45"
                    >
                      <Show when={isTesting()}>
                        <LoaderIcon size={11} class="animate-spin" />
                      </Show>
                      测试连接
                    </button>
                    <button
                      type="button"
                      onClick={() => props.onEdit(a)}
                      class="text-[11px] font-medium text-[var(--dial-accent)] transition-opacity hover:opacity-80"
                    >
                      编辑
                    </button>
                  </div>
                </div>
              );
            }}
          </For>
        </Show>
      </div>

      {/* Pinned Bottom Action */}
      <div class="shrink-0 border-t border-[var(--dial-border-subtle)] px-5 py-3.5">
        <Show
          when={!needsUrl()}
          fallback={
            <Button variant="accent" class="h-9 w-full text-xs" onClick={props.onConnect}>
              配置服务地址
            </Button>
          }
        >
          <Button variant="quiet" class="h-9 w-full text-xs" onClick={props.onCreate}>
            <PlusIcon size={13} />
            添加账号
          </Button>
        </Show>
      </div>
    </div>
  );
}

export interface AccountDrawerProps {
  open: boolean;
  detail: ProviderDetail;
  account: Account | null;
  creating: boolean;
  testingId: string;
  cooldownSecondsLeft: (a: Account) => number;
  onClose: () => void;
  onTest: (account: Account) => void;
  onSaved: () => Promise<void>;
}

// @elyx design/screens/providers.elyx#ProviderDetailLight
export function AccountDrawer(props: AccountDrawerProps) {
  const [saving, setSaving] = createSignal(false);
  const [draft, setDraft] = createSignal<AccountInput>({
    ...unlimited,
    name: "",
    priority: 1,
    enabled: true,
    config: {},
  });

  createEffect(
    () => [props.open, props.creating, props.account?.id, props.detail.accounts.length] as const,
    ([isOpen, isCreating, acctId]) => {
      if (!isOpen) return;
      const existing = !isCreating
        ? props.detail.accounts.find((a) => a.id === acctId) || null
        : null;
      if (existing) {
        setDraft({
          name: existing.name,
          config: { ...(existing.config || {}) },
          enabled: existing.enabled,
          priority: existing.priority,
          rpm_limit: existing.rpm_limit,
          max_concurrent: existing.max_concurrent,
        });
      } else {
        const count = props.detail.accounts.length;
        setDraft({
          ...unlimited,
          name: count === 0 ? "主账号" : `备用账号 #${count}`,
          priority: count > 0 ? 2 : 1,
          enabled: true,
          config: {},
        });
      }
    },
  );

  const isMultiAccount = createMemo(
    () => props.detail.accounts.length > 1 || (props.creating && props.detail.accounts.length >= 1),
  );
  const minPriority = createMemo(() =>
    props.detail.accounts.reduce((min, a) => Math.min(min, a.priority), Infinity),
  );
  const isPrimaryDraft = () =>
    draft().priority <= (Number.isFinite(minPriority()) ? minPriority() : 1);

  const accountFields = createMemo(() =>
    (props.detail.manifest.config_schema || []).filter((f) => f.scope === "account"),
  );

  async function save() {
    if (!draft().name.trim()) return;
    setSaving(true);
    try {
      const { provider, saved } = props.detail;
      if (!saved) await api.upsertProvider(provider.id, { driver_id: provider.driver_id });
      const editing = props.creating ? null : props.account;
      await api.saveAccount(provider.id, draft(), editing?.id);
      toast.success("账号已保存");
      await props.onSaved();
      props.onClose();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : "保存失败");
    } finally {
      setSaving(false);
    }
  }

  return (
    <Drawer
      open={props.open}
      onOpenChange={(o) => {
        if (!o && !saving()) props.onClose();
      }}
      title={props.creating ? "添加账号" : props.account?.name || "编辑账号"}
      badge={
        <Show when={!props.creating && props.account}>
          {(acct) => {
            const cool = () => props.cooldownSecondsLeft(acct());
            return (
              <Show
                when={cool() > 0}
                fallback={
                  <Tag palette={acct().enabled ? "success" : "neutral"} size="sm" dot>
                    {acct().enabled ? "正常" : "已停用"}
                  </Tag>
                }
              >
                <Tag palette="warning" size="sm" dot pulse>
                  冷却 {cool()}s
                </Tag>
              </Show>
            );
          }}
        </Show>
      }
      class="w-[min(440px,95vw)]"
      footer={
        <div class="flex w-full items-center justify-between gap-2">
          <div>
            <Show when={!props.creating && props.account}>
              {(acct) => (
                <Button
                  variant="quiet"
                  size="sm"
                  class="h-8 text-xs"
                  loading={props.testingId === acct().id}
                  disabled={Boolean(props.testingId) || saving()}
                  onClick={() => props.onTest(acct())}
                >
                  <RefreshCwIcon size={12} />
                  测试连接
                </Button>
              )}
            </Show>
          </div>
          <div class="flex items-center gap-2">
            <Button
              variant="quiet"
              size="sm"
              class="h-8 text-xs"
              disabled={saving()}
              onClick={props.onClose}
            >
              取消
            </Button>
            <Button
              variant="accent"
              size="sm"
              class="h-8 text-xs"
              loading={saving()}
              disabled={!draft().name.trim()}
              onClick={() => void save()}
            >
              保存账号
            </Button>
          </div>
        </div>
      }
    >
      <div class="space-y-4">
        <FormField label="账号名称" required>
          <Input
            aria-label="账号名称"
            class="studio-card h-9 border border-[var(--dial-border-subtle)]"
            value={draft().name}
            onInput={(e) => setDraft((d) => ({ ...d, name: e.currentTarget.value }))}
          />
        </FormField>

        <ConfigSchemaForm
          fields={accountFields()}
          values={draft().config}
          configuredSecretKeys={props.creating ? undefined : props.account?.configured_secrets}
          onValueChange={(k, v) =>
            setDraft((d) => ({ ...d, config: { ...d.config, [k]: v } }))
          }
        />

        <div class="grid grid-cols-2 gap-2.5">
          <FormField label="优先级">
            <div class="relative flex items-center">
              <Input
                type="number"
                mono
                min="0"
                aria-label="优先级"
                class="studio-card h-9 border border-[var(--dial-border-subtle)] pr-10"
                value={String(draft().priority)}
                onInput={(e) =>
                  setDraft((d) => ({ ...d, priority: Number(e.currentTarget.value) }))
                }
              />
              <Show when={isMultiAccount()}>
                <span
                  class={cn(
                    "pointer-events-none absolute right-2.5 text-[11px] font-medium",
                    isPrimaryDraft()
                      ? "text-[var(--dial-accent)]"
                      : "text-[var(--dial-text-tertiary)]",
                  )}
                >
                  {isPrimaryDraft() ? "主力" : "备用"}
                </span>
              </Show>
            </div>
          </FormField>

          <FormField label="最大并发">
            <Input
              type="number"
              mono
              min="0"
              aria-label="最大并发数"
              placeholder="不限"
              class="studio-card h-9 border border-[var(--dial-border-subtle)]"
              value={draft().max_concurrent > 0 ? String(draft().max_concurrent) : ""}
              onInput={(e) => {
                const n = Number(e.currentTarget.value);
                setDraft((d) => ({
                  ...d,
                  max_concurrent: Number.isFinite(n) && n > 0 ? Math.trunc(n) : 0,
                }));
              }}
            />
          </FormField>
        </div>

        <FormField label="RPM">
          <Input
            type="number"
            mono
            min="0"
            aria-label="每分钟请求上限"
            placeholder="不限"
            class="studio-card h-9 border border-[var(--dial-border-subtle)]"
            value={draft().rpm_limit > 0 ? String(draft().rpm_limit) : ""}
            onInput={(e) => {
              const n = Number(e.currentTarget.value);
              setDraft((d) => ({
                ...d,
                rpm_limit: Number.isFinite(n) && n > 0 ? Math.trunc(n) : 0,
              }));
            }}
          />
        </FormField>

        <DialSwitch
          label="启用账号"
          aria-label="启用账号"
          checked={draft().enabled}
          onCheckedChange={(enabled) => setDraft((d) => ({ ...d, enabled }))}
        />

        <Show when={!props.creating && props.account}>
          {(acct) => (
            <div class="flex items-center justify-between gap-3 border-t border-[var(--dial-border-subtle)] pt-4">
              <span class="text-xs text-[var(--dial-text-tertiary)]">移除账号</span>
              <ConfirmAction
                danger
                triggerVariant="danger"
                triggerSize="sm"
                title={`删除账号「${acct().name}」？`}
                confirmLabel="确认删除"
                aria-label={`删除账号 ${acct().name}`}
                onConfirm={async () => {
                  await api.deleteAccount(props.detail.provider.id, acct().id);
                  toast.success(`已删除账号 ${acct().name}`);
                  await props.onSaved();
                  props.onClose();
                }}
              >
                <TrashIcon size={12} />
                删除账号
              </ConfirmAction>
            </div>
          )}
        </Show>
      </div>
    </Drawer>
  );
}
