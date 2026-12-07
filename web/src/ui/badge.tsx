import { cva, type VariantProps } from "class-variance-authority";
import type { HTMLAttributes } from "react";
import { cn } from "./cn";

export const badgeVariants = cva(
  "inline-flex items-center gap-1.5 rounded-full border font-medium whitespace-nowrap leading-none",
  {
    variants: {
      tone: {
        neutral: "bg-surface-subtle border-border text-fg-muted",
        accent: "bg-accent-soft border-accent-border text-accent-text",
        success: "bg-success-bg border-success-border text-success-text",
        warning: "bg-warning-bg border-warning-border text-warning-text",
        danger: "bg-danger-bg border-danger-border text-danger-text",
        info: "bg-info-bg border-info-border text-info-text",
      },
      size: {
        sm: "px-2 py-0.5 text-[11px]",
        md: "px-2.5 py-1 text-xs",
      },
    },
    defaultVariants: {
      tone: "neutral",
      size: "md",
    },
  },
);

const DOT_COLOR: Record<NonNullable<VariantProps<typeof badgeVariants>["tone"]>, string> = {
  neutral: "bg-fg-subtle",
  accent: "bg-accent",
  success: "bg-success-dot",
  warning: "bg-warning-dot",
  danger: "bg-danger-dot",
  info: "bg-info-dot",
};

export interface BadgeProps
  extends HTMLAttributes<HTMLSpanElement>,
    VariantProps<typeof badgeVariants> {
  dot?: boolean;
  pulse?: boolean;
}

export function Badge({
  tone = "neutral",
  size,
  dot = false,
  pulse = false,
  className,
  children,
  ...props
}: BadgeProps) {
  const dotColor = DOT_COLOR[tone ?? "neutral"];
  return (
    <span className={cn(badgeVariants({ tone, size }), className)} {...props}>
      {dot && (
        <span className="relative flex h-1.5 w-1.5 shrink-0" aria-hidden="true">
          {pulse && (
            <span
              className={cn(
                "absolute inline-flex h-full w-full animate-ping rounded-full opacity-75",
                dotColor,
              )}
            />
          )}
          <span className={cn("relative inline-flex h-1.5 w-1.5 rounded-full", dotColor)} />
        </span>
      )}
      {children}
    </span>
  );
}

export type BadgeTone = NonNullable<VariantProps<typeof badgeVariants>["tone"]>;

export const STATUS_META: Record<
  string,
  { label: string; tone: BadgeTone; pulse?: boolean }
> = {
  active: { label: "已启用", tone: "success" },
  enabled: { label: "已上架", tone: "success" },
  healthy: { label: "健康", tone: "success" },
  ready: { label: "可使用", tone: "success" },
  available: { label: "可用", tone: "success" },
  verified: { label: "已验收", tone: "success" },
  bound: { label: "已绑定", tone: "success" },
  synchronized: { label: "已同步", tone: "success" },

  discovered: { label: "待准入", tone: "info" },
  validated: { label: "待发布", tone: "info" },

  pending: { label: "待验收", tone: "warning" },
  degraded: { label: "降级", tone: "warning" },
  draining: { label: "摘流中", tone: "warning", pulse: true },
  suspended: { label: "已暂停", tone: "warning" },
  training: { label: "训练中", tone: "warning", pulse: true },
  verifying: { label: "验收中", tone: "warning", pulse: true },
  smoke_testing: { label: "冒烟中", tone: "warning", pulse: true },
  queued: { label: "排队中", tone: "warning", pulse: true },
  uploading: { label: "提交中", tone: "warning", pulse: true },
  reserved: { label: "已预留", tone: "warning" },
  rotating: { label: "轮换中", tone: "warning", pulse: true },

  unhealthy: { label: "异常", tone: "danger" },
  missing_upstream: { label: "上游已失效", tone: "danger" },
  failed: { label: "失败", tone: "danger" },
  revoked: { label: "已吊销", tone: "danger" },
  expired: { label: "已过期", tone: "danger" },

  disabled: { label: "已关闭", tone: "neutral" },
  canceled: { label: "已取消", tone: "neutral" },
  archived: { label: "已归档", tone: "neutral" },
  rolled_back: { label: "已回滚", tone: "neutral" },
};

export interface StatusBadgeProps extends HTMLAttributes<HTMLSpanElement> {
  value: unknown;
  label?: string;
  pulse?: boolean;
}

export function StatusBadge({
  value,
  label,
  pulse,
  className,
  ...props
}: StatusBadgeProps) {
  const key = String(value ?? "");
  const meta = STATUS_META[key];
  const displayLabel = label ?? meta?.label ?? (key || "—");
  const isPulsing = pulse ?? meta?.pulse ?? false;
  return (
    <span className={cn("status", `s-${key}`, className)} {...props}>
      <i className={isPulsing ? "animate-pulse" : undefined} aria-hidden="true" />
      {displayLabel}
    </span>
  );
}
