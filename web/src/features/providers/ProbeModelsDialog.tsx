import { For, Show, createEffect, createMemo, createSignal } from "solid-js";
import {
  Alert,
  Button,
  Checkbox,
  Dialog,
  EmptyState,
  LoaderIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchInput,
  SegmentedControl,
  Select,
  SparklesIcon,
  Tag,
  toast,
} from "../../ui";
import { api, ApiError, type DiscoveredModel } from "../../lib/api";
import { defaultSpecForOperation } from "./modelPresets";

export interface ProbeModelsDialogProps {
  open: boolean;
  providerId: string;
  onClose: () => void;
  onManualAdd: () => void;
  onImported: () => Promise<void>;
}

export function ProbeModelsDialog(props: ProbeModelsDialogProps) {
  const [loading, setLoading] = createSignal(false);
  const [error, setError] = createSignal("");
  const [supported, setSupported] = createSignal(true);
  const [unsupportedMsg, setUnsupportedMsg] = createSignal("");
  const [models, setModels] = createSignal<DiscoveredModel[]>([]);
  const [search, setSearch] = createSignal("");
  const [viewFilter, setViewFilter] = createSignal<"suggested" | "all">("all");
  const [selected, setSelected] = createSignal<Record<string, boolean>>({});
  const [ops, setOps] = createSignal<Record<string, "tts" | "asr">>({});
  const [importing, setImporting] = createSignal(false);

  async function runProbe() {
    setLoading(true);
    setError("");
    setUnsupportedMsg("");
    try {
      const res = await api.probeModels(props.providerId);
      setSupported(res.supported);
      setUnsupportedMsg(res.message || "");
      const list = res.models || [];
      setModels(list);

      const nextOps: Record<string, "tts" | "asr"> = {};
      const nextSel: Record<string, boolean> = {};
      let hasSuggested = false;
      for (const m of list) {
        if (m.suggested_operation === "tts" || m.suggested_operation === "asr") {
          hasSuggested = true;
          nextOps[m.id] = m.suggested_operation;
          if (!m.already_added) nextSel[m.id] = true;
        } else {
          nextOps[m.id] = "tts";
        }
      }
      setOps(nextOps);
      setSelected(nextSel);
      setViewFilter(hasSuggested && list.length > 8 ? "suggested" : "all");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "探测上游模型失败");
    } finally {
      setLoading(false);
    }
  }

  createEffect(
    () => props.open,
    (isOpen) => {
      if (isOpen) {
        setSearch("");
        void runProbe();
      }
    },
  );

  const visible = createMemo(() => {
    const q = search().trim().toLowerCase();
    const f = viewFilter();
    return models().filter((m) => {
      if (f === "suggested" && !m.suggested_operation) return false;
      if (q && !m.id.toLowerCase().includes(q) && !(m.owned_by || "").toLowerCase().includes(q)) {
        return false;
      }
      return true;
    });
  });

  const selectedIds = createMemo(() =>
    models()
      .filter((m) => !m.already_added && selected()[m.id])
      .map((m) => m.id),
  );

  async function handleImport() {
    const ids = selectedIds();
    if (ids.length === 0) {
      toast.error("请先勾选要导入的模型");
      return;
    }
    setImporting(true);
    let okCount = 0;
    const failed: string[] = [];
    try {
      for (const id of ids) {
        const op = ops()[id] || "tts";
        try {
          await api.upsertModel(props.providerId, {
            model_id: id,
            is_custom: true,
            operation: op,
            display_name: id,
            enabled: true,
            voice_policy: op === "tts" ? "all" : "selected",
            spec: defaultSpecForOperation(op),
          });
          okCount++;
        } catch {
          failed.push(id);
        }
      }
      await props.onImported();
      if (failed.length > 0) {
        toast.info(`已导入 ${okCount} 个模型，${failed.length} 个失败：${failed.join(", ")}`);
      } else {
        toast.success(`已导入并启用 ${okCount} 个模型，可在列表中按需微调能力与音色`);
      }
      props.onClose();
    } finally {
      setImporting(false);
    }
  }

  return (
    <Dialog
      open={props.open}
      onClose={() => !importing() && props.onClose()}
      title="探测并导入上游模型"
      description="从上游 GET /models 拉取可用模型 ID。由于 OpenAI /models 接口不携带能力信息，请确认每个模型的 TTS / ASR 类型后导入。"
      class="w-[min(680px,calc(100vw-24px))]"
      footer={
        <Show when={supported() && models().length > 0}>
          <>
            <Button variant="quiet" disabled={importing()} onClick={props.onClose}>
              取消
            </Button>
            <Button
              variant="primary"
              loading={importing()}
              disabled={selectedIds().length === 0}
              onClick={() => void handleImport()}
            >
              <PlusIcon size={14} />
              导入所选模型 ({selectedIds().length})
            </Button>
          </>
        </Show>
      }
    >
      <Show
        when={!loading()}
        fallback={
          <div class="flex items-center justify-center gap-2 py-12 text-xs text-[var(--dial-text-secondary)]">
            <LoaderIcon size={16} class="animate-spin" />
            正在请求上游 /models 接口…
          </div>
        }
      >
        <Show when={error()}>
          <div class="space-y-3">
            <Alert tone="danger">{error()}</Alert>
            <div class="flex justify-end gap-2">
              <Button size="sm" variant="quiet" onClick={() => void runProbe()}>
                <RefreshCwIcon size={13} />
                重试探测
              </Button>
              <Button
                size="sm"
                variant="primary"
                onClick={() => {
                  props.onClose();
                  props.onManualAdd();
                }}
              >
                改为手动添加
              </Button>
            </div>
          </div>
        </Show>

        <Show when={!error() && !supported()}>
          <EmptyState
            icon={<SparklesIcon size={20} />}
            title="上游未提供 /models 列表接口"
            description={unsupportedMsg() || "可直接手动填写你部署的模型 ID 并声明其能力与音色。"}
            actions={
              <Button
                variant="primary"
                onClick={() => {
                  props.onClose();
                  props.onManualAdd();
                }}
              >
                <PlusIcon size={14} />
                手动添加模型
              </Button>
            }
          />
        </Show>

        <Show when={!error() && supported()}>
          <Show
            when={models().length > 0}
            fallback={
              <EmptyState
                icon={<SparklesIcon size={20} />}
                title="上游返回了空的模型列表"
                description="该服务未在 /models 中列出模型，请改为手动添加。"
                actions={
                  <Button
                    variant="primary"
                    onClick={() => {
                      props.onClose();
                      props.onManualAdd();
                    }}
                  >
                    <PlusIcon size={14} />
                    手动添加模型
                  </Button>
                }
              />
            }
          >
            <div class="space-y-3">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <SegmentedControl
                  size="sm"
                  value={viewFilter()}
                  onChange={setViewFilter}
                  options={[
                    { value: "all", label: `全部 (${models().length})` },
                    {
                      value: "suggested",
                      label: `疑似语音 (${models().filter((m) => m.suggested_operation).length})`,
                    },
                  ]}
                />
                <div class="flex items-center gap-2">
                  <SearchInput
                    placeholder="过滤模型 ID…"
                    class="w-48"
                    value={search()}
                    onValueChange={setSearch}
                  />
                  <Button size="sm" variant="ghost" onClick={() => void runProbe()}>
                    <RefreshCwIcon size={13} />
                  </Button>
                </div>
              </div>

              <div class="max-h-[46vh] space-y-1.5 overflow-y-auto pr-0.5">
                <For each={visible()}>
                  {(m) => {
                    const checked = () => Boolean(selected()[m.id]);
                    const op = () => ops()[m.id] || "tts";
                    return (
                      <div class="flex flex-wrap items-center justify-between gap-2 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3 py-2">
                        <div class="flex min-w-0 flex-1 items-center gap-2.5">
                          <Checkbox
                            checked={m.already_added ? true : checked()}
                            disabled={m.already_added}
                            aria-label={`选择模型 ${m.id}`}
                            onCheckedChange={(c) =>
                              setSelected((prev) => ({ ...prev, [m.id]: c }))
                            }
                          />
                          <div class="min-w-0">
                            <div class="flex flex-wrap items-center gap-1.5">
                              <code class="truncate font-mono text-xs font-medium text-[var(--dial-text-root)]">
                                {m.id}
                              </code>
                              <Show when={m.already_added}>
                                <Tag palette="success" size="sm">
                                  已添加
                                </Tag>
                              </Show>
                              <Show when={!m.already_added && !m.suggested_operation}>
                                <Tag palette="warning" size="sm">
                                  请确认类型
                                </Tag>
                              </Show>
                            </div>
                            <Show when={m.owned_by}>
                              <div class="text-[11px] text-[var(--dial-text-tertiary)]">
                                {m.owned_by}
                              </div>
                            </Show>
                          </div>
                        </div>

                        <Show when={!m.already_added}>
                          <Select
                            aria-label={`${m.id} 模型类型`}
                            class="w-32 shrink-0"
                            value={op()}
                            onChange={(e) => {
                              const nextOp = e.currentTarget.value as "tts" | "asr";
                              setOps((prev) => ({ ...prev, [m.id]: nextOp }));
                              setSelected((prev) => ({ ...prev, [m.id]: true }));
                            }}
                          >
                            <option value="tts">TTS 合成</option>
                            <option value="asr">ASR 识别</option>
                          </Select>
                        </Show>
                      </div>
                    );
                  }}
                </For>
              </div>
              <p class="text-[11px] text-[var(--dial-text-tertiary)]">
                导入时将使用「通用 OpenAI 兼容」宽松预设（透传任意音色与私有参数）；导入后可随时点击模型的「编辑能力」细调音频格式、参数与音色。
              </p>
            </div>
          </Show>
        </Show>
      </Show>
    </Dialog>
  );
}
