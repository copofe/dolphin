import {
  Radio as SdkRadio,
  RadioGroup as SdkRadioGroup,
  RadioIndicator,
} from "@ui-sdk/solid/radio";
import { For, Show } from "solid-js";
import { cn } from "./cn";

export interface RadioOption<T extends string = string> {
  value: T;
  label: string;
  description?: string;
  disabled?: boolean;
}

export interface RadioGroupProps<T extends string = string> {
  options: readonly RadioOption<T>[];
  value: T;
  onChange: (value: T) => void;
  variant?: "inline" | "card";
  name?: string;
  "aria-label"?: string;
  class?: string;
}

export function RadioGroup<T extends string = string>(props: RadioGroupProps<T>) {
  return (
    <SdkRadioGroup
      value={props.value}
      name={props.name}
      aria-label={props["aria-label"]}
      onValueChange={(v) => {
        if (v !== undefined) props.onChange(v as T);
      }}
      class={cn(
        props.variant === "card"
          ? "grid grid-cols-1 gap-2.5 sm:grid-cols-3"
          : "flex flex-wrap items-center gap-4",
        props.class,
      )}
    >
      <For each={props.options}>
        {(opt) => (
          <Show
            when={props.variant === "card"}
            fallback={
              <label
                class={cn(
                  "inline-flex cursor-pointer items-center gap-2 text-[13px] font-medium text-[var(--dial-text-primary)]",
                  opt.disabled && "pointer-events-none opacity-38",
                )}
              >
                <SdkRadio
                  value={opt.value}
                  disabled={opt.disabled}
                  class="inline-flex size-[18px] shrink-0 items-center justify-center rounded-full border border-[var(--dial-border-hover)] bg-[var(--dial-quiet)] transition-colors data-[checked]:border-transparent data-[checked]:bg-[var(--dial-inverse)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                >
                  <RadioIndicator class="size-1.5 rounded-full bg-[var(--dial-inverse-fg)]" />
                </SdkRadio>
                <span>{opt.label}</span>
              </label>
            }
          >
            <label
              class={cn(
                "flex cursor-pointer flex-col gap-1.5 rounded-[var(--dial-radius-card-sm)] border p-3.5 transition-colors",
                props.value === opt.value
                  ? "border-[var(--dial-border-hover)] bg-[var(--dial-quiet-hover)]"
                  : "border-transparent bg-[var(--dial-surface)] hover:bg-[var(--dial-surface-hover)]",
                opt.disabled && "pointer-events-none opacity-38",
              )}
            >
              <span class="flex items-center gap-2.5 text-[13px] font-semibold text-[var(--dial-text-root)]">
                <SdkRadio
                  value={opt.value}
                  disabled={opt.disabled}
                  class="inline-flex size-[18px] shrink-0 items-center justify-center rounded-full border border-[var(--dial-border-hover)] bg-[var(--dial-quiet)] transition-colors data-[checked]:border-transparent data-[checked]:bg-[var(--dial-inverse)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
                >
                  <RadioIndicator class="size-1.5 rounded-full bg-[var(--dial-inverse-fg)]" />
                </SdkRadio>
                {opt.label}
              </span>
              <Show when={opt.description}>
                <span class="pl-[26px] text-xs leading-relaxed text-[var(--dial-text-secondary)]">
                  {opt.description}
                </span>
              </Show>
            </label>
          </Show>
        )}
      </For>
    </SdkRadioGroup>
  );
}
