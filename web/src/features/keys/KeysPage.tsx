import { useCallback, useEffect, useState } from "react";
import {
  Activity,
  GitBranch,
  KeyRound,
  Plus,
  RefreshCw,
  Shield,
  Trash2,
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
  CodeBlock,
  Dialog,
  EmptyState,
  FormField,
  Input,
  MetricGrid,
  Select,
  StatCard,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  toast,
} from "../../ui";
import {
  api,
  ApiError,
  type APIKeyRecord,
  type AuditEntry,
  type FallbackAlias,
  type FallbackTarget,
  type PlaygroundModel,
  type UsageOverview,
} from "../../lib/api";

export function KeysPage() {
  const [tab, setTab] = useState("keys");
  const [keys, setKeys] = useState<APIKeyRecord[]>([]);
  const [usage, setUsage] = useState<UsageOverview | null>(null);
  const [usageHours, setUsageHours] = useState(24);
  const [aliases, setAliases] = useState<FallbackAlias[]>([]);
  const [audit, setAudit] = useState<AuditEntry[]>([]);
  const [enabledModels, setEnabledModels] = useState<PlaygroundModel[]>([]);

  // Create API key dialog
  const [showCreateKey, setShowCreateKey] = useState(false);
  const [keyName, setKeyName] = useState("");
  const [keyOwner, setKeyOwner] = useState("");
  const [keyRPM, setKeyRPM] = useState("");
  const [keyDailyChars, setKeyDailyChars] = useState("");
  const [creatingKey, setCreatingKey] = useState(false);
  const [revealedSecret, setRevealedSecret] = useState("");

  // Create Fallback Alias dialog
  const [showCreateAlias, setShowCreateAlias] = useState(false);
  const [aliasId, setAliasId] = useState("asr/prod");
  const [aliasType, setAliasType] = useState<"asr" | "tts">("asr");
  const [aliasStrategy, setAliasStrategy] = useState<"failover" | "round_robin" | "lowest_ttfa">("failover");
  const [aliasTargets, setAliasTargets] = useState<FallbackTarget[]>([
    { provider_id: "", model_id: "", voice_id: "" },
  ]);
  const [savingAlias, setSavingAlias] = useState(false);

  const [reloadingCat, setReloadingCat] = useState(false);
  const [reloadingPlug, setReloadingPlug] = useState(false);

  const loadAll = useCallback(async () => {
    const [kRes, uRes, aRes, auRes, mRes] = await Promise.all([
      api.listAPIKeys(),
      api.usageOverview(usageHours),
      api.listAliases(),
      api.auditLogs(50),
      api.playgroundModels(),
    ]);
    setKeys(kRes.data);
    setUsage(uRes);
    setAliases(aRes.data);
    setAudit(auRes.data);
    setEnabledModels(mRes.data.filter((m) => !m.is_alias));
  }, [usageHours]);

  useEffect(() => {
    void loadAll().catch((err) =>
      toast.error(err instanceof ApiError ? err.message : "加载数据失败"),
    );
  }, [loadAll]);

  async function createKey() {
    if (!keyName.trim()) {
      toast.error("请输入密钥名称");
      return;
    }
    setCreatingKey(true);
    try {
      const res = await api.createAPIKey({
        name: keyName.trim(),
        owner_tag: keyOwner.trim() || undefined,
        rpm_limit: Number(keyRPM) || 0,
        daily_char_limit: Number(keyDailyChars) || 0,
      });
      setRevealedSecret(res.api_key);
      setKeyName("");
      setKeyOwner("");
      setKeyRPM("");
      setKeyDailyChars("");
      await loadAll();
      toast.success("API Key 已创建");
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "创建 API Key 失败");
    } finally {
      setCreatingKey(false);
    }
  }

  async function saveAlias() {
    const validTargets = aliasTargets.filter((t) => t.provider_id && t.model_id);
    if (!aliasId.trim() || validTargets.length === 0) {
      toast.error("请填写别名 ID 并至少选择一个目标模型");
      return;
    }
    setSavingAlias(true);
    try {
      await api.upsertAlias({
        id: aliasId.trim(),
        type: aliasType,
        strategy: aliasStrategy,
        on_unsupported_param: "ignore",
        targets: validTargets,
        enabled: true,
      });
      setShowCreateAlias(false);
      await loadAll();
      toast.success(`已保存容灾别名 ${aliasId.trim()}`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "保存别名失败");
    } finally {
      setSavingAlias(false);
    }
  }

  const candidateModelsForAlias = enabledModels.filter((m) => m.type === aliasType);

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-lg font-semibold tracking-tight text-fg">密钥与用量</h1>
          <p className="text-xs text-fg-muted">
            为外部应用签发 OpenAI 兼容 API Key、查看调用延迟与消耗，或按需配置跨厂商 ASR/TTS 容灾兜底别名。
          </p>
        </div>
        <Button variant="primary" onClick={() => { setRevealedSecret(""); setShowCreateKey(true); }}>
          <Plus className="h-4 w-4" />
          新建 API Key
        </Button>
      </div>

      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="keys">
            <KeyRound className="mr-1.5 h-3.5 w-3.5" />
            API Keys ({keys.length})
          </TabsTrigger>
          <TabsTrigger value="usage">
            <Activity className="mr-1.5 h-3.5 w-3.5" />
            用量与延迟
          </TabsTrigger>
          <TabsTrigger value="aliases">
            <GitBranch className="mr-1.5 h-3.5 w-3.5" />
            容灾别名 ({aliases.length})
          </TabsTrigger>
          <TabsTrigger value="system">
            <Shield className="mr-1.5 h-3.5 w-3.5" />
            系统与审计
          </TabsTrigger>
        </TabsList>

        {/* Tab 1: API Keys */}
        <TabsContent value="keys" className="mt-4 space-y-4">
          {keys.length === 0 ? (
            <Card>
              <CardContent className="py-12">
                <EmptyState
                  icon={<KeyRound className="h-6 w-6" />}
                  title="尚未创建外部 API Key"
                  description="应用侧通过 Bearer API Key 访问 /v1/audio/speech 和 /v1/audio/transcriptions。"
                  action={
                    <Button variant="primary" onClick={() => setShowCreateKey(true)}>
                      <Plus className="h-4 w-4" />
                      立即创建第一把 Key
                    </Button>
                  }
                />
              </CardContent>
            </Card>
          ) : (
            <Card>
              <CardContent className="p-0 overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead className="border-b border-border bg-surface-subtle text-fg-muted">
                    <tr>
                      <th className="px-4 py-2.5 font-medium">名称</th>
                      <th className="px-4 py-2.5 font-medium">前缀</th>
                      <th className="px-4 py-2.5 font-medium">配额</th>
                      <th className="px-4 py-2.5 font-medium">状态</th>
                      <th className="px-4 py-2.5 font-medium">最近使用</th>
                      <th className="px-4 py-2.5 text-right font-medium">操作</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border-subtle">
                    {keys.map((k) => (
                      <tr key={k.id} className="hover:bg-surface-hover/50">
                        <td className="px-4 py-3">
                          <div className="font-medium text-fg">{k.name}</div>
                          {k.owner_tag && (
                            <div className="text-[11px] text-fg-subtle">{k.owner_tag}</div>
                          )}
                        </td>
                        <td className="px-4 py-3 font-mono text-fg-muted">{k.key_prefix}</td>
                        <td className="px-4 py-3 text-fg-muted">
                          {k.rpm_limit > 0 ? `${k.rpm_limit} RPM` : "不限 RPM"}
                          {k.daily_char_limit > 0 ? ` · ${k.daily_char_limit} 字/天` : ""}
                        </td>
                        <td className="px-4 py-3">
                          <Badge tone={k.status === "active" ? "success" : "danger"}>
                            {k.status === "active" ? "有效" : "已吊销"}
                          </Badge>
                        </td>
                        <td className="px-4 py-3 text-fg-subtle">
                          {k.last_used_at
                            ? new Date(k.last_used_at).toLocaleString()
                            : "尚未使用"}
                        </td>
                        <td className="px-4 py-3 text-right">
                          <div className="inline-flex items-center gap-1.5">
                            <Button
                              size="xs"
                              variant="ghost"
                              onClick={async () => {
                                await api.updateAPIKey(k.id, {
                                  status: k.status === "active" ? "revoked" : "active",
                                });
                                await loadAll();
                              }}
                            >
                              {k.status === "active" ? "吊销" : "恢复"}
                            </Button>
                            <Button
                              size="icon-sm"
                              variant="ghost"
                              onClick={async () => {
                                await api.deleteAPIKey(k.id);
                                await loadAll();
                                toast.success(`已删除密钥 ${k.name}`);
                              }}
                            >
                              <Trash2 className="h-3.5 w-3.5 text-danger-text" />
                            </Button>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </CardContent>
            </Card>
          )}
        </TabsContent>

        {/* Tab 2: Usage & Latency */}
        <TabsContent value="usage" className="mt-4 space-y-4">
          <div className="flex justify-end">
            <Select
              controlSize="sm"
              className="w-36"
              value={String(usageHours)}
              options={[
                { value: "24", label: "最近 24 小时" },
                { value: "168", label: "最近 7 天" },
                { value: "720", label: "最近 30 天" },
              ]}
              onChange={(e) => setUsageHours(Number(e.target.value))}
            />
          </div>

          {usage && (
            <>
              <MetricGrid>
                <StatCard label="总请求数" value={usage.requests} />
                <StatCard
                  label="错误请求"
                  value={usage.errors}
                  tone={usage.errors > 0 ? "danger" : "success"}
                />
                <StatCard
                  label="平均首包延迟 (TTFA)"
                  value={`${Math.round(usage.avg_ttfa_ms)} ms`}
                  tone="accent"
                />
                <StatCard
                  label="合成字符 / 识别时长"
                  value={`${usage.total_chars} 字 · ${(usage.total_audio_ms / 1000).toFixed(1)}s`}
                />
              </MetricGrid>

              <Card>
                <CardHeader className="pb-2">
                  <CardTitle className="text-sm">按模型统计</CardTitle>
                </CardHeader>
                <CardContent className="p-0 overflow-x-auto">
                  {usage.by_model.length === 0 ? (
                    <div className="p-6 text-center text-xs text-fg-muted">
                      当前时间窗口暂无调用记录。
                    </div>
                  ) : (
                    <table className="w-full text-left text-xs">
                      <thead className="border-b border-border bg-surface-subtle text-fg-muted">
                        <tr>
                          <th className="px-4 py-2.5">模型</th>
                          <th className="px-4 py-2.5">类型</th>
                          <th className="px-4 py-2.5">请求数</th>
                          <th className="px-4 py-2.5">错误</th>
                          <th className="px-4 py-2.5">平均 TTFA</th>
                          <th className="px-4 py-2.5">用量</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-border-subtle">
                        {usage.by_model.map((row) => (
                          <tr key={row.model_public_id}>
                            <td className="px-4 py-2.5 font-mono">{row.model_public_id}</td>
                            <td className="px-4 py-2.5 uppercase">{row.operation}</td>
                            <td className="px-4 py-2.5">{row.requests}</td>
                            <td className="px-4 py-2.5">{row.errors}</td>
                            <td className="px-4 py-2.5">{Math.round(row.avg_ttfa_ms)} ms</td>
                            <td className="px-4 py-2.5 text-fg-muted">
                              {row.operation === "tts"
                                ? `${row.total_chars} 字符`
                                : `${(row.total_audio_ms / 1000).toFixed(1)} 秒`}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  )}
                </CardContent>
              </Card>
            </>
          )}
        </TabsContent>

        {/* Tab 3: Optional Cross-Vendor Fallback Aliases */}
        <TabsContent value="aliases" className="mt-4 space-y-4">
          <AlertBanner tone="info">
            同厂商的高可用与限流切换请直接在「厂商与插件」里为该厂商添加多把 Key（零音色漂移）。仅当需要<strong>跨厂商 ASR 主备兜底</strong>或<strong>TTS 角色别名映射</strong>时，再在此创建容灾别名。
          </AlertBanner>

          <div className="flex justify-end">
            <Button
              size="sm"
              variant="primary"
              onClick={() => {
                setAliasId("asr/prod");
                setAliasType("asr");
                setAliasStrategy("failover");
                setAliasTargets([{ provider_id: "", model_id: "", voice_id: "" }]);
                setShowCreateAlias(true);
              }}
            >
              <Plus className="h-3.5 w-3.5" />
              新建容灾别名
            </Button>
          </div>

          {aliases.length === 0 ? (
            <Card>
              <CardContent className="py-10 text-center text-xs text-fg-muted">
                暂未配置跨厂商容灾别名。大多数场景直接使用 <code className="font-mono">厂商/模型</code> 即可。
              </CardContent>
            </Card>
          ) : (
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              {aliases.map((a) => (
                <Card key={a.id}>
                  <CardHeader className="pb-2">
                    <div className="flex items-center justify-between">
                      <div className="flex items-center gap-2">
                        <code className="font-mono text-sm font-semibold text-fg">{a.id}</code>
                        <Badge tone={a.type === "asr" ? "info" : "accent"}>
                          {a.type.toUpperCase()}
                        </Badge>
                        <Badge tone="neutral">{a.strategy}</Badge>
                      </div>
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        onClick={async () => {
                          await api.deleteAlias(a.id);
                          await loadAll();
                          toast.success(`已删除别名 ${a.id}`);
                        }}
                      >
                        <Trash2 className="h-3.5 w-3.5 text-danger-text" />
                      </Button>
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-1.5 text-xs">
                    {a.targets.map((t, idx) => (
                      <div
                        key={idx}
                        className="flex items-center justify-between rounded-lg bg-surface-subtle px-2.5 py-1.5 font-mono"
                      >
                        <span>
                          #{idx + 1} {t.provider_id}/{t.model_id}
                        </span>
                        {t.voice_id && <span className="text-fg-muted">voice: {t.voice_id}</span>}
                      </div>
                    ))}
                  </CardContent>
                </Card>
              ))}
            </div>
          )}
        </TabsContent>

        {/* Tab 4: System Reload & Audit */}
        <TabsContent value="system" className="mt-4 space-y-4">
          <Card>
            <CardHeader className="pb-3">
              <CardTitle className="text-sm">配置热重载</CardTitle>
              <CardDescription>
                更新外部 YAML 厂商目录或放入新插件后，可零停机热刷新内存快照。
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-wrap gap-2">
              <Button
                size="sm"
                variant="secondary"
                loading={reloadingCat}
                onClick={async () => {
                  setReloadingCat(true);
                  try {
                    await api.reloadCatalog();
                    toast.success("已热重载厂商模型与音色目录");
                  } finally {
                    setReloadingCat(false);
                  }
                }}
              >
                <RefreshCw className="h-3.5 w-3.5" />
                热重载厂商目录 (Catalog YAML)
              </Button>
              <Button
                size="sm"
                variant="secondary"
                loading={reloadingPlug}
                onClick={async () => {
                  setReloadingPlug(true);
                  try {
                    const res = await api.reloadPlugins();
                    toast.success(`已热重载外部插件，当前共 ${res.data.length} 个`);
                  } finally {
                    setReloadingPlug(false);
                  }
                }}
              >
                <RefreshCw className="h-3.5 w-3.5" />
                热重载外部插件
              </Button>
            </CardContent>
          </Card>

          <Card>
            <CardHeader className="pb-2">
              <CardTitle className="text-sm">最近操作审计</CardTitle>
            </CardHeader>
            <CardContent className="p-0 overflow-x-auto">
              <table className="w-full text-left text-xs">
                <thead className="border-b border-border bg-surface-subtle text-fg-muted">
                  <tr>
                    <th className="px-4 py-2">时间</th>
                    <th className="px-4 py-2">操作人</th>
                    <th className="px-4 py-2">动作</th>
                    <th className="px-4 py-2">目标</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border-subtle">
                  {audit.map((a) => (
                    <tr key={a.id}>
                      <td className="px-4 py-2 text-fg-subtle">
                        {new Date(a.created_at).toLocaleString()}
                      </td>
                      <td className="px-4 py-2">{a.actor}</td>
                      <td className="px-4 py-2 font-mono">{a.action}</td>
                      <td className="px-4 py-2 font-mono text-fg-muted">
                        {a.resource_type}:{a.resource_id}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </CardContent>
          </Card>
        </TabsContent>
      </Tabs>

      {/* Create API Key Dialog */}
      <Dialog
        open={showCreateKey}
        onClose={() => setShowCreateKey(false)}
        size="md"
        title={revealedSecret ? "API Key 已生成（仅展示一次）" : "新建 API Key"}
      >
        {revealedSecret ? (
          <div className="space-y-4">
            <AlertBanner tone="success">
              请立即复制保存，关闭窗口后将无法再次查看完整明文密钥。
            </AlertBanner>
            <CodeBlock code={revealedSecret} language="text" />
            <CodeBlock
              code={`curl -sS http://127.0.0.1:8080/v1/models \\\n  -H "Authorization: Bearer ${revealedSecret}"`}
              language="bash"
            />
            <div className="flex justify-end">
              <Button variant="primary" onClick={() => setShowCreateKey(false)}>
                我已保存，关闭
              </Button>
            </div>
          </div>
        ) : (
          <div className="space-y-3">
            <FormField label="密钥名称" required>
              <Input
                value={keyName}
                placeholder="例如：生产客服后端 / 移动客户端"
                onChange={(e) => setKeyName(e.target.value)}
              />
            </FormField>
            <FormField label="归属标签（可选）">
              <Input
                value={keyOwner}
                placeholder="例如：team-voice"
                onChange={(e) => setKeyOwner(e.target.value)}
              />
            </FormField>
            <div className="grid grid-cols-2 gap-3">
              <FormField label="每分钟请求上限 (RPM)" hint="0 或留空为不限制">
                <Input
                  type="number"
                  value={keyRPM}
                  placeholder="0"
                  onChange={(e) => setKeyRPM(e.target.value)}
                />
              </FormField>
              <FormField label="每日 TTS 字符配额" hint="0 或留空为不限制">
                <Input
                  type="number"
                  value={keyDailyChars}
                  placeholder="0"
                  onChange={(e) => setKeyDailyChars(e.target.value)}
                />
              </FormField>
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <Button variant="secondary" onClick={() => setShowCreateKey(false)}>
                取消
              </Button>
              <Button variant="primary" loading={creatingKey} onClick={createKey}>
                立即签发密钥
              </Button>
            </div>
          </div>
        )}
      </Dialog>

      {/* Create Alias Dialog */}
      <Dialog
        open={showCreateAlias}
        onClose={() => setShowCreateAlias(false)}
        size="lg"
        title="新建容灾兜底别名"
        description="按顺序配置主备目标模型，主目标出现故障或限流时自动无缝切换。"
      >
        <div className="space-y-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <FormField label="别名 ID" required>
              <Input
                mono
                value={aliasId}
                placeholder="asr/prod 或 tts/narrator"
                onChange={(e) => setAliasId(e.target.value)}
              />
            </FormField>
            <FormField label="类型">
              <Select
                value={aliasType}
                options={[
                  { value: "asr", label: "ASR 语音识别" },
                  { value: "tts", label: "TTS 语音合成" },
                ]}
                onChange={(e) => {
                  const t = e.target.value as "asr" | "tts";
                  setAliasType(t);
                  setAliasId(t === "asr" ? "asr/prod" : "tts/role");
                  setAliasTargets([{ provider_id: "", model_id: "", voice_id: "" }]);
                }}
              />
            </FormField>
            <FormField label="调度策略">
              <Select
                value={aliasStrategy}
                options={[
                  { value: "failover", label: "主备顺延 (failover)" },
                  { value: "lowest_ttfa", label: "最低首包延迟 (lowest_ttfa)" },
                  { value: "round_robin", label: "轮询 (round_robin)" },
                ]}
                onChange={(e) =>
                  setAliasStrategy(
                    e.target.value as "failover" | "round_robin" | "lowest_ttfa",
                  )
                }
              />
            </FormField>
          </div>

          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <span className="text-xs font-medium text-fg">主备目标顺序</span>
              <Button
                size="xs"
                variant="secondary"
                onClick={() =>
                  setAliasTargets((prev) => [
                    ...prev,
                    { provider_id: "", model_id: "", voice_id: "" },
                  ])
                }
              >
                <Plus className="h-3 w-3" />
                添加备选目标
              </Button>
            </div>
            {aliasTargets.map((t, idx) => (
              <div key={idx} className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                <Select
                  controlSize="sm"
                  className="sm:col-span-2"
                  placeholder="选择已启用的模型..."
                  value={t.provider_id && t.model_id ? `${t.provider_id}::${t.model_id}` : ""}
                  options={candidateModelsForAlias.map((m) => {
                    const modelRaw = m.id.includes("/")
                      ? m.id.slice(m.id.indexOf("/") + 1)
                      : m.id;
                    return {
                      value: `${m.provider}::${modelRaw}`,
                      label: `${m.display_name} (${m.id})`,
                    };
                  })}
                  onChange={(e) => {
                    const [pid, mid] = e.target.value.split("::");
                    setAliasTargets((prev) =>
                      prev.map((item, i) =>
                        i === idx ? { ...item, provider_id: pid || "", model_id: mid || "" } : item,
                      ),
                    );
                  }}
                />
                {aliasType === "tts" && (
                  <Input
                    controlSize="sm"
                    mono
                    value={t.voice_id || ""}
                    placeholder="映射音色 ID（可选）"
                    onChange={(e) =>
                      setAliasTargets((prev) =>
                        prev.map((item, i) =>
                          i === idx ? { ...item, voice_id: e.target.value } : item,
                        ),
                      )
                    }
                  />
                )}
              </div>
            ))}
          </div>

          <div className="flex justify-end gap-2 pt-2">
            <Button variant="secondary" onClick={() => setShowCreateAlias(false)}>
              取消
            </Button>
            <Button variant="primary" loading={savingAlias} onClick={saveAlias}>
              保存别名
            </Button>
          </div>
        </div>
      </Dialog>
    </div>
  );
}
