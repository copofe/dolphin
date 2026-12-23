import { Show, omit } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";

export interface CardProps extends JSX.HTMLAttributes<HTMLDivElement> {
  surface?: "panel" | "elevated" | "subtle";
  interactive?: boolean;
}

export function Card(props: CardProps) {
  const rest = omit(props, "surface", "interactive", "class", "children");
  return (
    <div
      class={cn(
        "rounded-[var(--dial-radius-panel)] border transition-colors",
        props.surface === "elevated" && "border-[var(--dial-border-subtle)] bg-[var(--dial-bg-elevated)]",
        props.surface === "subtle" && "border-transparent bg-[var(--dial-surface)]",
        (!props.surface || props.surface === "panel") &&
          "border-[var(--dial-border)] bg-[var(--dial-bg-panel)]",
        props.interactive &&
          "cursor-pointer hover:border-[var(--dial-border-hover)] hover:shadow-sm",
        props.class,
      )}
      {...rest}
    >
      {props.children}
    </div>
  );
}

export function CardHeader(props: JSX.HTMLAttributes<HTMLDivElement>) {
  const rest = omit(props, "class", "children");
  return (
    <div
      class={cn(
        "flex flex-wrap items-center justify-between gap-3 border-b border-[var(--dial-border-subtle)] px-5 py-3.5",
        props.class,
      )}
      {...rest}
    >
      {props.children}
    </div>
  );
}

export function CardTitle(props: JSX.HTMLAttributes<HTMLHeadingElement>) {
  const rest = omit(props, "class", "children");
  return (
    <h3
      class={cn("text-[15px] font-semibold tracking-[-0.01em] text-[var(--dial-text-root)]", props.class)}
      {...rest}
    >
      {props.children}
    </h3>
  );
}

export function CardDescription(props: JSX.HTMLAttributes<HTMLParagraphElement>) {
  const rest = omit(props, "class", "children");
  return (
    <p class={cn("text-xs text-[var(--dial-text-secondary)]", props.class)} {...rest}>
      {props.children}
    </p>
  );
}

export function CardContent(props: JSX.HTMLAttributes<HTMLDivElement>) {
  const rest = omit(props, "class", "children");
  return (
    <div class={cn("p-5", props.class)} {...rest}>
      {props.children}
    </div>
  );
}

export function CardFooter(props: JSX.HTMLAttributes<HTMLDivElement>) {
  const rest = omit(props, "class", "children");
  return (
    <div
      class={cn(
        "flex items-center justify-end gap-[var(--dial-row-gap)] border-t border-[var(--dial-border-subtle)] bg-[var(--dial-surface-subtle)] px-5 py-3",
        props.class,
      )}
      {...rest}
    >
      {props.children}
    </div>
  );
}

export interface StatCardProps {
  label: string;
  value: string | number;
  hint?: string;
  tone?: "default" | "success" | "warning" | "danger" | "accent";
  class?: string;
}

export function StatCard(props: StatCardProps) {
  return (
    <div
      class={cn(
        "flex flex-col gap-1 rounded-[var(--dial-radius-card-sm)] bg-[var(--dial-surface)] px-4 py-3.5",
        props.class,
      )}
    >
      <span class="font-mono text-[11px] uppercase tracking-[0.03em] text-[var(--dial-text-tertiary)]">
        {props.label}
      </span>
      <span class="font-mono text-[22px] font-semibold tabular-nums tracking-[-0.02em] text-[var(--dial-text-root)]">
        {props.value}
      </span>
      <Show when={props.hint}>
        <span
          class={cn(
            "font-mono text-[11px]",
            props.tone === "success" && "text-[var(--dial-success)]",
            props.tone === "warning" && "text-[var(--dial-warning)]",
            props.tone === "danger" && "text-[var(--dial-error)]",
            props.tone === "accent" && "text-[var(--dial-accent)]",
            (!props.tone || props.tone === "default") && "text-[var(--dial-text-secondary)]",
          )}
        >
          {props.hint}
        </span>
      </Show>
    </div>
  );
}

export function Separator(props: {
  orientation?: "horizontal" | "vertical";
  label?: string;
  class?: string;
}) {
  if (props.orientation === "vertical") {
    return (
      <span
        role="separator"
        aria-orientation="vertical"
        class={cn("inline-block h-4 w-px bg-[var(--dial-border)]", props.class)}
      />
    );
  }
  if (props.label) {
    return (
      <div
        role="separator"
        class={cn(
          "flex items-center gap-3 font-mono text-[11px] uppercase tracking-[0.04em] text-[var(--dial-text-tertiary)]",
          props.class,
        )}
      >
        <span class="h-px flex-1 bg-[var(--dial-border-subtle)]" />
        <span>{props.label}</span>
        <span class="h-px flex-1 bg-[var(--dial-border-subtle)]" />
      </div>
    );
  }
  return <hr class={cn("border-0 border-t border-[var(--dial-border-subtle)]", props.class)} />;
}
