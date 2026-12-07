import { useState } from "react";
import { Plug, Plus, RefreshCw, Trash2 } from "lucide-react";
import {
  AlertBanner,
  Badge,
  Button,
  Dialog,
  FormField,
  Input,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  toast,
} from "../../ui";
import { api, ApiError, type PluginInfo } from "../../lib/api";

export interface PluginManagerDialogProps {
  open: boolean;
  plugins: PluginInfo[];
  onClose: () => void;
  onChanged: (selectProviderId?: string) => Promise<void>;
}

export function PluginManagerDialog({
  open,
  plugins,
  onClose,
  onChanged,
}: PluginManagerDialogProps) {
  const [tab, setTab] = useState("compat");

  // New OpenAI-compatible instance state
  const [compatId, setCompatId] = useState("");
  const [compatName, setCompatName] = useState("");
  const [compatUrl, setCompatUrl] = useState("http://127.0.0.1:8000/v1");
  const [compatKey, setCompatKey] = useState("");
  const [creatingCompat, setCreatingCompat] = useState(false);

  // Remote plugin state
  const [remId, setRemId] = useState("");
  const [remUrl, setRemUrl] = useState("");
  const [remToken, setRemToken] = useState("");
  const [addingRemote, setAddingRemote] = useState(false);
  const [reloading, setReloading] = useState(false);

  async function createCompatInstance() {
    const id = compatId.trim();
    if (!id || !/^[a-zA-Z0-9_-]+$/.test(id)) {
      toast.error("实例 ID 仅支持字母、数字、中划线和下划线（例如 kokoro-local）");
      return;
    }
    if (!compatUrl.trim()) {
      toast.error("请填写兼容服务的 Base URL");
      return;
    }
    setCreatingCompat(true);
    try {
      await api.upsertProvider(id, {
        driver_id: "openai_compat",
        name: compatName.trim() || id,
        enabled: true,
        base_url: compatUrl.trim(),
        secrets: compatKey.trim() ? { api_key: compatKey.trim() } : undefined,
      });
      toast.success(`已添加 OpenAI 兼容实例 ${id}`);
      setCompatId("");
      setCompatName("");
      setCompatKey("");
      await onChanged(id);
      onClose();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "创建实例失败");
    } finally {
      setCreatingCompat(false);
    }
  }

  async function addRemotePlugin() {
    if (!remUrl.trim()) {
      toast.error("请填写远程插件的 HTTP/HTTPS 地址");
      return;
    }
    setAddingRemote(true);
    try {
      await api.addRemotePlugin({
        id: remId.trim() || undefined,
        url: remUrl.trim(),
        token: remToken.trim() || undefined,
      });
      toast.success("已成功接入远程插件");
      const targetId = remId.trim();
      setRemId("");
      setRemUrl("");
      setRemToken("");
      await onChanged(targetId || undefined);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "连接远程插件失败");
    } finally {
      setAddingRemote(false);
    }
  }

  async function reloadLocalPlugins() {
    setReloading(true);
    try {
      const res = await api.reloadPlugins();
      await onChanged();
      toast.success(`已重载插件目录，当前共 ${res.data.length} 个外部插件`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "重载插件失败");
    } finally {
      setReloading(false);
    }
  }

  async function removePlugin(id: string) {
    try {
      await api.removeRemotePlugin(id);
      await onChanged();
      toast.success(`已移除插件 ${id}`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "移除插件失败");
    }
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="lg"
      title="扩展厂商实例与外部插件"
      description="无需改代码即可接入任意 OpenAI Audio 兼容服务，或挂载自定义 Python / Node / Go 外部插件。"
    >
      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="compat">OpenAI 兼容服务</TabsTrigger>
          <TabsTrigger value="plugins">外部插件 ({plugins.length})</TabsTrigger>
        </TabsList>

        <TabsContent value="compat" className="mt-4 space-y-4">
          <AlertBanner tone="info">
            适合接入 Kokoro-FastAPI、Fish Speech、Faster-Whisper、Speaches、vLLM 或任意第三方中转站。添加后可直接粘贴 URL 并同步模型。
          </AlertBanner>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <FormField label="实例 ID" required hint="将作为模型前缀，如 kokoro-local/kokoro">
              <Input
                mono
                value={compatId}
                placeholder="kokoro-local"
                onChange={(e) => setCompatId(e.target.value)}
              />
            </FormField>
            <FormField label="显示名称">
              <Input
                value={compatName}
                placeholder="本地 Kokoro 引擎"
                onChange={(e) => setCompatName(e.target.value)}
              />
            </FormField>
          </div>
          <FormField label="Base URL" required>
            <Input
              mono
              value={compatUrl}
              placeholder="http://127.0.0.1:8000/v1"
              onChange={(e) => setCompatUrl(e.target.value)}
            />
          </FormField>
          <FormField label="API Key（可选）" hint="本地免鉴权服务可直接留空">
            <Input
              type="password"
              mono
              value={compatKey}
              placeholder="sk-...（可选）"
              onChange={(e) => setCompatKey(e.target.value)}
            />
          </FormField>
          <div className="flex justify-end gap-2 pt-2">
            <Button variant="secondary" onClick={onClose}>
              取消
            </Button>
            <Button variant="primary" loading={creatingCompat} onClick={createCompatInstance}>
              <Plus className="h-4 w-4" />
              创建兼容实例
            </Button>
          </div>
        </TabsContent>

        <TabsContent value="plugins" className="mt-4 space-y-4">
          <div className="flex items-center justify-between gap-2">
            <p className="text-xs text-fg-muted">
              将自定义插件目录放入配置的 <code>plugins.dir</code> 后点击热重载，或在下方挂载远程 HTTP/WS 插件。
            </p>
            <Button size="sm" variant="secondary" loading={reloading} onClick={reloadLocalPlugins}>
              <RefreshCw className="h-3.5 w-3.5" />
              扫描本地插件
            </Button>
          </div>

          {plugins.length > 0 && (
            <div className="space-y-2">
              {plugins.map((p) => (
                <div
                  key={p.id}
                  className="flex items-center justify-between gap-3 rounded-lg border border-border bg-surface-subtle px-3 py-2"
                >
                  <div className="min-w-0">
                    <div className="flex items-center gap-2">
                      <Plug className="h-3.5 w-3.5 text-accent" />
                      <span className="text-[13px] font-medium text-fg">{p.name || p.id}</span>
                      <Badge tone={p.status === "running" ? "success" : "danger"}>
                        {p.status}
                      </Badge>
                      <Badge tone="neutral">{p.kind === "process" ? "本地进程" : "远程服务"}</Badge>
                    </div>
                    <div className="mt-0.5 truncate font-mono text-[11px] text-fg-subtle">
                      {p.id} · {p.endpoint}
                    </div>
                    {p.error && (
                      <div className="mt-1 text-xs text-danger-text">{p.error}</div>
                    )}
                  </div>
                  {p.kind === "remote" && (
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      title="卸载远程插件"
                      onClick={() => removePlugin(p.id)}
                    >
                      <Trash2 className="h-3.5 w-3.5 text-danger-text" />
                    </Button>
                  )}
                </div>
              ))}
            </div>
          )}

          <div className="space-y-3 rounded-lg border border-border p-3.5">
            <div className="text-xs font-semibold text-fg">挂载远程插件（Voice Plugin Protocol v1）</div>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <FormField label="插件地址 (URL)" required className="sm:col-span-2">
                <Input
                  mono
                  value={remUrl}
                  placeholder="http://127.0.0.1:9001"
                  onChange={(e) => setRemUrl(e.target.value)}
                />
              </FormField>
              <FormField label="覆盖 ID（可选）">
                <Input
                  mono
                  value={remId}
                  placeholder="留空读取 /manifest"
                  onChange={(e) => setRemId(e.target.value)}
                />
              </FormField>
            </div>
            <FormField label="Bearer Token（可选）">
              <Input
                type="password"
                mono
                value={remToken}
                placeholder="若插件启用了鉴权则填写"
                onChange={(e) => setRemToken(e.target.value)}
              />
            </FormField>
            <div className="flex justify-end">
              <Button variant="primary" size="sm" loading={addingRemote} onClick={addRemotePlugin}>
                <Plug className="h-3.5 w-3.5" />
                连接并注册插件
              </Button>
            </div>
          </div>
        </TabsContent>
      </Tabs>
    </Dialog>
  );
}
