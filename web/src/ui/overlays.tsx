import {
  Dialog as SdkDialog,
  DialogBackdrop,
  DialogContent,
} from "@ui-sdk/solid/dialog";
import {
  Popover as SdkPopover,
  PopoverContent,
  PopoverTrigger,
} from "@ui-sdk/solid/popover";
import {
  Tooltip as SdkTooltip,
  TooltipContent,
  TooltipTrigger,
} from "@ui-sdk/solid/tooltip";
import { For, Show, createEffect, createMemo, createSignal } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";
import { SearchIcon } from "./icon";
import { Kbd } from "./kbd";

export function SimpleTooltip(props: {
  content: string;
  shortcut?: string;
  children: JSX.Element;
  class?: string;
}) {
  return (
    <SdkTooltip>
      <TooltipTrigger class="inline-flex">{props.children}</TooltipTrigger>
      <TooltipContent
        class={cn(
          "z-50 inline-flex items-center gap-2 rounded-[var(--dial-radius)] bg-[var(--dial-inverse)] px-2.5 py-1.5 text-xs font-medium text-[var(--dial-inverse-fg)] shadow-md data-[closed]:hidden",
          props.class,
        )}
      >
        <span>{props.content}</span>
        <Show when={props.shortcut}>
          <span class="font-mono text-[10px] opacity-65">{props.shortcut}</span>
        </Show>
      </TooltipContent>
    </SdkTooltip>
  );
}

export function Popover(props: {
  trigger: JSX.Element;
  children: JSX.Element;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  class?: string;
}) {
  return (
    <SdkPopover open={props.open} onOpenChange={(next) => props.onOpenChange?.(next)}>
      <PopoverTrigger class="inline-flex">{props.trigger}</PopoverTrigger>
      <PopoverContent
        class={cn(
          "z-50 min-w-[220px] rounded-[var(--dial-radius-panel)] border border-[var(--dial-border)] bg-[var(--dial-bg-dropdown)] p-3 text-[var(--dial-text-primary)] shadow-md outline-none data-[closed]:hidden",
          props.class,
        )}
      >
        {props.children}
      </PopoverContent>
    </SdkPopover>
  );
}

export interface MenuEntry {
  id: string;
  label: string;
  shortcut?: string;
  danger?: boolean;
  disabled?: boolean;
  separatorBefore?: boolean;
  onSelect: () => void;
}

export function DropdownMenu(props: {
  trigger: JSX.Element;
  items: MenuEntry[];
  class?: string;
}) {
  const [open, setOpen] = createSignal(false);
  return (
    <Popover
      open={open()}
      onOpenChange={setOpen}
      trigger={props.trigger}
      class={cn("min-w-[196px] p-1.5", props.class)}
    >
      <div role="menu" class="flex flex-col gap-0.5">
        <For each={props.items}>
          {(item) => (
            <>
              <Show when={item.separatorBefore}>
                <div class="mx-1.5 my-1 h-px bg-[var(--dial-border-subtle)]" />
              </Show>
              <button
                type="button"
                role="menuitem"
                disabled={item.disabled}
                onClick={() => {
                  setOpen(false);
                  item.onSelect();
                }}
                class={cn(
                  "flex h-[34px] w-full items-center justify-between gap-3 rounded-[6px] px-2.5 text-left text-[13px] font-medium transition-colors",
                  item.danger
                    ? "text-[var(--dial-error)] hover:bg-[var(--dial-error-bg)]"
                    : "text-[var(--dial-text-label)] hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)]",
                  "disabled:pointer-events-none disabled:opacity-38",
                )}
              >
                <span class="truncate">{item.label}</span>
                <Show when={item.shortcut}>
                  <Kbd size="sm">{item.shortcut}</Kbd>
                </Show>
              </button>
            </>
          )}
        </For>
      </div>
    </Popover>
  );
}

export interface CommandAction {
  id: string;
  group: string;
  label: string;
  keywords?: string;
  meta?: string;
  shortcut?: string;
  onSelect: () => void;
}

export function CommandPalette(props: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  actions: CommandAction[];
  placeholder?: string;
}) {
  const [query, setQuery] = createSignal("");
  const [activeIdx, setActiveIdx] = createSignal(0);
  let inputEl: HTMLInputElement | undefined;

  const filtered = createMemo(() => {
    const q = query().trim().toLowerCase();
    if (!q) return props.actions;
    return props.actions.filter(
      (a) =>
        a.label.toLowerCase().includes(q) ||
        a.group.toLowerCase().includes(q) ||
        (a.keywords ?? "").toLowerCase().includes(q),
    );
  });

  const grouped = createMemo(() => {
    const map = new Map<string, CommandAction[]>();
    for (const item of filtered()) {
      const list = map.get(item.group) ?? [];
      list.push(item);
      map.set(item.group, list);
    }
    return [...map.entries()];
  });

  createEffect(
    () => props.open,
    (isOpen) => {
      if (isOpen) {
        setQuery("");
        setActiveIdx(0);
        queueMicrotask(() => inputEl?.focus());
      }
    },
  );

  function selectAction(action: CommandAction) {
    props.onOpenChange(false);
    action.onSelect();
  }

  return (
    <SdkDialog open={props.open} onOpenChange={(next) => props.onOpenChange(next)}>
      <DialogBackdrop class="fixed inset-0 z-50 bg-[var(--dial-backdrop)] backdrop-blur-sm data-[closed]:hidden" />
      <DialogContent class="fixed top-[18vh] left-1/2 z-50 w-[min(560px,calc(100vw-24px))] -translate-x-1/2 overflow-hidden rounded-[var(--dial-radius-modal)] border border-[var(--dial-border-hover)] bg-[var(--dial-bg-panel)] text-[var(--dial-text-primary)] shadow-lg outline-none data-[closed]:hidden">
        <div class="flex h-12 items-center gap-2.5 border-b border-[var(--dial-border-subtle)] px-4">
          <SearchIcon size={16} class="text-[var(--dial-text-tertiary)]" />
          <input
            ref={inputEl}
            type="text"
            value={query()}
            placeholder={props.placeholder ?? "搜索页面、供应商或快捷操作…"}
            onInput={(e) => {
              setQuery(e.currentTarget.value);
              setActiveIdx(0);
            }}
            onKeyDown={(e) => {
              const list = filtered();
              if (e.key === "ArrowDown") {
                e.preventDefault();
                setActiveIdx((i) => (list.length ? (i + 1) % list.length : 0));
              } else if (e.key === "ArrowUp") {
                e.preventDefault();
                setActiveIdx((i) => (list.length ? (i - 1 + list.length) % list.length : 0));
              } else if (e.key === "Enter" && list[activeIdx()]) {
                e.preventDefault();
                selectAction(list[activeIdx()]);
              }
            }}
            class="h-full min-w-0 flex-1 bg-transparent text-sm text-[var(--dial-text-root)] placeholder:text-[var(--dial-text-tertiary)] outline-none"
          />
          <Kbd size="sm">ESC</Kbd>
        </div>

        <div class="max-h-[320px] overflow-y-auto p-2">
          <Show
            when={grouped().length > 0}
            fallback={
              <div class="py-10 text-center text-xs text-[var(--dial-text-tertiary)]">
                没有匹配的命令
              </div>
            }
          >
            <For each={grouped()}>
              {([groupName, items]) => (
                <div class="mb-2 last:mb-0">
                  <div class="px-2.5 pt-1.5 pb-1 font-mono text-[10px] uppercase tracking-[0.04em] text-[var(--dial-text-tertiary)]">
                    {groupName}
                  </div>
                  <For each={items}>
                    {(item) => {
                      const flatIndex = () => filtered().indexOf(item);
                      const active = () => flatIndex() === activeIdx();
                      return (
                        <button
                          type="button"
                          onMouseEnter={() => setActiveIdx(flatIndex())}
                          onClick={() => selectAction(item)}
                          class={cn(
                            "flex h-9 w-full items-center justify-between gap-3 rounded-[var(--dial-radius)] px-2.5 text-left text-[13px] transition-colors",
                            active()
                              ? "bg-[var(--dial-surface-hover)] font-medium text-[var(--dial-text-root)]"
                              : "text-[var(--dial-text-label)]",
                          )}
                        >
                          <span class="truncate">{item.label}</span>
                          <span class="flex shrink-0 items-center gap-2">
                            <Show when={item.meta}>
                              <span class="font-mono text-[11px] text-[var(--dial-text-tertiary)]">
                                {item.meta}
                              </span>
                            </Show>
                            <Show when={item.shortcut}>
                              <Kbd size="sm">{item.shortcut}</Kbd>
                            </Show>
                          </span>
                        </button>
                      );
                    }}
                  </For>
                </div>
              )}
            </For>
          </Show>
        </div>

        <div class="flex items-center justify-between border-t border-[var(--dial-border-subtle)] bg-[var(--dial-surface-subtle)] px-3.5 py-2 text-[11px] text-[var(--dial-text-tertiary)]">
          <span class="flex items-center gap-1.5">
            <Kbd size="sm">↑</Kbd>
            <Kbd size="sm">↓</Kbd>
            切换
          </span>
          <span class="flex items-center gap-1.5">
            <Kbd size="sm">↵</Kbd>
            执行
          </span>
        </div>
      </DialogContent>
    </SdkDialog>
  );
}
