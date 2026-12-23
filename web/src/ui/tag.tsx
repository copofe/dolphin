import { cva, type VariantProps } from "class-variance-authority";
import { Show, omit } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";
import { XIcon } from "./icon";

export const tagVariants = cva(
  "inline-flex items-center gap-1.5 whitespace-nowrap rounded-[6px] font-medium leading-none select-none",
  {
    variants: {
      palette: {
        neutral: "bg-[var(--dial-quiet)] text-[var(--dial-text-label)]",
        purple: "bg-[var(--dial-purple-bg)] text-[var(--dial-purple)]",
        info: "bg-[var(--dial-cyan-bg)] text-[var(--dial-cyan)]",
        mint: "bg-[var(--dial-mint-bg)] text-[var(--dial-mint)]",
        success: "bg-[var(--dial-success-bg)] text-[var(--dial-success)]",
        pink: "bg-[var(--dial-pink-bg)] text-[var(--dial-pink)]",
        orange: "bg-[var(--dial-orange-bg)] text-[var(--dial-orange)]",
        warning: "bg-[var(--dial-warning-bg)] text-[var(--dial-warning)]",
        brown: "bg-[var(--dial-brown-bg)] text-[var(--dial-brown)]",
        danger: "bg-[var(--dial-error-bg)] text-[var(--dial-error)]",
        accent: "bg-[var(--dial-accent-bg)] text-[var(--dial-accent)]",
      },
      size: {
        sm: "h-5 px-1.5 text-[11px]",
        md: "h-6 px-2 text-xs",
      },
    },
    defaultVariants: {
      palette: "neutral",
      size: "md",
    },
  },
);

export type TagPalette = NonNullable<VariantProps<typeof tagVariants>["palette"]>;

export interface TagProps extends JSX.HTMLAttributes<HTMLSpanElement> {
  palette?: TagPalette;
  size?: "sm" | "md";
  dot?: boolean;
  pulse?: boolean;
  icon?: JSX.Element;
  onRemove?: () => void;
  removeLabel?: string;
}

export function Tag(props: TagProps) {
  const rest = omit(
    props,
    "palette",
    "size",
    "dot",
    "pulse",
    "icon",
    "onRemove",
    "removeLabel",
    "class",
    "children",
  );
  return (
    <span
      class={cn(tagVariants({ palette: props.palette ?? "neutral", size: props.size }), props.class)}
      {...rest}
    >
      <Show when={props.dot}>
        <span
          aria-hidden="true"
          class={cn("size-1.5 shrink-0 rounded-full bg-current", props.pulse && "animate-pulse")}
        />
      </Show>
      <Show when={props.icon}>{props.icon}</Show>
      {props.children}
      <Show when={props.onRemove}>
        <button
          type="button"
          aria-label={props.removeLabel ?? "移除标签"}
          onClick={(e) => {
            e.stopPropagation();
            props.onRemove?.();
          }}
          class="-mr-1 inline-flex size-4 items-center justify-center rounded-[4px] opacity-65 transition-opacity hover:bg-black/10 hover:opacity-100 dark:hover:bg-white/10"
        >
          <XIcon size={11} />
        </button>
      </Show>
    </span>
  );
}
