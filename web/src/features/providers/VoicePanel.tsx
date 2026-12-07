import { useEffect, useMemo, useRef, useState } from "react";
import {
  Check,
  Loader2,
  Play,
  Plus,
  RefreshCw,
  Search,
  Square,
  Star,
  Trash2,
} from "lucide-react";
import {
  Badge,
  Button,
  Checkbox,
  Input,
  cn,
  toast,
} from "../../ui";
import {
  api,
  ApiError,
  type CustomVoice,
  type ModelView,
  type VoiceView,
} from "../../lib/api";

export interface VoicePanelProps {
  providerId: string;
  configured: boolean;
  canSyncVoices: boolean;
  model: ModelView;
  onUpdated: () => Promise<void>;
}

export function VoicePanel({
  providerId,
  configured,
  canSyncVoices,
  model,
  onUpdated,
}: VoicePanelProps) {
  const [search, setSearch] = useState("");
  const [saving, setSaving] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [showAdd, setShowAdd] = useState(false);
  const [newVoiceId, setNewVoiceId] = useState("");
  const [newVoiceName, setNewVoiceName] = useState("");
  const [newVoiceLang, setNewVoiceLang] = useState("zh,en");

  // Inline audio audition player state
  const audioRef = useRef<HTMLAudioElement | null>(null);
  const audioUrlRef = useRef<string>("");
  const [playingVoice, setPlayingVoice] = useState<string>("");
  const [loadingVoice, setLoadingVoice] = useState<string>("");

  useEffect(() => {
    return () => {
      audioRef.current?.pause();
      if (audioUrlRef.current) URL.revokeObjectURL(audioUrlRef.current);
    };
  }, []);

  const voices = model.voices || [];
  const customIds = useMemo(
    () => new Set((model.custom_voices || []).map((v) => v.id)),
    [model.custom_voices],
  );

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return voices;
    return voices.filter(
      (v) =>
        v.id.toLowerCase().includes(q) ||
        v.name.toLowerCase().includes(q) ||
        (v.tags || []).some((t) => t.toLowerCase().includes(q)) ||
        (v.languages || []).some((l) => l.toLowerCase().includes(q)),
    );
  }, [voices, search]);

  async function patchModel(patch: {
    voice_policy?: "selected" | "all";
    default_voice?: string;
    enabled_voices?: string[];
    custom_voices?: CustomVoice[];
  }) {
    setSaving(true);
    try {
      await api.upsertModel(providerId, {
        model_id: model.model_id,
        operation: model.operation,
        display_name: model.display_name,
        enabled: model.enabled,
        voice_policy: patch.voice_policy ?? model.voice_policy,
        default_voice: patch.default_voice ?? model.default_voice,
        enabled_voices: patch.enabled_voices ?? model.enabled_voices ?? [],
        custom_voices: patch.custom_voices ?? model.custom_voices ?? [],
        default_extra: model.default_extra ?? {},
      });
      await onUpdated();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "更新音色配置失败");
    } finally {
      setSaving(false);
    }
  }

  async function toggleVoice(v: VoiceView, checked: boolean) {
    const current = new Set(model.enabled_voices || []);
    if (checked) current.add(v.id);
    else current.delete(v.id);
    const nextList = Array.from(current);
    const nextDefault =
      !model.default_voice && checked
        ? v.id
        : model.default_voice === v.id && !checked
          ? nextList[0] || ""
          : model.default_voice;
    await patchModel({
      voice_policy: "selected",
      enabled_voices: nextList,
      default_voice: nextDefault,
    });
  }

  async function selectAllVisible() {
    const set = new Set(model.enabled_voices || []);
    for (const v of filtered) set.add(v.id);
    const list = Array.from(set);
    await patchModel({
      voice_policy: "selected",
      enabled_voices: list,
      default_voice: model.default_voice || list[0] || "",
    });
  }

  async function setDefaultVoice(voiceId: string) {
    const enabled = new Set(model.enabled_voices || []);
    if (model.voice_policy === "selected") {
      enabled.add(voiceId);
    }
    await patchModel({
      default_voice: voiceId,
      enabled_voices: Array.from(enabled),
    });
    toast.success(`已将 ${voiceId} 设为默认音色`);
  }

  async function addCustomVoice() {
    const id = newVoiceId.trim();
    if (!id) {
      toast.error("请输入音色 ID（如复刻音色 ID）");
      return;
    }
    const name = newVoiceName.trim() || id;
    const langs = newVoiceLang
      .split(/[,，\s]+/)
      .map((s) => s.trim())
      .filter(Boolean);
    const existing = (model.custom_voices || []).filter((c) => c.id !== id);
    const nextCustom: CustomVoice[] = [
      ...existing,
      { id, name, languages: langs.length ? langs : ["zh"], category: "custom", tags: ["自定义"] },
    ];
    const nextEnabled = Array.from(new Set([...(model.enabled_voices || []), id]));
    await patchModel({
      custom_voices: nextCustom,
      enabled_voices: nextEnabled,
      default_voice: model.default_voice || id,
    });
    setNewVoiceId("");
    setNewVoiceName("");
    setShowAdd(false);
    toast.success(`已添加自定义音色 ${name}`);
  }

  async function removeCustomVoice(voiceId: string) {
    const nextCustom = (model.custom_voices || []).filter((c) => c.id !== voiceId);
    const nextEnabled = (model.enabled_voices || []).filter((id) => id !== voiceId);
    await patchModel({
      custom_voices: nextCustom,
      enabled_voices: nextEnabled,
      default_voice: model.default_voice === voiceId ? nextEnabled[0] || "" : model.default_voice,
    });
    toast.success(`已删除自定义音色 ${voiceId}`);
  }

  async function syncFromUpstream() {
    setSyncing(true);
    try {
      const res = await api.syncVoices(providerId, model.model_id);
      await onUpdated();
      toast.success(`已同步 ${res.discovered} 个上游音色`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "同步音色失败");
    } finally {
      setSyncing(false);
    }
  }

  function stopAudition() {
    audioRef.current?.pause();
    audioRef.current = null;
    if (audioUrlRef.current) {
      URL.revokeObjectURL(audioUrlRef.current);
      audioUrlRef.current = "";
    }
    setPlayingVoice("");
  }

  async function audition(voiceId: string) {
    if (playingVoice === voiceId) {
      stopAudition();
      return;
    }
    stopAudition();
    setLoadingVoice(voiceId);
    try {
      const blob = await api.previewVoice(providerId, model.model_id, voiceId);
      const url = URL.createObjectURL(blob);
      audioUrlRef.current = url;
      const el = new Audio(url);
      audioRef.current = el;
      el.onended = () => setPlayingVoice("");
      el.onerror = () => {
        setPlayingVoice("");
        toast.error("浏览器无法播放返回的试听音频");
      };
      await el.play();
      setPlayingVoice(voiceId);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : "试听失败");
    } finally {
      setLoadingVoice("");
    }
  }

  const enabledCount =
    model.voice_policy === "all"
      ? voices.length
      : (model.enabled_voices || []).length;

  return (
    <div className="mt-3 space-y-3 border-t border-border-subtle pt-3">
      {/* Voice policy & toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-1.5 rounded-lg border border-border bg-surface-subtle p-0.5 text-xs">
          <button
            type="button"
            disabled={saving}
            onClick={() => patchModel({ voice_policy: "selected" })}
            className={cn(
              "rounded-md px-2.5 py-1 font-medium transition-colors",
              model.voice_policy === "selected"
                ? "bg-surface text-fg shadow-xs"
                : "text-fg-muted hover:text-fg",
            )}
          >
            仅启用勾选 ({enabledCount})
          </button>
          <button
            type="button"
            disabled={saving}
            onClick={() => patchModel({ voice_policy: "all" })}
            className={cn(
              "rounded-md px-2.5 py-1 font-medium transition-colors",
              model.voice_policy === "all"
                ? "bg-surface text-fg shadow-xs"
                : "text-fg-muted hover:text-fg",
            )}
          >
            透传全部厂商音色
          </button>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {model.voice_policy === "selected" && filtered.length > 0 && (
            <Button size="xs" variant="ghost" disabled={saving} onClick={selectAllVisible}>
              <Check className="h-3 w-3" />
              全选当前
            </Button>
          )}
          {canSyncVoices && configured && (
            <Button size="xs" variant="secondary" loading={syncing} onClick={syncFromUpstream}>
              <RefreshCw className="h-3 w-3" />
              同步音色
            </Button>
          )}
          <Button size="xs" variant="secondary" onClick={() => setShowAdd((v) => !v)}>
            <Plus className="h-3 w-3" />
            添加自定义 / 复刻音色
          </Button>
        </div>
      </div>

      {/* Add custom / cloned voice form */}
      {showAdd && (
        <div className="grid grid-cols-1 gap-2 rounded-lg border border-border bg-surface-subtle p-3 sm:grid-cols-4">
          <Input
            controlSize="sm"
            mono
            value={newVoiceId}
            placeholder="厂商音色 ID（如复刻 voice_id）"
            onChange={(e) => setNewVoiceId(e.target.value)}
          />
          <Input
            controlSize="sm"
            value={newVoiceName}
            placeholder="显示名称（如 品牌客服女声）"
            onChange={(e) => setNewVoiceName(e.target.value)}
          />
          <Input
            controlSize="sm"
            value={newVoiceLang}
            placeholder="语言（zh,en）"
            onChange={(e) => setNewVoiceLang(e.target.value)}
          />
          <div className="flex items-center gap-1.5">
            <Button size="sm" variant="primary" loading={saving} onClick={addCustomVoice}>
              保存音色
            </Button>
            <Button size="sm" variant="ghost" onClick={() => setShowAdd(false)}>
              取消
            </Button>
          </div>
        </div>
      )}

      {/* Search filter */}
      {voices.length > 4 && (
        <Input
          controlSize="sm"
          leadingIcon={<Search />}
          value={search}
          placeholder={`搜索音色名称、ID 或标签（共 ${voices.length} 个）...`}
          onChange={(e) => setSearch(e.target.value)}
        />
      )}

      {/* Voice list */}
      {filtered.length === 0 ? (
        <div className="rounded-lg border border-dashed border-border px-4 py-5 text-center text-xs text-fg-muted">
          {voices.length === 0
            ? "暂无预设音色，点击「添加自定义 / 复刻音色」或「同步音色」即可开始使用。"
            : "没有匹配当前搜索条件的音色。"}
        </div>
      ) : (
        <div className="grid max-h-[340px] grid-cols-1 gap-2 overflow-y-auto pr-0.5 md:grid-cols-2">
          {filtered.map((v) => {
            const isPlaying = playingVoice === v.id;
            const isLoading = loadingVoice === v.id;
            const isCustom = customIds.has(v.id);
            const hasOverride =
              Boolean(v.param_overrides?.params && Object.keys(v.param_overrides.params).length) ||
              Boolean(
                v.param_overrides?.extra_params &&
                  Object.keys(v.param_overrides.extra_params).length,
              );

            return (
              <div
                key={v.id}
                className={cn(
                  "flex items-center justify-between gap-2 rounded-lg border px-3 py-2 transition-colors",
                  v.enabled
                    ? "border-accent-border/70 bg-accent-soft/25"
                    : "border-border-subtle bg-surface",
                )}
              >
                <div className="flex min-w-0 items-start gap-2.5">
                  <div className="pt-0.5">
                    <Checkbox
                      checked={v.enabled}
                      disabled={saving || model.voice_policy === "all"}
                      onCheckedChange={(checked) => toggleVoice(v, checked)}
                      aria-label={`启用音色 ${v.name}`}
                    />
                  </div>
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="truncate text-[13px] font-medium text-fg">
                        {v.name}
                      </span>
                      {v.is_default && (
                        <Badge tone="accent" className="text-[10px] px-1.5 py-0">
                          默认
                        </Badge>
                      )}
                      {hasOverride && (
                        <Badge tone="info" className="text-[10px] px-1.5 py-0">
                          专属参数
                        </Badge>
                      )}
                    </div>
                    <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11px] text-fg-subtle">
                      <code className="truncate font-mono">{v.id}</code>
                      {v.languages?.slice(0, 3).map((l) => (
                        <span key={l} className="rounded bg-surface-subtle px-1 text-[10px]">
                          {l}
                        </span>
                      ))}
                      {v.tags?.slice(0, 2).map((t) => (
                        <span key={t} className="text-fg-muted">
                          · {t}
                        </span>
                      ))}
                    </div>
                  </div>
                </div>

                <div className="flex shrink-0 items-center gap-1">
                  <Button
                    size="xs"
                    variant={isPlaying ? "primary" : "ghost"}
                    disabled={!configured || (Boolean(loadingVoice) && !isLoading)}
                    title={configured ? "立即试听该音色" : "请先保存厂商密钥"}
                    onClick={() => audition(v.id)}
                  >
                    {isLoading ? (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    ) : isPlaying ? (
                      <Square className="h-3 w-3" />
                    ) : (
                      <Play className="h-3 w-3" />
                    )}
                    <span>{isPlaying ? "停止" : "试听"}</span>
                  </Button>

                  {!v.is_default && (
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      disabled={saving}
                      title="设为默认音色"
                      onClick={() => setDefaultVoice(v.id)}
                    >
                      <Star className="h-3.5 w-3.5" />
                    </Button>
                  )}

                  {isCustom && (
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      disabled={saving}
                      title="删除自定义音色"
                      onClick={() => removeCustomVoice(v.id)}
                    >
                      <Trash2 className="h-3.5 w-3.5 text-danger-text" />
                    </Button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
