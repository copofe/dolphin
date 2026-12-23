import { useLocation } from "@solidjs/router";
import { For, createEffect, createSignal, onCleanup } from "solid-js";
import type { JSX } from "@solidjs/web";
import {
  ActivityIcon,
  AudioLinesIcon,
  Avatar,
  BlocksIcon,
  Button,
  DolphinIcon,
  Drawer,
  GitBranchIcon,
  KeyRoundIcon,
  LogOutIcon,
  MenuIcon,
  MicIcon,
  PlugIcon,
  SettingsIcon,
  SparklesIcon,
  ThemeToggle,
  WandIcon,
  cn,
  type IconComponent,
} from "../ui";
import { PageBoundary } from "./RequestState";

interface NavItemDef {
  to: string;
  label: string;
  icon: IconComponent;
}

const sections: { name: string; items: NavItemDef[] }[] = [
  {
    name: "工作台",
    items: [
      { to: "/playground", label: "文字转语音", icon: AudioLinesIcon },
      { to: "/voices", label: "音色库", icon: SparklesIcon },
      { to: "/voices/new", label: "新建音色", icon: WandIcon },
      { to: "/asr", label: "语音转文字", icon: MicIcon },
    ],
  },
  {
    name: "网关管理",
    items: [
      { to: "/providers", label: "供应商", icon: BlocksIcon },
      { to: "/routes", label: "模型路由", icon: GitBranchIcon },
      { to: "/keys", label: "API 密钥", icon: KeyRoundIcon },
      { to: "/usage", label: "用量与延迟", icon: ActivityIcon },
      { to: "/plugins", label: "插件", icon: PlugIcon },
      { to: "/system", label: "操作日志", icon: SettingsIcon },
    ],
  },
];

const STUDIO_ROUTES = new Set([
  "/playground",
  "/voices",
  "/voices/new",
  "/asr",
  "/providers",
  "/routes",
  "/keys",
  "/usage",
  "/plugins",
  "/system",
]);

export function Brand() {
  return (
    <span class="inline-flex items-center gap-[9px] text-[15px] font-semibold tracking-[-0.02em] text-[var(--dial-text-root)]">
      <span class="grid size-[26px] place-items-center rounded-[7px] bg-[var(--dial-inverse)] text-[var(--dial-inverse-fg)]">
        <DolphinIcon size={17} />
      </span>
      Dolphin
    </span>
  );
}

export interface AppShellProps {
  username: string;
  loggingOut: boolean;
  onLogout: () => void;
  children?: JSX.Element;
}

// @elyx design/screens/layout.elyx#AppLayoutLight
export function AppShell(props: AppShellProps) {
  const location = useLocation();
  const [navOpen, setNavOpen] = createSignal(false);
  const [accountOpen, setAccountOpen] = createSignal(false);
  let mainEl: HTMLElement | undefined;
  let accountTriggerEl: HTMLButtonElement | undefined;
  let accountPopoverEl: HTMLDivElement | undefined;
  let logoutItemEl: HTMLButtonElement | undefined;
  let closeTimer: number | undefined;
  let enterMenuOnOpen = false;
  let restoreFocusOnClose = false;

  const accountPopoverId = "dolphin-account-popover";
  const hasNativePopover = () => typeof accountPopoverEl?.showPopover === "function";
  const supportsAnchorArea = () =>
    typeof CSS !== "undefined" && typeof CSS.supports === "function" && CSS.supports("position-area: block-start");

  const isCurrent = (to: string) => {
    const p = location.pathname;
    return p === `/admin${to}` || p === to;
  };

  const isStudioRoute = () => {
    const p = location.pathname.replace(/^\/admin/, "") || "/";
    return STUDIO_ROUTES.has(p);
  };

  createEffect(
    () => [location.pathname, location.search] as const,
    ([pathname]) => {
      const page = sections
        .flatMap((s) => s.items)
        .find((item) => pathname === `/admin${item.to}` || pathname === item.to);
      if (page) document.title = `${page.label} · Dolphin`;
      mainEl?.focus({ preventScroll: true });
      window.scrollTo(0, 0);
    },
  );

  function cancelCloseTimer() {
    if (closeTimer !== undefined) {
      window.clearTimeout(closeTimer);
      closeTimer = undefined;
    }
  }

  function positionPopoverFallback() {
    if (!accountPopoverEl || !accountTriggerEl || supportsAnchorArea()) return;
    const rect = accountTriggerEl.getBoundingClientRect();
    accountPopoverEl.style.left = `${Math.max(8, Math.round(rect.left))}px`;
    accountPopoverEl.style.bottom = `${Math.max(8, Math.round(window.innerHeight - rect.top + 8))}px`;
    accountPopoverEl.style.top = "auto";
  }

  function openAccountMenu(focusFirstItem = false) {
    cancelCloseTimer();
    enterMenuOnOpen = focusFirstItem;
    positionPopoverFallback();
    if (hasNativePopover()) {
      if (!accountPopoverEl!.matches(":popover-open")) {
        try {
          accountPopoverEl!.showPopover();
        } catch {}
      } else if (focusFirstItem) {
        logoutItemEl?.focus();
      }
      return;
    }
    setAccountOpen(true);
    if (focusFirstItem) queueMicrotask(() => logoutItemEl?.focus());
  }

  function closeAccountMenu(restoreFocus = false) {
    cancelCloseTimer();
    restoreFocusOnClose = restoreFocus;
    if (hasNativePopover()) {
      if (accountPopoverEl!.matches(":popover-open")) {
        try {
          accountPopoverEl!.hidePopover();
        } catch {}
      }
      return;
    }
    setAccountOpen(false);
    if (restoreFocus) accountTriggerEl?.focus();
  }

  function scheduleCloseAccountMenu() {
    cancelCloseTimer();
    closeTimer = window.setTimeout(() => {
      closeAccountMenu(false);
    }, 150);
  }

  if (typeof document !== "undefined") {
    const onDocPointerDown = (e: PointerEvent) => {
      if (hasNativePopover() || !accountOpen()) return;
      const target = e.target as Node | null;
      if (
        target &&
        !accountTriggerEl?.contains(target) &&
        !accountPopoverEl?.contains(target)
      ) {
        closeAccountMenu(false);
      }
    };
    const onDocKeyDown = (e: KeyboardEvent) => {
      if (hasNativePopover() || !accountOpen()) return;
      if (e.key === "Escape") {
        e.preventDefault();
        closeAccountMenu(true);
      }
    };
    document.addEventListener("pointerdown", onDocPointerDown);
    document.addEventListener("keydown", onDocKeyDown);
    onCleanup(() => {
      cancelCloseTimer();
      document.removeEventListener("pointerdown", onDocPointerDown);
      document.removeEventListener("keydown", onDocKeyDown);
    });
  }

  const renderNav = (mobile = false) => (
    <nav aria-label="主导航" class="space-y-[18px]">
      <For each={sections}>
        {(sec) => (
          <div class="space-y-0.5">
            <h2 class="px-2.5 pb-1 text-[11px] font-medium text-[var(--dial-text-tertiary)]">
              {sec.name}
            </h2>
            <For each={sec.items}>
              {(item) => {
                const Icon = item.icon;
                return (
                  <a
                    href={`/admin${item.to}`}
                    aria-current={isCurrent(item.to) ? "page" : undefined}
                    onClick={() => setNavOpen(false)}
                    class={cn(
                      "flex items-center gap-[9px] rounded-[var(--dial-radius)] px-2.5 text-[13px] transition-colors",
                      mobile ? "h-9" : "h-8",
                      isCurrent(item.to)
                        ? "bg-[var(--dial-quiet)] font-semibold text-[var(--dial-text-root)]"
                        : "font-medium text-[var(--dial-text-label)] hover:bg-[var(--dial-surface)] hover:text-[var(--dial-text-root)]",
                    )}
                  >
                    <Icon size={15} />
                    <span>{item.label}</span>
                  </a>
                );
              }}
            </For>
          </div>
        )}
      </For>
    </nav>
  );

  const renderDesktopFooter = () => (
    <div class="mt-auto border-t border-[var(--dial-border-subtle)] pt-2.5">
      <div class="flex items-center justify-between gap-2">
        <button
          ref={accountTriggerEl}
          type="button"
          aria-haspopup="menu"
          aria-expanded={accountOpen() ? "true" : "false"}
          aria-controls={accountPopoverId}
          aria-label={`账户 ${props.username}`}
          onPointerEnter={(e) => {
            if (e.pointerType !== "touch") openAccountMenu(false);
          }}
          onPointerLeave={(e) => {
            if (e.pointerType !== "touch") scheduleCloseAccountMenu();
          }}
          onClick={(e) => {
            const isKeyboardClick = e.detail === 0;
            if (accountOpen()) {
              closeAccountMenu(isKeyboardClick);
            } else {
              openAccountMenu(isKeyboardClick);
            }
          }}
          onKeyDown={(e) => {
            if (e.key === "ArrowUp" || e.key === "ArrowDown") {
              e.preventDefault();
              openAccountMenu(true);
            }
          }}
          class={cn(
            "account-trigger flex min-w-0 items-center gap-[9px] rounded-[var(--dial-radius)] py-1 pr-2 pl-1.5 text-left transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
            accountOpen()
              ? "bg-[var(--dial-surface)]"
              : "hover:bg-[var(--dial-surface)]",
          )}
        >
          <Avatar agent="nova" class="size-[26px]" />
          <span class="truncate text-[13px] font-semibold text-[var(--dial-text-root)]">
            {props.username}
          </span>
        </button>

        <div
          id={accountPopoverId}
          ref={accountPopoverEl}
          popover="auto"
          hidden={!hasNativePopover() && !accountOpen()}
          data-open={accountOpen() ? "true" : undefined}
          onToggle={(e) => {
            const nextOpen = (e as ToggleEvent).newState === "open";
            setAccountOpen(nextOpen);
            if (nextOpen) {
              positionPopoverFallback();
              if (enterMenuOnOpen) {
                enterMenuOnOpen = false;
                queueMicrotask(() => logoutItemEl?.focus());
              }
            } else {
              enterMenuOnOpen = false;
              if (restoreFocusOnClose) {
                restoreFocusOnClose = false;
                accountTriggerEl?.focus();
              }
            }
          }}
          onPointerEnter={(e) => {
            if (e.pointerType !== "touch") cancelCloseTimer();
          }}
          onPointerLeave={(e) => {
            if (e.pointerType !== "touch") scheduleCloseAccountMenu();
          }}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              e.preventDefault();
              closeAccountMenu(true);
            } else if (e.key === "Tab") {
              closeAccountMenu(false);
            }
          }}
          class="account-popover w-[152px] rounded-[var(--dial-radius-panel)] border border-[var(--dial-border)] bg-[var(--dial-bg-dropdown)] p-[5px] shadow-[var(--dial-shadow-md)] outline-none"
        >
          <div role="menu" aria-label="账户操作">
            <button
              ref={logoutItemEl}
              type="button"
              role="menuitem"
              disabled={props.loggingOut}
              onClick={() => {
                closeAccountMenu(false);
                props.onLogout();
              }}
              class="flex h-8 w-full items-center gap-2 rounded-[var(--dial-radius)] bg-[var(--dial-error-bg)] px-2.5 text-left text-[13px] font-medium text-[var(--dial-error)] transition-colors hover:brightness-95 focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-45 dark:hover:brightness-110"
            >
              <LogOutIcon size={14} />
              <span>{props.loggingOut ? "退出中…" : "退出账户"}</span>
            </button>
          </div>
        </div>

        <ThemeToggle variant="compact" class="shrink-0" />
      </div>
    </div>
  );

  const renderMobileFooter = () => (
    <div class="flex items-center justify-between gap-2.5 border-t border-[var(--dial-border-subtle)] pt-3">
      <div class="flex min-w-0 items-center gap-[9px]">
        <Avatar agent="nova" class="size-[26px]" />
        <span class="truncate text-[13px] font-semibold text-[var(--dial-text-root)]">
          {props.username}
        </span>
      </div>
      <button
        type="button"
        disabled={props.loggingOut}
        onClick={() => {
          setNavOpen(false);
          props.onLogout();
        }}
        class="inline-flex h-[30px] shrink-0 items-center gap-[5px] rounded-[var(--dial-radius)] bg-[var(--dial-error-bg)] px-2.5 text-xs font-medium text-[var(--dial-error)] transition-colors hover:brightness-95 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-45 dark:hover:brightness-110"
      >
        <LogOutIcon size={13} />
        <span>{props.loggingOut ? "退出中…" : "退出"}</span>
      </button>
    </div>
  );

  return (
    <div class="min-h-dvh bg-canvas md:grid md:grid-cols-[224px_minmax(0,1fr)]">
      <a
        href="#workspace"
        class="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-[var(--dial-radius)] focus:bg-[var(--dial-bg-panel)] focus:px-3 focus:py-2 focus:text-xs"
      >
        跳到主内容
      </a>

      {/* Desktop Sidebar */}
      <aside class="studio-inspector sticky top-0 hidden h-dvh flex-col gap-[18px] overflow-y-auto border-r border-[var(--dial-border-subtle)] px-3 py-3.5 md:flex">
        <div class="flex items-center px-1.5 py-1">
          <Brand />
        </div>

        {renderNav()}

        {renderDesktopFooter()}
      </aside>

      {/* Mobile Topbar + Drawer */}
      <header class="flex h-14 items-center justify-between border-b border-[var(--dial-border-subtle)] bg-[var(--dial-bg-elevated)] px-4 md:hidden">
        <Brand />
        <div class="flex items-center gap-1.5">
          <ThemeToggle variant="compact" />
          <Drawer
            open={navOpen()}
            onOpenChange={setNavOpen}
            title="控制台导航"
            trigger={
              <Button variant="ghost" size="icon" aria-label="打开导航">
                <MenuIcon size={18} />
              </Button>
            }
          >
            <div class="flex h-full flex-col justify-between gap-6">
              {renderNav(true)}
              {renderMobileFooter()}
            </div>
          </Drawer>
        </div>
      </header>

      <main
        ref={mainEl}
        tabindex={-1}
        id="workspace"
        class={cn(
          "w-full min-w-0 outline-none",
          isStudioRoute()
            ? "studio-stage md:h-dvh md:overflow-hidden"
            : "mx-auto max-w-[1440px] px-4 py-6 sm:px-7 sm:py-7 xl:px-10",
        )}
      >
        <PageBoundary>{props.children}</PageBoundary>
      </main>
    </div>
  );
}
