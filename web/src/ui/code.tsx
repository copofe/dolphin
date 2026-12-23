import { Show, createSignal, onCleanup } from "solid-js";
import { cn } from "./cn";
import { Button } from "./button";
import { CheckIcon, CopyIcon } from "./icon";
import { toast } from "./toast";

let lastCopyAnnouncement = "";

export function CopyButton(props: {
  text: string;
  label?: string;
  size?: "sm" | "md";
  class?: string;
}) {
  const [copied, setCopied] = createSignal(false);
  const [announcement, setAnnouncement] = createSignal("");
  let resetTimer: number | undefined;

  onCleanup(() => {
    if (resetTimer !== undefined) window.clearTimeout(resetTimer);
  });

  function announce(msg: string) {
    const next = msg === lastCopyAnnouncement ? `${msg}\u00A0` : msg;
    lastCopyAnnouncement = next;
    setAnnouncement(next);
  }

  async function onCopy() {
    if (resetTimer !== undefined) window.clearTimeout(resetTimer);
    try {
      await navigator.clipboard.writeText(props.text);
      setCopied(true);
      announce("已复制");
      toast.success("已复制到剪贴板");
      resetTimer = window.setTimeout(() => {
        setCopied(false);
        setAnnouncement("");
      }, 1800);
    } catch {
      setCopied(false);
      announce("复制失败");
      toast.error("复制失败");
      resetTimer = window.setTimeout(() => setAnnouncement(""), 1800);
    }
  }

  return (
    <span class="inline-flex items-center">
      <Button
        variant="quiet"
        size={props.size ?? "sm"}
        onClick={() => void onCopy()}
        class={props.class}
      >
        <Show when={copied()} fallback={<CopyIcon size={13} />}>
          <CheckIcon size={13} />
        </Show>
        {copied() ? "已复制" : (props.label ?? "复制")}
      </Button>
      <span class="sr-only" role="status" aria-live="polite">
        {announcement()}
      </span>
    </span>
  );
}

export function CodeBlock(props: {
  code: string;
  copyText?: string;
  language?: string;
  title?: string;
  class?: string;
}) {
  return (
    <div
      class={cn(
        "code-block overflow-hidden rounded-[var(--dial-radius-panel)] border border-[var(--dial-border)] bg-[var(--dial-bg-elevated)]",
        props.class,
      )}
    >
      <div class="flex items-center justify-between gap-2 border-b border-[var(--dial-border-subtle)] bg-[var(--dial-surface-subtle)] px-3.5 py-2">
        <span class="font-mono text-[11px] uppercase tracking-[0.04em] text-[var(--dial-text-tertiary)]">
          {props.title ?? props.language ?? "code"}
        </span>
        <CopyButton text={props.copyText ?? props.code} />
      </div>
      <pre class="max-h-[420px] overflow-auto p-4 font-mono text-xs leading-relaxed text-[var(--dial-text-primary)]">
        <code>{props.code}</code>
      </pre>
    </div>
  );
}
