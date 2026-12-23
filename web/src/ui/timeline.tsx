import { For, Show } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";

export interface TimelineEntry {
  id: string;
  title: string;
  description?: string;
  timestamp: string;
  tone?: "default" | "accent" | "success" | "warning" | "danger";
  meta?: JSX.Element;
}

const DOT_TONES = {
  default: "bg-[var(--dial-text-tertiary)]",
  accent: "bg-[var(--dial-accent)]",
  success: "bg-[var(--dial-success)]",
  warning: "bg-[var(--dial-warning)]",
  danger: "bg-[var(--dial-error)]",
};

export function Timeline(props: { items: TimelineEntry[]; class?: string }) {
  return (
    <ol class={cn("flex flex-col", props.class)}>
      <For each={props.items}>
        {(item, idx) => {
          const isLast = () => idx() === props.items.length - 1;
          return (
            <li class={cn("grid grid-cols-[20px_minmax(0,1fr)_auto] gap-3", !isLast() && "pb-4")}>
              <div class="flex flex-col items-center">
                <span
                  aria-hidden="true"
                  class={cn("mt-1.5 size-2 shrink-0 rounded-full", DOT_TONES[item.tone ?? "default"])}
                />
                <Show when={!isLast()}>
                  <span class="mt-1.5 w-px flex-1 bg-[var(--dial-border-subtle)]" />
                </Show>
              </div>
              <div class="min-w-0">
                <div class="flex flex-wrap items-center gap-2">
                  <span class="text-[13px] font-semibold text-[var(--dial-text-root)]">
                    {item.title}
                  </span>
                  <Show when={item.meta}>{item.meta}</Show>
                </div>
                <Show when={item.description}>
                  <p class="mt-0.5 text-xs leading-relaxed text-[var(--dial-text-secondary)]">
                    {item.description}
                  </p>
                </Show>
              </div>
              <time class="font-mono text-[11px] tabular-nums text-[var(--dial-text-tertiary)]">
                {item.timestamp}
              </time>
            </li>
          );
        }}
      </For>
    </ol>
  );
}
