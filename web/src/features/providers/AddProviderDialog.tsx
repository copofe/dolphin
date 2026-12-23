import { For, Show, createEffect, createMemo, createSignal } from "solid-js";
import {
  Alert,
  ArrowLeftIcon,
  ArrowRightIcon,
  AudioLinesIcon,
  Button,
  CheckCircleIcon,
  Checkbox,
  ChevronRightIcon,
  FormField,
  Input,
  MicIcon,
  RadioIcon,
  SearchIcon,
  Select,
  Tag,
  XIcon,
  cn,
} from "../../ui";
import { ConfigSchemaForm } from "../../components/SchemaForm";
import {
  api,
  ApiError,
  type ConfigField,
  type DiscoveredModel,
  type DriverManifest,
  type ProviderSetupResult,
} from "../../lib/api";
import { ProviderIcon } from "./ProviderIcon";

export interface AddProviderDialogProps {
  open: boolean;
  drivers: DriverManifest[];
  existingIds: string[];
  existingByDriver: Record<string, number>;
  initialDriverId?: string;
  onClose: () => void;
  onCreated: (
    providerId: string,
    destination: "playground" | "models" | "accounts",
    targetModelId?: string,
  ) => Promise<void>;
}

interface AuthModeOption {
  id: string;
  title: string;
  recommended?: boolean;
  authModeValue?: string;
  fields: string[];
}

const MULTI_AUTH_MODES: Record<string, AuthModeOption[]> = {
  volcengine: [
    {
      id: "api_key",
      title: "API Key",
      recommended: true,
      authModeValue: "api_key",
      fields: ["api_key"],
    },
    {
      id: "access_token",
      title: "App ID + Access Token",
      authModeValue: "access_token",
      fields: ["app_id", "access_token"],
    },
  ],
  baidu: [
    {
      id: "api_key",
      title: "API Key",
      recommended: true,
      authModeValue: "api_key",
      fields: ["api_key"],
    },
    {
      id: "oauth",
      title: "OAuth (API Key + Secret Key)",
      authModeValue: "oauth",
      fields: ["client_id", "client_secret"],
    },
    {
      id: "appkey",
      title: "App ID + OAuth",
      authModeValue: "oauth",
      fields: ["app_id", "client_id", "client_secret"],
    },
  ],
  huawei: [
    {
      id: "iam",
      title: "IAM 自动换票",
      recommended: true,
      authModeValue: "iam",
      fields: ["project_id", "iam_domain", "iam_username", "iam_password"],
    },
    {
      id: "auth_token",
      title: "静态 X-Auth-Token",
      authModeValue: "auth_token",
      fields: ["project_id", "auth_token"],
    },
  ],
  tencent: [
    {
      id: "tc3_app",
      title: "SecretId + SecretKey + AppId",
      recommended: true,
      fields: ["secret_id", "secret_key", "app_id"],
    },
    {
      id: "tc3",
      title: "仅 SecretId + SecretKey",
      fields: ["secret_id", "secret_key"],
    },
  ],
};

function suggestInstanceId(driver: DriverManifest, existing: Set<string>, region?: string): string {
  if (driver.category === "compat") {
    if (!existing.has("openai-compat")) return "openai-compat";
    for (let i = 2; i < 100; i++) {
      const candidate = `openai-compat-${i}`;
      if (!existing.has(candidate)) return candidate;
    }
    return "";
  }
  if (!existing.has(driver.id)) return driver.id;
  if (region) {
    const shortRegion = region.replace(/^cn-/, "").replace(/^ap-/, "");
    const candidate = `${driver.id}-${shortRegion}`;
    if (!existing.has(candidate)) return candidate;
  }
  for (let i = 2; i < 100; i++) {
    const candidate = `${driver.id}-${i}`;
    if (!existing.has(candidate)) return candidate;
  }
  return "";
}

function suggestDisplayName(driver: DriverManifest, existingCount: number, regionId?: string): string {
  if (driver.category === "compat") return existingCount === 0 ? "" : `兼容服务 #${existingCount + 1}`;
  if (existingCount === 0) return driver.name;
  const reg = driver.regions?.find((r) => r.id === regionId);
  return reg ? `${driver.name}（${reg.label}）` : `${driver.name} #${existingCount + 1}`;
}

interface CompatModelSelection {
  id: string;
  operation: "tts" | "asr";
  selected: boolean;
}

// @elyx design/screens/providers.elyx#ProviderAddModalLight
export function AddProviderDialog(props: AddProviderDialogProps) {
  let dialogEl: HTMLDialogElement | undefined;
  let pressedOutside = false;

  const [selectedDriverId, setSelectedDriverId] = createSignal<string | null>(null);
  const [templateSearch, setTemplateSearch] = createSignal("");
  const [step, setStep] = createSignal<"credentials" | "compat_models" | "success">("credentials");

  const [providerId, setProviderId] = createSignal("");
  const [name, setName] = createSignal("");
  const [region, setRegion] = createSignal("");
  const [baseUrl, setBaseUrl] = createSignal("");
  const [settings, setSettings] = createSignal<Record<string, unknown>>({});

  const [authPresetId, setAuthPresetId] = createSignal("");
  const [accountName, setAccountName] = createSignal("主账号");
  const [accountConfig, setAccountConfig] = createSignal<Record<string, unknown>>({});
  const [advancedOpen, setAdvancedOpen] = createSignal(false);

  const [submitting, setSubmitting] = createSignal(false);
  const [inlineError, setInlineError] = createSignal("");

  const [compatModels, setCompatModels] = createSignal<CompatModelSelection[]>([]);
  const [compatManualId, setCompatManualId] = createSignal("");
  const [compatManualOp, setCompatManualOp] = createSignal<"tts" | "asr">("tts");
  const [verifySummary, setVerifySummary] = createSignal("");
  const [setupResult, setSetupResult] = createSignal<ProviderSetupResult | null>(null);

  const existingSet = createMemo(() => new Set(props.existingIds));
  const selectedDriver = createMemo(() =>
    selectedDriverId() ? props.drivers.find((d) => d.id === selectedDriverId()) ?? null : null,
  );
  const authOptions = createMemo(() => {
    const id = selectedDriver()?.id;
    return id ? MULTI_AUTH_MODES[id] || [] : [];
  });
  const activeAuthOption = createMemo(
    () => authOptions().find((o) => o.id === authPresetId()) || authOptions()[0] || null,
  );

  function pickDriver(d: DriverManifest) {
    setSelectedDriverId(d.id);
    setStep("credentials");
    setInlineError("");
    setSetupResult(null);
    setCompatModels([]);
    setCompatManualId("");
    setCompatManualOp("tts");
    setVerifySummary("");

    const defaultRegion = d.regions?.[0]?.id || "";
    const count = props.existingByDriver[d.id] || 0;
    setRegion(defaultRegion);
    setProviderId(suggestInstanceId(d, existingSet(), defaultRegion));
    setName(suggestDisplayName(d, count, defaultRegion));
    setBaseUrl("");
    setSettings({});
    setAccountName("主账号");

    const opts = MULTI_AUTH_MODES[d.id] || [];
    const defaultOpt = opts[0];
    setAuthPresetId(defaultOpt?.id || "");
    setAccountConfig(defaultOpt?.authModeValue ? { auth_mode: defaultOpt.authModeValue } : {});
    setAdvancedOpen(count > 0 || d.category === "compat");
  }

  createEffect(
    () => props.open,
    (isOpen) => {
      if (!dialogEl) return;
      if (isOpen && !dialogEl.open) {
        dialogEl.showModal();
      } else if (!isOpen && dialogEl.open) {
        dialogEl.close();
      }
    },
  );

  createEffect(
    () => [props.open, props.initialDriverId, props.drivers.length] as const,
    ([isOpen, initId]) => {
      if (!isOpen) return;
      setTemplateSearch("");
      setInlineError("");
      setSetupResult(null);
      setStep("credentials");
      const preferred =
        (initId ? props.drivers.find((d) => d.id === initId) : null) ||
        props.drivers.find((d) => d.category === "builtin") ||
        props.drivers[0] ||
        null;
      if (preferred) pickDriver(preferred);
    },
  );

  const filteredDrivers = createMemo(() => {
    const q = templateSearch().trim().toLowerCase();
    if (!q) return props.drivers;
    return props.drivers.filter((d) =>
      [d.name, d.id].some((v) => v.toLowerCase().includes(q)),
    );
  });

  const builtinDrivers = createMemo(() =>
    filteredDrivers().filter((d) => d.category === "builtin"),
  );
  const compatDrivers = createMemo(() =>
    filteredDrivers().filter((d) => d.category === "compat"),
  );
  const pluginDrivers = createMemo(() =>
    filteredDrivers().filter((d) => d.category === "plugin"),
  );

  const endpointMode = () => {
    const d = selectedDriver();
    if (!d) return "optional";
    return d.endpoint_mode || (d.category === "compat" ? "required" : "optional");
  };

  const providerFields = createMemo(() =>
    (selectedDriver()?.config_schema || []).filter((f) => f.scope === "provider"),
  );
  const allAccountFields = createMemo(() =>
    (selectedDriver()?.config_schema || []).filter((f) => f.scope === "account"),
  );

  const visibleAccountFields = createMemo<ConfigField[]>(() => {
    const fields = allAccountFields();
    const opt = activeAuthOption();
    if (!opt) return fields.filter((f) => !f.advanced);
    const allowed = new Set(opt.fields);
    return fields
      .filter((f) => allowed.has(f.key))
      .map((f) => ({ ...f, required: true, advanced: false }));
  });

  const extraAccountFields = createMemo<ConfigField[]>(() => {
    const shown = new Set(visibleAccountFields().map((f) => f.key));
    return allAccountFields().filter((f) => !shown.has(f.key) && f.key !== "auth_mode");
  });

  function switchAuthPreset(opt: AuthModeOption) {
    setAuthPresetId(opt.id);
    setInlineError("");
    setAccountConfig((prev) => {
      const next: Record<string, unknown> = {};
      for (const k of opt.fields) {
        if (prev[k] !== undefined) next[k] = prev[k];
      }
      if (opt.authModeValue) next.auth_mode = opt.authModeValue;
      return next;
    });
  }

  function buildCleanAccountConfig(): Record<string, unknown> {
    const out: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(accountConfig())) {
      if (typeof v === "string") {
        const trimmed = v.trim();
        if (trimmed) out[k] = trimmed;
      } else if (v !== undefined && v !== null && v !== "") {
        out[k] = v;
      }
    }
    const nonMetaKeys = Object.keys(out).filter((k) => k !== "auth_mode");
    if (nonMetaKeys.length === 0) return {};
    return out;
  }

  function validateBasicInputs(): string | null {
    const id = providerId().trim();
    if (!id || id.length > 64 || /[/\\?#\s]/.test(id)) {
      setAdvancedOpen(true);
      return "供应商 ID 长度为 1–64 字符且不含 / \\ ? # 或空白";
    }
    if (existingSet().has(id)) {
      setAdvancedOpen(true);
      return `供应商 ID「${id}」已存在`;
    }
    if (endpointMode() === "required" && !baseUrl().trim()) {
      return "请填写 Base URL";
    }
    return null;
  }

  async function handleVerifyAndEnable(skipVerify = false) {
    const drv = selectedDriver();
    if (!drv) return;
    setInlineError("");

    const basicErr = validateBasicInputs();
    if (basicErr) {
      setInlineError(basicErr);
      return;
    }

    const acctCfg = buildCleanAccountConfig();
    const id = providerId().trim();
    const resolvedName = name().trim() || (drv.category === "compat" ? id : drv.name);
    const resolvedBaseUrl = endpointMode() === "fixed" ? "" : baseUrl().trim();

    setSubmitting(true);
    try {
      if (drv.category === "compat" && !skipVerify) {
        const verified = await api.verifyProvider({
          driver_id: drv.id,
          region: region(),
          base_url: resolvedBaseUrl,
          settings: settings(),
          account_config: acctCfg,
          probe_models: true,
        });
        setVerifySummary(
          verified.probed
            ? `${verified.message}（${verified.latency_ms} ms）`
            : verified.message,
        );
        const discovered: DiscoveredModel[] = verified.discovered_models || [];
        setCompatModels(
          discovered.map((m) => ({
            id: m.id,
            operation: m.suggested_operation === "asr" ? "asr" : "tts",
            selected: false,
          })),
        );
        setStep("compat_models");
        return;
      }

      const res = await api.setupProvider({
        id,
        driver_id: drv.id,
        name: resolvedName,
        region: region(),
        base_url: resolvedBaseUrl,
        settings: settings(),
        account_name: accountName().trim() || "主账号",
        account_config: acctCfg,
        skip_verify: skipVerify,
        auto_enable_recommended: false,
      });
      setSetupResult(res);
      setStep("success");
    } catch (err) {
      setInlineError(err instanceof ApiError ? err.message : "验证或创建失败");
    } finally {
      setSubmitting(false);
    }
  }

  async function handleFinishCompatSetup() {
    const drv = selectedDriver();
    if (!drv) return;
    setInlineError("");
    const id = providerId().trim();
    const resolvedName = name().trim() || id;
    const selectedList = compatModels()
      .filter((m) => m.selected)
      .map((m) => ({ model_id: m.id, operation: m.operation, display_name: m.id }));

    const manualId = compatManualId().trim();
    if (manualId && !selectedList.some((m) => m.model_id === manualId)) {
      selectedList.push({
        model_id: manualId,
        operation: compatManualOp(),
        display_name: manualId,
      });
    }

    setSubmitting(true);
    try {
      const res = await api.setupProvider({
        id,
        driver_id: drv.id,
        name: resolvedName,
        region: region(),
        base_url: baseUrl().trim(),
        settings: settings(),
        account_name: accountName().trim() || "主账号",
        account_config: buildCleanAccountConfig(),
        skip_verify: true,
        auto_enable_recommended: false,
        selected_models: selectedList,
      });
      setSetupResult(res);
      setStep("success");
    } catch (err) {
      setInlineError(err instanceof ApiError ? err.message : "保存兼容服务失败");
    } finally {
      setSubmitting(false);
    }
  }

  function isPointerOutside(e: PointerEvent): boolean {
    if (!dialogEl) return false;
    const r = dialogEl.getBoundingClientRect();
    return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
  }

  function renderRailItem(d: DriverManifest) {
    const active = () => selectedDriverId() === d.id;
    const count = () => props.existingByDriver[d.id] || 0;
    return (
      <button
        type="button"
        onClick={() => pickDriver(d)}
        class={cn(
          "flex h-[34px] w-full items-center justify-between gap-2 rounded-[var(--dial-radius)] px-2.5 text-left text-[13px] transition-colors",
          active()
            ? "bg-[var(--dial-accent-bg)] font-semibold text-[var(--dial-text-root)]"
            : "font-medium text-[var(--dial-text-label)] hover:bg-[var(--dial-surface)] hover:text-[var(--dial-text-root)]",
        )}
      >
        <span class="flex min-w-0 items-center gap-2">
          <ProviderIcon id={d.id} size="sm" class="size-5 rounded-[5px]" />
          <span class="truncate">{d.name}</span>
        </span>
        <Show when={count() > 0}>
          <span
            class={cn(
              "shrink-0 font-mono text-[11px]",
              active() ? "text-[var(--dial-accent)]" : "text-[var(--dial-text-tertiary)]",
            )}
          >
            {count()}
          </span>
        </Show>
      </button>
    );
  }

  return (
    <dialog
      ref={dialogEl}
      aria-labelledby="add-provider-title"
      class="vg-dialog w-[min(760px,calc(100vw-24px))] max-w-[760px] overflow-hidden p-0"
      onCancel={(e) => {
        e.preventDefault();
        if (!submitting()) props.onClose();
      }}
      onPointerDown={(e) => {
        pressedOutside = isPointerOutside(e);
      }}
      onPointerUp={(e) => {
        if (pressedOutside && isPointerOutside(e) && !submitting()) {
          props.onClose();
        }
        pressedOutside = false;
      }}
    >
      <Show when={props.open}>
        <div class="grid max-h-[82vh] grid-cols-1 sm:h-[540px] sm:grid-cols-[240px_minmax(0,1fr)]">
          {/* Left Template Rail */}
          <aside class="studio-inspector studio-scroller flex max-h-[200px] flex-col gap-3 overflow-y-auto border-b border-[var(--dial-border-subtle)] p-3.5 sm:max-h-none sm:border-r sm:border-b-0">
            <div class="relative flex h-[30px] shrink-0 items-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-2.5">
              <SearchIcon size={12} class="mr-1.5 shrink-0 text-[var(--dial-text-tertiary)]" />
              <input
                type="search"
                aria-label="搜索模板"
                value={templateSearch()}
                onInput={(e) => setTemplateSearch(e.currentTarget.value)}
                placeholder="搜索模板"
                class="w-full bg-transparent text-xs text-[var(--dial-text-root)] placeholder:text-[var(--dial-text-tertiary)] outline-none"
              />
            </div>

            <Show when={builtinDrivers().length > 0}>
              <div class="space-y-0.5">
                <div class="px-2 pb-1 text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                  官方云供应商
                </div>
                <For each={builtinDrivers()}>{(d) => renderRailItem(d)}</For>
              </div>
            </Show>

            <Show when={compatDrivers().length > 0}>
              <div class="space-y-0.5">
                <div class="px-2 pb-1 text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                  OpenAI 兼容
                </div>
                <For each={compatDrivers()}>{(d) => renderRailItem(d)}</For>
              </div>
            </Show>

            <Show when={pluginDrivers().length > 0}>
              <div class="space-y-0.5">
                <div class="px-2 pb-1 text-[11px] font-medium text-[var(--dial-text-tertiary)]">
                  扩展驱动
                </div>
                <For each={pluginDrivers()}>{(d) => renderRailItem(d)}</For>
              </div>
            </Show>
          </aside>

          {/* Right Setup Pane */}
          <Show when={selectedDriver()}>
            {(drv) => (
              <div class="studio-stage flex min-h-0 flex-col">
                {/* Header */}
                <div class="flex shrink-0 items-center justify-between gap-3 border-b border-[var(--dial-border-subtle)] px-6 py-4">
                  <div class="flex min-w-0 items-center gap-2.5">
                    <ProviderIcon id={drv().id} size="sm" />
                    <h1
                      id="add-provider-title"
                      class="truncate text-[15px] font-semibold text-[var(--dial-text-root)]"
                    >
                      {step() === "success"
                        ? `${setupResult()?.provider.name || drv().name} 已接入就绪`
                        : step() === "compat_models"
                          ? `选择模型 · ${name().trim() || drv().name}`
                          : `接入${drv().name}`}
                    </h1>
                  </div>
                  <Button
                    variant="surface"
                    size="icon-sm"
                    aria-label="关闭弹窗"
                    disabled={submitting()}
                    onClick={props.onClose}
                  >
                    <XIcon size={14} />
                  </Button>
                </div>

                {/* Body */}
                <div class="studio-scroller min-h-0 flex-1 space-y-4 overflow-y-auto px-6 py-5">
                  <Show when={inlineError()}>
                    <Alert tone="danger" title="无法完成接入" description={inlineError()} />
                  </Show>

                  {/* Step 1: Credentials */}
                  <Show when={step() === "credentials"}>
                    <Show when={(drv().regions?.length ?? 0) > 1}>
                      <FormField label="区域">
                        <Select
                          aria-label="区域"
                          value={region()}
                          onChange={(e) => {
                            const nextReg = e.currentTarget.value;
                            setRegion(nextReg);
                            const count = props.existingByDriver[drv().id] || 0;
                            if (count > 0) {
                              setProviderId(suggestInstanceId(drv(), existingSet(), nextReg));
                              setName(suggestDisplayName(drv(), count, nextReg));
                            }
                          }}
                        >
                          <For each={drv().regions!}>
                            {(r) => <option value={r.id}>{r.label}</option>}
                          </For>
                        </Select>
                      </FormField>
                    </Show>

                    <Show when={endpointMode() === "required"}>
                      <FormField label="Base URL" required>
                        <Input
                          mono
                          aria-label="服务 Base URL"
                          value={baseUrl()}
                          placeholder={drv().default_endpoint || "http://127.0.0.1:8880/v1"}
                          onInput={(e) => {
                            setBaseUrl(e.currentTarget.value);
                            setInlineError("");
                          }}
                        />
                      </FormField>
                    </Show>

                    <Show when={authOptions().length > 0}>
                      <div class="space-y-1.5">
                        <div class="text-xs font-medium text-[var(--dial-text-secondary)]">
                          鉴权方式
                        </div>
                        <div class="flex flex-wrap gap-1.5" role="radiogroup" aria-label="鉴权方式">
                          <For each={authOptions()}>
                            {(opt) => {
                              const selected = () => activeAuthOption()?.id === opt.id;
                              return (
                                <button
                                  type="button"
                                  role="radio"
                                  aria-checked={selected() ? "true" : "false"}
                                  onClick={() => switchAuthPreset(opt)}
                                  class={cn(
                                    "inline-flex h-8 items-center gap-1.5 rounded-[var(--dial-radius)] border px-2.5 text-xs font-medium transition-colors",
                                    selected()
                                      ? "border-[var(--dial-accent)] bg-[var(--dial-accent-bg)] text-[var(--dial-accent)]"
                                      : "border-[var(--dial-border-subtle)] bg-[var(--dial-surface)] text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]",
                                  )}
                                >
                                  <span>{opt.title}</span>
                                  <Show when={opt.recommended}>
                                    <span class="text-[10px] opacity-80">推荐</span>
                                  </Show>
                                </button>
                              );
                            }}
                          </For>
                        </div>
                      </div>
                    </Show>

                    <Show when={visibleAccountFields().length > 0}>
                      <ConfigSchemaForm
                        fields={visibleAccountFields()}
                        values={accountConfig()}
                        onValueChange={(k, v) => {
                          setAccountConfig((prev) => ({ ...prev, [k]: v }));
                          setInlineError("");
                        }}
                      />
                    </Show>

                    <FormField label="账号名称">
                      <Input
                        aria-label="账号名称"
                        value={accountName()}
                        placeholder="主账号"
                        onInput={(e) => setAccountName(e.currentTarget.value)}
                      />
                    </FormField>

                    {/* Collapsible Advanced Settings */}
                    <details
                      open={advancedOpen()}
                      onToggle={(e) => setAdvancedOpen(e.currentTarget.open)}
                      class="group border-t border-[var(--dial-border-subtle)] pt-3"
                    >
                      <summary class="flex cursor-pointer list-none items-center justify-between text-xs font-medium text-[var(--dial-text-secondary)] select-none hover:text-[var(--dial-text-root)]">
                        <span class="inline-flex items-center gap-1">
                          <ChevronRightIcon
                            size={12}
                            class="transition-transform group-open:rotate-90"
                          />
                          高级设置
                        </span>
                        <span class="font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                          {providerId() || drv().id}
                        </span>
                      </summary>
                      <div class="mt-3 space-y-3">
                        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                          <FormField label="供应商 ID" required>
                            <Input
                              mono
                              aria-label="供应商 ID"
                              value={providerId()}
                              placeholder={drv().category === "compat" ? "local-kokoro" : drv().id}
                              onInput={(e) => setProviderId(e.currentTarget.value)}
                            />
                          </FormField>
                          <FormField label="显示名称">
                            <Input
                              aria-label="显示名称"
                              value={name()}
                              placeholder={drv().name}
                              onInput={(e) => setName(e.currentTarget.value)}
                            />
                          </FormField>
                        </div>

                        <Show when={endpointMode() === "optional"}>
                          <FormField label="自定义 Base URL">
                            <Input
                              mono
                              aria-label="服务 Base URL"
                              value={baseUrl()}
                              placeholder={drv().default_endpoint || "默认官方地址"}
                              onInput={(e) => setBaseUrl(e.currentTarget.value)}
                            />
                          </FormField>
                        </Show>

                        <Show when={providerFields().length > 0}>
                          <ConfigSchemaForm
                            fields={providerFields()}
                            values={settings()}
                            onValueChange={(k, v) =>
                              setSettings((prev) => ({ ...prev, [k]: v }))
                            }
                          />
                        </Show>

                        <Show when={extraAccountFields().length > 0}>
                          <ConfigSchemaForm
                            fields={extraAccountFields()}
                            values={accountConfig()}
                            onValueChange={(k, v) =>
                              setAccountConfig((prev) => ({ ...prev, [k]: v }))
                            }
                          />
                        </Show>
                      </div>
                    </details>
                  </Show>

                  {/* Step 2: Compat Probed Models */}
                  <Show when={step() === "compat_models"}>
                    <Show when={verifySummary()}>
                      <Alert tone="success" title="连接验证通过" description={verifySummary()} />
                    </Show>

                    <Show when={compatModels().length > 0}>
                      <div class="space-y-2">
                        <div class="flex items-center justify-between text-xs font-medium text-[var(--dial-text-root)]">
                          <span>探测到 {compatModels().length} 个模型</span>
                          <span class="font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                            已选 {compatModels().filter((m) => m.selected).length} 个
                          </span>
                        </div>
                        <div class="max-h-48 divide-y divide-[var(--dial-border-subtle)] overflow-y-auto rounded-[var(--dial-radius)] border border-[var(--dial-border)]">
                          <For each={compatModels()}>
                            {(item, idx) => (
                              <div class="flex items-center justify-between gap-3 px-3 py-2 text-xs">
                                <label class="flex min-w-0 flex-1 cursor-pointer items-center gap-2">
                                  <Checkbox
                                    checked={item.selected}
                                    onCheckedChange={(checked) =>
                                      setCompatModels((prev) =>
                                        prev.map((m, i) =>
                                          i === idx() ? { ...m, selected: checked } : m,
                                        ),
                                      )
                                    }
                                  />
                                  <span class="truncate font-mono text-[var(--dial-text-root)]">
                                    {item.id}
                                  </span>
                                </label>
                                <Select
                                  class="h-7 w-24 text-xs"
                                  value={item.operation}
                                  onChange={(e) => {
                                    const op = e.currentTarget.value as "tts" | "asr";
                                    setCompatModels((prev) =>
                                      prev.map((m, i) =>
                                        i === idx() ? { ...m, operation: op } : m,
                                      ),
                                    );
                                  }}
                                >
                                  <option value="tts">语音合成</option>
                                  <option value="asr">语音识别</option>
                                </Select>
                              </div>
                            )}
                          </For>
                        </div>
                      </div>
                    </Show>

                    <div class="space-y-1.5">
                      <div class="text-xs font-medium text-[var(--dial-text-secondary)]">
                        手动添加模型 ID
                      </div>
                      <div class="flex items-center gap-2">
                        <Input
                          mono
                          class="flex-1"
                          placeholder="kokoro / whisper-1"
                          value={compatManualId()}
                          onInput={(e) => setCompatManualId(e.currentTarget.value)}
                        />
                        <Select
                          class="w-28"
                          value={compatManualOp()}
                          onChange={(e) =>
                            setCompatManualOp(e.currentTarget.value as "tts" | "asr")
                          }
                        >
                          <option value="tts">语音合成</option>
                          <option value="asr">语音识别</option>
                        </Select>
                      </div>
                    </div>
                  </Show>

                  {/* Step 3: Success */}
                  <Show when={step() === "success" && setupResult()}>
                    {(res) => {
                      const firstModel = () =>
                        res().enabled_models.find((m) => m.operation === "tts") ||
                        res().enabled_models[0];
                      return (
                        <div class="space-y-4">
                          <div class="flex items-center gap-2.5 rounded-[var(--dial-radius)] border border-[var(--dial-success-border)] bg-[var(--dial-success-bg)] px-3.5 py-3 text-sm font-semibold text-[var(--dial-text-root)]">
                            <CheckCircleIcon size={18} class="shrink-0 text-[var(--dial-success)]" />
                            <span>{res().provider.name} 已接入就绪</span>
                          </div>

                          <Show when={res().enabled_models.length > 0}>
                            <div class="divide-y divide-[var(--dial-border-subtle)] rounded-[var(--dial-radius)] border border-[var(--dial-border)]">
                              <For each={res().enabled_models}>
                                {(m) => (
                                  <div class="flex items-center justify-between gap-2 px-3 py-2 text-xs">
                                    <div class="flex items-center gap-2">
                                      <Tag
                                        palette={m.operation === "tts" ? "mint" : "info"}
                                        size="sm"
                                        icon={
                                          m.operation === "tts" ? (
                                            <AudioLinesIcon size={10} />
                                          ) : (
                                            <MicIcon size={10} />
                                          )
                                        }
                                      >
                                        {m.operation.toUpperCase()}
                                      </Tag>
                                      <span class="font-medium text-[var(--dial-text-root)]">
                                        {m.display_name}
                                      </span>
                                    </div>
                                    <code class="font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                                      {m.public_id}
                                    </code>
                                  </div>
                                )}
                              </For>
                            </div>
                          </Show>

                          <div class="flex flex-wrap items-center justify-end gap-2 pt-2">
                            <Show
                              when={firstModel()}
                              fallback={
                                <>
                                  <Button
                                    variant="quiet"
                                    size="sm"
                                    onClick={() =>
                                      void props.onCreated(res().provider.id, "accounts")
                                    }
                                  >
                                    管理账号池
                                  </Button>
                                  <Button
                                    variant="accent"
                                    size="sm"
                                    onClick={() =>
                                      void props.onCreated(res().provider.id, "models")
                                    }
                                  >
                                    {drv().static_models?.length ? "前往开启模型" : "前往添加模型"}
                                    <ArrowRightIcon size={13} />
                                  </Button>
                                </>
                              }
                            >
                              {(fm) => (
                                <>
                                  <Button
                                    variant="quiet"
                                    size="sm"
                                    onClick={() =>
                                      void props.onCreated(res().provider.id, "models")
                                    }
                                  >
                                    管理模型与账号池
                                  </Button>
                                  <Button
                                    variant="accent"
                                    size="sm"
                                    onClick={() =>
                                      void props.onCreated(
                                        res().provider.id,
                                        "playground",
                                        fm().public_id,
                                      )
                                    }
                                  >
                                    <RadioIcon size={13} />
                                    立即去测试台试听
                                  </Button>
                                </>
                              )}
                            </Show>
                          </div>
                        </div>
                      );
                    }}
                  </Show>
                </div>

                {/* Footer */}
                <Show when={step() !== "success"}>
                  <div class="flex shrink-0 items-center justify-between gap-2 border-t border-[var(--dial-border-subtle)] bg-[var(--dial-surface-subtle)] px-6 py-3.5">
                    <Show
                      when={step() === "credentials"}
                      fallback={
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={submitting()}
                          onClick={() => {
                            setStep("credentials");
                            setInlineError("");
                          }}
                        >
                          <ArrowLeftIcon size={13} />
                          返回
                        </Button>
                      }
                    >
                      <button
                        type="button"
                        disabled={submitting()}
                        onClick={() => void handleVerifyAndEnable(true)}
                        class="text-xs font-medium text-[var(--dial-text-tertiary)] transition-colors hover:text-[var(--dial-text-root)] disabled:opacity-45"
                      >
                        跳过验证
                      </button>
                    </Show>

                    <div class="flex items-center gap-2">
                      <Button
                        variant="quiet"
                        size="sm"
                        disabled={submitting()}
                        onClick={props.onClose}
                      >
                        取消
                      </Button>
                      <Show
                        when={step() === "credentials"}
                        fallback={
                          <Button
                            variant="accent"
                            size="sm"
                            loading={submitting()}
                            onClick={() => void handleFinishCompatSetup()}
                          >
                            完成接入
                          </Button>
                        }
                      >
                        <Button
                          variant="accent"
                          size="sm"
                          loading={submitting()}
                          onClick={() => void handleVerifyAndEnable(false)}
                        >
                          验证并启用
                        </Button>
                      </Show>
                    </div>
                  </div>
                </Show>
              </div>
            )}
          </Show>
        </div>
      </Show>
    </dialog>
  );
}
