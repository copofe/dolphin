import { Toaster as SonnerToaster, toast } from "sonner";
import { useTheme } from "./theme";

export { toast };

export function Toaster() {
  const { resolvedTheme } = useTheme();
  return (
    <SonnerToaster
      theme={resolvedTheme}
      position="bottom-right"
      richColors
      closeButton
      toastOptions={{
        classNames: {
          toast:
            "!rounded-xl !border !border-border !bg-surface-elevated !text-fg !shadow-md !font-sans !text-[13px]",
          title: "!font-medium !text-fg",
          description: "!text-xs !text-fg-muted",
          closeButton:
            "!border-border !bg-surface !text-fg-muted hover:!bg-surface-hover hover:!text-fg",
        },
      }}
    />
  );
}
