import {
  Collapsible,
  CollapsiblePanel,
  CollapsibleTrigger,
} from "@ui-sdk/solid/collapsible";
import { Show } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";
import { ChevronDownIcon } from "./icon";

export interface DialFolderProps {
  title: string;
  badge?: JSX.Element;
  defaultOpen?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  children?: JSX.Element;
  class?: string;
}

export function DialFolder(props: DialFolderProps) {
  return (
    <Collapsible
      defaultOpen={props.defaultOpen}
      open={props.open}
      onOpenChange={(next) => props.onOpenChange?.(next)}
      class={cn("border-t border-[var(--dial-border-subtle)] first:border-t-0", props.class)}
    >
      <CollapsibleTrigger class="group flex h-9 w-full items-center justify-between gap-2 text-left text-[13px] font-semibold text-[var(--dial-text-label)] transition-colors hover:text-[var(--dial-text-root)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring">
        <span class="flex min-w-0 items-center gap-2 truncate">
          <span class="truncate">{props.title}</span>
          <Show when={props.badge}>{props.badge}</Show>
        </span>
        <ChevronDownIcon
          size={14}
          class="text-[var(--dial-text-tertiary)] transition-transform duration-150 group-data-[closed]:-rotate-90"
        />
      </CollapsibleTrigger>
      <CollapsiblePanel class="flex flex-col gap-[var(--dial-row-gap)] pb-2.5 data-[closed]:hidden">
        {props.children}
      </CollapsiblePanel>
    </Collapsible>
  );
}
