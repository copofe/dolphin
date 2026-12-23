// @vitest-environment happy-dom
import { render } from "@solidjs/web";
import { afterEach, describe, expect, it, vi } from "vitest";
import { api } from "../../lib/api";
import { queryClient } from "../../lib/query";
import KeysPage from "./KeysPage";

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

describe("KeysPage Studio redesign", () => {
  it("stages active/revoked status and saves manually from the 560px drawer", async () => {
    const updateSpy = vi.spyOn(api, "updateAPIKey").mockResolvedValue({
      id: "k1",
      name: "生产客服后端",
      key_prefix: "sk-dlp-9f2a••••",
      has_secret: true,
      scopes: ["tts", "asr"],
      allowed_models: ["*"],
      max_voices: 0,
      max_concurrent: 20,
      rpm_limit: 120,
      daily_char_limit: 0,
      daily_audio_ms_limit: 0,
      status: "revoked",
      created_at: "2026-12-20T00:00:00Z",
    });
    vi.spyOn(api, "listAPIKeys").mockResolvedValue({
      data: [
        {
          id: "k1",
          name: "生产客服后端",
          key_prefix: "sk-dlp-9f2a••••",
          has_secret: true,
          scopes: ["tts", "asr"],
          allowed_models: ["*"],
          max_voices: 0,
          max_concurrent: 20,
          rpm_limit: 120,
          daily_char_limit: 0,
          daily_audio_ms_limit: 0,
          status: "active",
          created_at: "2026-12-20T00:00:00Z",
        },
      ],
    });
    vi.spyOn(api, "playgroundModels").mockResolvedValue({ snapshot_version: 1, data: [] });
    vi.spyOn(api, "listProviders").mockResolvedValue({ snapshot_version: 1, data: [] });

    host = document.createElement("div");
    document.body.appendChild(host);
    dispose = render(() => <KeysPage />, host);
    await flush();

    // Open Config Drawer
    const cfgBtn = host.querySelector<HTMLButtonElement>('button[aria-label="配置密钥 生产客服后端"]')!;
    cfgBtn.click();
    await flush();

    const enableSwitch = document.querySelector<HTMLButtonElement>(
      '[role="switch"][aria-label="启用密钥"]',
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
    expect(updateSpy.mock.calls[0][1].status).toBe("revoked");
  });
});
