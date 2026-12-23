// @vitest-environment happy-dom
import { render } from "@solidjs/web";
import { afterEach, describe, expect, it, vi } from "vitest";
import { api } from "../../lib/api";
import { queryClient } from "../../lib/query";
import { UsagePanel } from "./UsagePanel";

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

describe("UsagePanel Studio 2-column cockpit", () => {
  it("renders historical metrics + accessible tabs on left and live concurrency inspector on right", async () => {
    vi.spyOn(api, "usageOverview").mockResolvedValue({
      window_hours: 24,
      requests: 12480,
      errors: 18,
      avg_ttfa_ms: 164,
      total_chars: 486000,
      total_audio_ms: 1420000,
      by_model: [
        {
          model_public_id: "aliyun/cosyvoice-v3-flash",
          provider_id: "aliyun",
          operation: "tts",
          requests: 5420,
          errors: 3,
          avg_ttfa_ms: 142,
          total_chars: 218400,
          total_audio_ms: 0,
        },
      ],
      recent: [
        {
          id: 1,
          request_id: "req_1",
          api_key_id: "k1",
          provider_id: "aliyun",
          model_public_id: "aliyun/cosyvoice-v3-flash",
          route_id: "tts/narrator",
          route_attempts: 2,
          operation: "tts",
          mode: "stream",
          status_code: 200,
          ttfa_ms: 138,
          duration_ms: 842,
          chars: 50,
          audio_ms: 0,
          created_at: "2026-12-23T03:54:12Z",
        },
      ],
    });
    vi.spyOn(api, "concurrency").mockResolvedValue({
      current: 7,
      peak: 24,
      rejected: 0,
      active: { acct_1: 4 },
      accounts: [
        {
          id: "acct_1",
          provider_id: "aliyun",
          name: "华东主账号",
          max_concurrent: 10,
          enabled: true,
        },
      ],
    });

    host = document.createElement("div");
    document.body.appendChild(host);
    dispose = render(() => <UsagePanel />, host);
    await flush();

    // Fixed right live inspector
    const liveAside = host.querySelector('aside[aria-label="实时并发"]')!;
    expect(liveAside.textContent).toContain("华东主账号");
    expect(liveAside.textContent).toContain("4 / 10");

    // Accessible tablist switching via keyboard ArrowRight
    const tabs = host.querySelectorAll<HTMLButtonElement>('[role="tab"]');
    expect(tabs.length).toBe(2);
    expect(tabs[0].getAttribute("aria-selected")).toBe("true");
    expect(host.textContent).toContain("aliyun/cosyvoice-v3-flash");

    tabs[0].dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true }));
    await flush();
    expect(tabs[1].getAttribute("aria-selected")).toBe("true");
    expect(host.textContent).toContain("tts/narrator");
    expect(host.textContent).toContain("2次尝试");
  });
});
