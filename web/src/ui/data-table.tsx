import { For, Show, createMemo, createSignal } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";
import { Checkbox } from "./checkbox";

export interface DataTableColumn<T> {
  id: string;
  header: string;
  align?: "left" | "right";
  sortable?: boolean;
  sortValue?: (row: T) => string | number;
  cell: (row: T) => JSX.Element;
  class?: string;
}

export interface DataTableProps<T> {
  data: readonly T[];
  columns: DataTableColumn<T>[];
  rowKey?: (row: T, index: number) => string;
  selectable?: boolean;
  selectedKeys?: Set<string>;
  onSelectChange?: (keys: Set<string>) => void;
  empty?: JSX.Element;
  "aria-label"?: string;
  class?: string;
  tableClass?: string;
}

export function DataTable<T>(props: DataTableProps<T>) {
  const [sortCol, setSortCol] = createSignal<string | null>(null);
  const [sortDir, setSortDir] = createSignal<"asc" | "desc">("asc");

  const sorted = createMemo(() => {
    const colId = sortCol();
    if (!colId) return props.data;
    const col = props.columns.find((c) => c.id === colId);
    if (!col?.sortValue) return props.data;
    const dir = sortDir() === "asc" ? 1 : -1;
    return [...props.data].sort((a, b) => {
      const av = col.sortValue!(a);
      const bv = col.sortValue!(b);
      if (av < bv) return -1 * dir;
      if (av > bv) return 1 * dir;
      return 0;
    });
  });

  function toggleSort(colId: string) {
    if (sortCol() === colId) {
      setSortDir((d) => (d === "asc" ? "desc" : "asc"));
    } else {
      setSortCol(colId);
      setSortDir("asc");
    }
  }

  const allSelected = createMemo(() => {
    if (!props.selectable || !props.selectedKeys || props.data.length === 0) return false;
    return props.data.every((r, i) =>
      props.selectedKeys!.has(props.rowKey ? props.rowKey(r, i) : String(i)),
    );
  });

  const someSelected = createMemo(() => {
    if (!props.selectable || !props.selectedKeys || props.data.length === 0) return false;
    return !allSelected() && props.selectedKeys.size > 0;
  });

  function toggleAll(checked: boolean) {
    if (!props.onSelectChange) return;
    if (!checked) {
      props.onSelectChange(new Set());
      return;
    }
    const next = new Set<string>();
    props.data.forEach((r, i) => next.add(props.rowKey ? props.rowKey(r, i) : String(i)));
    props.onSelectChange(next);
  }

  function toggleRow(key: string, checked: boolean) {
    if (!props.onSelectChange) return;
    const next = new Set(props.selectedKeys ?? []);
    if (checked) next.add(key);
    else next.delete(key);
    props.onSelectChange(next);
  }

  return (
    <div
      class={cn(
        "overflow-x-auto rounded-[var(--dial-radius-panel)] border border-[var(--dial-border-subtle)] bg-[var(--dial-bg-elevated)]",
        props.class,
      )}
    >
      <table
        aria-label={props["aria-label"]}
        class={cn("w-full border-collapse text-left text-[13px]", props.tableClass)}
      >
        <thead>
          <tr class="border-b border-[var(--dial-border-subtle)] bg-[var(--dial-surface-subtle)]">
            <Show when={props.selectable}>
              <th class="w-10 px-3.5 py-2.5">
                <Checkbox
                  checked={allSelected()}
                  indeterminate={someSelected()}
                  aria-label="全选"
                  onCheckedChange={toggleAll}
                />
              </th>
            </Show>
            <For each={props.columns}>
              {(col) => (
                <th
                  class={cn(
                    "px-3.5 py-2.5 font-mono text-[11px] font-medium uppercase tracking-[0.03em] text-[var(--dial-text-tertiary)]",
                    col.align === "right" && "text-right",
                    col.class,
                  )}
                >
                  <Show when={col.sortable && col.sortValue} fallback={col.header}>
                    <button
                      type="button"
                      onClick={() => toggleSort(col.id)}
                      class="inline-flex items-center gap-1 hover:text-[var(--dial-text-primary)]"
                    >
                      {col.header}
                      <span class="text-[10px]">
                        {sortCol() === col.id ? (sortDir() === "asc" ? "▴" : "▾") : "↕"}
                      </span>
                    </button>
                  </Show>
                </th>
              )}
            </For>
          </tr>
        </thead>
        <tbody>
          <For
            each={sorted()}
            fallback={
              <tr>
                <td
                  colspan={props.columns.length + (props.selectable ? 1 : 0)}
                  class="px-4 py-10 text-center text-xs text-[var(--dial-text-tertiary)]"
                >
                  {props.empty ?? "暂无数据"}
                </td>
              </tr>
            }
          >
            {(row, idx) => {
              const key = () => (props.rowKey ? props.rowKey(row, idx()) : String(idx()));
              const isSelected = () => Boolean(props.selectedKeys?.has(key()));
              return (
                <tr
                  class={cn(
                    "border-b border-[var(--dial-border-subtle)] transition-colors last:border-b-0",
                    isSelected() ? "bg-[var(--dial-quiet)]" : "hover:bg-[var(--dial-surface)]",
                  )}
                >
                  <Show when={props.selectable}>
                    <td class="w-10 px-3.5 py-3">
                      <Checkbox
                        checked={isSelected()}
                        aria-label={`选择第 ${idx() + 1} 行`}
                        onCheckedChange={(c) => toggleRow(key(), c)}
                      />
                    </td>
                  </Show>
                  <For each={props.columns}>
                    {(col) => (
                      <td
                        class={cn(
                          "px-3.5 py-3 align-middle text-[var(--dial-text-primary)]",
                          col.align === "right" && "text-right",
                          col.class,
                        )}
                      >
                        {col.cell(row)}
                      </td>
                    )}
                  </For>
                </tr>
              );
            }}
          </For>
        </tbody>
      </table>
    </div>
  );
}
