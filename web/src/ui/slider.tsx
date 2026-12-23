import {
  Slider as SdkSlider,
  SliderControl,
  SliderIndicator,
  SliderThumb,
  SliderTrack,
} from "@ui-sdk/solid/slider";
import { Show, createSignal } from "solid-js";
import { cn } from "./cn";

export interface DialSliderProps {
  label: string;
  value: number;
  onChange: (value: number) => void;
  min?: number;
  max?: number;
  step?: number;
  unit?: string;
  precision?: number;
  disabled?: boolean;
  class?: string;
}

export function DialSlider(props: DialSliderProps) {
  const min = () => props.min ?? 0;
  const max = () => props.max ?? 100;
  const step = () => props.step ?? 1;
  const precision = () => props.precision ?? (step() < 1 ? String(step()).split(".")[1]?.length ?? 2 : 0);

  const [editing, setEditing] = createSignal(false);
  const [draft, setDraft] = createSignal("");
  let inputEl: HTMLInputElement | undefined;

  const formatted = () => `${props.value.toFixed(precision())}${props.unit ?? ""}`;

  function beginEdit(e: MouseEvent) {
    e.stopPropagation();
    if (props.disabled) return;
    setDraft(props.value.toFixed(precision()));
    setEditing(true);
  }

  function commitEdit(raw?: string) {
    if (!editing()) return;
    const text = raw ?? inputEl?.value ?? draft();
    setEditing(false);
    const parsed = Number.parseFloat(text);
    if (Number.isFinite(parsed)) {
      const clamped = Math.min(max(), Math.max(min(), parsed));
      props.onChange(clamped);
    }
  }

  return (
    <SdkSlider
      value={props.value}
      min={min()}
      max={max()}
      step={step()}
      thumbAlignment="edge"
      disabled={props.disabled}
      onValueChange={(v) => {
        const next = Array.isArray(v) ? v[0] : v;
        if (typeof next === "number" && Number.isFinite(next)) props.onChange(next);
      }}
      class={cn("relative block h-9 w-full select-none", props.class)}
    >
      <SliderControl
        aria-label={props.label}
        class="group block h-9 w-full cursor-ew-resize data-[disabled]:pointer-events-none data-[disabled]:opacity-38"
      >
        <SliderTrack
          class={cn(
            "flex h-full w-full items-center justify-between gap-2 overflow-hidden rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3 pl-2.5",
            "transition-colors group-hover:bg-[var(--dial-surface-hover)] group-data-[dragging]:bg-[var(--dial-surface-hover)]",
            "has-[[data-slot=slider-thumb-input]:focus-visible]:outline-2 has-[[data-slot=slider-thumb-input]:focus-visible]:outline-offset-2 has-[[data-slot=slider-thumb-input]:focus-visible]:outline-ring",
          )}
        >
          <SliderIndicator class="pointer-events-none bg-[var(--dial-accent-bg)] transition-colors group-data-[dragging]:bg-[var(--dial-accent-bg)]" />
          <SliderThumb
            aria-label={props.label}
            class="h-5 w-[3px] rounded-full bg-[var(--dial-accent)]"
          />
          <span class="pointer-events-none relative z-10 min-w-0 truncate text-[13px] font-medium text-[var(--dial-text-label)]">
            {props.label}
          </span>
          <Show
            when={editing()}
            fallback={
              <button
                type="button"
                tabindex={-1}
                onPointerDown={(e) => e.stopPropagation()}
                onClick={beginEdit}
                title="点击直接输入数值"
                class="relative z-10 shrink-0 cursor-text rounded px-1 font-mono text-[13px] font-medium tabular-nums text-[var(--dial-text-label)] transition-colors hover:text-[var(--dial-text-root)] group-data-[dragging]:text-[var(--dial-text-root)]"
              >
                {formatted()}
              </button>
            }
          >
            <input
              ref={(el) => {
                inputEl = el;
                queueMicrotask(() => {
                  el.focus();
                  el.select();
                });
              }}
              type="text"
              inputmode="decimal"
              value={draft()}
              onInput={(e) => setDraft(e.currentTarget.value)}
              onBlur={(e) => commitEdit(e.currentTarget.value)}
              onPointerDown={(e) => e.stopPropagation()}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  commitEdit(e.currentTarget.value);
                } else if (e.key === "Escape") {
                  e.preventDefault();
                  setEditing(false);
                }
              }}
              class="relative z-20 w-16 border-b border-[var(--dial-focus-ring)] bg-transparent text-right font-mono text-[13px] font-medium tabular-nums text-[var(--dial-text-root)] outline-none"
            />
          </Show>
        </SliderTrack>
      </SliderControl>
    </SdkSlider>
  );
}
