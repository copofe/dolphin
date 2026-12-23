import {
  Dialog as SdkDialog,
  DialogBackdrop,
  DialogClose,
  DialogContent as SdkDialogContent,
  DialogTitle as SdkDialogTitle,
  DialogTrigger,
} from "@ui-sdk/solid/dialog";
import { Show, createEffect, createUniqueId } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";
import { Button } from "./button";
import { XIcon } from "./icon";

export interface DialogProps {
  open: boolean;
  onClose: () => void;
  title?: string;
  description?: string;
  dismissible?: boolean;
  size?: "sm" | "md" | "lg";
  children?: JSX.Element;
  footer?: JSX.Element;
  class?: string;
}

/**
 * Native <dialog class="vg-dialog"> modal for crisp top-layer isolation,
 * Escape dismissal, backdrop click close, and exact dialog[open] semantics.
 */
export function Dialog(props: DialogProps) {
  let el: HTMLDialogElement | undefined;
  const titleId = createUniqueId();

  createEffect(
    () => props.open,
    (isOpen) => {
      if (!el) return;
      if (isOpen && !el.open) {
        el.showModal();
      } else if (!isOpen && el.open) {
        el.close();
      }
    },
  );

  const canDismiss = () => props.dismissible !== false;
  const sizeClass = () =>
    props.size === "lg"
      ? "max-w-[680px]"
      : props.size === "sm"
        ? "max-w-[420px]"
        : undefined;

  return (
    <dialog
      ref={el}
      aria-labelledby={props.title ? titleId : undefined}
      class={cn("vg-dialog", sizeClass(), props.class)}
      onCancel={(e) => {
        e.preventDefault();
        if (canDismiss()) props.onClose();
      }}
      onClick={(e) => {
        if (e.target === el && canDismiss()) props.onClose();
      }}
    >
      <Show when={props.open}>
        <div class="flex flex-col">
          <Show when={props.title}>
            <div class="flex items-start justify-between gap-4 border-b border-[var(--dial-border-subtle)] px-5 py-4">
              <div class="min-w-0">
                <h2
                  id={titleId}
                  class="text-[15px] font-semibold tracking-[-0.01em] text-[var(--dial-text-root)]"
                >
                  {props.title}
                </h2>
                <Show when={props.description}>
                  <p class="mt-1 text-xs text-[var(--dial-text-secondary)]">{props.description}</p>
                </Show>
              </div>
              <Show when={canDismiss()}>
                <Button
                  variant="surface"
                  size="icon-sm"
                  aria-label="关闭弹窗"
                  onClick={props.onClose}
                >
                  <XIcon size={14} />
                </Button>
              </Show>
            </div>
          </Show>
          <div class="p-5">{props.children}</div>
          <Show when={props.footer}>
            <div class="flex items-center justify-end gap-[var(--dial-row-gap)] border-t border-[var(--dial-border-subtle)] bg-[var(--dial-surface-subtle)] px-5 py-3.5">
              {props.footer}
            </div>
          </Show>
        </div>
      </Show>
    </dialog>
  );
}

export interface DrawerProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  subtitle?: string;
  badge?: JSX.Element;
  trigger?: JSX.Element;
  children?: JSX.Element;
  footer?: JSX.Element;
  side?: "right" | "left";
  class?: string;
  bodyClass?: string;
}

export function Drawer(props: DrawerProps) {
  return (
    <SdkDialog open={props.open} onOpenChange={(next) => props.onOpenChange(next)}>
      <Show when={props.trigger}>
        <DialogTrigger class="contents">{props.trigger}</DialogTrigger>
      </Show>
      <DialogBackdrop class="fixed inset-0 z-40 bg-[var(--dial-backdrop)] backdrop-blur-sm data-[closed]:hidden" />
      <SdkDialogContent
        class={cn(
          "fixed inset-y-0 z-50 flex w-[min(360px,92vw)] flex-col border-[var(--dial-border-hover)] bg-[var(--dial-bg-panel)] text-[var(--dial-text-primary)] shadow-lg outline-none data-[closed]:hidden",
          props.side === "left" ? "left-0 border-r" : "right-0 border-l",
          props.class,
        )}
        style={{ animation: "vg-sheet-in 180ms var(--dial-spring)" }}
      >
        <div class="flex items-start justify-between gap-3 border-b border-[var(--dial-border-subtle)] px-5 py-3.5">
          <div class="min-w-0 flex-1 space-y-0.5">
            <div class="flex items-center gap-2">
              <SdkDialogTitle class="truncate text-sm font-semibold text-[var(--dial-text-root)]">
                {props.title}
              </SdkDialogTitle>
              <Show when={props.badge}>{props.badge}</Show>
            </div>
            <Show when={props.subtitle}>
              <div class="truncate font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                {props.subtitle}
              </div>
            </Show>
          </div>
          <DialogClose
            aria-label="关闭抽屉"
            class="dial-press-icon inline-flex size-7 shrink-0 items-center justify-center rounded-[7px] bg-[var(--dial-surface)] text-[var(--dial-text-label)] hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)]"
          >
            <XIcon size={14} />
          </DialogClose>
        </div>
        <div class={cn("flex-1 overflow-y-auto p-4", props.bodyClass)}>{props.children}</div>
        <Show when={props.footer}>
          <div class="flex items-center justify-end gap-[var(--dial-row-gap)] border-t border-[var(--dial-border-subtle)] bg-[var(--dial-surface-subtle)] px-5 py-3">
            {props.footer}
          </div>
        </Show>
      </SdkDialogContent>
    </SdkDialog>
  );
}
