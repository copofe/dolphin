import {
  Tabs as SdkTabs,
  TabsList as SdkTabsList,
  TabsPanel,
  TabsTab,
} from "@ui-sdk/solid/tabs";
import { createContext, useContext } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";

const TabsVariantContext = createContext<() => "underline" | "pill">(() => "underline");

export interface TabsProps {
  value?: string;
  defaultValue?: string;
  onValueChange?: (value: string) => void;
  variant?: "underline" | "pill";
  children?: JSX.Element;
  class?: string;
}

export function Tabs(props: TabsProps) {
  return (
    <TabsVariantContext value={() => props.variant ?? "underline"}>
      <SdkTabs
        value={props.value}
        defaultValue={props.defaultValue}
        onValueChange={(v) => {
          if (v !== null) props.onValueChange?.(v);
        }}
        class={cn("flex flex-col gap-4", props.class)}
      >
        {props.children}
      </SdkTabs>
    </TabsVariantContext>
  );
}

export function TabsList(props: {
  children?: JSX.Element;
  class?: string;
  "aria-label"?: string;
}) {
  const variant = useContext(TabsVariantContext);
  return (
    <SdkTabsList
      aria-label={props["aria-label"]}
      class={cn(
        variant() === "pill"
          ? "inline-flex w-fit items-center gap-1 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] p-[3px]"
          : "flex items-center gap-5 border-b border-[var(--dial-border-subtle)]",
        props.class,
      )}
    >
      {props.children}
    </SdkTabsList>
  );
}

export function TabsTrigger(props: {
  value: string;
  disabled?: boolean;
  children?: JSX.Element;
  class?: string;
}) {
  const variant = useContext(TabsVariantContext);
  return (
    <TabsTab
      value={props.value}
      disabled={props.disabled}
      class={cn(
        "inline-flex items-center gap-1.5 whitespace-nowrap text-[13px] font-medium transition-colors select-none",
        "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-38",
        variant() === "pill"
          ? "h-[30px] rounded-[6px] px-3 text-[var(--dial-text-label)] hover:text-[var(--dial-text-primary)] data-[selected]:bg-[var(--dial-surface-active)] data-[selected]:text-[var(--dial-text-root)]"
          : "-mb-px border-b-2 border-transparent px-0.5 py-2.5 text-[var(--dial-text-secondary)] hover:text-[var(--dial-text-primary)] data-[selected]:border-[var(--dial-text-root)] data-[selected]:font-semibold data-[selected]:text-[var(--dial-text-root)]",
        props.class,
      )}
    >
      {props.children}
    </TabsTab>
  );
}

export function TabsContent(props: {
  value: string;
  keepMounted?: boolean;
  children?: JSX.Element;
  class?: string;
}) {
  return (
    <TabsPanel
      value={props.value}
      keepMounted={props.keepMounted}
      class={cn("outline-none [&[hidden]]:hidden [&[inert]]:hidden", props.class)}
    >
      {props.children}
    </TabsPanel>
  );
}
