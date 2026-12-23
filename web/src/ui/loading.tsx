import { For, Show } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";

export function Spinner(props: { size?: number; accent?: boolean; class?: string }) {
  const sz = () => props.size ?? 18;
  return (
    <svg
      width={sz()}
      height={sz()}
      viewBox="0 0 24 24"
      fill="none"
      aria-hidden="true"
      class={cn("animate-spin shrink-0", props.class)}
    >
      <circle
        cx="12"
        cy="12"
        r="9"
        stroke="currentColor"
        stroke-opacity="0.18"
        stroke-width="2.2"
      />
      <path
        d="M12 3a9 9 0 0 1 9 9"
        stroke={props.accent ? "var(--dial-accent)" : "currentColor"}
        stroke-width="2.2"
        stroke-linecap="round"
      />
    </svg>
  );
}

const TICKS = [0, 45, 90, 135, 180, 225, 270, 315];

export function StepLoader(props: { size?: number; class?: string }) {
  const sz = () => props.size ?? 20;
  return (
    <svg
      width={sz()}
      height={sz()}
      viewBox="0 0 24 24"
      aria-hidden="true"
      class={cn("animate-spin shrink-0", props.class)}
      style={{ "animation-duration": "1.1s" }}
    >
      <For each={TICKS}>
        {(deg, idx) => (
          <line
            x1="12"
            y1="3"
            x2="12"
            y2="6.5"
            stroke="currentColor"
            stroke-width="2"
            stroke-linecap="round"
            opacity={(0.18 + idx() * 0.115).toFixed(2)}
            transform={`rotate(${deg} 12 12)`}
          />
        )}
      </For>
    </svg>
  );
}

export function AudioPulse(props: { active?: boolean; class?: string }) {
  const bars = [10, 18, 13, 20, 11];
  return (
    <span aria-hidden="true" class={cn("inline-flex h-5 items-center gap-[3px]", props.class)}>
      <For each={bars}>
        {(h, idx) => (
          <span
            class="w-[3px] rounded-full bg-[var(--dial-accent)]"
            style={{
              height: `${h}px`,
              animation: props.active === false ? undefined : `dial-audio-bar 0.9s ease-in-out ${idx() * 0.12}s infinite`,
            }}
          />
        )}
      </For>
    </span>
  );
}

export function ProgressRing(props: {
  value: number;
  size?: number;
  strokeWidth?: number;
  showLabel?: boolean;
  class?: string;
}) {
  const sz = () => props.size ?? 36;
  const sw = () => props.strokeWidth ?? 3;
  const r = () => (sz() - sw() * 2) / 2;
  const circ = () => 2 * Math.PI * r();
  const pct = () => Math.max(0, Math.min(100, props.value));

  return (
    <svg width={sz()} height={sz()} viewBox={`0 0 ${sz()} ${sz()}`} class={cn("shrink-0", props.class)}>
      <circle
        cx={sz() / 2}
        cy={sz() / 2}
        r={r()}
        fill="none"
        stroke="var(--dial-surface-active)"
        stroke-width={sw()}
      />
      <circle
        cx={sz() / 2}
        cy={sz() / 2}
        r={r()}
        fill="none"
        stroke="var(--dial-accent)"
        stroke-width={sw()}
        stroke-linecap="round"
        stroke-dasharray={String(circ())}
        stroke-dashoffset={String(circ() * (1 - pct() / 100))}
        transform={`rotate(-90 ${sz() / 2} ${sz() / 2})`}
        class="transition-[stroke-dashoffset] duration-300"
      />
      <Show when={props.showLabel}>
        <text
          x={sz() / 2}
          y={sz() / 2 + 3.5}
          text-anchor="middle"
          fill="var(--dial-text-root)"
          font-size="9"
          class="font-mono font-semibold"
        >
          {Math.round(pct())}%
        </text>
      </Show>
    </svg>
  );
}

export function InlineProgress(props: {
  label: string;
  value: number;
  meta?: string;
  accent?: boolean;
  class?: string;
}) {
  const pct = () => Math.max(0, Math.min(100, props.value));
  return (
    <div
      role="progressbar"
      aria-valuenow={Math.round(pct())}
      aria-valuemin={0}
      aria-valuemax={100}
      class={cn(
        "relative flex h-9 items-center justify-between gap-3 overflow-hidden rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3",
        props.class,
      )}
    >
      <div
        class={cn(
          "pointer-events-none absolute inset-y-0 left-0 transition-[width] duration-200",
          props.accent
            ? "border-r-2 border-[var(--dial-accent)] bg-[var(--dial-accent-bg)]"
            : "bg-[var(--dial-surface-active)]",
        )}
        style={{ width: `${pct()}%` }}
      />
      <span class="relative z-10 truncate text-[13px] font-medium text-[var(--dial-text-primary)]">
        {props.label}
      </span>
      <span class="relative z-10 shrink-0 font-mono text-xs tabular-nums text-[var(--dial-text-label)]">
        {props.meta ?? `${Math.round(pct())}%`}
      </span>
    </div>
  );
}

export function Skeleton(props: JSX.HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      aria-hidden="true"
      class={cn(
        "animate-pulse rounded-[var(--dial-radius)] bg-[var(--dial-surface-hover)]",
        props.class,
      )}
    />
  );
}
