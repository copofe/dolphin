import { Show, createSignal } from "solid-js";
import { Button, MicIcon, MicOffIcon, TrashIcon, UploadIcon, toast } from "../../ui";
import { useSampleRecorder } from "../../lib/audio/useSampleRecorder";
import {
  DEFAULT_MAX_CLONE_BYTES,
  voiceCloneAccept,
  voiceCloneFormatHint,
} from "../../lib/voiceCapabilities";
import { InlineAudioPlayer } from "./InlineAudioPlayer";

export interface AudioSampleInputProps {
  file: File | null;
  onChange: (file: File | null) => void;
  acceptFormats?: string[];
  maxBytes?: number;
  hint?: string;
}

export function fileToDataURL(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result || ""));
    reader.onerror = () => reject(new Error("读取音频文件失败"));
    reader.readAsDataURL(file);
  });
}

export function AudioSampleInput(props: AudioSampleInputProps) {
  const recorder = useSampleRecorder({ sampleRate: 24000, fileNamePrefix: "mic-sample" });
  const [dragging, setDragging] = createSignal(false);
  let fileInputRef: HTMLInputElement | undefined;

  const capsProxy = () => ({
    clone_formats: props.acceptFormats,
    max_clone_bytes: props.maxBytes || DEFAULT_MAX_CLONE_BYTES,
  });

  function selectFile(f: File | null | undefined) {
    if (!f) return;
    const maxBytes = props.maxBytes || DEFAULT_MAX_CLONE_BYTES;
    if (f.size > maxBytes) {
      const mb = (maxBytes / (1024 * 1024)).toFixed(1);
      toast.error(`参考音频超过上限 (${mb} MB)`);
      return;
    }
    props.onChange(f);
  }

  async function toggleMic() {
    if (recorder.recording()) {
      const elapsed = recorder.seconds();
      const recFile = recorder.stop();
      if (recFile) {
        props.onChange(recFile);
        toast.success(`已录制 ${elapsed} 秒 WAV 样本`);
      }
      return;
    }

    try {
      await recorder.start();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "无法访问麦克风，请检查浏览器权限");
    }
  }

  return (
    <div class="space-y-2.5">
      <input
        ref={fileInputRef}
        type="file"
        accept={voiceCloneAccept(capsProxy())}
        class="hidden"
        onChange={(e) => {
          selectFile(e.currentTarget.files?.[0]);
          e.currentTarget.value = "";
        }}
      />

      <div
        class={`flex flex-wrap items-center justify-between gap-2 rounded-[var(--dial-radius-card-sm)] border border-dashed px-3.5 py-3 transition-colors ${
          dragging()
            ? "border-[var(--dial-accent)] bg-[var(--dial-accent-soft)]"
            : "border-[var(--dial-border)] bg-[var(--dial-surface-subtle)]"
        }`}
        onDragOver={(e) => {
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={(e) => {
          e.preventDefault();
          setDragging(false);
          selectFile(e.dataTransfer?.files?.[0]);
        }}
      >
        <div class="min-w-0 flex-1 space-y-0.5">
          <div class="truncate text-xs font-medium text-[var(--dial-text-root)]">
            <Show
              when={recorder.recording()}
              fallback={
                props.file
                  ? `${props.file.name} (${(props.file.size / 1024).toFixed(1)} KB)`
                  : "拖入参考音频文件，或点击上传 / 现场录音"
              }
            >
              正在录音... {recorder.seconds()}s（建议清晰朗读 10~20 秒）
            </Show>
          </div>
          <div class="text-[11px] text-[var(--dial-text-tertiary)]">
            {props.hint || voiceCloneFormatHint(capsProxy(), ["WAV", "MP3", "M4A"])}
          </div>
        </div>

        <div class="flex items-center gap-1.5">
          <Button
            size="sm"
            variant="quiet"
            disabled={recorder.recording()}
            onClick={() => fileInputRef?.click()}
          >
            <UploadIcon size={13} />
            上传音频
          </Button>
          <Button
            size="sm"
            variant={recorder.recording() ? "danger" : "quiet"}
            onClick={() => void toggleMic()}
          >
            <Show when={recorder.recording()} fallback={<MicIcon size={13} />}>
              <MicOffIcon size={13} />
            </Show>
            {recorder.recording() ? "停止录音" : "麦克风录制"}
          </Button>
          <Show when={props.file && !recorder.recording()}>
            <Button
              size="icon-sm"
              variant="ghost"
              title="清除音频"
              aria-label="清除音频"
              onClick={() => props.onChange(null)}
            >
              <TrashIcon size={13} class="text-[var(--dial-error)]" />
            </Button>
          </Show>
        </div>
      </div>

      <Show when={props.file}>
        {(f) => (
          <InlineAudioPlayer
            blob={f()}
            format={f().name.split(".").pop()?.toLowerCase() || "wav"}
            downloadName={f().name}
            meta={`${f().name} · ${(f().size / 1024).toFixed(1)} KB`}
          />
        )}
      </Show>
    </div>
  );
}
