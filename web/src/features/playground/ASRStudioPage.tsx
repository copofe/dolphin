import { useSearchParams } from "@solidjs/router";
import { Show, createMemo } from "solid-js";
import { EmptyState, MicIcon, buttonVariants } from "../../ui";
import { api } from "../../lib/api";
import { useQuery } from "../../lib/query";
import { queryKeys } from "../../lib/queryKeys";
import { LoadError, Loading } from "../../components/RequestState";
import { RecognitionPanel } from "./RecognitionPanel";

export default function ASRStudioPage() {
  const [params] = useSearchParams();
  const paramModel = () => {
    const raw = params.model;
    return Array.isArray(raw) ? raw[0] : raw;
  };

  const models = useQuery({
    queryKey: queryKeys.models,
    queryFn: () => api.playgroundModels(),
  });

  const asrModels = createMemo(() => (models.data()?.data || []).filter((m) => m.type === "asr"));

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
        <Show
          when={asrModels().length > 0}
          fallback={
            <div class="flex h-full min-h-[420px] items-center justify-center p-8">
              <EmptyState
                icon={<MicIcon size={24} />}
                title="还没有已启用的语音识别模型"
                description="接入语音供应商并在详情页开启至少一个 ASR 模型后，即可在此进行文件转写与实时听写。"
                actions={
                  <a href="/admin/providers" class={buttonVariants({ variant: "primary" })}>
                    前往接入供应商
                  </a>
                }
              />
            </div>
          }
        >
          <RecognitionPanel asrModels={asrModels()} initialModelId={paramModel()} />
        </Show>
      </Show>
    </Show>
  );
}
