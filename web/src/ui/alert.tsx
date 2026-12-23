import { Show } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";

export type AlertTone = "info" | "success" | "warning" | "danger";

export interface AlertProps {
  tone?: AlertTone;
  title?: string;
  description?: string;
  children?: JSX.Element;
  action?: JSX.Element;
  class?: string;
}

const TONE_STYLES: Record<AlertTone, { box: string; dot: string }> = {
  info: {
    box: "border-[var(--dial-info-border)] bg-[var(--dial-accent-bg)]",
    dot: "bg-[var(--dial-accent)]",
  },
  success: {
    box: "border-[var(--dial-success-border)] bg-[var(--dial-success-bg)]",
    dot: "bg-[var(--dial-success)]",
  },
  warning: {
    box: "border-[var(--dial-warning-border)] bg-[var(--dial-warning-bg)]",
    dot: "bg-[var(--dial-warning)]",
  },
  danger: {
    box: "border-[var(--dial-error-border)] bg-[var(--dial-error-bg)]",
    dot: "bg-[var(--dial-error)]",
  },
};

export function Alert(props: AlertProps) {
  const styles = () => TONE_STYLES[props.tone ?? "info"];
  return (
    <div
      role="alert"
      class={cn(
        "flex items-start justify-between gap-3 rounded-[var(--dial-radius-card-sm)] border px-3.5 py-3 text-[13px]",
        styles().box,
        props.class,
      )}
    >
      <div class="flex min-w-0 items-start gap-2.5">
        <span aria-hidden="true" class={cn("mt-1.5 size-2 shrink-0 rounded-full", styles().dot)} />
        <div class="min-w-0 space-y-0.5">
          <Show when={props.title}>
            <div class="font-semibold text-[var(--dial-text-root)]">{props.title}</div>
          </Show>
          <Show when={props.description}>
            <div class="text-xs leading-relaxed text-[var(--dial-text-label)]">
              {props.description}
            </div>
          </Show>
          <Show when={props.children}>
            <div class="leading-relaxed text-[var(--dial-text-primary)]">{props.children}</div>
          </Show>
        </div>
      </div>
      <Show when={props.action}>
        <div class="shrink-0">{props.action}</div>
      </Show>
    </div>
  );
}
