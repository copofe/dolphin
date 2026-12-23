import {
  PasswordInput,
  PasswordInputControl,
  PasswordInputToggle,
} from "@ui-sdk/solid/password-input";
import { Show, children, createEffect, omit } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";
import { ChevronDownIcon, EyeIcon, EyeOffIcon, SearchIcon, XIcon } from "./icon";
import { Kbd } from "./kbd";

const baseFieldClass = [
  "w-full rounded-[var(--dial-radius)] border border-transparent bg-[var(--dial-surface)] px-3",
  "text-[13px] font-medium text-[var(--dial-text-primary)] placeholder:font-normal placeholder:text-[var(--dial-text-tertiary)]",
  "transition-colors hover:bg-[var(--dial-surface-hover)]",
  "focus:bg-[var(--dial-surface-hover)] focus:outline-2 focus:outline-offset-2 focus:outline-ring",
  "disabled:pointer-events-none disabled:opacity-38",
].join(" ");

export interface InputProps extends JSX.InputHTMLAttributes<HTMLInputElement> {
  invalid?: boolean;
  mono?: boolean;
}

export function Input(props: InputProps) {
  const rest = omit(props, "invalid", "mono", "class", "aria-invalid");
  return (
    <input
      aria-invalid={props["aria-invalid"] ?? (props.invalid ? "true" : undefined)}
      class={cn(
        baseFieldClass,
        "h-9",
        props.mono && "font-mono tabular-nums",
        props.invalid &&
          "border-[var(--dial-error)] bg-[var(--dial-error-bg)] hover:bg-[var(--dial-error-bg)] focus:bg-[var(--dial-error-bg)] focus:outline-[var(--dial-error)]",
        props.class,
      )}
      {...rest}
    />
  );
}

export interface SearchInputProps extends Omit<InputProps, "type" | "onInput"> {
  value: string;
  onValueChange: (value: string) => void;
  clearLabel?: string;
  shortcut?: string;
}

export function SearchInput(props: SearchInputProps) {
  const rest = omit(props, "value", "onValueChange", "clearLabel", "shortcut", "class", "ref");
  let inputRef: HTMLInputElement | undefined;

  return (
    <div
      class={cn(
        "relative flex h-9 items-center gap-2 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3 transition-colors",
        "hover:bg-[var(--dial-surface-hover)] focus-within:bg-[var(--dial-surface-hover)] focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-ring",
        props.class,
      )}
    >
      <SearchIcon size={14} class="text-[var(--dial-text-tertiary)]" />
      <input
        ref={(el) => {
          inputRef = el;
          if (typeof props.ref === "function") props.ref(el);
        }}
        type="search"
        value={props.value}
        onInput={(e) => props.onValueChange(e.currentTarget.value)}
        class="h-full min-w-0 flex-1 bg-transparent text-[13px] font-medium text-[var(--dial-text-primary)] placeholder:font-normal placeholder:text-[var(--dial-text-tertiary)] outline-none [&::-webkit-search-cancel-button]:hidden"
        {...rest}
      />
      <Show when={props.value.length > 0}>
        <button
          type="button"
          aria-label={props.clearLabel ?? "清空搜索"}
          onClick={() => {
            props.onValueChange("");
            inputRef?.focus();
          }}
          class="inline-flex size-5 items-center justify-center rounded-[5px] text-[var(--dial-text-tertiary)] hover:bg-[var(--dial-quiet)] hover:text-[var(--dial-text-root)]"
        >
          <XIcon size={12} />
        </button>
      </Show>
      <Show when={props.shortcut && props.value.length === 0}>
        <Kbd size="sm">{props.shortcut}</Kbd>
      </Show>
    </div>
  );
}

export interface SecretInputProps {
  id?: string;
  name?: string;
  value: string;
  onValueChange: (value: string) => void;
  placeholder?: string;
  required?: boolean;
  disabled?: boolean;
  invalid?: boolean;
  autoComplete?: string;
  toggleLabel?: string;
  enterkeyhint?: JSX.InputHTMLAttributes<HTMLInputElement>["enterkeyhint"];
  "aria-invalid"?: "true" | "false";
  "aria-describedby"?: string;
  class?: string;
}

export function SecretInput(props: SecretInputProps) {
  return (
    <PasswordInput
      name={props.name}
      value={props.value}
      onValueChange={(v) => props.onValueChange(v)}
      required={props.required}
      disabled={props.disabled}
      autoComplete={props.autoComplete}
      class={cn(
        "flex h-9 items-center rounded-[var(--dial-radius)] border border-transparent bg-[var(--dial-surface)] transition-colors",
        "hover:bg-[var(--dial-surface-hover)] focus-within:bg-[var(--dial-surface-hover)] focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-ring",
        props.invalid &&
          "border-[var(--dial-error)] bg-[var(--dial-error-bg)] hover:bg-[var(--dial-error-bg)] focus-within:bg-[var(--dial-error-bg)] focus-within:outline-[var(--dial-error)]",
        props.class,
      )}
    >
      <PasswordInputControl
        id={props.id}
        placeholder={props.placeholder}
        enterkeyhint={props.enterkeyhint}
        aria-invalid={props["aria-invalid"] ?? (props.invalid ? "true" : undefined)}
        aria-describedby={props["aria-describedby"]}
        class="h-full min-w-0 flex-1 bg-transparent px-3 font-mono text-[13px] text-[var(--dial-text-primary)] placeholder:font-sans placeholder:text-[var(--dial-text-tertiary)] outline-none"
      />
      <PasswordInputToggle
        aria-label={props.toggleLabel ?? "切换密码可见性"}
        class="grid size-9 shrink-0 place-items-center text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-root)]"
      >
        {(state) => (state.visible ? <EyeOffIcon size={15} /> : <EyeIcon size={15} />)}
      </PasswordInputToggle>
    </PasswordInput>
  );
}

export interface NumberInputProps {
  id?: string;
  value: number | string;
  onChange: (value: string) => void;
  min?: number;
  max?: number;
  step?: number;
  unit?: string;
  placeholder?: string;
  disabled?: boolean;
  "aria-label"?: string;
  class?: string;
}

export function NumberInput(props: NumberInputProps) {
  const step = () => props.step ?? 1;

  function bump(delta: number) {
    const cur = Number.parseFloat(String(props.value || "0"));
    const base = Number.isFinite(cur) ? cur : 0;
    let next = base + delta;
    if (props.min !== undefined) next = Math.max(props.min, next);
    if (props.max !== undefined) next = Math.min(props.max, next);
    props.onChange(String(next));
  }

  return (
    <div
      class={cn(
        "flex h-9 items-center justify-between gap-1 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] pr-1 pl-3 transition-colors",
        "hover:bg-[var(--dial-surface-hover)] focus-within:bg-[var(--dial-surface-hover)] focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-ring",
        props.class,
      )}
    >
      <input
        id={props.id}
        type="number"
        inputmode="numeric"
        min={props.min}
        max={props.max}
        step={step()}
        disabled={props.disabled}
        placeholder={props.placeholder}
        aria-label={props["aria-label"]}
        value={props.value}
        onInput={(e) => props.onChange(e.currentTarget.value)}
        class="h-full min-w-0 flex-1 bg-transparent font-mono text-[13px] font-medium tabular-nums text-[var(--dial-text-root)] placeholder:font-sans placeholder:font-normal placeholder:text-[var(--dial-text-tertiary)] outline-none [appearance:textfield] [&::-webkit-inner-spin-button]:appearance-none [&::-webkit-outer-spin-button]:appearance-none"
      />
      <Show when={props.unit}>
        <span class="pr-1 font-mono text-[11px] text-[var(--dial-text-tertiary)]">
          {props.unit}
        </span>
      </Show>
      <div class="flex items-center gap-[3px]">
        <button
          type="button"
          tabindex={-1}
          disabled={props.disabled}
          aria-label="减少"
          onClick={() => bump(-step())}
          class="dial-press-icon flex size-7 items-center justify-center rounded-[6px] bg-[var(--dial-quiet)] text-sm font-medium text-[var(--dial-text-primary)] hover:bg-[var(--dial-quiet-hover)]"
        >
          −
        </button>
        <button
          type="button"
          tabindex={-1}
          disabled={props.disabled}
          aria-label="增加"
          onClick={() => bump(step())}
          class="dial-press-icon flex size-7 items-center justify-center rounded-[6px] bg-[var(--dial-quiet)] text-sm font-medium text-[var(--dial-text-primary)] hover:bg-[var(--dial-quiet-hover)]"
        >
          +
        </button>
      </div>
    </div>
  );
}

export interface TextareaProps extends JSX.TextareaHTMLAttributes<HTMLTextAreaElement> {
  invalid?: boolean;
}

export function Textarea(props: TextareaProps) {
  const rest = omit(props, "invalid", "class");
  return (
    <textarea
      aria-invalid={props.invalid ? "true" : undefined}
      class={cn(
        baseFieldClass,
        "min-h-[88px] resize-y py-2.5 leading-relaxed",
        props.invalid &&
          "border-[var(--dial-error)] bg-[var(--dial-error-bg)] hover:bg-[var(--dial-error-bg)] focus:bg-[var(--dial-error-bg)] focus:outline-[var(--dial-error)]",
        props.class,
      )}
      {...rest}
    />
  );
}

export interface SelectProps extends JSX.SelectHTMLAttributes<HTMLSelectElement> {
  invalid?: boolean;
  size?: "default" | "sm";
  wrapperClass?: string;
}

export function Select(props: SelectProps) {
  const rest = omit(props, "invalid", "size", "wrapperClass", "class", "children", "ref");
  const resolvedChildren = children(() => props.children);
  let selectEl: HTMLSelectElement | undefined;

  // Keep native DOM .value aligned even when dynamic <option> children hydrate asynchronously.
  createEffect(
    () => [props.value, resolvedChildren()] as const,
    ([val]) => {
      if (!selectEl || val === undefined) return;
      const target = String(val);
      const sync = () => {
        if (selectEl && selectEl.value !== target) {
          selectEl.value = target;
        }
      };
      sync();
      queueMicrotask(sync);
    },
  );

  const isSm = () => props.size === "sm";

  return (
    <div
      class={cn(
        "relative flex items-center",
        isSm() ? "inline-flex" : "w-full",
        props.wrapperClass,
      )}
    >
      <select
        ref={(el) => {
          selectEl = el;
          if (typeof props.ref === "function") props.ref(el);
        }}
        aria-invalid={props.invalid ? "true" : undefined}
        class={cn(
          baseFieldClass,
          isSm()
            ? "h-7 w-auto cursor-pointer appearance-none pr-7 pl-2.5 text-xs"
            : "h-9 cursor-pointer appearance-none pr-8",
          props.invalid &&
            "border-[var(--dial-error)] bg-[var(--dial-error-bg)] hover:bg-[var(--dial-error-bg)] focus:bg-[var(--dial-error-bg)] focus:outline-[var(--dial-error)]",
          props.class,
        )}
        {...rest}
      >
        {resolvedChildren()}
      </select>
      <ChevronDownIcon
        size={14}
        class={cn(
          "pointer-events-none absolute text-[var(--dial-text-tertiary)]",
          isSm() ? "right-2" : "right-2.5",
        )}
      />
    </div>
  );
}
