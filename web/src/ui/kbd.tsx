import { For } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";

export interface KbdProps {
  children: JSX.Element;
  size?: "sm" | "md";
  class?: string;
}

export function Kbd(props: KbdProps) {
  return (
    <kbd
      class={cn(
        "inline-flex items-center justify-center whitespace-nowrap font-mono font-medium leading-none select-none",
        "border border-[var(--dial-border)] bg-[var(--dial-quiet)] text-[var(--dial-text-label)]",
        "shadow-[inset_0_-1px_0_var(--dial-border-subtle)]",
        props.size === "sm"
          ? "h-[18px] min-w-[18px] rounded-[4px] px-1 text-[10px]"
          : "h-[22px] min-w-[22px] rounded-[5px] px-1.5 text-[11px]",
        props.class,
      )}
    >
      {props.children}
    </kbd>
  );
}

export function Shortcut(props: { keys: string[]; size?: "sm" | "md"; class?: string }) {
  return (
    <span class={cn("inline-flex items-center gap-1", props.class)}>
      <For each={props.keys}>{(k) => <Kbd size={props.size}>{k}</Kbd>}</For>
    </span>
  );
}
