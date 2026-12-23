import {
  SegmentedControl as SdkSegmentedControl,
  SegmentedControlIndicator,
  SegmentedControlItem,
} from "@ui-sdk/solid/segmented-control";
import { For, Show } from "solid-js";
import { cn } from "./cn";

export interface SegmentedOption<T extends string = string> {
  value: T;
  label: string;
  disabled?: boolean;
}

export interface SegmentedControlProps<T extends string = string> {
  options: readonly SegmentedOption<T>[];
  value: T;
  onChange: (value: T) => void;
  label?: string;
  fullWidth?: boolean;
  size?: "sm" | "md";
  "aria-label"?: string;
  class?: string;
}

export function SegmentedControl<T extends string = string>(props: SegmentedControlProps<T>) {
  const control = (
    <SdkSegmentedControl
      value={props.value}
      onValueChange={(v) => {
        if (v !== undefined) props.onChange(v as T);
      }}
      aria-label={props["aria-label"] ?? props.label}
      class={cn(
        "relative inline-flex items-center rounded-[var(--dial-radius)] p-[3px]",
        props.label ? "bg-transparent" : "bg-[var(--dial-surface)]",
        props.fullWidth && "grid w-full auto-cols-fr grid-flow-col",
        !props.label && props.class,
      )}
    >
      <SegmentedControlIndicator
        class="pointer-events-none absolute top-[3px] bottom-[3px] left-0 rounded-[6px] bg-[var(--dial-surface-active)] transition-[transform,width] duration-200 ease-out"
        style={{
          width: "var(--segmented-control-indicator-width)",
          transform: "translateX(var(--segmented-control-indicator-left))",
        }}
      />
      <For each={props.options}>
        {(opt) => (
          <SegmentedControlItem
            value={opt.value}
            disabled={opt.disabled}
            class={cn(
              "relative z-10 inline-flex items-center justify-center whitespace-nowrap rounded-[6px] font-medium transition-colors",
              "text-[var(--dial-text-label)] hover:text-[var(--dial-text-primary)] data-[checked]:text-[var(--dial-text-root)]",
              "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:opacity-38",
              props.size === "sm" ? "h-[26px] px-2.5 text-xs" : "h-[30px] px-3 text-[13px]",
            )}
          >
            {opt.label}
          </SegmentedControlItem>
        )}
      </For>
    </SdkSegmentedControl>
  );

  return (
    <Show when={props.label} fallback={control}>
      <div
        class={cn(
          "flex h-9 items-center justify-between gap-3 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] pr-1 pl-3",
          props.class,
        )}
      >
        <span class="shrink-0 text-[13px] font-medium text-[var(--dial-text-label)]">
          {props.label}
        </span>
        {control}
      </div>
    </Show>
  );
}
