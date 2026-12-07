import {
  useEffect,
  useId,
  useRef,
  type ReactNode,
} from "react";
import { AlertTriangle, X } from "lucide-react";
import { Button } from "./button";
import { cn } from "./cn";

export type DialogSize = "sm" | "md" | "lg" | "xl";

const MODAL_WIDTH: Record<DialogSize, string> = {
  sm: "w-[min(420px,calc(100vw-2rem))]",
  md: "w-[min(540px,calc(100vw-2rem))]",
  lg: "w-[min(680px,calc(100vw-2rem))]",
  xl: "w-[min(860px,calc(100vw-2rem))]",
};

const SHEET_WIDTH: Record<DialogSize, string> = {
  sm: "w-[min(400px,100vw)]",
  md: "w-[min(520px,100vw)]",
  lg: "w-[min(660px,100vw)]",
  xl: "w-[min(820px,100vw)]",
};

function isPointerOutside(e: PointerEvent, el: HTMLDialogElement) {
  const r = el.getBoundingClientRect();
  return (
    e.clientX < r.left ||
    e.clientX > r.right ||
    e.clientY < r.top ||
    e.clientY > r.bottom
  );
}

export interface DialogProps {
  /** Controlled open flag; defaults to true for legacy mounted-when-open usage. */
  open?: boolean;
  onClose?: () => void;
  onOpenChange?: (open: boolean) => void;
  title: ReactNode;
  description?: ReactNode;
  size?: DialogSize;
  /** Render as a right-aligned slide-over drawer (Sheet). */
  drawer?: boolean;
  /** Allow Esc / backdrop light dismiss. Defaults to true. */
  dismissible?: boolean;
  footer?: ReactNode;
  className?: string;
  bodyClassName?: string;
  children: ReactNode;
}

export function Dialog({
  open = true,
  onClose,
  onOpenChange,
  title,
  description,
  size = "md",
  drawer = false,
  dismissible = true,
  footer,
  className,
  bodyClassName,
  children,
}: DialogProps) {
  const ref = useRef<HTMLDialogElement>(null);
  const closingInternallyRef = useRef(false);
  const titleId = useId();
  const descId = useId();

  const closeRef = useRef(() => {
    onClose?.();
    onOpenChange?.(false);
  });
  closeRef.current = () => {
    onClose?.();
    onOpenChange?.(false);
  };

  const dismiss = () => {
    if (closingInternallyRef.current) return;
    closingInternallyRef.current = true;
    closeRef.current();
  };

  useEffect(() => {
    const dialog = ref.current;
    if (!dialog) return;

    if (open) {
      closingInternallyRef.current = false;
      if (!dialog.open && typeof dialog.showModal === "function") {
        dialog.showModal();
      }
    } else if (dialog.open) {
      closingInternallyRef.current = true;
      dialog.returnValue = "";
      dialog.close();
    }

    return () => {
      if (dialog.open) {
        closingInternallyRef.current = true;
        dialog.returnValue = "";
        dialog.close();
      }
    };
  }, [open]);

  // Fallback light-dismiss for browsers without native <dialog closedby="any">
  useEffect(() => {
    const dialog = ref.current;
    if (!dialog || !open || !dismissible) return;
    if (
      typeof HTMLDialogElement !== "undefined" &&
      "closedBy" in HTMLDialogElement.prototype
    ) {
      return;
    }

    let pressedOutside = false;
    const onPointerDown = (e: PointerEvent) => {
      pressedOutside = isPointerOutside(e, dialog);
    };
    const onPointerUp = (e: PointerEvent) => {
      if (pressedOutside && isPointerOutside(e, dialog)) {
        if (!closingInternallyRef.current) {
          closingInternallyRef.current = true;
          closeRef.current();
        }
      }
      pressedOutside = false;
    };
    dialog.addEventListener("pointerdown", onPointerDown);
    dialog.addEventListener("pointerup", onPointerUp);
    return () => {
      dialog.removeEventListener("pointerdown", onPointerDown);
      dialog.removeEventListener("pointerup", onPointerUp);
    };
  }, [open, dismissible]);

  if (!open) return null;

  const closedByAttr = dismissible ? "any" : "none";

  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      aria-describedby={description ? descId : undefined}
      {...({ closedby: closedByAttr } as Record<string, string>)}
      onCancel={(e) => {
        e.preventDefault();
        if (dismissible) dismiss();
      }}
      onClose={(e) => {
        e.currentTarget.returnValue = "";
        if (closingInternallyRef.current) return;
        closingInternallyRef.current = true;
        if (open) closeRef.current();
      }}
      className={cn(
        "vg-dialog",
        drawer ? cn("vg-sheet drawer", SHEET_WIDTH[size]) : MODAL_WIDTH[size],
        className,
      )}
    >
      <div className="flex shrink-0 items-start justify-between gap-4 border-b border-border-subtle px-5 py-4">
        <div className="min-w-0 space-y-1">
          <h2
            id={titleId}
            className="text-[15px] font-semibold leading-snug tracking-tight text-fg"
          >
            {title}
          </h2>
          {description && (
            <p id={descId} className="text-xs leading-relaxed text-fg-muted">
              {description}
            </p>
          )}
        </div>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label="关闭"
          onClick={dismiss}
          className="-mr-1 -mt-0.5 shrink-0"
        >
          <X className="h-4 w-4" aria-hidden="true" />
        </Button>
      </div>

      <div className={cn("min-h-0 flex-1 overflow-y-auto px-5 py-4", bodyClassName)}>
        {children}
      </div>

      {footer && (
        <div className="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-border-subtle bg-surface-subtle/60 px-5 py-3">
          {footer}
        </div>
      )}
    </dialog>
  );
}

export type SheetProps = Omit<DialogProps, "drawer">;

export function Sheet(props: SheetProps) {
  return <Dialog {...props} drawer />;
}

export interface ConfirmDialogProps {
  open?: boolean;
  onClose?: () => void;
  onOpenChange?: (open: boolean) => void;
  title: string;
  description?: ReactNode;
  confirmLabel?: string;
  cancelLabel?: string;
  variant?: "default" | "warning" | "danger";
  loading?: boolean;
  onConfirm: () => void | Promise<void>;
  children?: ReactNode;
}

export function ConfirmDialog({
  open = true,
  onClose,
  onOpenChange,
  title,
  description,
  confirmLabel = "确认",
  cancelLabel = "取消",
  variant = "default",
  loading = false,
  onConfirm,
  children,
}: ConfirmDialogProps) {
  const close = () => {
    onClose?.();
    onOpenChange?.(false);
  };

  const isDestructive = variant === "danger";

  return (
    <Dialog
      open={open}
      onClose={close}
      size="sm"
      title={
        <span className="inline-flex items-center gap-2">
          {variant !== "default" && (
            <span
              className={cn(
                "flex h-6 w-6 shrink-0 items-center justify-center rounded-md border",
                isDestructive
                  ? "border-danger-border bg-danger-bg text-danger-text"
                  : "border-warning-border bg-warning-bg text-warning-text",
              )}
              aria-hidden="true"
            >
              <AlertTriangle className="h-3.5 w-3.5" />
            </span>
          )}
          <span>{title}</span>
        </span>
      }
      footer={
        <>
          <Button
            variant="secondary"
            onClick={close}
            disabled={loading}
            autoFocus={isDestructive}
          >
            {cancelLabel}
          </Button>
          <Button
            variant={isDestructive ? "danger-solid" : "primary"}
            loading={loading}
            onClick={() => void onConfirm()}
          >
            {confirmLabel}
          </Button>
        </>
      }
    >
      {description && (
        <p className="text-[13px] leading-relaxed text-fg-muted">{description}</p>
      )}
      {children && <div className={description ? "mt-3" : undefined}>{children}</div>}
    </Dialog>
  );
}
