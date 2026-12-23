import {
  Meter as SdkMeter,
  MeterIndicator,
  MeterLabel,
  MeterTrack,
} from "@ui-sdk/solid/meter";
import { Show } from "solid-js";
import { cn } from "./cn";

export interface MeterProps {
  label: string;
  value: number;
  min?: number;
  max?: number;
  valueLabel?: string;
  low?: number;
  high?: number;
  class?: string;
}

export function Meter(props: MeterProps) {
  const min = () => props.min ?? 0;
  const max = () => props.max ?? 100;
  const ratio = () => {
    const span = max() - min();
    if (span <= 0) return 0;
    return Math.max(0, Math.min(1, (props.value - min()) / span));
  };

  const tone = () => {
    const r = ratio();
    if (r >= (props.high ?? 0.9)) return "danger";
    if (r >= (props.low ?? 0.7)) return "warning";
    return "success";
  };

  const fillColor = () =>
    tone() === "danger"
      ? "bg-[var(--dial-error)]"
      : tone() === "warning"
        ? "bg-[var(--dial-warning)]"
        : "bg-[var(--dial-success)]";

  const textColor = () =>
    tone() === "danger"
      ? "text-[var(--dial-error)]"
      : tone() === "warning"
        ? "text-[var(--dial-warning)]"
        : "text-[var(--dial-text-root)]";

  return (
    <SdkMeter
      value={props.value}
      min={min()}
      max={max()}
      class={cn(
        "flex flex-col gap-2 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3.5 py-3",
        props.class,
      )}
    >
      <div class="flex items-baseline justify-between gap-2 text-[13px]">
        <MeterLabel class="font-medium text-[var(--dial-text-label)]">{props.label}</MeterLabel>
        <span class={cn("font-mono text-xs font-medium tabular-nums", textColor())}>
          <Show when={props.valueLabel} fallback={`${Math.round(ratio() * 100)}%`}>
            {props.valueLabel}
          </Show>
        </span>
      </div>
      <MeterTrack class="h-1.5 w-full overflow-hidden rounded-full bg-[var(--dial-surface-active)]">
        <MeterIndicator
          class={cn("h-full rounded-full transition-[width] duration-300", fillColor())}
          style={{ width: `${ratio() * 100}%` }}
        />
      </MeterTrack>
    </SdkMeter>
  );
}
