// @vitest-environment happy-dom
import { render } from "@solidjs/web";
import { afterEach, describe, expect, it, vi } from "vitest";
import { api } from "../../lib/api";
import { queryClient } from "../../lib/query";

vi.mock("@solidjs/router", () => ({
  useNavigate: () => vi.fn(),
}));

import PluginsPage from "./PluginsPage";

let dispose: (() => void) | undefined;
let host: HTMLDivElement | undefined;

async function flush() {
  await Promise.resolve();
  await new Promise((r) => setTimeout(r, 15));
}

afterEach(() => {
  dispose?.();
  dispose = undefined;
  host?.remove();
  host = undefined;
  queryClient.clear();
  vi.restoreAllMocks();
});

describe("PluginsPage Studio redesign", () => {
  it("stages plugin enable/disable inside the 480px config drawer with pure manual save", async () => {
    const samplePlugin = {
      id: "content-guard",
      name: "敏感词过滤",
      roles: ["middleware" as const],
      transport: "process" as const,
      source: "dir" as const,
      enabled: true,
      status: "running",
      endpoint: "plugins/content-guard",
      priority: 100,
      timeout_ms: 5000,
      fail_policy: "open" as const,
      options: {},
    };
    const updateSpy = vi.spyOn(api, "updatePlugin").mockResolvedValue({
      ok: true,
      plugin: { ...samplePlugin, enabled: false },
      data: [{ ...samplePlugin, enabled: false }],
    });
    vi.spyOn(api, "listPlugins").mockResolvedValue({
      data: [samplePlugin],
    });

    host = document.createElement("div");
    document.body.appendChild(host);
    dispose = render(() => <PluginsPage />, host);
    await flush();

    // No inline switch on list row
    expect(host.querySelector('tbody [role="switch"]')).toBeNull();

    const cfgBtn = host.querySelector<HTMLButtonElement>('button[aria-label="配置插件 content-guard"]')!;
    cfgBtn.click();
    await flush();

    const enableSwitch = document.querySelector<HTMLButtonElement>(
      '[role="switch"][aria-label="启用插件 content-guard"]',
    )!;
    enableSwitch.click();
    await flush();
    expect(updateSpy).not.toHaveBeenCalled();

    const saveBtn = Array.from(document.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("保存配置"),
    )!;
    saveBtn.click();
    await flush();
    expect(updateSpy).toHaveBeenCalledTimes(1);
    expect(updateSpy.mock.calls[0][1].enabled).toBe(false);
  });
});
