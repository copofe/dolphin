import { Button as SdkButton } from "@ui-sdk/solid/button";
import { cva, type VariantProps } from "class-variance-authority";
import { Show, omit } from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";

export const buttonVariants = cva(
  [
    "dial-press inline-flex items-center justify-center gap-1.5 whitespace-nowrap select-none",
    "rounded-[var(--dial-radius)] border border-transparent font-medium tracking-[-0.005em]",
    "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
    "disabled:pointer-events-none disabled:opacity-38",
    "[&_svg]:size-4 [&_svg]:shrink-0",
  ].join(" "),
  {
    variants: {
      variant: {
        primary:
          "bg-[var(--dial-inverse)] text-[var(--dial-inverse-fg)] font-semibold hover:bg-[var(--dial-inverse-hover)]",
        quiet:
          "bg-[var(--dial-quiet)] text-[var(--dial-text-primary)] hover:bg-[var(--dial-quiet-hover)] active:bg-[var(--dial-surface-active)]",
        surface:
          "bg-[var(--dial-surface)] text-[var(--dial-text-label)] hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-primary)] active:bg-[var(--dial-surface-active)]",
        ghost:
          "bg-transparent text-[var(--dial-text-label)] hover:bg-[var(--dial-surface)] hover:text-[var(--dial-text-primary)] active:bg-[var(--dial-surface-hover)]",
        danger:
          "bg-[var(--dial-error-bg)] text-[var(--dial-error)] hover:bg-[var(--dial-error)] hover:text-white",
        accent:
          "bg-[var(--dial-accent)] text-[var(--dial-accent-fg)] hover:bg-[var(--dial-accent-hover)]",
      },
      size: {
        sm: "h-[30px] px-2.5 text-xs [&_svg]:size-3.5",
        md: "h-9 px-3.5 text-[13px]",
        lg: "h-10 px-4 text-sm",
        icon: "dial-press-icon size-9 p-0",
        "icon-sm": "dial-press-icon size-[30px] p-0 [&_svg]:size-3.5",
      },
    },
    defaultVariants: {
      variant: "surface",
      size: "md",
    },
  },
);

export type ButtonVariantProps = VariantProps<typeof buttonVariants>;

export interface ButtonProps
  extends Omit<JSX.ButtonHTMLAttributes<HTMLButtonElement>, "type">,
    ButtonVariantProps {
  type?: "button" | "submit" | "reset";
  loading?: boolean;
}

export function Button(props: ButtonProps) {
  const rest = omit(props, "variant", "size", "loading", "class", "disabled", "children", "type");
  return (
    <SdkButton
      type={props.type ?? "button"}
      disabled={props.disabled || props.loading}
      aria-busy={props.loading ? "true" : undefined}
      class={cn(buttonVariants({ variant: props.variant, size: props.size }), props.class)}
      {...(rest as any)}
    >
      <Show when={props.loading}>
        <span
          aria-hidden="true"
          class="size-3.5 animate-spin rounded-full border-[1.6px] border-current border-r-transparent"
        />
      </Show>
      {props.children}
    </SdkButton>
  );
}

export interface IconButtonProps extends Omit<ButtonProps, "size"> {
  size?: "sm" | "md";
  shape?: "square" | "rounded";
  floating?: boolean;
}

export function IconButton(props: IconButtonProps) {
  const rest = omit(props, "size", "shape", "floating", "class");
  return (
    <Button
      size={props.size === "sm" ? "icon-sm" : "icon"}
      class={cn(
        props.shape === "rounded" && "rounded-full",
        props.floating && "border-[var(--dial-border-hover)] shadow-md",
        props.class,
      )}
      {...rest}
    />
  );
}

export function ButtonGroup(props: {
  children?: JSX.Element;
  class?: string;
  align?: "start" | "end" | "stretch";
}) {
  return (
    <div
      role="group"
      class={cn(
        "flex items-center gap-[var(--dial-row-gap)]",
        props.align === "end" && "justify-end",
        props.align === "stretch" && "[&>*]:flex-1",
        props.class,
      )}
    >
      {props.children}
    </div>
  );
}
