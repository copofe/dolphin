import {
  forwardRef,
  type InputHTMLAttributes,
  type ReactNode,
  type SelectHTMLAttributes,
  type TextareaHTMLAttributes,
} from "react";
import { ChevronDown } from "lucide-react";
import { cn } from "./cn";

const CONTROL_BASE =
  "w-full min-w-0 rounded-lg border border-border-strong bg-surface text-[13px] text-fg placeholder:text-fg-subtle transition-colors focus:border-accent focus:outline-none focus:ring-2 focus:ring-accent/20 disabled:cursor-not-allowed disabled:opacity-50";

export interface InputProps extends InputHTMLAttributes<HTMLInputElement> {
  mono?: boolean;
  invalid?: boolean;
  leadingIcon?: ReactNode;
  trailing?: ReactNode;
  controlSize?: "sm" | "md";
}

export const Input = forwardRef<HTMLInputElement, InputProps>(function Input(
  {
    mono,
    invalid,
    leadingIcon,
    trailing,
    controlSize = "md",
    className,
    ...props
  },
  ref,
) {
  const height = controlSize === "sm" ? "h-8 text-xs" : "h-9";
  if (!leadingIcon && !trailing) {
    return (
      <input
        ref={ref}
        aria-invalid={invalid || undefined}
        className={cn(
          "vg-bare",
          CONTROL_BASE,
          height,
          "px-3",
          mono && "font-mono",
          invalid && "border-danger focus:border-danger focus:ring-danger/20",
          className,
        )}
        {...props}
      />
    );
  }

  return (
    <div className="relative flex w-full items-center">
      {leadingIcon && (
        <span
          className="pointer-events-none absolute left-2.5 flex items-center text-fg-subtle [&_svg]:h-4 [&_svg]:w-4"
          aria-hidden="true"
        >
          {leadingIcon}
        </span>
      )}
      <input
        ref={ref}
        aria-invalid={invalid || undefined}
        className={cn(
          "vg-bare",
          CONTROL_BASE,
          height,
          leadingIcon ? "pl-8.5" : "pl-3",
          trailing ? "pr-9" : "pr-3",
          mono && "font-mono",
          invalid && "border-danger focus:border-danger focus:ring-danger/20",
          className,
        )}
        {...props}
      />
      {trailing && (
        <div className="absolute right-1.5 flex items-center">{trailing}</div>
      )}
    </div>
  );
});

export interface TextareaProps
  extends TextareaHTMLAttributes<HTMLTextAreaElement> {
  mono?: boolean;
  invalid?: boolean;
}

export const Textarea = forwardRef<HTMLTextAreaElement, TextareaProps>(
  function Textarea({ mono, invalid, className, rows = 3, ...props }, ref) {
    return (
      <textarea
        ref={ref}
        rows={rows}
        aria-invalid={invalid || undefined}
        className={cn(
          "vg-bare",
          CONTROL_BASE,
          "px-3 py-2 leading-relaxed",
          mono && "font-mono text-xs",
          invalid && "border-danger focus:border-danger focus:ring-danger/20",
          className,
        )}
        {...props}
      />
    );
  },
);

export interface SelectOption {
  value: string;
  label: string;
  disabled?: boolean;
}

export interface SelectProps extends SelectHTMLAttributes<HTMLSelectElement> {
  mono?: boolean;
  invalid?: boolean;
  options?: SelectOption[];
  placeholder?: string;
  controlSize?: "sm" | "md";
}

export const Select = forwardRef<HTMLSelectElement, SelectProps>(
  function Select(
    {
      mono,
      invalid,
      options,
      placeholder,
      controlSize = "md",
      className,
      children,
      ...props
    },
    ref,
  ) {
    const height = controlSize === "sm" ? "h-8 text-xs" : "h-9";
    return (
      <div className="relative flex w-full items-center">
        <select
          ref={ref}
          aria-invalid={invalid || undefined}
          className={cn(
            "vg-bare",
            CONTROL_BASE,
            height,
            "appearance-none pl-3 pr-8",
            mono && "font-mono",
            invalid && "border-danger focus:border-danger focus:ring-danger/20",
            className,
          )}
          {...props}
        >
          {placeholder !== undefined && <option value="">{placeholder}</option>}
          {options
            ? options.map((opt) => (
                <option key={opt.value} value={opt.value} disabled={opt.disabled}>
                  {opt.label}
                </option>
              ))
            : children}
        </select>
        <ChevronDown
          className="pointer-events-none absolute right-2.5 h-4 w-4 text-fg-subtle"
          aria-hidden="true"
        />
      </div>
    );
  },
);

export interface SwitchProps
  extends Omit<InputHTMLAttributes<HTMLInputElement>, "type" | "onChange"> {
  label?: ReactNode;
  description?: ReactNode;
  onCheckedChange?: (checked: boolean) => void;
  onChange?: InputHTMLAttributes<HTMLInputElement>["onChange"];
}

export const Switch = forwardRef<HTMLInputElement, SwitchProps>(function Switch(
  {
    label,
    description,
    onCheckedChange,
    onChange,
    className,
    ...props
  },
  ref,
) {
  const input = (
    <input
      ref={ref}
      type="checkbox"
      role="switch"
      className={cn("vg-switch", !label && className)}
      onChange={(e) => {
        onChange?.(e);
        onCheckedChange?.(e.target.checked);
      }}
      {...props}
    />
  );

  if (!label) return input;

  if (description) {
    return (
      <div className={cn("flex items-start gap-2.5", className)}>
        <label className="check-line">
          {input}
          {label}
        </label>
        <p className="text-xs text-fg-subtle">{description}</p>
      </div>
    );
  }

  return (
    <label className={cn("check-line", className)}>
      {input}
      {label}
    </label>
  );
});

export interface CheckboxProps
  extends Omit<InputHTMLAttributes<HTMLInputElement>, "type" | "onChange"> {
  label?: ReactNode;
  onCheckedChange?: (checked: boolean) => void;
  onChange?: InputHTMLAttributes<HTMLInputElement>["onChange"];
}

export const Checkbox = forwardRef<HTMLInputElement, CheckboxProps>(
  function Checkbox({ label, onCheckedChange, onChange, className, ...props }, ref) {
    const input = (
      <input
        ref={ref}
        type="checkbox"
        className={cn(
          "h-4 w-4 shrink-0 rounded border-border-strong accent-accent cursor-pointer disabled:cursor-not-allowed",
          !label && className,
        )}
        onChange={(e) => {
          onChange?.(e);
          onCheckedChange?.(e.target.checked);
        }}
        {...props}
      />
    );

    if (!label) return input;

    return (
      <label className={cn("check-line", className)}>
        {input}
        {label}
      </label>
    );
  },
);

export interface FormFieldProps {
  label: string;
  htmlFor?: string;
  required?: boolean;
  hint?: ReactNode;
  error?: ReactNode;
  mono?: boolean;
  className?: string;
  children: ReactNode;
}

export function FormField({
  label,
  htmlFor,
  required = false,
  hint,
  error,
  mono = false,
  className,
  children,
}: FormFieldProps) {
  const labelStyle = cn(
    "text-[12.5px] font-medium text-fg-muted leading-none",
    mono && "font-mono",
    required && "after:ml-0.5 after:text-danger-text after:content-['*']",
  );

  return (
    <div className={cn("flex flex-col gap-1.5", className)}>
      {htmlFor ? (
        <>
          <label htmlFor={htmlFor} className={labelStyle}>
            {label}
          </label>
          {children}
        </>
      ) : (
        <label className="flex flex-col gap-1.5">
          <span className={labelStyle}>{label}</span>
          {children}
        </label>
      )}
      {error ? (
        <p className="text-xs text-danger-text" role="alert">
          {error}
        </p>
      ) : hint ? (
        <p className="text-xs text-fg-subtle">{hint}</p>
      ) : null}
    </div>
  );
}

export function FieldGroup({
  columns = 2,
  className,
  children,
}: {
  columns?: 1 | 2 | 3;
  className?: string;
  children: ReactNode;
}) {
  const cols = {
    1: "grid-cols-1",
    2: "grid-cols-1 sm:grid-cols-2",
    3: "grid-cols-1 sm:grid-cols-2 lg:grid-cols-3",
  }[columns];
  return <div className={cn("grid gap-3.5", cols, className)}>{children}</div>;
}
