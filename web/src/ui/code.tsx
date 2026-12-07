import { useCallback, useState, type ReactNode } from "react";
import { Check, Copy } from "lucide-react";
import { Button, type ButtonProps } from "./button";
import { cn } from "./cn";

export interface CopyButtonProps
  extends Omit<ButtonProps, "onClick" | "children"> {
  value: string;
  label?: string;
  copiedLabel?: string;
  onCopied?: () => void;
}

export function CopyButton({
  value,
  label,
  copiedLabel = "已复制",
  onCopied,
  variant = "ghost",
  size = label ? "xs" : "icon-sm",
  className,
  ...props
}: CopyButtonProps) {
  const [copied, setCopied] = useState(false);

  const handleCopy = useCallback(async () => {
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(value);
      } else {
        const el = document.createElement("textarea");
        el.value = value;
        el.style.position = "fixed";
        el.style.opacity = "0";
        document.body.appendChild(el);
        el.select();
        document.execCommand("copy");
        el.remove();
      }
      setCopied(true);
      onCopied?.();
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // Ignore clipboard rejection in restricted contexts
    }
  }, [value, onCopied]);

  return (
    <Button
      type="button"
      variant={variant}
      size={size}
      onClick={handleCopy}
      aria-label={copied ? copiedLabel : label ?? "复制"}
      title={copied ? copiedLabel : label ?? "复制到剪贴板"}
      className={cn(copied && "text-success-text", className)}
      {...props}
    >
      {copied ? (
        <Check className="h-3.5 w-3.5" aria-hidden="true" />
      ) : (
        <Copy className="h-3.5 w-3.5" aria-hidden="true" />
      )}
      {label ? <span>{copied ? copiedLabel : label}</span> : null}
    </Button>
  );
}

export interface CodeBlockProps {
  code: string;
  title?: string;
  language?: string;
  copyable?: boolean;
  wrap?: boolean;
  maxHeightClass?: string;
  headerAction?: ReactNode;
  className?: string;
}

export function CodeBlock({
  code,
  title,
  language,
  copyable = true,
  wrap = true,
  maxHeightClass = "max-h-80",
  headerAction,
  className,
}: CodeBlockProps) {
  return (
    <div
      className={cn(
        "overflow-hidden rounded-xl border border-border bg-surface-subtle",
        className,
      )}
    >
      {(title || language || copyable || headerAction) && (
        <div className="flex items-center justify-between gap-2 border-b border-border-subtle bg-surface/60 px-3.5 py-2">
          <div className="flex min-w-0 items-center gap-2">
            {title && (
              <span className="truncate text-xs font-medium text-fg">
                {title}
              </span>
            )}
            {language && (
              <span className="rounded bg-surface-active px-1.5 py-0.5 font-mono text-[10px] uppercase tracking-wider text-fg-muted">
                {language}
              </span>
            )}
          </div>
          <div className="flex shrink-0 items-center gap-1">
            {headerAction}
            {copyable && <CopyButton value={code} label="复制" />}
          </div>
        </div>
      )}
      <pre
        className={cn(
          "m-0 overflow-auto p-3.5 font-mono text-xs leading-relaxed text-fg",
          wrap ? "whitespace-pre-wrap break-all" : "whitespace-pre",
          maxHeightClass,
        )}
      >
        <code>{code}</code>
      </pre>
    </div>
  );
}
