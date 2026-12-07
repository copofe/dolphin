import type { HTMLAttributes, ReactNode } from "react";
import { cn } from "./cn";

export function Card({
  className,
  ...props
}: HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn(
        "rounded-xl border border-border bg-surface text-fg shadow-xs",
        className,
      )}
      {...props}
    />
  );
}

export function CardHeader({
  className,
  ...props
}: HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn(
        "flex flex-wrap items-center justify-between gap-3 border-b border-border-subtle px-5 py-4",
        className,
      )}
      {...props}
    />
  );
}

export function CardTitle({
  className,
  ...props
}: HTMLAttributes<HTMLHeadingElement>) {
  return (
    <h2
      className={cn(
        "text-[15px] font-semibold tracking-tight text-fg",
        className,
      )}
      {...props}
    />
  );
}

export function CardDescription({
  className,
  ...props
}: HTMLAttributes<HTMLParagraphElement>) {
  return (
    <p
      className={cn("mt-0.5 text-xs text-fg-muted", className)}
      {...props}
    />
  );
}

export function CardAction({
  className,
  ...props
}: HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn("flex shrink-0 items-center gap-2", className)}
      {...props}
    />
  );
}

export function CardContent({
  className,
  ...props
}: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("p-5", className)} {...props} />;
}

export function CardFooter({
  className,
  ...props
}: HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn(
        "flex flex-wrap items-center justify-between gap-3 border-t border-border-subtle bg-surface-subtle/60 px-5 py-3 rounded-b-xl",
        className,
      )}
      {...props}
    />
  );
}

export type StatTone = "neutral" | "accent" | "success" | "warning" | "danger" | "info";

const STAT_ICON_TONE: Record<StatTone, string> = {
  neutral: "bg-surface-subtle text-fg-muted border-border",
  accent: "bg-accent-soft text-accent-text border-accent-border",
  success: "bg-success-bg text-success-text border-success-border",
  warning: "bg-warning-bg text-warning-text border-warning-border",
  danger: "bg-danger-bg text-danger-text border-danger-border",
  info: "bg-info-bg text-info-text border-info-border",
};

const STAT_BAR_TONE: Record<StatTone, string> = {
  neutral: "bg-accent",
  accent: "bg-accent",
  success: "bg-success-dot",
  warning: "bg-warning-dot",
  danger: "bg-danger-dot",
  info: "bg-info-dot",
};

export interface StatCardProps {
  label: string;
  value: ReactNode;
  hint?: ReactNode;
  delta?: ReactNode;
  icon?: ReactNode;
  tone?: StatTone;
  mono?: boolean;
  progress?: number;
  /** Default "tone" derives bar color from card tone; "quota" applies warning/danger utilization thresholds. */
  progressTone?: "tone" | "quota";
  action?: ReactNode;
  className?: string;
}

export function StatCard({
  label,
  value,
  hint,
  delta,
  icon,
  tone = "neutral",
  mono = true,
  progress,
  progressTone = "tone",
  action,
  className,
}: StatCardProps) {
  const clamped =
    progress === undefined ? undefined : Math.max(0, Math.min(100, progress));
  const barTone =
    clamped === undefined
      ? ""
      : progressTone === "quota"
        ? clamped >= 95
          ? "bg-danger-dot"
          : clamped >= 80
            ? "bg-warning-dot"
            : "bg-accent"
        : STAT_BAR_TONE[tone];

  return (
    <div
      className={cn(
        "relative flex flex-col justify-between gap-3 rounded-xl border border-border bg-surface p-4 shadow-xs transition-colors",
        className,
      )}
    >
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0 flex-1">
          <div className="text-xs font-medium text-fg-muted">{label}</div>
          <div
            className={cn(
              "mt-1.5 truncate text-xl font-semibold tracking-tight text-fg tabular-nums",
              mono && "font-mono",
            )}
          >
            {value}
          </div>
        </div>
        {icon && (
          <div
            className={cn(
              "flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border [&_svg]:h-4 [&_svg]:w-4",
              STAT_ICON_TONE[tone],
            )}
            aria-hidden="true"
          >
            {icon}
          </div>
        )}
      </div>

      {clamped !== undefined && (
        <div
          className="h-1.5 w-full overflow-hidden rounded-full bg-surface-active"
          role="progressbar"
          aria-valuenow={Math.round(clamped)}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-label={label}
        >
          <div
            className={cn("h-full rounded-full transition-all duration-300", barTone)}
            style={{ width: `${clamped}%` }}
          />
        </div>
      )}

      {(hint || delta || action) && (
        <div className="flex items-center justify-between gap-2 text-xs text-fg-subtle">
          <div className="flex min-w-0 items-center gap-2 truncate">
            {delta && <span className="font-medium text-fg-muted tabular-nums">{delta}</span>}
            {hint && <span className="truncate">{hint}</span>}
          </div>
          {action && <div className="shrink-0">{action}</div>}
        </div>
      )}
    </div>
  );
}

export function MetricGrid({
  columns = 4,
  className,
  children,
}: {
  columns?: 2 | 3 | 4 | 5;
  className?: string;
  children: ReactNode;
}) {
  const cols = {
    2: "grid-cols-1 sm:grid-cols-2",
    3: "grid-cols-1 sm:grid-cols-2 lg:grid-cols-3",
    4: "grid-cols-1 sm:grid-cols-2 xl:grid-cols-4",
    5: "grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-5",
  }[columns];

  return <div className={cn("grid gap-3.5", cols, className)}>{children}</div>;
}

export function PageHeader({
  title,
  description,
  badge,
  actions,
  className,
}: {
  title: ReactNode;
  description?: ReactNode;
  badge?: ReactNode;
  actions?: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between",
        className,
      )}
    >
      <div className="min-w-0 space-y-1">
        <div className="flex flex-wrap items-center gap-2.5">
          <h1 className="text-xl font-semibold tracking-tight text-fg sm:text-2xl">
            {title}
          </h1>
          {badge}
        </div>
        {description && (
          <p className="text-[13px] text-fg-muted">{description}</p>
        )}
      </div>
      {actions && (
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {actions}
        </div>
      )}
    </div>
  );
}

export function SectionHeader({
  title,
  description,
  icon,
  actions,
  className,
}: {
  title: ReactNode;
  description?: ReactNode;
  icon?: ReactNode;
  actions?: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "flex flex-wrap items-center justify-between gap-3",
        className,
      )}
    >
      <div className="flex min-w-0 items-center gap-2.5">
        {icon && (
          <span
            className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-border bg-surface-subtle text-accent-text [&_svg]:h-4 [&_svg]:w-4"
            aria-hidden="true"
          >
            {icon}
          </span>
        )}
        <div className="min-w-0">
          <h3 className="text-sm font-semibold text-fg">{title}</h3>
          {description && (
            <p className="text-xs text-fg-muted">{description}</p>
          )}
        </div>
      </div>
      {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
    </div>
  );
}

export function SplitPane({
  ratio = "1:1",
  className,
  children,
}: {
  ratio?: "1:1" | "1:2" | "2:1" | "3:2";
  className?: string;
  children: ReactNode;
}) {
  const layout = {
    "1:1": "lg:grid-cols-2",
    "1:2": "lg:grid-cols-[minmax(0,1fr)_minmax(0,2fr)]",
    "2:1": "lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]",
    "3:2": "lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]",
  }[ratio];

  return (
    <div className={cn("grid grid-cols-1 gap-4", layout, className)}>
      {children}
    </div>
  );
}
