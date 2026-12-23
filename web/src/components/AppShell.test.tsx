// @vitest-environment happy-dom
import { render } from "@solidjs/web";
import { createRouter } from "@solidjs/router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider } from "../ui";
import { AppShell } from "./AppShell";

let dispose: (() => void) | undefined;
let host: HTMLDivElement | undefined;

function mount(props: { username?: string; loggingOut?: boolean; onLogout?: () => void } = {}) {
  const onLogout = props.onLogout ?? vi.fn();
  window.history.replaceState({}, "", "/admin/playground");
  const Router = createRouter({
    base: "/admin",
    routes: [
      { path: "/playground", component: () => <div>Playground Content</div> },
      { path: "/providers", component: () => <div>Providers Content</div> },
      { path: "*all", component: () => <div>Fallback</div> },
    ],
  });

  host = document.createElement("div");
  document.body.appendChild(host);
  dispose = render(
    () => (
      <ThemeProvider>
        <Router>
          {(routeProps) => (
            <AppShell
              username={props.username ?? "admin"}
              loggingOut={props.loggingOut ?? false}
              onLogout={onLogout}
            >
              {routeProps.children}
            </AppShell>
          )}
        </Router>
      </ThemeProvider>
    ),
    host,
  );
  return { host, onLogout };
}

afterEach(() => {
  dispose?.();
  dispose = undefined;
  host?.remove();
  host = undefined;
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("AppShell", () => {
  it("renders global layout without search box, role label, or standalone theme row", () => {
    const { host: el } = mount({ username: "admin" });
    const aside = el.querySelector("aside")!;

    expect(aside.textContent).not.toContain("搜索");
    expect(aside.textContent).not.toContain("快速跳转");
    expect(aside.textContent).not.toContain("管理员");
    expect(aside.textContent).not.toContain("外观主题");
    expect(aside.textContent).not.toContain("语音工作台");

    const headings = Array.from(aside.querySelectorAll("nav h2")).map((h) => h.textContent?.trim());
    expect(headings).toEqual(["工作台", "网关管理"]);

    const studioLinks = Array.from(aside.querySelectorAll("nav > div:nth-child(1) a")).map((a) =>
      a.textContent?.trim(),
    );
    expect(studioLinks).toEqual(["文字转语音", "音色库", "新建音色", "语音转文字"]);

    const gatewayLinks = Array.from(aside.querySelectorAll("nav > div:nth-child(2) a")).map((a) =>
      a.textContent?.trim(),
    );
    expect(gatewayLinks).toEqual([
      "供应商",
      "模型路由",
      "API 密钥",
      "用量与延迟",
      "插件",
      "操作日志",
    ]);

    // Theme toggle sits in the footer row beside the account trigger.
    const accountTrigger = aside.querySelector<HTMLButtonElement>('button[aria-haspopup="menu"]');
    expect(accountTrigger?.textContent?.trim()).toBe("admin");
    expect(accountTrigger?.getAttribute("aria-expanded")).toBe("false");
    expect(aside.querySelector('button[aria-label^="主题："]')).not.toBeNull();
  });

  it("opens account popover on hover, stays open when moving into popover, and logs out on click", async () => {
    vi.useFakeTimers();
    const { host: el, onLogout } = mount({ username: "admin" });
    const aside = el.querySelector("aside")!;
    const trigger = aside.querySelector<HTMLButtonElement>('button[aria-haspopup="menu"]')!;
    const popover = aside.querySelector<HTMLDivElement>("#dolphin-account-popover")!;
    const logoutBtn = popover.querySelector<HTMLButtonElement>('button[role="menuitem"]')!;

    expect(popover.hidden).toBe(true);

    // Hovering trigger opens popover without moving focus.
    trigger.dispatchEvent(new PointerEvent("pointerenter", { pointerType: "mouse" }));
    await Promise.resolve();
    expect(popover.hidden).toBe(false);
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(document.activeElement).not.toBe(logoutBtn);

    // Leaving trigger starts close timer, entering popover cancels it.
    trigger.dispatchEvent(new PointerEvent("pointerleave", { pointerType: "mouse" }));
    vi.advanceTimersByTime(80);
    popover.dispatchEvent(new PointerEvent("pointerenter", { pointerType: "mouse" }));
    vi.advanceTimersByTime(200);
    await Promise.resolve();
    expect(popover.hidden).toBe(false);

    // Leaving popover closes it after delay.
    popover.dispatchEvent(new PointerEvent("pointerleave", { pointerType: "mouse" }));
    vi.advanceTimersByTime(160);
    await Promise.resolve();
    expect(popover.hidden).toBe(true);

    // Re-open via hover and click logout.
    trigger.dispatchEvent(new PointerEvent("pointerenter", { pointerType: "mouse" }));
    await Promise.resolve();
    logoutBtn.click();
    await Promise.resolve();
    expect(onLogout).toHaveBeenCalledTimes(1);
    expect(popover.hidden).toBe(true);
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
  });

  it("supports keyboard open with ArrowUp and dismiss with Escape restoring focus", async () => {
    const { host: el } = mount({ username: "admin" });
    const aside = el.querySelector("aside")!;
    const trigger = aside.querySelector<HTMLButtonElement>('button[aria-haspopup="menu"]')!;
    const popover = aside.querySelector<HTMLDivElement>("#dolphin-account-popover")!;
    const logoutBtn = popover.querySelector<HTMLButtonElement>('button[role="menuitem"]')!;

    trigger.focus();
    trigger.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowUp", bubbles: true }));
    await Promise.resolve();
    expect(popover.hidden).toBe(false);
    expect(document.activeElement).toBe(logoutBtn);

    popover.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    await Promise.resolve();
    expect(popover.hidden).toBe(true);
    expect(document.activeElement).toBe(trigger);
  });
});
