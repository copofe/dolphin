// @vitest-environment happy-dom
import { render } from "@solidjs/web";
import { afterEach, describe, expect, it, vi } from "vitest";
import { api } from "../../lib/api";
import { queryClient } from "../../lib/query";
import RoutesPage from "./RoutesPage";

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

describe("RoutesPage Studio redesign", () => {
  it("uses pure manual save in 560px drawer without auto-saving table switches", async () => {
    const upsertSpy = vi.spyOn(api, "upsertRoute").mockResolvedValue({
      id: "asr/prod",
      type: "asr",
      strategy: "failover",
      on_unsupported_param: "ignore",
      targets: [{ provider_id: "volcengine", model_id: "bigmodel-asr", weight: 1 }],
      enabled: false,
    });
    vi.spyOn(api, "listRoutes").mockResolvedValue({
      data: [
        {
          id: "asr/prod",
          type: "asr",
          description: "火山主用",
          strategy: "failover",
          pinned_target: "volcengine/bigmodel-asr",
          on_unsupported_param: "ignore",
          targets: [
            { provider_id: "volcengine", model_id: "bigmodel-asr", weight: 1 },
            { provider_id: "aliyun", model_id: "paraformer-v2", weight: 1 },
          ],
          enabled: true,
        },
      ],
    });
    vi.spyOn(api, "playgroundModels").mockResolvedValue({ snapshot_version: 1, data: [] });
    vi.spyOn(api, "concurrency").mockResolvedValue({
      current: 0,
      peak: 0,
      rejected: 0,
      active: {},
      accounts: [],
    });

    host = document.createElement("div");
    document.body.appendChild(host);
    dispose = render(() => <RoutesPage />, host);
    await flush();

    // No inline switch on list row
    expect(host.querySelector('tbody [role="switch"]')).toBeNull();
    expect(host.textContent).toContain("已锁定");

    // Open Config Drawer -> toggle 启用路由 -> must NOT auto-save until clicking 保存路由
    const cfgBtn = Array.from(host.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("配置"),
    )!;
    cfgBtn.click();
    await flush();

    const enableSwitch = document.querySelector<HTMLButtonElement>(
      '[role="switch"][aria-label="启用路由"]',
    )!;
    expect(enableSwitch).not.toBeNull();
    enableSwitch.click();
    await flush();
    expect(upsertSpy).not.toHaveBeenCalled();

    const saveBtn = Array.from(document.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("保存路由"),
    )!;
    saveBtn.click();
    await flush();
    expect(upsertSpy).toHaveBeenCalledTimes(1);
    expect(upsertSpy.mock.calls[0][0].enabled).toBe(false);
  });
});
