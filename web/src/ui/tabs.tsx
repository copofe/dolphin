import * as TabsPrimitive from "@radix-ui/react-tabs";
import {
  createContext,
  useContext,
  type ComponentPropsWithoutRef,
  type ReactNode,
} from "react";
import { cn } from "./cn";

export type TabsVariant = "underline" | "pill";

const TabsVariantContext = createContext<TabsVariant>("underline");

export interface TabsProps
  extends ComponentPropsWithoutRef<typeof TabsPrimitive.Root> {
  variant?: TabsVariant;
}

export function Tabs({
  variant = "underline",
  className,
  ...props
}: TabsProps) {
  return (
    <TabsVariantContext.Provider value={variant}>
      <TabsPrimitive.Root className={cn("flex flex-col gap-4", className)} {...props} />
    </TabsVariantContext.Provider>
  );
}

export interface TabsListProps
  extends ComponentPropsWithoutRef<typeof TabsPrimitive.List> {
  variant?: TabsVariant;
}

export function TabsList({
  variant,
  className,
  ...props
}: TabsListProps) {
  const ctxVariant = useContext(TabsVariantContext);
  const resolved = variant ?? ctxVariant;
  return (
    <TabsPrimitive.List
      className={cn(
        "flex items-center overflow-x-auto",
        resolved === "underline"
          ? "gap-1 border-b border-border"
          : "inline-flex w-fit max-w-full gap-1 rounded-lg border border-border bg-surface-subtle p-1",
        className,
      )}
      {...props}
    />
  );
}

export interface TabsTriggerProps
  extends ComponentPropsWithoutRef<typeof TabsPrimitive.Trigger> {
  icon?: ReactNode;
  badge?: ReactNode;
}

export function TabsTrigger({
  icon,
  badge,
  className,
  children,
  ...props
}: TabsTriggerProps) {
  const variant = useContext(TabsVariantContext);
  return (
    <TabsPrimitive.Trigger
      type="button"
      className={cn(
        "relative inline-flex shrink-0 items-center justify-center gap-1.5 whitespace-nowrap text-[13px] font-medium transition-colors select-none disabled:pointer-events-none disabled:opacity-45 [&_svg]:h-3.5 [&_svg]:w-3.5",
        variant === "underline"
          ? "px-3.5 py-2.5 text-fg-muted hover:text-fg data-[state=active]:text-accent-text after:absolute after:inset-x-0 after:bottom-0 after:h-0.5 after:border-b-2 after:border-transparent data-[state=active]:after:border-accent"
          : "rounded-md px-3 py-1.5 text-fg-muted hover:text-fg data-[state=active]:bg-surface data-[state=active]:text-fg data-[state=active]:shadow-xs",
        className,
      )}
      {...props}
    >
      {icon}
      <span>{children}</span>
      {badge !== undefined && badge !== null && (
        <span className="rounded-full bg-surface-active px-1.5 py-0.5 font-mono text-[10.5px] font-medium leading-none text-fg-muted tabular-nums">
          {badge}
        </span>
      )}
    </TabsPrimitive.Trigger>
  );
}

export function TabsContent({
  className,
  ...props
}: ComponentPropsWithoutRef<typeof TabsPrimitive.Content>) {
  return (
    <TabsPrimitive.Content
      className={cn("outline-none focus-visible:outline-2 focus-visible:outline-ring", className)}
      {...props}
    />
  );
}
