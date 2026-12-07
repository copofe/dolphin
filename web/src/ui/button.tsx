import { forwardRef, type ButtonHTMLAttributes } from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { Loader2 } from "lucide-react";
import { cn } from "./cn";

export const buttonVariants = cva(
  "inline-flex items-center justify-center gap-1.5 whitespace-nowrap rounded-lg text-[13px] font-medium transition-colors select-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-45 [&_svg]:pointer-events-none [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        primary:
          "bg-accent text-accent-fg border border-accent shadow-xs hover:bg-accent-hover hover:border-accent-hover",
        secondary:
          "bg-surface text-fg border border-border-strong shadow-xs hover:bg-surface-hover",
        outline:
          "bg-transparent text-fg border border-border-strong hover:bg-surface-hover",
        ghost:
          "bg-transparent text-fg-muted border border-transparent hover:bg-surface-hover hover:text-fg",
        quiet:
          "bg-transparent text-fg-muted border border-transparent hover:bg-surface-hover hover:text-fg",
        danger:
          "bg-danger-bg text-danger-text border border-danger-border hover:bg-danger hover:text-danger-fg hover:border-danger",
        "danger-solid":
          "bg-danger text-danger-fg border border-danger shadow-xs hover:bg-danger-hover hover:border-danger-hover",
      },
      size: {
        xs: "h-7 px-2 text-xs rounded-md [&_svg]:h-3.5 [&_svg]:w-3.5",
        sm: "h-8 px-2.5 text-xs [&_svg]:h-3.5 [&_svg]:w-3.5",
        md: "h-9 px-3.5 text-[13px] [&_svg]:h-4 [&_svg]:w-4",
        lg: "h-10 px-4 text-sm [&_svg]:h-4 [&_svg]:w-4",
        icon: "h-9 w-9 p-0 [&_svg]:h-4 [&_svg]:w-4",
        "icon-sm": "h-8 w-8 p-0 [&_svg]:h-3.5 [&_svg]:w-3.5",
      },
    },
    defaultVariants: {
      variant: "secondary",
      size: "md",
    },
  },
);

export interface ButtonProps
  extends ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  loading?: boolean;
}

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(
  function Button(
    {
      variant,
      size,
      loading = false,
      disabled,
      className,
      type = "button",
      children,
      ...props
    },
    ref,
  ) {
    return (
      <button
        ref={ref}
        type={type}
        disabled={disabled || loading}
        aria-busy={loading || undefined}
        className={cn(buttonVariants({ variant, size }), className)}
        {...props}
      >
        {loading && <Loader2 className="animate-spin" aria-hidden="true" />}
        {children}
      </button>
    );
  },
);
