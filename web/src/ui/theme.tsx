import {
  createContext,
  createEffect,
  createMemo,
  createSignal,
  onCleanup,
  useContext,
  type Accessor,
} from "solid-js";
import type { JSX } from "@solidjs/web";
import { cn } from "./cn";
import { MonitorIcon, MoonIcon, SunIcon } from "./icon";

export type ThemePreference = "system" | "light" | "dark";
export type ResolvedTheme = "light" | "dark";

const STORAGE_KEY = "vg-theme";

function readStored(): ThemePreference {
  if (typeof window === "undefined") return "system";
  try {
    const v = window.localStorage.getItem(STORAGE_KEY);
    if (v === "light" || v === "dark") return v;
  } catch {}
  return "system";
}

function readOsDark(): boolean {
  if (typeof window === "undefined" || !window.matchMedia) return false;
  return window.matchMedia("(prefers-color-scheme: dark)").matches;
}

interface ThemeContextValue {
  theme: Accessor<ThemePreference>;
  resolvedTheme: Accessor<ResolvedTheme>;
  setTheme: (next: ThemePreference) => void;
  cycleTheme: () => void;
}

const ThemeContext = createContext<ThemeContextValue>();

export function ThemeProvider(props: { children?: JSX.Element }) {
  const [theme, setThemeState] = createSignal<ThemePreference>(readStored());
  const [osDark, setOsDark] = createSignal<boolean>(readOsDark());

  const resolvedTheme = createMemo<ResolvedTheme>(() => {
    const t = theme();
    if (t === "dark") return "dark";
    if (t === "light") return "light";
    return osDark() ? "dark" : "light";
  });

  if (typeof window !== "undefined" && window.matchMedia) {
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = (e: MediaQueryListEvent) => setOsDark(e.matches);
    mq.addEventListener("change", onChange);
    onCleanup(() => mq.removeEventListener("change", onChange));
  }

  createEffect(
    () => [theme(), resolvedTheme()] as const,
    ([pref, resolved]) => {
      if (typeof document === "undefined") return;
      const root = document.documentElement;
      root.classList.toggle("dark", resolved === "dark");
      root.classList.toggle("light", pref === "light");
      root.dataset.theme = pref;
      const meta = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]');
      if (meta) meta.content = pref === "system" ? "light dark" : pref;
      try {
        window.localStorage.setItem(STORAGE_KEY, pref);
      } catch {}
    },
  );

  function setTheme(next: ThemePreference) {
    setThemeState(next);
  }

  function cycleTheme() {
    setThemeState((cur) => (cur === "system" ? "light" : cur === "light" ? "dark" : "system"));
  }

  return (
    <ThemeContext value={{ theme, resolvedTheme, setTheme, cycleTheme }}>
      {props.children}
    </ThemeContext>
  );
}

export function useTheme(): ThemeContextValue {
  const ctx = useContext(ThemeContext);
  if (!ctx) {
    return {
      theme: () => "system",
      resolvedTheme: () => "light",
      setTheme: () => {},
      cycleTheme: () => {},
    };
  }
  return ctx;
}

const LABELS: Record<ThemePreference, string> = {
  system: "跟随系统",
  light: "浅色",
  dark: "深色",
};

export function ThemeToggle(props: { variant?: "compact" | "full"; class?: string }) {
  const { theme, cycleTheme } = useTheme();
  const label = () => `主题：${LABELS[theme()]}，点击切换`;

  return (
    <button
      type="button"
      onClick={cycleTheme}
      aria-label={label()}
      title={label()}
      class={cn(
        "dial-press inline-flex items-center justify-center gap-2 rounded-[var(--dial-radius)] bg-[var(--dial-surface)] text-[13px] font-medium text-[var(--dial-text-label)] transition-colors hover:bg-[var(--dial-surface-hover)] hover:text-[var(--dial-text-root)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
        props.variant === "compact" ? "size-8 p-0" : "h-9 w-full justify-between px-3",
        props.class,
      )}
    >
      {props.variant === "compact" ? (
        theme() === "dark" ? (
          <MoonIcon size={15} />
        ) : theme() === "light" ? (
          <SunIcon size={15} />
        ) : (
          <MonitorIcon size={15} />
        )
      ) : (
        <>
          <span class="flex items-center gap-2">
            {theme() === "dark" ? (
              <MoonIcon size={15} />
            ) : theme() === "light" ? (
              <SunIcon size={15} />
            ) : (
              <MonitorIcon size={15} />
            )}
            <span>外观主题</span>
          </span>
          <span class="font-mono text-xs text-[var(--dial-text-tertiary)]">
            {LABELS[theme()]}
          </span>
        </>
      )}
    </button>
  );
}
