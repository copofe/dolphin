import { Checkbox as SdkCheckbox, CheckboxIndicator } from "@ui-sdk/solid/checkbox";
import { Show } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";
import { CheckIcon } from "./icon";

export interface CheckboxProps {
  checked?: boolean;
  defaultChecked?: boolean;
  indeterminate?: boolean;
  onCheckedChange?: (checked: boolean) => void;
  disabled?: boolean;
  id?: string;
  name?: string;
  "aria-label"?: string;
  children?: JSX.Element;
  class?: string;
}

export function Checkbox(props: CheckboxProps) {
  const box = (
    <SdkCheckbox
      id={props.id}
      name={props.name}
      checked={props.indeterminate ? "indeterminate" : props.checked}
      defaultChecked={props.defaultChecked}
      disabled={props.disabled}
      aria-label={props["aria-label"]}
      onCheckedChange={(next) => props.onCheckedChange?.(next === true)}
      class={cn(
        "inline-flex size-[18px] shrink-0 items-center justify-center rounded-[5px] border border-[var(--dial-border-hover)] bg-[var(--dial-quiet)] text-[var(--dial-inverse-fg)] transition-colors",
        "data-[checked]:border-transparent data-[checked]:bg-[var(--dial-inverse)]",
        "data-[indeterminate]:border-transparent data-[indeterminate]:bg-[var(--dial-inverse)]",
        "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
        "data-[disabled]:pointer-events-none data-[disabled]:opacity-38",
        !props.children && props.class,
      )}
    >
      <CheckboxIndicator class="flex items-center justify-center">
        {(state) =>
          state.indeterminate ? (
            <span class="h-[2px] w-2.5 rounded-full bg-current" />
          ) : (
            <CheckIcon size={12} strokeWidth={2.6} />
          )
        }
      </CheckboxIndicator>
    </SdkCheckbox>
  );

  return (
    <Show when={props.children} fallback={box}>
      <label
        class={cn(
          "check-line",
          props.disabled && "pointer-events-none opacity-38",
          props.class,
        )}
      >
        {box}
        <span>{props.children}</span>
      </label>
    </Show>
  );
}
