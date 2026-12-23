import {
  AlertDialog,
  AlertDialogBackdrop,
  AlertDialogClose,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@ui-sdk/solid/alert-dialog";
import { createSignal } from "solid-js";
import type { JSX } from "@solidjs/web";
import { Button, buttonVariants, type ButtonVariantProps } from "./button";
import { cn } from "./cn";
import { toast } from "./toast";

export interface ConfirmActionProps {
  title: string;
  description?: string;
  confirmLabel?: string;
  cancelLabel?: string;
  danger?: boolean;
  disabled?: boolean;
  onConfirm: () => void | Promise<void>;
  triggerLabel?: string;
  triggerVariant?: ButtonVariantProps["variant"];
  triggerSize?: ButtonVariantProps["size"];
  triggerClass?: string;
  "aria-label"?: string;
  children?: JSX.Element;
}

export function ConfirmAction(props: ConfirmActionProps) {
  const [open, setOpen] = createSignal(false);
  const [busy, setBusy] = createSignal(false);

  async function run() {
    setBusy(true);
    try {
      await props.onConfirm();
      setOpen(false);
    } catch (err) {
      toast.error(err instanceof Error && err.message ? err.message : "操作失败");
    } finally {
      setBusy(false);
    }
  }

  return (
    <AlertDialog open={open()} onOpenChange={(next) => !busy() && setOpen(next)}>
      <AlertDialogTrigger
        disabled={props.disabled}
        aria-label={props["aria-label"] ?? props.triggerLabel}
        class={cn(
          buttonVariants({
            variant: props.triggerVariant ?? (props.danger ? "danger" : "quiet"),
            size: props.triggerSize ?? "sm",
          }),
          props.triggerClass,
        )}
      >
        {props.children ?? props.triggerLabel ?? "删除"}
      </AlertDialogTrigger>
      <AlertDialogBackdrop class="fixed inset-0 z-50 bg-[var(--dial-backdrop)] backdrop-blur-sm data-[closed]:hidden" />
      <AlertDialogContent class="fixed top-1/2 left-1/2 z-50 w-[min(440px,calc(100vw-24px))] -translate-x-1/2 -translate-y-1/2 overflow-hidden rounded-[var(--dial-radius-modal)] border border-[var(--dial-border-hover)] bg-[var(--dial-bg-panel)] text-[var(--dial-text-primary)] shadow-lg outline-none data-[closed]:hidden">
        <div class="space-y-2 p-5">
          <AlertDialogTitle
            class={cn(
              "text-[15px] font-semibold",
              props.danger ? "text-[var(--dial-error)]" : "text-[var(--dial-text-root)]",
            )}
          >
            {props.title}
          </AlertDialogTitle>
          {props.description && (
            <AlertDialogDescription class="text-[13px] leading-relaxed text-[var(--dial-text-secondary)]">
              {props.description}
            </AlertDialogDescription>
          )}
        </div>
        <div class="flex items-center justify-end gap-[var(--dial-row-gap)] border-t border-[var(--dial-border-subtle)] bg-[var(--dial-surface-subtle)] px-5 py-3.5">
          <AlertDialogClose
            disabled={busy()}
            class={buttonVariants({ variant: "quiet", size: "md" })}
          >
            {props.cancelLabel ?? "取消"}
          </AlertDialogClose>
          <Button
            variant={props.danger ? "danger" : "primary"}
            size="md"
            loading={busy()}
            onClick={() => void run()}
          >
            {props.confirmLabel ?? "确认"}
          </Button>
        </div>
      </AlertDialogContent>
    </AlertDialog>
  );
}
