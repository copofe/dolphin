import { Show } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";

export interface FormFieldProps {
  label: string;
  htmlFor?: string;
  required?: boolean;
  optional?: boolean;
  hint?: string;
  error?: string;
  children?: JSX.Element;
  class?: string;
}

export function FormField(props: FormFieldProps) {
  return (
    <div class={cn("space-y-1.5", props.class)}>
      <div class="flex items-center justify-between gap-2">
        <label
          for={props.htmlFor}
          class="text-xs font-medium text-[var(--dial-text-label)]"
        >
          {props.label}
          <Show when={props.required}>
            <span class="ml-0.5 text-[var(--dial-error)]">*</span>
          </Show>
        </label>
        <Show when={props.optional}>
          <span class="text-[11px] text-[var(--dial-text-tertiary)]">可选</span>
        </Show>
      </div>
      {props.children}
      <Show when={props.error}>
        <p role="alert" class="text-xs text-[var(--dial-error)]">
          {props.error}
        </p>
      </Show>
      <Show when={!props.error && props.hint}>
        <p class="text-xs text-[var(--dial-text-secondary)]">{props.hint}</p>
      </Show>
    </div>
  );
}

export function FieldGroup(props: { children?: JSX.Element; class?: string }) {
  return <div class={cn("grid grid-cols-1 gap-4 sm:grid-cols-2", props.class)}>{props.children}</div>;
}

export function InlineLabel(props: { children?: JSX.Element; class?: string }) {
  return <span class={cn("inline-label", props.class)}>{props.children}</span>;
}
