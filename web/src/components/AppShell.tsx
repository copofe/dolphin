import type { ReactNode } from "react";
import { NavLink } from "react-router-dom";
import { AudioLines, Boxes, KeyRound, LogOut, Play } from "lucide-react";
import { Button, ThemeToggle, cn } from "../ui";

const NAV_ITEMS = [
  { to: "/providers", label: "厂商与插件", icon: Boxes },
  { to: "/playground", label: "语音测试台", icon: Play },
  { to: "/keys", label: "密钥与用量", icon: KeyRound },
] as const;

export interface AppShellProps {
  username: string;
  onLogout: () => void;
  children: ReactNode;
}

export function AppShell({ username, onLogout, children }: AppShellProps) {
  return (
    <div className="flex min-h-screen flex-col bg-canvas text-fg">
      <header className="sticky top-0 z-30 border-b border-border bg-topbar backdrop-blur-md">
        <div className="mx-auto flex h-14 max-w-[1440px] items-center justify-between gap-4 px-4 sm:px-6">
          <div className="flex items-center gap-6">
            <NavLink
              to="/providers"
              className="flex items-center gap-2.5 text-sm font-semibold tracking-tight text-fg"
            >
              <span className="flex h-8 w-8 items-center justify-center rounded-xl bg-accent/12 text-accent ring-1 ring-accent/25">
                <AudioLines className="h-4 w-4" />
              </span>
              <span>Voice Gateway</span>
              <span className="rounded-md bg-surface-subtle px-1.5 py-0.5 text-[10px] font-mono font-medium text-fg-muted border border-border-subtle">
                v3
              </span>
            </NavLink>

            <nav aria-label="主导航" className="flex items-center gap-1">
              {NAV_ITEMS.map(({ to, label, icon: Icon }) => (
                <NavLink
                  key={to}
                  to={to}
                  className={({ isActive }) =>
                    cn(
                      "inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-[13px] font-medium transition-colors",
                      isActive
                        ? "bg-accent-soft text-accent-text"
                        : "text-fg-muted hover:bg-surface-hover hover:text-fg",
                    )
                  }
                >
                  <Icon className="h-3.5 w-3.5" />
                  <span>{label}</span>
                </NavLink>
              ))}
            </nav>
          </div>

          <div className="flex items-center gap-2">
            <span className="hidden text-xs text-fg-muted sm:inline">
              {username}
            </span>
            <ThemeToggle />
            <Button
              variant="ghost"
              size="sm"
              onClick={onLogout}
              title="退出登录"
            >
              <LogOut className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">退出</span>
            </Button>
          </div>
        </div>
      </header>

      <main className="mx-auto w-full max-w-[1440px] flex-1 px-4 py-5 sm:px-6">
        {children}
      </main>
    </div>
  );
}
