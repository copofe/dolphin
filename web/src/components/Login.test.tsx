// @vitest-environment happy-dom
import { render } from "@solidjs/web";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider } from "../ui";
import { api, ApiError } from "../lib/api";
import Login from "./Login";

let dispose: (() => void) | undefined;
let host: HTMLDivElement | undefined;

function mount(needsSetup: boolean, onAuthenticated = vi.fn()) {
  host = document.createElement("div");
  document.body.appendChild(host);
  dispose = render(
    () => (
      <ThemeProvider>
        <Login needsSetup={needsSetup} onAuthenticated={onAuthenticated} />
      </ThemeProvider>
    ),
    host,
  );
  return { host, onAuthenticated };
}

afterEach(() => {
  dispose?.();
  dispose = undefined;
  host?.remove();
  host = undefined;
  vi.restoreAllMocks();
});

describe("Login", () => {
  it("renders minimal centered login form with reserved 24px field feedback slots", () => {
    const { host: el } = mount(false);

    expect(el.querySelector("h1")?.textContent).toBe("登录 Dolphin");
    expect(el.querySelector("button[type='submit']")?.textContent?.trim()).toBe("登录");
    expect(el.querySelector<HTMLInputElement>("#vg-user")?.value).toBe("");
    expect(el.querySelector("#vg-user")?.getAttribute("aria-invalid")).toBe("false");
    expect(el.querySelector("#vg-pass")?.getAttribute("aria-invalid")).toBe("false");
    expect(el.querySelector("#vg-pass")?.getAttribute("aria-describedby")).toBeNull();
    expect(el.querySelectorAll("form .h-6")).toHaveLength(2);
  });

  it("shows inline error below password input without inserting a top banner", async () => {
    vi.spyOn(api, "authLogin").mockRejectedValue(new ApiError(401, "unauthorized", "用户名或密码错误"));
    const { host: el } = mount(false);
    await new Promise((r) => setTimeout(r, 10));

    const userInput = el.querySelector<HTMLInputElement>("#vg-user")!;
    userInput.value = "admin";
    userInput.dispatchEvent(new Event("input", { bubbles: true }));
    const passInput = el.querySelector<HTMLInputElement>("#vg-pass")!;
    passInput.value = "wrong-password";
    passInput.dispatchEvent(new Event("input", { bubbles: true }));
    await new Promise((r) => setTimeout(r, 10));

    el.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    await vi.waitFor(() => {
      expect(el.querySelector("#vg-pass-msg")?.textContent).toBe("用户名或密码错误");
    });

    expect(passInput.getAttribute("aria-invalid")).toBe("true");
    expect(passInput.getAttribute("aria-describedby")).toBe("vg-pass-msg");
    // Only the reserved slot under the password field carries the alert; no alert sits before #vg-user.
    const formChildren = Array.from(el.querySelector("form")!.children);
    expect(formChildren[0].querySelector("#vg-user")).not.toBeNull();
    expect(formChildren[1].querySelector("#vg-pass-msg")?.textContent).toBe("用户名或密码错误");

    // Typing clears the error state immediately.
    passInput.value = "next-password";
    passInput.dispatchEvent(new Event("input", { bubbles: true }));
    await vi.waitFor(() => {
      expect(el.querySelector("#vg-pass-msg")).toBeNull();
    });
    expect(passInput.getAttribute("aria-invalid")).toBe("false");
  });

  it("renders setup flow with inline password hint and confirm validation in reserved slots", async () => {
    const { host: el } = mount(true);
    await new Promise((r) => setTimeout(r, 10));

    expect(el.querySelector("h1")?.textContent).toBe("创建管理员");
    expect(el.querySelector("button[type='submit']")?.textContent?.trim()).toBe("创建并登录");
    expect(el.querySelector("#vg-pass-msg")?.textContent).toBe("至少 12 位");
    expect(el.querySelector("#vg-pass")?.getAttribute("aria-describedby")).toBe("vg-pass-msg");
    expect(el.querySelectorAll("form .h-6")).toHaveLength(3);

    const userInput = el.querySelector<HTMLInputElement>("#vg-user")!;
    const passInput = el.querySelector<HTMLInputElement>("#vg-pass")!;
    const confirmInput = el.querySelector<HTMLInputElement>("#vg-confirm")!;
    userInput.value = "admin";
    userInput.dispatchEvent(new Event("input", { bubbles: true }));
    passInput.value = "valid-12-char-pass";
    passInput.dispatchEvent(new Event("input", { bubbles: true }));
    confirmInput.value = "mismatch-password";
    confirmInput.dispatchEvent(new Event("input", { bubbles: true }));
    await new Promise((r) => setTimeout(r, 10));

    el.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    await vi.waitFor(() => {
      expect(el.querySelector("#vg-confirm-msg")?.textContent).toBe("两次输入的密码不一致");
    });
    expect(confirmInput.getAttribute("aria-invalid")).toBe("true");
    expect(confirmInput.getAttribute("aria-describedby")).toBe("vg-confirm-msg");
  });
});
