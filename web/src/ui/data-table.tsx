import { useState, type ReactNode } from "react";
import {
  flexRender,
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  useReactTable,
  type ColumnDef,
  type SortingState,
  type VisibilityState,
} from "@tanstack/react-table";
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  ChevronLeft,
  ChevronRight,
  Columns3,
  Search,
  X,
} from "lucide-react";
import { Button } from "./button";
import { cn, isImeSafeEnter } from "./cn";
import { EmptyState, Skeleton } from "./feedback";
import { Input } from "./form";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "./overlays";

// Stable reference prevents TanStack Table from looping pagination resets when data is undefined.
const EMPTY_DATA: never[] = [];

export interface DataTableFilterPill {
  value: string;
  label: string;
  count?: number;
}

export interface DataTableProps<TData> {
  title: string;
  data?: TData[];
  columns: ColumnDef<TData, unknown>[];
  loading?: boolean;
  skeletonRows?: number;
  searchPlaceholder?: string;
  searchable?: boolean;
  searchValue?: string;
  onSearchChange?: (value: string) => void;
  filterPills?: DataTableFilterPill[];
  activeFilter?: string;
  onFilterChange?: (value: string) => void;
  filterSlot?: ReactNode;
  toolbarActions?: ReactNode;
  enableSorting?: boolean;
  enableColumnVisibility?: boolean;
  enablePagination?: boolean;
  pageSize?: number;
  onRowClick?: (row: TData) => void;
  rowClassName?: (row: TData) => string | undefined;
  getRowId?: (row: TData, index: number) => string;
  emptyIcon?: ReactNode;
  emptyTitle?: ReactNode;
  emptyDescription?: ReactNode;
  emptyAction?: ReactNode;
  className?: string;
}

export function DataTable<TData>({
  title,
  data,
  columns,
  loading = false,
  skeletonRows = 5,
  searchPlaceholder = "搜索关键字…",
  searchable = false,
  searchValue,
  onSearchChange,
  filterPills,
  activeFilter,
  onFilterChange,
  filterSlot,
  toolbarActions,
  enableSorting = true,
  enableColumnVisibility = false,
  enablePagination = false,
  pageSize = 20,
  onRowClick,
  rowClassName,
  getRowId,
  emptyIcon,
  emptyTitle = "暂无记录",
  emptyDescription,
  emptyAction,
  className,
}: DataTableProps<TData>) {
  const [sorting, setSorting] = useState<SortingState>([]);
  const [columnVisibility, setColumnVisibility] = useState<VisibilityState>({});
  const [internalSearch, setInternalSearch] = useState("");
  const [sortStatus, setSortStatus] = useState("");

  const controlledSearch = searchValue !== undefined;
  const globalFilter = controlledSearch ? searchValue : internalSearch;
  const setGlobalFilter = (next: string) => {
    if (controlledSearch) {
      onSearchChange?.(next);
    } else {
      setInternalSearch(next);
    }
  };

  const table = useReactTable({
    data: data ?? EMPTY_DATA,
    columns,
    getRowId,
    state: {
      sorting,
      columnVisibility,
      globalFilter: searchable && !controlledSearch ? globalFilter : undefined,
    },
    onSortingChange: setSorting,
    onColumnVisibilityChange: setColumnVisibility,
    onGlobalFilterChange: controlledSearch ? undefined : setInternalSearch,
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: enableSorting ? getSortedRowModel() : undefined,
    getFilteredRowModel:
      searchable && !controlledSearch ? getFilteredRowModel() : undefined,
    getPaginationRowModel: enablePagination ? getPaginationRowModel() : undefined,
    initialState: {
      pagination: { pageIndex: 0, pageSize },
    },
  });

  const rows = table.getRowModel().rows;
  const totalFiltered = table.getFilteredRowModel().rows.length;
  const pageIndex = table.getState().pagination.pageIndex;
  const currentPageSize = table.getState().pagination.pageSize;
  const pageCount = table.getPageCount();
  const visibleColumnCount = table.getVisibleLeafColumns().length || 1;

  const hasToolbar =
    searchable ||
    Boolean(filterPills?.length) ||
    Boolean(filterSlot) ||
    Boolean(toolbarActions) ||
    enableColumnVisibility;

  return (
    <div className={cn("flex flex-col", className)}>
      {hasToolbar && (
        <div className="flex flex-wrap items-center justify-between gap-2.5 border-b border-border-subtle px-4 py-3">
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
            {searchable && (
              <div className="w-full sm:w-64">
                <Input
                  type="search"
                  controlSize="sm"
                  value={globalFilter}
                  onChange={(e) => setGlobalFilter(e.target.value)}
                  onKeyDown={(e) => {
                    if (isImeSafeEnter(e)) e.preventDefault();
                  }}
                  placeholder={searchPlaceholder}
                  aria-label={searchPlaceholder}
                  leadingIcon={<Search />}
                  trailing={
                    globalFilter ? (
                      <button
                        type="button"
                        onClick={() => setGlobalFilter("")}
                        aria-label="清空搜索"
                        className="rounded p-1 text-fg-subtle hover:bg-surface-hover hover:text-fg"
                      >
                        <X className="h-3.5 w-3.5" aria-hidden="true" />
                      </button>
                    ) : undefined
                  }
                />
              </div>
            )}

            {filterPills && filterPills.length > 0 && (
              <div
                role="group"
                aria-label="筛选条件"
                className="flex flex-wrap items-center gap-1"
              >
                {filterPills.map((pill) => {
                  const selected = activeFilter === pill.value;
                  return (
                    <button
                      key={pill.value}
                      type="button"
                      aria-pressed={selected}
                      onClick={() => onFilterChange?.(pill.value)}
                      className={cn(
                        "inline-flex h-7 items-center gap-1.5 rounded-full border px-2.5 text-xs font-medium transition-colors",
                        selected
                          ? "border-accent-border bg-accent-soft text-accent-text"
                          : "border-border bg-surface text-fg-muted hover:bg-surface-hover hover:text-fg",
                      )}
                    >
                      <span>{pill.label}</span>
                      {pill.count !== undefined && (
                        <span className="font-mono text-[10.5px] opacity-80 tabular-nums">
                          {pill.count}
                        </span>
                      )}
                    </button>
                  );
                })}
              </div>
            )}

            {filterSlot}
          </div>

          <div className="flex shrink-0 flex-wrap items-center gap-2">
            {toolbarActions}
            {enableColumnVisibility && (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="outline" size="sm">
                    <Columns3 aria-hidden="true" />
                    <span>列显示</span>
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" className="w-44">
                  <DropdownMenuLabel>显示列</DropdownMenuLabel>
                  <DropdownMenuSeparator />
                  {table
                    .getAllLeafColumns()
                    .filter((col) => col.getCanHide())
                    .map((col) => {
                      const label =
                        typeof col.columnDef.header === "string"
                          ? col.columnDef.header
                          : col.id;
                      return (
                        <DropdownMenuCheckboxItem
                          key={col.id}
                          checked={col.getIsVisible()}
                          onCheckedChange={(checked) =>
                            col.toggleVisibility(Boolean(checked))
                          }
                        >
                          {label}
                        </DropdownMenuCheckboxItem>
                      );
                    })}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </div>
        </div>
      )}

      {/* Single sr-only status announcer for sorting (per sortable-table guidance) */}
      <div role="status" className="sr-only">
        {sortStatus}
      </div>

      <div
        className="w-full overflow-x-auto"
        role="region"
        aria-label={title}
        tabIndex={0}
      >
        <table className="w-full border-separate border-spacing-0 text-left text-[13px]">
          <caption className="sr-only">{title}</caption>
          <thead className="sticky top-0 z-10 bg-surface-subtle">
            {table.getHeaderGroups().map((group) => (
              <tr key={group.id}>
                {group.headers.map((header) => {
                  const canSort = enableSorting && header.column.getCanSort();
                  const sorted = header.column.getIsSorted();
                  const ariaSort =
                    sorted === "asc"
                      ? "ascending"
                      : sorted === "desc"
                        ? "descending"
                        : undefined;
                  const headerText =
                    typeof header.column.columnDef.header === "string"
                      ? header.column.columnDef.header
                      : header.id;

                  return (
                    <th
                      key={header.id}
                      scope="col"
                      aria-sort={ariaSort}
                      className={cn(
                        "border-b border-border text-xs font-medium text-fg-muted whitespace-nowrap",
                        canSort ? "p-0" : "px-4 py-2.5",
                      )}
                    >
                      {header.isPlaceholder ? null : canSort ? (
                        <button
                          type="button"
                          aria-description="Sortable"
                          onClick={(e) => {
                            header.column.getToggleSortingHandler()?.(e);
                            const next = header.column.getNextSortingOrder();
                            setSortStatus(
                              next === "asc"
                                ? `已按${headerText}升序排列`
                                : next === "desc"
                                  ? `已按${headerText}降序排列`
                                  : `已清除${headerText}排序`,
                            );
                          }}
                          className="inline-flex min-h-9 w-full items-center gap-1.5 px-4 py-2 text-left text-xs font-medium text-fg-muted transition-colors hover:text-fg focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-ring"
                        >
                          <span>
                            {flexRender(
                              header.column.columnDef.header,
                              header.getContext(),
                            )}
                          </span>
                          <span
                            className={cn(
                              "inline-flex shrink-0",
                              sorted ? "text-accent-text" : "text-fg-subtle/70",
                            )}
                            aria-hidden="true"
                          >
                            {sorted === "asc" ? (
                              <ArrowUp className="h-3.5 w-3.5" />
                            ) : sorted === "desc" ? (
                              <ArrowDown className="h-3.5 w-3.5" />
                            ) : (
                              <ArrowUpDown className="h-3 w-3" />
                            )}
                          </span>
                        </button>
                      ) : (
                        flexRender(
                          header.column.columnDef.header,
                          header.getContext(),
                        )
                      )}
                    </th>
                  );
                })}
              </tr>
            ))}
          </thead>

          <tbody className="divide-y divide-border-subtle">
            {loading ? (
              Array.from({ length: skeletonRows }).map((_, rowIdx) => (
                <tr key={`skeleton-${rowIdx}`}>
                  {Array.from({ length: visibleColumnCount }).map((_, colIdx) => (
                    <td
                      key={`skeleton-${rowIdx}-${colIdx}`}
                      className="border-b border-border-subtle px-4 py-3"
                    >
                      <Skeleton
                        className={cn(
                          "h-4",
                          colIdx === 0 ? "w-28" : "w-20",
                        )}
                      />
                    </td>
                  ))}
                </tr>
              ))
            ) : rows.length > 0 ? (
              rows.map((row) => (
                <tr
                  key={row.id}
                  onClick={
                    onRowClick ? () => onRowClick(row.original) : undefined
                  }
                  className={cn(
                    "transition-colors hover:bg-surface-hover/70",
                    onRowClick && "cursor-pointer",
                    rowClassName?.(row.original),
                  )}
                >
                  {row.getVisibleCells().map((cell) => (
                    <td
                      key={cell.id}
                      className="border-b border-border-subtle px-4 py-2.5 align-middle text-fg [overflow-wrap:anywhere]"
                    >
                      {flexRender(cell.column.columnDef.cell, cell.getContext())}
                    </td>
                  ))}
                </tr>
              ))
            ) : null}
          </tbody>
        </table>
      </div>

      {!loading && rows.length === 0 && (
        <EmptyState
          compact
          icon={emptyIcon}
          title={emptyTitle}
          description={emptyDescription}
          action={emptyAction}
        />
      )}

      {enablePagination && !loading && totalFiltered > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border-subtle px-4 py-2.5 text-xs text-fg-muted">
          <div className="tabular-nums">
            第{" "}
            <span className="font-mono font-medium text-fg">
              {pageIndex * currentPageSize + 1}–
              {Math.min((pageIndex + 1) * currentPageSize, totalFiltered)}
            </span>{" "}
            条，共{" "}
            <span className="font-mono font-medium text-fg">
              {totalFiltered}
            </span>{" "}
            条
          </div>
          <div className="flex items-center gap-1.5">
            <Button
              variant="outline"
              size="xs"
              disabled={!table.getCanPreviousPage()}
              onClick={() => table.previousPage()}
              aria-label="上一页"
            >
              <ChevronLeft className="h-3.5 w-3.5" aria-hidden="true" />
              <span>上一页</span>
            </Button>
            <span className="px-2 font-mono text-xs tabular-nums text-fg-muted">
              {pageIndex + 1} / {Math.max(1, pageCount)}
            </span>
            <Button
              variant="outline"
              size="xs"
              disabled={!table.getCanNextPage()}
              onClick={() => table.nextPage()}
              aria-label="下一页"
            >
              <span>下一页</span>
              <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}
