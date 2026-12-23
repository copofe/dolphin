import { Show, omit } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";

export interface ChipProps extends JSX.ButtonHTMLAttributes<HTMLButtonElement> {
  selected?: boolean;
  dot?: boolean;
  icon?: JSX.Element;
}

export function Chip(props: ChipProps) {
  const rest = omit(props, "selected", "dot", "icon", "class", "children", "type");
  return (
    <button
      type={props.type ?? "button"}
      aria-pressed={props.selected ? "true" : "false"}
      data-selected={props.selected ? "" : undefined}
      class={cn(
        "dial-press inline-flex h-9 items-center gap-2 whitespace-nowrap rounded-[var(--dial-radius)] border px-3 text-[13px] font-medium select-none",
        "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
        "disabled:pointer-events-none disabled:opacity-38",
        props.selected
          ? "border-[var(--dial-border-hover)] bg-[var(--dial-quiet-hover)] text-[var(--dial-text-root)]"
          : "border-transparent bg-[var(--dial-surface)] text-[var(--dial-text-label)] hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-primary)]",
        props.class,
      )}
      {...rest}
    >
      <Show when={props.dot}>
        <span
          aria-hidden="true"
          class={cn(
            "size-1.5 shrink-0 rounded-full",
            props.selected ? "bg-[var(--dial-text-root)]" : "bg-[var(--dial-text-tertiary)]",
          )}
        />
      </Show>
      <Show when={props.icon}>{props.icon}</Show>
      {props.children}
    </button>
  );
}

export function ChipGroup(props: {
  children?: JSX.Element;
  class?: string;
  "aria-label"?: string;
}) {
  return (
    <div
      role="group"
      aria-label={props["aria-label"]}
      class={cn("flex flex-wrap items-center gap-2", props.class)}
    >
      {props.children}
    </div>
  );
}
