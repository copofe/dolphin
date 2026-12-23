import { Switch as SdkSwitch, SwitchThumb } from "@ui-sdk/solid/switch";
import { omit } from "solid-js";
import { cn } from "./cn";

export interface SwitchProps {
  checked?: boolean;
  defaultChecked?: boolean;
  onCheckedChange?: (checked: boolean) => void;
  disabled?: boolean;
  id?: string;
  name?: string;
  "aria-label"?: string;
  "aria-labelledby"?: string;
  class?: string;
}

export function Switch(props: SwitchProps) {
  const rest = omit(props, "onCheckedChange", "class");
  return (
    <SdkSwitch
      {...rest}
      onCheckedChange={(next) => props.onCheckedChange?.(next)}
      class={cn("vg-switch", props.class)}
    >
      <SwitchThumb class="vg-switch-thumb" />
    </SdkSwitch>
  );
}

export interface DialSwitchProps extends SwitchProps {
  label: string;
  description?: string;
}

export function DialSwitch(props: DialSwitchProps) {
  const swProps = omit(props, "label", "description", "class");
  return (
    <label
      class={cn(
        "flex min-h-9 cursor-pointer items-center justify-between gap-3 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3 py-1.5 transition-colors hover:bg-[var(--dial-surface-hover)]",
        props.disabled && "pointer-events-none opacity-38",
        props.class,
      )}
    >
      <span class="min-w-0">
        <span class="block text-[13px] font-medium text-[var(--dial-text-primary)]">
          {props.label}
        </span>
        {props.description && (
          <span class="block text-[11px] text-[var(--dial-text-secondary)]">
            {props.description}
          </span>
        )}
      </span>
      <Switch {...swProps} />
    </label>
  );
}
