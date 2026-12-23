import { For, Show, createSignal } from "solid-js";
import { cn } from "./cn";
import { XIcon } from "./icon";
import { Spinner } from "./loading";

export type ToastTone = "info" | "success" | "warning" | "error" | "loading";

export interface ToastItem {
  id: string;
  title: string;
  description?: string;
  tone: ToastTone;
  actionLabel?: string;
  onAction?: () => void;
}

const [toasts, setToasts] = createSignal<ToastItem[]>([]);
let seq = 0;

function push(
  tone: ToastTone,
  title: string,
  opts?: { description?: string; duration?: number; actionLabel?: string; onAction?: () => void },
): string {
  const id = `toast-${++seq}`;
  setToasts((prev) => [
    ...prev.slice(-4),
    {
      id,
      title,
      tone,
      description: opts?.description,
      actionLabel: opts?.actionLabel,
      onAction: opts?.onAction,
    },
  ]);
  const duration = opts?.duration ?? (tone === "loading" ? 0 : 3200);
  if (duration > 0 && typeof window !== "undefined") {
    window.setTimeout(() => dismiss(id), duration);
  }
  return id;
}

function dismiss(id?: string) {
  if (!id) {
    setToasts([]);
    return;
  }
  setToasts((prev) => prev.filter((t) => t.id !== id));
}

export const toast = Object.assign(
  (title: string, opts?: Parameters<typeof push>[2]) => push("info", title, opts),
  {
    success: (title: string, opts?: Parameters<typeof push>[2]) => push("success", title, opts),
    error: (title: string, opts?: Parameters<typeof push>[2]) => push("error", title, opts),
    warning: (title: string, opts?: Parameters<typeof push>[2]) => push("warning", title, opts),
    info: (title: string, opts?: Parameters<typeof push>[2]) => push("info", title, opts),
    loading: (title: string, opts?: Parameters<typeof push>[2]) => push("loading", title, opts),
    dismiss,
  },
);

const DOT_COLOR: Record<ToastTone, string> = {
  info: "bg-[var(--dial-accent)]",
  success: "bg-[var(--dial-success)]",
  warning: "bg-[var(--dial-warning)]",
  error: "bg-[var(--dial-error)]",
  loading: "",
};

export function Toaster() {
  return (
    <div
      aria-live="polite"
      class="pointer-events-none fixed bottom-4 left-1/2 z-[60] flex w-[min(360px,calc(100vw-32px))] -translate-x-1/2 flex-col gap-2"
    >
      <For each={toasts()}>
        {(item) => (
          <div class="pointer-events-auto flex items-center justify-between gap-3 rounded-[var(--dial-radius-panel)] border border-[var(--dial-border-hover)] bg-[var(--dial-bg-dropdown)] px-3.5 py-3 shadow-md backdrop-blur-xl">
            <div class="flex min-w-0 items-center gap-2.5">
              <Show
                when={item.tone === "loading"}
                fallback={<span class={cn("size-2 shrink-0 rounded-full", DOT_COLOR[item.tone])} />}
              >
                <Spinner size={15} accent />
              </Show>
              <div class="min-w-0">
                <div class="truncate text-[13px] font-semibold text-[var(--dial-text-root)]">
                  {item.title}
                </div>
                <Show when={item.description}>
                  <div class="truncate text-xs text-[var(--dial-text-secondary)]">
                    {item.description}
                  </div>
                </Show>
              </div>
            </div>
            <div class="flex shrink-0 items-center gap-1.5">
              <Show when={item.actionLabel && item.onAction}>
                <button
                  type="button"
                  onClick={() => {
                    item.onAction?.();
                    dismiss(item.id);
                  }}
                  class="rounded-[6px] bg-[var(--dial-quiet)] px-2 py-1 text-xs font-medium text-[var(--dial-text-primary)] hover:bg-[var(--dial-quiet-hover)]"
                >
                  {item.actionLabel}
                </button>
              </Show>
              <button
                type="button"
                aria-label="关闭通知"
                onClick={() => dismiss(item.id)}
                class="inline-flex size-6 items-center justify-center rounded-[6px] text-[var(--dial-text-tertiary)] hover:bg-[var(--dial-surface)] hover:text-[var(--dial-text-root)]"
              >
                <XIcon size={13} />
              </button>
            </div>
          </div>
        )}
      </For>
    </div>
  );
}
