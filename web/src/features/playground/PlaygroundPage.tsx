import { useNavigate, useSearchParams } from "@solidjs/router";
import { Show, createEffect, createMemo } from "solid-js";
import { EmptyState, SparklesIcon, buttonVariants } from "../../ui";
import { api, type PlaygroundModel } from "../../lib/api";
import { useQuery } from "../../lib/query";
import { queryKeys } from "../../lib/queryKeys";
import { LoadError, Loading } from "../../components/RequestState";
import { SynthesisPanel } from "./SynthesisPanel";

export default function PlaygroundPage() {
  const models = useQuery({
    queryKey: queryKeys.models,
    queryFn: () => api.playgroundModels(),
  });

  return (
    <Show when={!models.isPending()} fallback={<div class="p-8"><Loading /></div>}>
      <Show
        when={!models.isError() && models.data()}
        fallback={
          <div class="p-8">
            <LoadError message="无法加载可用模型" retry={() => void models.refetch()} />
          </div>
        }
      >
        {(res) => <TTSStudioHost models={res().data} />}
      </Show>
    </Show>
  );
}

function TTSStudioHost(props: { models: PlaygroundModel[] }) {
  const navigate = useNavigate();
  const [params] = useSearchParams();

  const paramModel = () => {
    const raw = params.model;
    return Array.isArray(raw) ? raw[0] : raw;
  };
  const paramVoice = () => {
    const raw = params.voice;
    return Array.isArray(raw) ? raw[0] : raw;
  };
  const paramCustomize = () => {
    const raw = params.customize;
    return Boolean(Array.isArray(raw) ? raw[0] : raw);
  };

  const ttsModels = createMemo(() => props.models.filter((m) => m.type === "tts"));

  // Preserve backward compatibility for legacy deep links (?customize=1 or ?model=<asr_model>)
  createEffect(
    () => [paramCustomize(), paramModel(), props.models] as const,
    ([customize, modelId, list]) => {
      if (customize) {
        const qs = modelId ? `?model=${encodeURIComponent(modelId)}` : "";
        navigate(`/admin/voices/new${qs}`, { replace: true });
        return;
      }
      if (modelId) {
        const found = list.find((m) => m.id === modelId);
        if (found && found.type === "asr") {
          navigate(`/admin/asr?model=${encodeURIComponent(modelId)}`, { replace: true });
        }
      }
    },
  );

  return (
    <Show
      when={ttsModels().length > 0}
      fallback={
        <div class="flex h-full min-h-[420px] items-center justify-center p-8">
          <EmptyState
            icon={<SparklesIcon size={24} />}
            title="还没有已启用的语音合成模型"
            description="接入语音供应商并在详情页开启所需 TTS 模型后，即可在工作台试听与调试。"
            actions={
              <a href="/admin/providers" class={buttonVariants({ variant: "primary" })}>
                前往接入供应商
              </a>
            }
          />
        </div>
      }
    >
      <SynthesisPanel
        ttsModels={ttsModels()}
        initialModelId={paramModel()}
        initialVoiceId={paramVoice()}
      />
    </Show>
  );
}
