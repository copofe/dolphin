import { For, Show } from "solid-js";
import { cn } from "./cn";
import { ChevronLeftIcon, ChevronRightIcon } from "./icon";

export interface BreadcrumbItem {
  label: string;
  href?: string;
  onClick?: () => void;
}

export function Breadcrumb(props: { items: BreadcrumbItem[]; class?: string }) {
  return (
    <nav
      aria-label="面包屑导航"
      class={cn(
        "inline-flex h-9 items-center gap-2 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] px-3.5 text-[13px]",
        props.class,
      )}
    >
      <For each={props.items}>
        {(item, idx) => {
          const isLast = () => idx() === props.items.length - 1;
          return (
            <>
              <Show when={idx() > 0}>
                <span aria-hidden="true" class="text-xs text-[var(--dial-text-tertiary)]">
                  /
                </span>
              </Show>
              <Show
                when={!isLast() && (item.href || item.onClick)}
                fallback={
                  <span
                    aria-current={isLast() ? "page" : undefined}
                    class={cn(
                      isLast()
                        ? "font-semibold text-[var(--dial-text-root)]"
                        : "text-[var(--dial-text-secondary)]",
                    )}
                  >
                    {item.label}
                  </span>
                }
              >
                <Show
                  when={item.href}
                  fallback={
                    <button
                      type="button"
                      onClick={item.onClick}
                      class="text-[var(--dial-text-secondary)] transition-colors hover:text-[var(--dial-text-root)]"
                    >
                      {item.label}
                    </button>
                  }
                >
                  <a
                    href={item.href}
                    class="text-[var(--dial-text-secondary)] transition-colors hover:text-[var(--dial-text-root)]"
                  >
                    {item.label}
                  </a>
                </Show>
              </Show>
            </>
          );
        }}
      </For>
    </nav>
  );
}

export interface PaginationProps {
  page: number;
  totalPages: number;
  totalItems?: number;
  onPageChange: (page: number) => void;
  class?: string;
}

export function Pagination(props: PaginationProps) {
  const pages = () => {
    const total = Math.max(1, props.totalPages);
    const cur = props.page;
    if (total <= 5) return Array.from({ length: total }, (_, i) => i + 1);
    const list: (number | "...")[] = [1];
    if (cur > 3) list.push("...");
    for (let p = Math.max(2, cur - 1); p <= Math.min(total - 1, cur + 1); p++) list.push(p);
    if (cur < total - 2) list.push("...");
    list.push(total);
    return list;
  };

  return (
    <div class={cn("flex items-center justify-between gap-3", props.class)}>
      <div class="flex items-center gap-1">
        <button
          type="button"
          disabled={props.page <= 1}
          aria-label="上一页"
          onClick={() => props.onPageChange(props.page - 1)}
          class="dial-press inline-flex size-8 items-center justify-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] text-[var(--dial-text-label)] hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)] disabled:pointer-events-none disabled:opacity-35"
        >
          <ChevronLeftIcon size={14} />
        </button>
        <For each={pages()}>
          {(item) =>
            item === "..." ? (
              <span class="inline-flex size-8 items-center justify-center font-mono text-xs text-[var(--dial-text-tertiary)]">
                …
              </span>
            ) : (
              <button
                type="button"
                aria-current={item === props.page ? "page" : undefined}
                onClick={() => props.onPageChange(item)}
                class={cn(
                  "dial-press inline-flex h-8 min-w-8 items-center justify-center rounded-[var(--dial-radius)] px-2 font-mono text-xs font-medium tabular-nums",
                  item === props.page
                    ? "bg-[var(--dial-inverse)] font-semibold text-[var(--dial-inverse-fg)]"
                    : "bg-[var(--dial-surface)] text-[var(--dial-text-label)] hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)]",
                )}
              >
                {item}
              </button>
            )
          }
        </For>
        <button
          type="button"
          disabled={props.page >= props.totalPages}
          aria-label="下一页"
          onClick={() => props.onPageChange(props.page + 1)}
          class="dial-press inline-flex size-8 items-center justify-center rounded-[var(--dial-radius)] bg-[var(--dial-surface)] text-[var(--dial-text-label)] hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)] disabled:pointer-events-none disabled:opacity-35"
        >
          <ChevronRightIcon size={14} />
        </button>
      </div>
      <Show when={props.totalItems !== undefined}>
        <span class="font-mono text-xs tabular-nums text-[var(--dial-text-tertiary)]">
          共 {props.totalItems} 条
        </span>
      </Show>
    </div>
  );
}
