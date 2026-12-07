import type { HTMLAttributes, ReactNode } from "react";
import {
  AlertCircle,
  AlertTriangle,
  CheckCircle2,
  Inbox,
  Info,
} from "lucide-react";
import { cn } from "./cn";

export type AlertTone = "info" | "success" | "warning" | "danger";

const ALERT_STYLES: Record<
  AlertTone,
  { wrap: string; icon: typeof Info; role: "status" | "alert" }
> = {
  info: {
    wrap: "bg-info-bg border-info-border text-info-text",
    icon: Info,
    role: "status",
  },
  success: {
    wrap: "bg-success-bg border-success-border text-success-text",
    icon: CheckCircle2,
    role: "status",
  },
  warning: {
    wrap: "bg-warning-bg border-warning-border text-warning-text",
    icon: AlertTriangle,
    role: "status",
  },
  danger: {
    wrap: "bg-danger-bg border-danger-border text-danger-text",
    icon: AlertCircle,
    role: "alert",
  },
};

export interface AlertBannerProps
  extends Omit<HTMLAttributes<HTMLDivElement>, "title"> {
  tone?: AlertTone;
  title?: ReactNode;
  description?: ReactNode;
  action?: ReactNode;
}

export function AlertBanner({
  tone = "info",
  title,
  description,
  action,
  children,
  className,
  ...props
}: AlertBannerProps) {
  const cfg = ALERT_STYLES[tone];
  const Icon = cfg.icon;
  return (
    <div
      role={cfg.role}
      className={cn(
        "flex items-start gap-2.5 rounded-lg border px-3.5 py-2.5 text-[13px]",
        cfg.wrap,
        className,
      )}
      {...props}
    >
      <Icon className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
      <div className="min-w-0 flex-1 space-y-0.5 break-words">
        {title && <div className="font-semibold leading-snug">{title}</div>}
        {description && <div className="opacity-90 leading-relaxed">{description}</div>}
        {children}
      </div>
      {action && <div className="shrink-0 self-center">{action}</div>}
    </div>
  );
}

export function Skeleton({
  className,
  ...props
}: HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      aria-hidden="true"
      className={cn(
        "animate-pulse rounded-md bg-surface-active/80",
        className,
      )}
      {...props}
    />
  );
}

export function SkeletonText({
  lines = 3,
  className,
}: {
  lines?: number;
  className?: string;
}) {
  return (
    <div className={cn("space-y-2", className)} aria-hidden="true">
      {Array.from({ length: lines }).map((_, idx) => (
        <Skeleton
          key={idx}
          className={cn("h-3.5", idx === lines - 1 ? "w-2/3" : "w-full")}
        />
      ))}
    </div>
  );
}

export interface EmptyStateProps {
  icon?: ReactNode;
  title: ReactNode;
  description?: ReactNode;
  action?: ReactNode;
  compact?: boolean;
  className?: string;
}

export function EmptyState({
  icon,
  title,
  description,
  action,
  compact = false,
  className,
}: EmptyStateProps) {
  return (
    <div
      className={cn(
        "flex flex-col items-center justify-center text-center",
        compact ? "px-4 py-8" : "px-6 py-12",
        className,
      )}
    >
      <div
        className="mb-3 flex h-11 w-11 items-center justify-center rounded-xl border border-border bg-surface-subtle text-fg-subtle [&_svg]:h-5 [&_svg]:w-5"
        aria-hidden="true"
      >
        {icon ?? <Inbox />}
      </div>
      <h3 className="text-sm font-medium text-fg">{title}</h3>
      {description && (
        <p className="mt-1 max-w-md text-xs leading-relaxed text-fg-muted">
          {description}
        </p>
      )}
      {action && <div className="mt-4 flex items-center gap-2">{action}</div>}
    </div>
  );
}

export interface ProgressBarProps {
  value: number;
  max?: number;
  label?: string;
  tone?: "auto" | "accent" | "success" | "warning" | "danger";
  size?: "sm" | "md";
  className?: string;
}

export function ProgressBar({
  value,
  max = 100,
  label,
  tone = "auto",
  size = "md",
  className,
}: ProgressBarProps) {
  const safeMax = max > 0 ? max : 100;
  const pct = Math.max(0, Math.min(100, (value / safeMax) * 100));
  const resolvedTone =
    tone === "auto"
      ? pct >= 95
        ? "danger"
        : pct >= 80
          ? "warning"
          : "accent"
      : tone;

  const barColor = {
    accent: "bg-accent",
    success: "bg-success-dot",
    warning: "bg-warning-dot",
    danger: "bg-danger-dot",
  }[resolvedTone];

  return (
    <div
      role="progressbar"
      aria-label={label}
      aria-valuenow={Math.round(value)}
      aria-valuemin={0}
      aria-valuemax={safeMax}
      className={cn(
        "w-full overflow-hidden rounded-full bg-surface-active",
        size === "sm" ? "h-1.5" : "h-2",
        className,
      )}
    >
      <div
        className={cn("h-full rounded-full transition-all duration-300", barColor)}
        style={{ width: `${pct}%` }}
      />
    </div>
  );
}

export interface QuotaBarProps {
  label: string;
  used: number;
  limit: number;
  unit?: string;
  className?: string;
}

export function QuotaBar({
  label,
  used,
  limit,
  unit,
  className,
}: QuotaBarProps) {
  const pct = limit > 0 ? Math.min(100, (used / limit) * 100) : 0;
  const isDanger = limit > 0 && pct >= 95;
  const isWarning = limit > 0 && pct >= 80 && !isDanger;

  return (
    <div className={cn("space-y-1.5", className)}>
      <div className="flex items-center justify-between gap-2 text-xs">
        <span className="font-medium text-fg-muted">{label}</span>
        <span
          className={cn(
            "font-mono tabular-nums",
            isDanger
              ? "font-semibold text-danger-text"
              : isWarning
                ? "font-semibold text-warning-text"
                : "text-fg",
          )}
        >
          {used}
          <span className="text-fg-subtle"> / {limit}</span>
          {unit ? <span className="ml-1 text-fg-subtle">{unit}</span> : null}
        </span>
      </div>
      <ProgressBar value={used} max={limit || 1} label={label} size="sm" />
    </div>
  );
}

export function Kbd({
  className,
  children,
}: HTMLAttributes<HTMLElement>) {
  return (
    <kbd
      className={cn(
        "inline-flex h-5 min-w-5 items-center justify-center rounded border border-border-strong bg-surface-subtle px-1.5 font-mono text-[11px] font-medium text-fg-muted shadow-xs",
        className,
      )}
    >
      {children}
    </kbd>
  );
}
