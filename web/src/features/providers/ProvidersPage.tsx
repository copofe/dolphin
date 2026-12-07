import { useCallback, useEffect, useMemo, useState } from "react";
import {
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  KeyRound,
  Plug,
  Plus,
  RefreshCw,
  Save,
  SlidersHorizontal,
  Sparkles,
  Trash2,
  Zap,
} from "lucide-react";
import {
  AlertBanner,
  Badge,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  Dialog,
  EmptyState,
  FormField,
  Input,
  Select,
  Sheet,
  Skeleton,
  Switch,
  cn,
  toast,
} from "../../ui";
import {
  api,
  ApiError,
  type DriverManifest,
  type ModelView,
  type PluginInfo,
  type ProviderDetail,
  type ProviderSummary,
} from "../../lib/api";
import { ConfigSchemaForm, ExtraParamsEditor } from "../../components/SchemaForm";
import { VoicePanel } from "./VoicePanel";
import { PluginManagerDialog } from "./PluginManagerDialog";

interface SidebarEntry {
  id: string;
  driverId: string;
  name: string;
  category: "builtin" | "compat" | "plugin";
  configured: boolean;
  enabledModels: number;
  enabledVoices: number;
  warningModels: number;
  isCustomInstance: boolean;
}

export function ProvidersPage() {
  const [drivers, setDrivers] = useState<DriverManifest[]>([]);
  const [summaries, setSummaries] = useState<ProviderSummary[]>([]);
  const [plugins, setPlugins] = useState<PluginInfo[]>([]);
  const [selectedId, setSelectedId] = useState<string>("");
  const [detail, setDetail] = useState<ProviderDetail | null>(null);
  const [loadingList, setLoadingList] = useState(true);
  const [loadingDetail, setLoadingDetail] = useState(false);

  // Connection form state
  const [region, setRegion] = useState("");
  const [baseUrl, setBaseUrl] = useState("");
  const [settings, setSettings] = useState<Record<string, unknown>>({});
  const [secrets, setSecrets] = useState<Record<string, string>>({});
  const [savingConn, setSavingConn] = useState(false);
  const [testingConn, setTestingConn] = useState(false);
  const [testResult, setTestResult] = useState<{ ok: boolean; latency_ms: number; error?: string } | null>(null);

  // Multi-key pool drawer / collapsible
  const [showKeyPool, setShowKeyPool] = useState(false);
  const [newKeyLabel, setNewKeyLabel] = useState("");
  const [newKeyPriority, setNewKeyPriority] = useState("20");
  const [newKeySecrets, setNewKeySecrets] = useState<Record<string, string>>({});
  const [addingKey, setAddingKey] = useState(false);

  // Models filter, expansion & drawers
  const [opTab, setOpTab] = useState<"all" | "tts" | "asr">("all");
  const [expandedModels, setExpandedModels] = useState<Record<string, boolean>>({});
  const [syncingModels, setSyncingModels] = useState(false);
  const [reloadingCatalog, setReloadingCatalog] = useState(false);
  const [paramDrawerModel, setParamDrawerModel] = useState<ModelView | null>(null);
  const [drawerExtra, setDrawerExtra] = useState<Record<string, unknown>>({});
  const [savingDrawer, setSavingDrawer] = useState(false);

  // Add custom model dialog
  const [showAddModel, setShowAddModel] = useState(false);
  const [customModelId, setCustomModelId] = useState("");
  const [customModelName, setCustomModelName] = useState("");
  const [customModelOp, setCustomModelOp] = useState<"tts" | "asr">("tts");
  const [savingCustomModel, setSavingCustomModel] = useState(false);

  // Plugin / Compat dialog
  const [showPluginDialog, setShowPluginDialog] = useState(false);

  const loadSidebar = useCallback(async (preferredId?: string) => {
    const [drvRes, provRes, plugRes] = await Promise.all([
      api.listDrivers(),
      api.listProviders(),
      api.listPlugins().catch(() => ({ data: [] as PluginInfo[] })),
    ]);
    setDrivers(drvRes.data);
    setSummaries(provRes.data);
    setPlugins(plugRes.data);
    setLoadingList(false);

    setSelectedId((prev) => {
      if (preferredId) return preferredId;
      if (prev) return prev;
      const firstConfigured = provRes.data.find((p) => p.configured);
      if (firstConfigured) return firstConfigured.provider.id;
      return drvRes.data[0]?.id || "aliyun";
    });
  }, []);

  const loadDetail = useCallback(async (id: string) => {
    if (!id) return;
    setLoadingDetail(true);
    setTestResult(null);
    try {
      const d = await api.getProvider(id);
      setDetail(d);
      setRegion(d.provider.region || d.manifest.regions?.[0]?.id || "");
      setBaseUrl(d.provider.base_url || "");
      setSettings(d.provider.settings || {});
      setSecrets({});
      setNewKeySecrets({});
      // Auto-expand enabled TTS models with voices so users immediately see voices
      setExpandedModels((prev) => {
        const next = { ...prev };
        for (const m of d.models) {
          if (m.operation === "tts" && m.enabled && next[m.model_id] === undefined) {
            next[m.model_id] = true;
          }
        }
        return next;
      });
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "加载厂商详情失败");
    } finally {
      setLoadingDetail(false);
    }
  }, []);

  useEffect(() => {
    void loadSidebar();
  }, [loadSidebar]);

  useEffect(() => {
    if (selectedId) {
      void loadDetail(selectedId);
    }
  }, [selectedId, loadDetail]);

  // Build unified sidebar entries: all registered drivers + any extra configured instances
  const entries = useMemo<SidebarEntry[]>(() => {
    const summaryById = new Map(summaries.map((s) => [s.provider.id, s]));
    const driverById = new Map(drivers.map((d) => [d.id, d]));
    const list: SidebarEntry[] = [];
    const seen = new Set<string>();

    for (const d of drivers) {
      const s = summaryById.get(d.id);
      seen.add(d.id);
      list.push({
        id: d.id,
        driverId: d.id,
        name: s?.provider.name || d.name,
        category: d.category,
        configured: s?.configured || false,
        enabledModels: s?.enabled_models || 0,
        enabledVoices: s?.enabled_voices || 0,
        warningModels: s?.warning_models || 0,
        isCustomInstance: false,
      });
    }
    for (const s of summaries) {
      if (seen.has(s.provider.id)) continue;
      const drv = driverById.get(s.provider.driver_id);
      list.push({
        id: s.provider.id,
        driverId: s.provider.driver_id,
        name: s.provider.name || s.provider.id,
        category: drv?.category || "compat",
        configured: s.configured,
        enabledModels: s.enabled_models,
        enabledVoices: s.enabled_voices,
        warningModels: s.warning_models || 0,
        isCustomInstance: true,
      });
    }
    return list;
  }, [drivers, summaries]);

  const grouped = useMemo(() => {
    return {
      builtin: entries.filter((e) => e.category === "builtin"),
      compat: entries.filter((e) => e.category === "compat"),
      plugin: entries.filter((e) => e.category === "plugin"),
    };
  }, [entries]);

  async function refreshCurrent() {
    await Promise.all([loadSidebar(selectedId), loadDetail(selectedId)]);
  }

  async function saveConnection() {
    if (!detail) return;
    setSavingConn(true);
    try {
      const cleanSecrets: Record<string, unknown> = {};
      for (const [k, v] of Object.entries(secrets)) {
        if (v.trim() !== "") cleanSecrets[k] = v.trim();
      }
      await api.upsertProvider(detail.provider.id, {
        driver_id: detail.provider.driver_id,
        name: detail.provider.name,
        enabled: true,
        region,
        base_url: baseUrl.trim(),
        settings,
        secrets: Object.keys(cleanSecrets).length > 0 ? cleanSecrets : undefined,
      });
      setSecrets({});
      await refreshCurrent();
      toast.success(`已保存 ${detail.manifest.name} 连接配置，即刻生效`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "保存连接配置失败");
    } finally {
      setSavingConn(false);
    }
  }

  async function testConnection() {
    if (!detail) return;
    setTestingConn(true);
    setTestResult(null);
    try {
      const res = await api.testProvider(detail.provider.id);
      setTestResult(res);
      if (res.ok) toast.success(`连接正常 (${res.latency_ms} ms)`);
      else toast.error(res.error || "连接探测失败");
    } catch (err) {
      const msg = err instanceof ApiError ? err.message : "测试失败";
      setTestResult({ ok: false, latency_ms: 0, error: msg });
      toast.error(msg);
    } finally {
      setTestingConn(false);
    }
  }

  async function addPoolKey() {
    if (!detail) return;
    const cleanSecrets: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(newKeySecrets)) {
      if (v.trim() !== "") cleanSecrets[k] = v.trim();
    }
    if (Object.keys(cleanSecrets).length === 0) {
      toast.error("请填写新密钥的凭据字段");
      return;
    }
    setAddingKey(true);
    try {
      await api.addProviderKey(detail.provider.id, {
        label: newKeyLabel.trim() || `备用密钥 #${detail.keys.length + 1}`,
        priority: Number(newKeyPriority) || 20,
        secrets: cleanSecrets,
      });
      setNewKeyLabel("");
      setNewKeySecrets({});
      await refreshCurrent();
      toast.success("已加入该厂商多 Key 容灾池");
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "添加密钥失败");
    } finally {
      setAddingKey(false);
    }
  }

  async function toggleModel(m: ModelView, enabled: boolean) {
    if (!detail) return;
    if (enabled && !detail.configured) {
      toast.error("请先在上方保存该厂商密钥后再启用模型");
      return;
    }
    try {
      const defaultVoice =
        m.default_voice ||
        m.enabled_voices?.[0] ||
        m.voices?.[0]?.id ||
        "";
      const enabledVoices =
        m.operation === "tts" &&
        enabled &&
        m.voice_policy === "selected" &&
        (!m.enabled_voices || m.enabled_voices.length === 0) &&
        defaultVoice
          ? [defaultVoice]
          : m.enabled_voices || [];

      await api.upsertModel(detail.provider.id, {
        model_id: m.model_id,
        operation: m.operation,
        display_name: m.display_name,
        enabled,
        voice_policy: m.voice_policy,
        default_voice: defaultVoice,
        enabled_voices: enabledVoices,
        custom_voices: m.custom_voices || [],
        default_extra: m.default_extra || {},
      });
      if (enabled && m.operation === "tts") {
        setExpandedModels((prev) => ({ ...prev, [m.model_id]: true }));
      }
      await refreshCurrent();
      toast.success(
        enabled
          ? `已启用 ${m.public_id}，立即开放调用`
          : `已停用 ${m.public_id}`,
      );
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "切换模型状态失败");
    }
  }

  async function handleSyncModels() {
    if (!detail) return;
    setSyncingModels(true);
    try {
      const res = await api.syncModels(detail.provider.id);
      await refreshCurrent();
      toast.success(`已从上游同步 ${res.discovered} 个模型`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "同步模型失败");
    } finally {
      setSyncingModels(false);
    }
  }

  async function handleReloadCatalog() {
    setReloadingCatalog(true);
    try {
      await api.reloadCatalog();
      await refreshCurrent();
      toast.success("已热重载厂商目录");
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "重载目录失败");
    } finally {
      setReloadingCatalog(false);
    }
  }

  async function handleAddCustomModel() {
    if (!detail) return;
    const mid = customModelId.trim();
    if (!mid) {
      toast.error("请填写厂商原始模型 ID");
      return;
    }
    setSavingCustomModel(true);
    try {
      await api.upsertModel(detail.provider.id, {
        model_id: mid,
        is_custom: true,
        operation: customModelOp,
        display_name: customModelName.trim() || mid,
        enabled: true,
        voice_policy: customModelOp === "tts" ? "all" : "selected",
      });
      setCustomModelId("");
      setCustomModelName("");
      setShowAddModel(false);
      await refreshCurrent();
      toast.success(`已添加并启用自定义模型 ${mid}`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "添加自定义模型失败");
    } finally {
      setSavingCustomModel(false);
    }
  }

  async function saveParamDrawer() {
    if (!detail || !paramDrawerModel) return;
    setSavingDrawer(true);
    try {
      await api.upsertModel(detail.provider.id, {
        model_id: paramDrawerModel.model_id,
        operation: paramDrawerModel.operation,
        display_name: paramDrawerModel.display_name,
        enabled: paramDrawerModel.enabled,
        voice_policy: paramDrawerModel.voice_policy,
        default_voice: paramDrawerModel.default_voice,
        enabled_voices: paramDrawerModel.enabled_voices || [],
        custom_voices: paramDrawerModel.custom_voices || [],
        default_extra: drawerExtra,
      });
      await refreshCurrent();
      setParamDrawerModel(null);
      toast.success("已保存模型默认私有参数");
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "保存默认参数失败");
    } finally {
      setSavingDrawer(false);
    }
  }

  const secretFields = useMemo(
    () => (detail?.manifest.config_schema || []).filter((f) => f.secret),
    [detail],
  );

  const visibleModels = useMemo(() => {
    if (!detail) return [];
    if (opTab === "all") return detail.models;
    return detail.models.filter((m) => m.operation === opTab);
  }, [detail, opTab]);

  const currentSidebarEntry = entries.find((e) => e.id === selectedId);

  return (
    <div className="grid grid-cols-1 gap-5 lg:grid-cols-[260px_minmax(0,1fr)]">
      {/* Left Sidebar: Vendors & Plugins */}
      <aside className="space-y-4">
        <div className="flex items-center justify-between">
          <h2 className="text-xs font-semibold tracking-wider text-fg-muted uppercase">
            厂商与插件
          </h2>
          <Button
            size="xs"
            variant="secondary"
            onClick={() => setShowPluginDialog(true)}
          >
            <Plus className="h-3.5 w-3.5" />
            添加 / 插件
          </Button>
        </div>

        {loadingList ? (
          <div className="space-y-2">
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-10 w-full" />
          </div>
        ) : (
          <div className="space-y-4">
            {(
              [
                ["builtin", "内置语音厂商", grouped.builtin],
                ["compat", "通用兼容 / 自建引擎", grouped.compat],
                ["plugin", "外部插件", grouped.plugin],
              ] as const
            ).map(([groupKey, label, list]) =>
              list.length === 0 && groupKey === "plugin" ? (
                <div
                  key={groupKey}
                  className="rounded-xl border border-dashed border-border px-3 py-3 text-xs text-fg-subtle"
                >
                  <div className="font-medium text-fg-muted">外部插件</div>
                  <p className="mt-1">支持 Python / Node / Go 自定义供应商插件。</p>
                  <button
                    type="button"
                    className="mt-1.5 text-accent-text hover:underline"
                    onClick={() => setShowPluginDialog(true)}
                  >
                    + 挂载插件或兼容服务
                  </button>
                </div>
              ) : list.length > 0 ? (
                <div key={groupKey} className="space-y-1">
                  <div className="px-2 text-[11px] font-medium text-fg-subtle">
                    {label}
                  </div>
                  {list.map((item) => {
                    const active = item.id === selectedId;
                    return (
                      <button
                        key={item.id}
                        type="button"
                        onClick={() => setSelectedId(item.id)}
                        className={cn(
                          "flex w-full items-center justify-between gap-2 rounded-xl border px-3 py-2 text-left transition-colors",
                          active
                            ? "border-accent-border bg-accent-soft/60 text-fg shadow-xs"
                            : "border-transparent hover:bg-surface-hover text-fg-muted hover:text-fg",
                        )}
                      >
                        <div className="flex min-w-0 items-center gap-2">
                          <span
                            className={cn(
                              "h-2 w-2 shrink-0 rounded-full",
                              item.enabledModels > 0
                                ? "bg-success-dot"
                                : item.configured
                                  ? "bg-warning-dot"
                                  : "bg-border-strong",
                            )}
                          />
                          <div className="min-w-0">
                            <div className="truncate text-[13px] font-medium">
                              {item.name}
                            </div>
                            {item.isCustomInstance && (
                              <div className="truncate font-mono text-[10px] text-fg-subtle">
                                {item.id}
                              </div>
                            )}
                          </div>
                        </div>
                        <div className="flex shrink-0 items-center gap-1">
                          {item.warningModels > 0 && (
                            <span
                              title={`包含 ${item.warningModels} 个即将停用或已下线的启用模型`}
                              className="inline-flex items-center text-warning-text"
                            >
                              <AlertTriangle className="h-3.5 w-3.5" />
                            </span>
                          )}
                          {item.enabledModels > 0 && (
                            <Badge tone="accent" className="text-[10px] px-1.5 py-0">
                              {item.enabledModels} 模型
                            </Badge>
                          )}
                        </div>
                      </button>
                    );
                  })}
                </div>
              ) : null,
            )}
          </div>
        )}
      </aside>

      {/* Right Main Area: Credentials + Models + Voices */}
      <section className="min-w-0 space-y-5">
        {loadingDetail || !detail ? (
          <Card>
            <CardContent className="space-y-3 py-8">
              <Skeleton className="h-6 w-48" />
              <Skeleton className="h-24 w-full" />
              <Skeleton className="h-40 w-full" />
            </CardContent>
          </Card>
        ) : (
          <>
            {/* Provider Header */}
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div>
                <div className="flex flex-wrap items-center gap-2">
                  <h1 className="text-lg font-semibold tracking-tight text-fg">
                    {detail.provider.name || detail.manifest.name}
                  </h1>
                  <Badge tone={detail.configured ? "success" : "neutral"}>
                    {detail.configured ? "已配置凭据" : "未填写密钥"}
                  </Badge>
                  {detail.manifest.category === "plugin" && (
                    <Badge tone="info">
                      <Plug className="h-3 w-3" />
                      外部插件
                    </Badge>
                  )}
                </div>
                <p className="mt-1 text-xs text-fg-muted">
                  {detail.manifest.description}
                </p>
              </div>
              <div className="flex items-center gap-2">
                {detail.manifest.homepage && (
                  <a
                    href={detail.manifest.homepage}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 rounded-lg border border-border px-2.5 py-1.5 text-xs text-fg-muted hover:bg-surface-hover hover:text-fg"
                  >
                    官方文档
                    <ExternalLink className="h-3 w-3" />
                  </a>
                )}
                {currentSidebarEntry?.isCustomInstance && (
                  <Button
                    size="sm"
                    variant="danger"
                    onClick={async () => {
                      await api.deleteProvider(detail.provider.id);
                      toast.success(`已删除实例 ${detail.provider.id}`);
                      setSelectedId("");
                      await loadSidebar();
                    }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    删除实例
                  </Button>
                )}
              </div>
            </div>

            {/* Step 1 Card: Credentials & Multi-Key Pool */}
            <Card>
              <CardHeader className="pb-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <CardTitle className="text-[15px]">1. 厂商密钥与接入点</CardTitle>
                    <CardDescription>
                      粘贴厂商密钥并保存后，下方模型与音色即可一键开启并在线试听。
                    </CardDescription>
                  </div>
                  <div className="flex items-center gap-2">
                    <Button
                      size="sm"
                      variant="secondary"
                      loading={testingConn}
                      disabled={!detail.configured}
                      onClick={testConnection}
                    >
                      <Zap className="h-3.5 w-3.5" />
                      测试连接
                    </Button>
                    <Button
                      size="sm"
                      variant="primary"
                      loading={savingConn}
                      onClick={saveConnection}
                    >
                      <Save className="h-3.5 w-3.5" />
                      保存配置
                    </Button>
                  </div>
                </div>
              </CardHeader>
              <CardContent className="space-y-4">
                {testResult && (
                  <AlertBanner tone={testResult.ok ? "success" : "danger"}>
                    {testResult.ok
                      ? `连接测试通过（延迟 ${testResult.latency_ms} ms）`
                      : `连接测试失败：${testResult.error}`}
                  </AlertBanner>
                )}

                <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                  {detail.manifest.regions && detail.manifest.regions.length > 0 && (
                    <FormField label="区域 / 接入点">
                      <Select
                        value={region}
                        options={detail.manifest.regions.map((r) => ({
                          value: r.id,
                          label: r.label,
                        }))}
                        onChange={(e) => setRegion(e.target.value)}
                      />
                    </FormField>
                  )}
                  <FormField
                    label={
                      detail.manifest.category === "compat"
                        ? "服务 Base URL"
                        : "自定义 Base URL（可选，私有化/中转时填写）"
                    }
                    required={detail.manifest.category === "compat"}
                  >
                    <Input
                      mono
                      value={baseUrl}
                      placeholder={detail.manifest.default_endpoint || "默认使用厂商官方地址"}
                      onChange={(e) => setBaseUrl(e.target.value)}
                    />
                  </FormField>
                </div>

                <ConfigSchemaForm
                  fields={detail.manifest.config_schema || []}
                  values={settings}
                  secrets={secrets}
                  hasExistingKey={detail.keys.length > 0}
                  onValueChange={(k, v) =>
                    setSettings((prev) => ({ ...prev, [k]: v }))
                  }
                  onSecretChange={(k, v) =>
                    setSecrets((prev) => ({ ...prev, [k]: v }))
                  }
                />

                {/* Optional Multi-Key Pool (native same-vendor high availability) */}
                {secretFields.length > 0 && (
                  <div className="border-t border-border-subtle pt-3">
                    <button
                      type="button"
                      className="flex items-center gap-1.5 text-xs font-medium text-fg-muted hover:text-fg"
                      onClick={() => setShowKeyPool((v) => !v)}
                    >
                      {showKeyPool ? (
                        <ChevronDown className="h-3.5 w-3.5" />
                      ) : (
                        <ChevronRight className="h-3.5 w-3.5" />
                      )}
                      <KeyRound className="h-3.5 w-3.5" />
                      多 Key 容灾密钥池（当前 {detail.keys.length} 把 · 遇 429 自动冷却切换）
                    </button>

                    {showKeyPool && (
                      <div className="mt-3 space-y-3 rounded-xl border border-border-subtle bg-surface-subtle p-3">
                        {detail.keys.length > 0 && (
                          <div className="space-y-1.5">
                            {detail.keys.map((k) => (
                              <div
                                key={k.id}
                                className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-surface px-3 py-2 text-xs"
                              >
                                <div className="flex items-center gap-2">
                                  <span className="font-medium text-fg">
                                    {k.label || "主密钥"}
                                  </span>
                                  <code className="font-mono text-[11px] text-fg-subtle">
                                    {k.fingerprint}
                                  </code>
                                  <Badge tone="neutral">优先级 {k.priority}</Badge>
                                </div>
                                <div className="flex items-center gap-2">
                                  <Switch
                                    checked={k.enabled}
                                    onCheckedChange={async (checked) => {
                                      await api.updateProviderKey(detail.provider.id, k.id, {
                                        enabled: checked,
                                      });
                                      await refreshCurrent();
                                    }}
                                  />
                                  <Button
                                    size="icon-sm"
                                    variant="ghost"
                                    title="删除该密钥"
                                    onClick={async () => {
                                      await api.deleteProviderKey(detail.provider.id, k.id);
                                      await refreshCurrent();
                                      toast.success("已删除密钥");
                                    }}
                                  >
                                    <Trash2 className="h-3.5 w-3.5 text-danger-text" />
                                  </Button>
                                </div>
                              </div>
                            ))}
                          </div>
                        )}

                        <div className="space-y-2 border-t border-border-subtle pt-2.5">
                          <div className="text-[11px] font-medium text-fg-muted">
                            添加备用密钥（同厂商多账号限流自动切换）
                          </div>
                          <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                            <Input
                              controlSize="sm"
                              value={newKeyLabel}
                              placeholder="备注名（如 备用账号 B）"
                              onChange={(e) => setNewKeyLabel(e.target.value)}
                            />
                            <Input
                              controlSize="sm"
                              type="number"
                              value={newKeyPriority}
                              placeholder="优先级（越小越优先）"
                              onChange={(e) => setNewKeyPriority(e.target.value)}
                            />
                            {secretFields.map((sf) => (
                              <Input
                                key={sf.key}
                                controlSize="sm"
                                type="password"
                                mono
                                value={newKeySecrets[sf.key] || ""}
                                placeholder={sf.label}
                                onChange={(e) =>
                                  setNewKeySecrets((prev) => ({
                                    ...prev,
                                    [sf.key]: e.target.value,
                                  }))
                                }
                              />
                            ))}
                          </div>
                          <Button
                            size="xs"
                            variant="secondary"
                            loading={addingKey}
                            onClick={addPoolKey}
                          >
                            <Plus className="h-3.5 w-3.5" />
                            加入密钥池
                          </Button>
                        </div>
                      </div>
                    )}
                  </div>
                )}
              </CardContent>
            </Card>

            {/* Step 2 Card: Models & Voices */}
            <Card>
              <CardHeader className="pb-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <CardTitle className="text-[15px]">2. 启用模型与选择音色</CardTitle>
                    <CardDescription>
                      打开开关即可对外提供服务（毫秒级热生效，无需发布或审批）。
                    </CardDescription>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <div className="flex items-center rounded-lg border border-border bg-surface-subtle p-0.5 text-xs">
                      {(
                        [
                          ["all", "全部"],
                          ["tts", "TTS 合成"],
                          ["asr", "ASR 识别"],
                        ] as const
                      ).map(([k, lbl]) => (
                        <button
                          key={k}
                          type="button"
                          onClick={() => setOpTab(k)}
                          className={cn(
                            "rounded-md px-2.5 py-1 font-medium transition-colors",
                            opTab === k
                              ? "bg-surface text-fg shadow-xs"
                              : "text-fg-muted hover:text-fg",
                          )}
                        >
                          {lbl}
                        </button>
                      ))}
                    </div>
                    {detail.manifest.capabilities.dynamic_models && detail.configured && (
                      <Button
                        size="sm"
                        variant="secondary"
                        loading={syncingModels}
                        onClick={handleSyncModels}
                      >
                        <RefreshCw className="h-3.5 w-3.5" />
                        同步上游模型
                      </Button>
                    )}
                    <Button
                      size="sm"
                      variant="ghost"
                      loading={reloadingCatalog}
                      title="重新读取内置与外部 catalog 目录"
                      onClick={handleReloadCatalog}
                    >
                      <RefreshCw className="h-3.5 w-3.5" />
                      重载目录
                    </Button>
                    <Button
                      size="sm"
                      variant="secondary"
                      disabled={!detail.configured}
                      onClick={() => setShowAddModel(true)}
                    >
                      <Plus className="h-3.5 w-3.5" />
                      添加自定义模型
                    </Button>
                  </div>
                </div>
              </CardHeader>

              <CardContent className="space-y-3">
                {visibleModels.length === 0 ? (
                  <EmptyState
                    icon={<Sparkles className="h-5 w-5" />}
                    title="暂无模型"
                    description="可点击右上角「添加自定义模型」或「同步上游模型」。"
                  />
                ) : (
                  visibleModels.map((m) => {
                    const isTTS = m.operation === "tts";
                    const expanded = Boolean(expandedModels[m.model_id]);
                    const extraSpecCount = Object.keys(m.extra_params || {}).length;
                    const defaultExtraCount = Object.keys(m.default_extra || {}).length;
                    const isRetired = Boolean(m.catalog_missing || m.status === "retired");
                    const isDeprecated = !isRetired && m.status === "deprecated";
                    const canDelete = Boolean(m.is_custom || isRetired);

                    return (
                      <div
                        key={m.model_id}
                        className={cn(
                          "rounded-xl border p-4 transition-colors",
                          isRetired
                            ? "border-danger-border/70 bg-danger-soft/20"
                            : m.enabled
                              ? "border-accent-border/80 bg-surface"
                              : "border-border-subtle bg-surface-subtle/40",
                        )}
                      >
                        <div className="flex flex-wrap items-start justify-between gap-3">
                          <div className="min-w-0 space-y-1">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="text-sm font-semibold text-fg">
                                {m.display_name}
                              </span>
                              <Badge tone={isTTS ? "accent" : "info"}>
                                {isTTS ? "TTS" : "ASR"}
                              </Badge>
                              {isRetired && (
                                <Badge tone="danger">
                                  {m.catalog_missing ? "已从目录移除" : "已下线"}
                                </Badge>
                              )}
                              {isDeprecated && (
                                <Badge tone="warning">
                                  即将停用{m.sunset_at ? ` · ${m.sunset_at}` : ""}
                                </Badge>
                              )}
                              <code className="rounded bg-surface-subtle px-1.5 py-0.5 font-mono text-[11px] text-fg-muted border border-border-subtle">
                                {m.public_id}
                              </code>
                              {m.modes.map((mode) => (
                                <span
                                  key={mode}
                                  className="rounded bg-surface-subtle px-1.5 py-0.5 text-[10px] text-fg-subtle"
                                >
                                  {mode}
                                </span>
                              ))}
                            </div>
                            {m.description && (
                              <p className="text-xs text-fg-muted">{m.description}</p>
                            )}
                            {m.replaced_by && (isDeprecated || isRetired) && (
                              <p className="text-xs text-warning-text">
                                推荐替代模型：<code className="font-mono">{m.replaced_by}</code>
                              </p>
                            )}
                          </div>

                          <div className="flex items-center gap-2">
                            <Button
                              size="xs"
                              variant="ghost"
                              onClick={() => {
                                setParamDrawerModel(m);
                                setDrawerExtra(m.default_extra || {});
                              }}
                            >
                              <SlidersHorizontal className="h-3.5 w-3.5" />
                              参数与默认值
                              {defaultExtraCount > 0 ? ` (${defaultExtraCount})` : extraSpecCount > 0 ? ` · ${extraSpecCount}` : ""}
                            </Button>

                            {isTTS && (
                              <Button
                                size="xs"
                                variant="secondary"
                                onClick={() =>
                                  setExpandedModels((prev) => ({
                                    ...prev,
                                    [m.model_id]: !prev[m.model_id],
                                  }))
                                }
                              >
                                {expanded ? (
                                  <ChevronDown className="h-3.5 w-3.5" />
                                ) : (
                                  <ChevronRight className="h-3.5 w-3.5" />
                                )}
                                音色 ({m.voice_policy === "all" ? "全部" : (m.enabled_voices || []).length})
                              </Button>
                            )}

                            {canDelete && (
                              <Button
                                size="icon-sm"
                                variant="ghost"
                                title={isRetired ? "删除已下线模型配置" : "删除自定义模型"}
                                onClick={async () => {
                                  await api.deleteModel(detail.provider.id, m.model_id);
                                  await refreshCurrent();
                                  toast.success(`已删除模型 ${m.model_id}`);
                                }}
                              >
                                <Trash2 className="h-3.5 w-3.5 text-danger-text" />
                              </Button>
                            )}

                            <Switch
                              checked={m.enabled}
                              aria-label={`启用模型 ${m.display_name}`}
                              onCheckedChange={(checked) => toggleModel(m, checked)}
                            />
                          </div>
                        </div>

                        {isTTS && expanded && (
                          <VoicePanel
                            providerId={detail.provider.id}
                            configured={detail.configured}
                            canSyncVoices={Boolean(detail.manifest.capabilities.dynamic_voices)}
                            model={m}
                            onUpdated={refreshCurrent}
                          />
                        )}
                      </div>
                    );
                  })
                )}
              </CardContent>
            </Card>
          </>
        )}
      </section>

      {/* Model Default Extra & Self-Describing Params Drawer */}
      <Sheet
        open={Boolean(paramDrawerModel)}
        onClose={() => setParamDrawerModel(null)}
        size="md"
        title={
          paramDrawerModel
            ? `${paramDrawerModel.display_name} · 参数与默认私有配置`
            : ""
        }
        description="这里展示该模型支持的所有标准参数与厂商私有参数；填写的默认私有参数会自动注入每次调用（可被请求级 extra 覆盖）。"
        footer={
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setParamDrawerModel(null)}>
              取消
            </Button>
            <Button variant="primary" loading={savingDrawer} onClick={saveParamDrawer}>
              <CheckCircle2 className="h-4 w-4" />
              保存默认参数
            </Button>
          </div>
        }
      >
        {paramDrawerModel && (
          <div className="space-y-5">
            <div className="rounded-lg border border-border-subtle bg-surface-subtle p-3 text-xs space-y-1.5">
              <div className="font-medium text-fg">音频格式与模式</div>
              <div className="text-fg-muted">
                对外模型 ID：<code className="font-mono text-fg">{paramDrawerModel.public_id}</code>
              </div>
              <div className="text-fg-muted">
                支持格式：{(paramDrawerModel.audio?.formats || []).join(", ") || "默认"}
                {paramDrawerModel.audio?.sample_rates?.length
                  ? ` · 采样率：${paramDrawerModel.audio.sample_rates.join(", ")} Hz`
                  : ""}
              </div>
            </div>

            {paramDrawerModel.params && Object.keys(paramDrawerModel.params).length > 0 && (
              <div className="space-y-2">
                <div className="text-xs font-semibold text-fg">标准参数 (请求顶层字段)</div>
                <div className="grid grid-cols-1 gap-2">
                  {Object.entries(paramDrawerModel.params).map(([k, spec]) => (
                    <div
                      key={k}
                      className="flex items-center justify-between rounded-lg border border-border-subtle px-3 py-2 text-xs"
                    >
                      <div>
                        <code className="font-mono font-medium text-fg">{k}</code>
                        {spec.label && (
                          <span className="ml-2 text-fg-muted">{spec.label}</span>
                        )}
                      </div>
                      <span className="text-fg-subtle">
                        {spec.type}
                        {spec.min !== undefined || spec.max !== undefined
                          ? ` (${spec.min ?? ""}~${spec.max ?? ""})`
                          : ""}
                      </span>
                    </div>
                  ))}
                </div>
              </div>
            )}

            <div className="space-y-2">
              <div className="text-xs font-semibold text-fg">
                厂商私有参数默认值 (default_extra)
              </div>
              <ExtraParamsEditor
                key={paramDrawerModel.model_id}
                specs={paramDrawerModel.extra_params}
                value={drawerExtra}
                onChange={setDrawerExtra}
              />
            </div>
          </div>
        )}
      </Sheet>

      {/* Add Custom Model Dialog */}
      <Dialog
        open={showAddModel}
        onClose={() => setShowAddModel(false)}
        size="sm"
        title="添加自定义模型"
        description="厂商发布了新模型但目录尚未更新时，可直接填入厂商原始模型 ID 立即启用。"
      >
        <div className="space-y-3">
          <FormField label="模型类型">
            <Select
              value={customModelOp}
              options={[
                { value: "tts", label: "TTS 语音合成" },
                { value: "asr", label: "ASR 语音识别" },
              ]}
              onChange={(e) => setCustomModelOp(e.target.value as "tts" | "asr")}
            />
          </FormField>
          <FormField label="厂商原始模型 ID" required>
            <Input
              mono
              value={customModelId}
              placeholder="例如 cosyvoice-v4 / whisper-large-v3-turbo"
              onChange={(e) => setCustomModelId(e.target.value)}
            />
          </FormField>
          <FormField label="显示名称（可选）">
            <Input
              value={customModelName}
              placeholder="留空则使用模型 ID"
              onChange={(e) => setCustomModelName(e.target.value)}
            />
          </FormField>
          <div className="flex justify-end gap-2 pt-2">
            <Button variant="secondary" onClick={() => setShowAddModel(false)}>
              取消
            </Button>
            <Button
              variant="primary"
              loading={savingCustomModel}
              onClick={handleAddCustomModel}
            >
              添加并启用
            </Button>
          </div>
        </div>
      </Dialog>

      <PluginManagerDialog
        open={showPluginDialog}
        plugins={plugins}
        onClose={() => setShowPluginDialog(false)}
        onChanged={async (targetId) => {
          await loadSidebar(targetId);
          if (targetId) {
            await loadDetail(targetId);
          } else if (selectedId) {
            await loadDetail(selectedId);
          }
        }}
      />
    </div>
  );
}
