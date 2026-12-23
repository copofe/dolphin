import { For, Show, createSignal } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";
import { toast } from "./toast";

export interface DescriptionItem {
  label: string;
  value: JSX.Element;
  copyText?: string;
  mono?: boolean;
}

export function DescriptionList(props: { items: DescriptionItem[]; class?: string }) {
  const [copiedKey, setCopiedKey] = createSignal<string | null>(null);

  async function copy(label: string, text: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedKey(label);
      toast.success(`已复制 ${label}`);
      window.setTimeout(() => setCopiedKey(null), 1500);
    } catch {
      toast.error("复制失败");
    }
  }

  return (
    <dl class={cn("flex flex-col gap-[var(--dial-row-gap)]", props.class)}>
      <For each={props.items}>
        {(item) => (
          <div class="flex min-h-9 items-center justify-between gap-3 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3 py-1.5">
            <dt class="shrink-0 text-[13px] font-medium text-[var(--dial-text-label)]">
              {item.label}
            </dt>
            <dd
              class={cn(
                "flex min-w-0 items-center gap-2 text-right text-xs text-[var(--dial-text-root)]",
                item.mono !== false && "font-mono tabular-nums",
              )}
            >
              <span class="truncate">{item.value}</span>
              <Show when={item.copyText}>
                <button
                  type="button"
                  onClick={() => void copy(item.label, item.copyText!)}
                  class="shrink-0 rounded-[5px] bg-[var(--dial-quiet)] px-2 py-0.5 font-sans text-[11px] font-medium text-[var(--dial-text-label)] hover:bg-[var(--dial-quiet-hover)] hover:text-[var(--dial-text-root)]"
                >
                  {copiedKey() === item.label ? "已复制" : "复制"}
                </button>
              </Show>
            </dd>
          </div>
        )}
      </For>
    </dl>
  );
}
