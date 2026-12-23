import { Show } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";

export interface EmptyStateProps {
  icon?: JSX.Element;
  title: string;
  description?: string;
  actions?: JSX.Element;
  class?: string;
}

export function EmptyState(props: EmptyStateProps) {
  return (
    <div
      class={cn(
        "flex flex-col items-center justify-center gap-3 rounded-[var(--dial-radius-panel)] border border-[var(--dial-border-subtle)] bg-[var(--dial-bg-elevated)] px-6 py-10 text-center",
        props.class,
      )}
    >
      <Show when={props.icon}>
        <div class="flex size-12 items-center justify-center rounded-[var(--dial-radius-panel)] border border-[var(--dial-border)] bg-[var(--dial-surface)] text-[var(--dial-text-label)]">
          {props.icon}
        </div>
      </Show>
      <div class="space-y-1">
        <div class="text-[15px] font-semibold text-[var(--dial-text-root)]">{props.title}</div>
        <Show when={props.description}>
          <p class="mx-auto max-w-sm text-xs leading-relaxed text-[var(--dial-text-secondary)]">
            {props.description}
          </p>
        </Show>
      </div>
      <Show when={props.actions}>
        <div class="mt-1 flex flex-wrap items-center justify-center gap-2">{props.actions}</div>
      </Show>
    </div>
  );
}
